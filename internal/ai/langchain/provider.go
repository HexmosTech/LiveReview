package langchain

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/livereview/internal/aiconnectors"
	"github.com/tmc/langchaingo/llms"
	"github.com/tmc/langchaingo/llms/anthropic"
	"github.com/tmc/langchaingo/llms/bedrock"
	"github.com/tmc/langchaingo/llms/googleai"
	"github.com/tmc/langchaingo/llms/googleai/vertex"
	"github.com/tmc/langchaingo/llms/ollama"
	"github.com/tmc/langchaingo/llms/openai"

	"github.com/livereview/internal/aidefault"
	"github.com/livereview/internal/batch"
	"github.com/livereview/internal/llm/adaptivelimiter"
	"github.com/livereview/internal/logging"
	"github.com/livereview/internal/prompts"
	vendorpack "github.com/livereview/internal/prompts/vendor"
	"github.com/livereview/pkg/models"
)

// LangchainProvider implements the AI Provider interface using langchain abstractions
type LangchainProvider struct {
	llm            llms.Model
	apiKey         string
	modelName      string
	maxTokens      int
	temperature    float64
	temperatureSet bool
	providerType   string                // NEW: Provider type (gemini, ollama, openai, etc.)
	baseURL        string                // NEW: Base URL for custom endpoints
	logger         *logging.ReviewLogger // Logger for this review
	providerName   string                // NEW: Provider name (e.g. "livereview-default-ai")
	gcpProjectID   string
	gcpLocation    string
	awsAccessKeyID string
	awsRegion      string
}

type aiResponseFileSummary struct {
	FilePath   string   `json:"filePath"`
	Summary    string   `json:"summary"`
	KeyChanges []string `json:"keyChanges"`
}

// minInt returns the minimum of two integers
func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// formatHunkWithLineNumbers processes a diff hunk to add line number annotations
// This is CRITICAL for proper comment positioning - handles multiple hunks properly
func (p *LangchainProvider) formatHunkWithLineNumbers(hunk models.DiffHunk) string {
	// Logger accessed via p.logger

	// Extract the original hunk content
	content := hunk.Content
	lines := strings.Split(content, "\n")

	if p.logger != nil {
		p.logger.Log("Processing hunk with %d lines of content", len(lines))
	}

	// Find all hunk headers in the content to handle multiple hunks
	var hunkBoundaries []int
	headerPattern := `@@ -(\d+),(\d+) \+(\d+),(\d+) @@`
	re := regexp.MustCompile(headerPattern)

	for i, line := range lines {
		if re.MatchString(line) {
			hunkBoundaries = append(hunkBoundaries, i)
			if p.logger != nil {
				p.logger.Log("Found hunk header at line %d: %s", i, line)
			}
		}
	}

	// If we don't have any hunk headers, process as single hunk with metadata
	if len(hunkBoundaries) == 0 {
		if p.logger != nil {
			p.logger.Log("No @@ headers found, using hunk metadata: old=%d+%d, new=%d+%d",
				hunk.OldStartLine, hunk.OldLineCount, hunk.NewStartLine, hunk.NewLineCount)
		}
		return p.formatSingleHunk(lines, hunk.OldStartLine, hunk.NewStartLine, "")
	}

	// If we have only one hunk header, process normally
	if len(hunkBoundaries) == 1 {
		headerIdx := hunkBoundaries[0]
		headerLine := lines[headerIdx]

		// Extract line numbers from header
		matches := re.FindStringSubmatch(headerLine)
		if matches == nil {
			if p.logger != nil {
				p.logger.Log("Failed to parse header line: %s", headerLine)
			}
			return p.formatSingleHunk(lines, hunk.OldStartLine, hunk.NewStartLine, "")
		}

		oldStart, _ := strconv.Atoi(matches[1])
		newStart, _ := strconv.Atoi(matches[3])

		if p.logger != nil {
			p.logger.Log("Single hunk: oldStart=%d, newStart=%d", oldStart, newStart)
		}

		return p.formatSingleHunk(lines[headerIdx+1:], oldStart, newStart, headerLine)
	}

	// Handle multiple hunks - process each separately
	if p.logger != nil {
		p.logger.Log("Found multiple hunks (%d), processing separately", len(hunkBoundaries))
	}

	var result strings.Builder
	for i, startIdx := range hunkBoundaries {
		endIdx := len(lines)
		if i < len(hunkBoundaries)-1 {
			endIdx = hunkBoundaries[i+1]
		}

		headerLine := lines[startIdx]
		matches := re.FindStringSubmatch(headerLine)
		if matches == nil {
			if p.logger != nil {
				p.logger.Log("Failed to parse header line in multi-hunk: %s", headerLine)
			}
			continue
		}

		oldStart, _ := strconv.Atoi(matches[1])
		newStart, _ := strconv.Atoi(matches[3])

		if p.logger != nil {
			p.logger.Log("Processing sub-hunk %d (lines %d-%d): oldStart=%d, newStart=%d",
				i+1, startIdx, endIdx-1, oldStart, newStart)
		}

		// Process this individual hunk
		hunkContent := p.formatSingleHunk(lines[startIdx+1:endIdx], oldStart, newStart, headerLine)
		result.WriteString(hunkContent)

		// Add separator between hunks except for the last one
		if i < len(hunkBoundaries)-1 {
			result.WriteString("\n")
		}
	}

	return result.String()
}

// formatSingleHunk formats a single hunk with line numbers
// Returns content formatted as "OLD | NEW | CONTENT" table
func (p *LangchainProvider) formatSingleHunk(lines []string, oldStart, newStart int, header string) string {
	// Logger accessed via p.logger

	var result strings.Builder

	// Add header if provided
	if header != "" {
		result.WriteString(header + "\n")
	}

	// Add table header
	result.WriteString("OLD | NEW | CONTENT\n")
	result.WriteString("----|-----|--------\n")

	currentOldLine := oldStart
	currentNewLine := newStart

	for _, line := range lines {
		if len(line) == 0 {
			continue
		}

		prefix := line[0:1]
		content := ""
		if len(line) > 1 {
			content = line[1:]
		}

		var oldNum, newNum string

		switch prefix {
		case "+":
			// Added line - only appears in new version
			oldNum = "   "
			newNum = fmt.Sprintf("%3d", currentNewLine)
			currentNewLine++

		case "-":
			// Removed line - only appears in old version
			oldNum = fmt.Sprintf("%3d", currentOldLine)
			newNum = "   "
			currentOldLine++

		case " ":
			// Context line - appears in both versions
			oldNum = fmt.Sprintf("%3d", currentOldLine)
			newNum = fmt.Sprintf("%3d", currentNewLine)
			currentOldLine++
			currentNewLine++

		default:
			// Handle special cases first
			if strings.HasPrefix(line, "@@") {
				// This is likely a stray hunk header that shouldn't be here
				if p.logger != nil {
					p.logger.Log("Encountered unexpected hunk header in content: %s", line)
				}
				// Skip processing this line
				continue
			}

			// Unknown prefix - treat as context but log it
			if p.logger != nil && prefix != "" {
				p.logger.Log("Unknown line prefix '%s' in hunk, treating as context: %s", prefix, line)
			}
			oldNum = fmt.Sprintf("%3d", currentOldLine)
			newNum = fmt.Sprintf("%3d", currentNewLine)
			currentOldLine++
			currentNewLine++
		}

		// Format the line with proper table structure
		result.WriteString(fmt.Sprintf("%s | %s | %s%s\n", oldNum, newNum, prefix, content))
	}

	if p.logger != nil {
		p.logger.Log("Formatted hunk: old lines %d-%d, new lines %d-%d",
			oldStart, currentOldLine-1, newStart, currentNewLine-1)
	}

	return result.String()
}

// Config for the langchain provider
type Config struct {
	APIKey         string  `json:"api_key"`
	ModelName      string  `json:"model_name"`
	MaxTokens      int     `json:"max_tokens"`
	Temperature    float64 `json:"temperature"`
	TemperatureSet bool    `json:"temperature_set"`
	ProviderType   string  `json:"provider_type"` // NEW: "gemini", "ollama", "openai", etc.
	BaseURL        string  `json:"base_url"`      // NEW: For custom endpoints like Ollama
	ProviderName   string  `json:"provider_name"` // NEW: Provider name (e.g. "livereview-default-ai")
	GCPProjectID   string  `json:"gcp_project_id"`
	GCPLocation    string  `json:"gcp_location"`
	AWSAccessKeyID string  `json:"aws_access_key_id"`
	AWSRegion      string  `json:"aws_region"`
}

// New creates a new langchain-based AI provider
func New(config Config, logger *logging.ReviewLogger) *LangchainProvider {
	return &LangchainProvider{
		apiKey:         config.APIKey,
		modelName:      config.ModelName,
		maxTokens:      config.MaxTokens,
		temperature:    config.Temperature,
		temperatureSet: config.TemperatureSet,
		providerType:   config.ProviderType, // NEW
		baseURL:        config.BaseURL,      // NEW
		logger:         logger,              // NEW: Thread logger through
		providerName:   config.ProviderName, // NEW
		gcpProjectID:   config.GCPProjectID,
		gcpLocation:    config.GCPLocation,
		awsAccessKeyID: config.AWSAccessKeyID,
		awsRegion:      config.AWSRegion,
	}
}

func (p *LangchainProvider) effectiveTemperature() float64 {
	provider := strings.ToLower(p.providerType)
	model := strings.ToLower(p.getModelName())

	// OpenAI o-series only supports the default temperature behavior.
	if provider == "openai" && isOpenAISeriesModel(model) {
		return 1.0
	}

	return normalizeTemperature(p.temperature, p.temperatureSet)
}

// buildCallOptions creates a slice of CallOption with the provider's default model configuration.
func (p *LangchainProvider) buildCallOptions(extra ...llms.CallOption) []llms.CallOption {
	var opts []llms.CallOption

	isGemini := false
	switch strings.ToLower(p.providerType) {
	case "gemini", "googleai", "gemini-enterprise", "vertex":
		isGemini = true
	}

	if !isGemini {
		opts = append(opts, llms.WithTemperature(p.effectiveTemperature()))
	}
	opts = append(opts, extra...)
	return opts
}

func isOpenAISeriesModel(model string) bool {
	model = strings.TrimSpace(strings.ToLower(model))
	if len(model) < 2 || model[0] != 'o' {
		return false
	}
	return model[1] >= '0' && model[1] <= '9'
}

func normalizeTemperature(temp float64, isSet bool) float64 {
	if !isSet {
		return 0.4
	}
	if math.IsNaN(temp) || math.IsInf(temp, 0) {
		return 0.4
	}
	if temp < 0 {
		return 0
	}
	if temp > 2 {
		return 2
	}
	return temp
}

func (p *LangchainProvider) Name() string {
	if p.providerType != "" {
		return p.providerType
	}
	return "langchain"
}

func (p *LangchainProvider) MaxTokensPerBatch() int {
	if p.maxTokens <= 0 {
		// Provider-specific defaults if not configured
		switch strings.ToLower(p.providerType) {
		case "ollama":
			return 8000 // Conservative limit for Ollama models
		case "gemini", "googleai":
			return 30000 // Gemini can handle larger batches
		case "openai":
			return 16000 // OpenAI models like GPT-3.5/4
		case "deepseek":
			return 16000 // DeepSeek chat/reasoner models
		case "openrouter":
			return 8000 // OpenRouter models commonly cap around 8k; stay conservative
		case "anthropic", "anthropic-compatible":
			return 20000 // Claude models
		case "bedrock":
			return 20000 // Claude/Nova models via Bedrock can handle large batches
		default:
			return 8000 // Conservative default for unknown providers
		}
	}
	return p.maxTokens
}

func (p *LangchainProvider) Configure(config map[string]interface{}) error {
	if apiKey, ok := config["api_key"].(string); ok {
		p.apiKey = apiKey
	}
	if modelName, ok := config["model_name"].(string); ok {
		p.modelName = modelName
	}
	if maxTokens, ok := config["max_tokens"].(float64); ok { // JSON numbers are float64
		p.maxTokens = int(maxTokens)
	}
	if temperature, ok := config["temperature"].(float64); ok {
		p.temperature = temperature
		p.temperatureSet = true
	}
	if gcpProjectID, ok := config["gcp_project_id"].(string); ok {
		p.gcpProjectID = gcpProjectID
	}
	if gcpLocation, ok := config["gcp_location"].(string); ok {
		p.gcpLocation = gcpLocation
	}
	if awsAccessKeyID, ok := config["aws_access_key_id"].(string); ok {
		p.awsAccessKeyID = awsAccessKeyID
	}
	if awsRegion, ok := config["aws_region"].(string); ok {
		p.awsRegion = awsRegion
	}

	// Initialize the LLM
	return p.initializeLLM()
}

func (p *LangchainProvider) initializeLLM() error {
	switch strings.ToLower(p.providerType) {
	case "ollama":
		return p.initializeOllamaLLM()
	case "google", "googleai", "gemini":
		return p.initializeGeminiLLM()
	case "vertex", "gemini-enterprise":
		return p.initializeVertexLLM()
	case "openai":
		return p.initializeOpenAILLM()
	case "deepseek":
		p.baseURL = aiconnectors.ResolveBaseURLForProviderName(p.providerType, p.baseURL)
		return p.initializeOpenAILLM()
	case "openrouter":
		p.baseURL = aiconnectors.ResolveBaseURLForProviderName(p.providerType, p.baseURL)
		return p.initializeOpenAILLM()
	case "atlas":
		p.baseURL = aiconnectors.ResolveBaseURLForProviderName(p.providerType, p.baseURL)
		return p.initializeOpenAILLM()
	case "anthropic", "claude", "anthropic-compatible":
		return p.initializeAnthropicLLM()
	case "bedrock":
		return p.initializeBedrockLLM()
	default:
		// Logger accessed via p.logger
		p.logger.Log("WARNING: Unknown provider type '%s', falling back to Gemini", p.providerType)
		return p.initializeGeminiLLM()
	}
}

func (p *LangchainProvider) initializeOllamaLLM() error {
	options := []ollama.Option{
		ollama.WithModel(p.getModelName()),
	}

	if p.baseURL != "" {
		// Clean up base URL - remove trailing /api/ if present for Ollama
		cleanURL := strings.TrimSuffix(p.baseURL, "/api/")
		cleanURL = strings.TrimSuffix(cleanURL, "/api")
		cleanURL = strings.TrimSuffix(cleanURL, "/")

		fmt.Printf("[OLLAMA INIT] Original base URL: %s\n", p.baseURL)
		fmt.Printf("[OLLAMA INIT] Cleaned base URL: %s\n", cleanURL)

		options = append(options, ollama.WithServerURL(cleanURL))
	}

	// If API key is provided, it might be a JWT token for authentication
	// We need to add it as an Authorization header
	if p.apiKey != "" {
		fmt.Printf("[OLLAMA INIT] API key provided (length: %d), adding as Authorization header\n", len(p.apiKey))

		// Create a custom HTTP client with Authorization header and generous timeouts for Ollama
		client := &http.Client{
			Timeout: 10 * time.Minute, // Overall request timeout - very generous for large models
		}

		// Create a custom transport that adds the Authorization header with generous connection timeouts
		transport := &http.Transport{
			TLSHandshakeTimeout:   30 * time.Second, // TLS timeout
			ResponseHeaderTimeout: 4 * time.Minute,  // Time to wait for response headers - MUCH more generous
			ExpectContinueTimeout: 10 * time.Second, // Expect 100-continue timeout
		}
		client.Transport = &authTransport{
			Transport: transport,
			token:     p.apiKey,
		}

		fmt.Printf("[OLLAMA INIT] Custom HTTP client configured with timeouts\n")
		options = append(options, ollama.WithHTTPClient(client))
	}

	fmt.Printf("[LANGCHAIN INIT] Initializing Ollama LLM with model: %s\n", p.getModelName())

	llm, err := ollama.New(options...)
	if err != nil {
		return fmt.Errorf("failed to create Ollama LLM: %w", err)
	}

	p.llm = llm
	return nil
}

// authTransport is a custom HTTP transport that adds Authorization header
type authTransport struct {
	Transport http.RoundTripper
	token     string
}

// maskCredentialHeader masks a header's value when the header name looks
// like it carries a credential (Authorization, API keys, tokens). This
// transport's debug logging runs on every LLM request in production, so
// without this every connector's API key would land in plaintext in the
// server log via the Authorization header dump below.
func maskCredentialHeader(name string, values []string) []string {
	lower := strings.ToLower(name)
	if lower != "authorization" && lower != "x-api-key" && !strings.Contains(lower, "token") && !strings.Contains(lower, "secret") {
		return values
	}
	masked := make([]string, len(values))
	for i, v := range values {
		if len(v) <= 12 {
			masked[i] = "[HIDDEN]"
		} else {
			masked[i] = v[:8] + "...[HIDDEN]"
		}
	}
	return masked
}

func (t *authTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	// Add Authorization header
	req.Header.Set("Authorization", "Bearer "+t.token)

	// Debug logging - show full request details including body
	fmt.Printf("[HTTP DEBUG] Request URL: %s\n", req.URL.String())
	fmt.Printf("[HTTP DEBUG] Request Method: %s\n", req.Method)
	fmt.Printf("[HTTP DEBUG] Authorization header set with token length: %d\n", len(t.token))
	fmt.Printf("[HTTP DEBUG] All Headers:\n")
	for k, v := range req.Header {
		fmt.Printf("  %s: %v\n", k, maskCredentialHeader(k, v))
	}

	// Log request body for debugging
	if req.Body != nil {
		bodyBytes, err := io.ReadAll(req.Body)
		if err == nil {
			fmt.Printf("[HTTP DEBUG] Request Body: %s\n", string(bodyBytes))
			// Restore the body for actual use
			req.Body = io.NopCloser(strings.NewReader(string(bodyBytes)))
		}
	}

	// Make the request
	resp, err := t.Transport.RoundTrip(req)

	// Debug response
	if err != nil {
		fmt.Printf("[HTTP DEBUG] Request failed: %v\n", err)
	} else {
		fmt.Printf("[HTTP DEBUG] Response status: %s\n", resp.Status)
		fmt.Printf("[HTTP DEBUG] Response content-type: %s\n", resp.Header.Get("Content-Type"))
		fmt.Printf("[HTTP DEBUG] Response headers:\n")
		for k, v := range resp.Header {
			fmt.Printf("  %s: %v\n", k, maskCredentialHeader(k, v))
		}
	}

	return resp, err
}

// openRouterLoggingTransport logs HTTP error bodies for OpenRouter to surface provider failures.
type openRouterLoggingTransport struct {
	base http.RoundTripper
}

func (t *openRouterLoggingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if t.base == nil {
		t.base = http.DefaultTransport
	}

	resp, err := t.base.RoundTrip(req)
	if err != nil {
		fmt.Printf("[OPENROUTER HTTP ERROR] request failed: %v\n", err)
		return resp, err
	}

	if resp != nil && resp.StatusCode >= 400 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		resp.Body.Close()
		resp.Body = io.NopCloser(bytes.NewBuffer(body))
		fmt.Printf("[OPENROUTER HTTP ERROR] status=%s url=%s body=%s\n",
			resp.Status, req.URL.String(), truncateString(string(body), 1200))
	}

	return resp, err
}

// atlasLoggingTransport logs HTTP error bodies for Atlas Cloud.
type atlasLoggingTransport struct {
	base http.RoundTripper
}

func (t *atlasLoggingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if t.base == nil {
		t.base = http.DefaultTransport
	}

	resp, err := t.base.RoundTrip(req)
	if err != nil {
		fmt.Printf("[ATLAS HTTP ERROR] request failed: %v\n", err)
		return resp, err
	}

	if resp != nil && resp.StatusCode >= 400 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
		resp.Body.Close()
		resp.Body = io.NopCloser(bytes.NewBuffer(body))
		fmt.Printf("[ATLAS HTTP ERROR] status=%s url=%s body=%s\n",
			resp.Status, req.URL.String(), truncateString(string(body), 1200))
	}

	return resp, err
}

func (p *LangchainProvider) initializeGeminiLLM() error {
	if p.apiKey == "" {
		return fmt.Errorf("API key is required for Gemini")
	}

	// Configure options for the LLM
	opts := []googleai.Option{
		googleai.WithAPIKey(p.apiKey),
		googleai.WithDefaultModel(p.getModelName()),
	}

	// Set max tokens if configured
	maxTokens := p.maxTokens
	if maxTokens <= 0 {
		maxTokens = 8192 // Default max output tokens for Gemini
	}
	opts = append(opts, googleai.WithDefaultMaxTokens(maxTokens))

	fmt.Printf("[LANGCHAIN INIT] Initializing Gemini LLM with model: %s, max tokens: %d\n", p.getModelName(), maxTokens)

	llm, err := googleai.New(context.Background(), opts...)
	if err != nil {
		return fmt.Errorf("failed to initialize Gemini LLM: %w", err)
	}

	p.llm = llm
	return nil
}

func (p *LangchainProvider) initializeVertexLLM() error {
	opts := []googleai.Option{
		googleai.WithCloudProject(p.gcpProjectID),
		googleai.WithCloudLocation(p.gcpLocation),
		aiconnectors.VertexEndpointOption(p.gcpLocation),
		googleai.WithDefaultModel(p.getModelName()),
	}

	maxTokens := p.maxTokens
	if maxTokens <= 0 {
		maxTokens = 8192
	}
	opts = append(opts, googleai.WithDefaultMaxTokens(maxTokens))

	if p.apiKey != "" {
		opts = append(opts, googleai.WithCredentialsJSON([]byte(p.apiKey)))
	}

	if p.logger != nil {
		p.logger.Log("[LANGCHAIN INIT] Initializing Vertex LLM (Gemini Enterprise) with model: %s, project: %s, location: %s", p.getModelName(), p.gcpProjectID, p.gcpLocation)
	}

	llm, err := vertex.New(context.Background(), opts...)
	if err != nil {
		return fmt.Errorf("failed to initialize Vertex LLM: %w", err)
	}

	p.llm = llm
	return nil
}

func (p *LangchainProvider) initializeBedrockLLM() error {
	if p.logger != nil {
		p.logger.Log("[LANGCHAIN INIT] Initializing Bedrock LLM with model: %s, region: %s", p.getModelName(), p.awsRegion)
	}

	cfg, err := aiconnectors.LoadBedrockAWSConfig(context.Background(), p.awsAccessKeyID, p.apiKey, p.awsRegion)
	if err != nil {
		return fmt.Errorf("failed to load AWS config for Bedrock: %w", err)
	}

	client := bedrockruntime.NewFromConfig(cfg)
	llm, err := bedrock.New(bedrock.WithClient(client), bedrock.WithModel(p.getModelName()))
	if err != nil {
		return fmt.Errorf("failed to initialize Bedrock LLM: %w", err)
	}

	p.llm = llm
	return nil
}

func (p *LangchainProvider) initializeOpenAILLM() error {
	if p.apiKey == "" {
		return fmt.Errorf("API key is required for OpenAI")
	}

	options := []openai.Option{
		openai.WithToken(p.apiKey),
		openai.WithModel(p.getModelName()),
	}

	if p.baseURL != "" {
		options = append(options, openai.WithBaseURL(p.baseURL))
	}

	if strings.EqualFold(p.providerType, "openrouter") {
		client := &http.Client{
			Transport: &openRouterLoggingTransport{base: http.DefaultTransport},
			Timeout:   5 * time.Minute,
		}
		options = append(options, openai.WithHTTPClient(client))
	} else if strings.EqualFold(p.providerType, "atlas") {
		client := &http.Client{
			Transport: &atlasLoggingTransport{base: http.DefaultTransport},
			Timeout:   5 * time.Minute,
		}
		options = append(options, openai.WithHTTPClient(client))
	}

	fmt.Printf("[LANGCHAIN INIT] Initializing OpenAI LLM with model: %s, base URL: %s\n", p.getModelName(), p.baseURL)

	llm, err := openai.New(options...)
	if err != nil {
		return fmt.Errorf("failed to create OpenAI LLM: %w", err)
	}

	p.llm = llm
	return nil
}

func (p *LangchainProvider) initializeAnthropicLLM() error {
	if p.apiKey == "" {
		return fmt.Errorf("API key is required for Anthropic")
	}

	modelName := p.getModelName()
	if strings.Contains(modelName, ".") {
		modelName = strings.ReplaceAll(modelName, ".", "-")
	}

	httpClient := &http.Client{
		Transport: &aiconnectors.AnthropicSanitizingTransport{Base: http.DefaultTransport},
	}

	options := []anthropic.Option{
		anthropic.WithToken(p.apiKey),
		anthropic.WithModel(modelName),
		anthropic.WithHTTPClient(httpClient),
	}
	if p.baseURL != "" {
		options = append(options, anthropic.WithBaseURL(p.baseURL))
	}

	fmt.Printf("[LANGCHAIN INIT] Initializing Anthropic LLM with model: %s, base URL: %s\n", modelName, p.baseURL)

	llm, err := anthropic.New(options...)
	if err != nil {
		return fmt.Errorf("failed to create Anthropic LLM: %w", err)
	}

	p.llm = llm
	return nil
}

func (p *LangchainProvider) getModelName() string {
	return p.modelName
}

// callAnthropicDirect makes a direct non-streaming POST to the Anthropic messages API.
// Used for anthropic-compatible providers (e.g. ClaudeAPI) to avoid langchaingo's internal
// streaming path, which hangs for models that don't use extended thinking (e.g. haiku).
func (p *LangchainProvider) callAnthropicDirect(ctx context.Context, prompt string, maxTokens int, temperature float64) (string, error) {
	baseURL := p.baseURL
	if baseURL == "" {
		baseURL = "https://api.anthropic.com/v1"
	}

	modelName := p.getModelName()

	type message struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	}
	reqPayload := map[string]interface{}{
		"model":      modelName,
		"max_tokens": maxTokens,
		"messages":   []message{{Role: "user", Content: prompt}},
	}
	// opus-4 models don't accept a temperature parameter
	if !strings.Contains(strings.ToLower(modelName), "opus-4") {
		reqPayload["temperature"] = temperature
	}

	bodyBytes, err := json.Marshal(reqPayload)
	if err != nil {
		return "", fmt.Errorf("marshal request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/messages", bytes.NewBuffer(bodyBytes))
	if err != nil {
		return "", fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("x-api-key", p.apiKey)
	req.Header.Set("anthropic-version", "2023-06-01")
	req.Header.Set("content-type", "application/json")

	httpClient := &http.Client{}
	resp, err := httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("http call: %w", err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("read response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("API error %d: %s", resp.StatusCode, truncateString(string(respBytes), 500))
	}

	var result struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		StopReason string `json:"stop_reason"`
	}
	if err := json.Unmarshal(respBytes, &result); err != nil {
		return "", fmt.Errorf("unmarshal response: %w", err)
	}

	for _, block := range result.Content {
		if block.Type == "text" && block.Text != "" {
			return block.Text, nil
		}
	}
	return "", fmt.Errorf("no text block in response (stop_reason=%s, blocks=%d)", result.StopReason, len(result.Content))
}

// callBedrockDirect calls the Bedrock LLM with an explicit System + Human message pair instead
// of langchaingo's llms.GenerateFromSinglePrompt (which sends only a Human message). This
// matters specifically for Amazon Nova models: langchaingo's Nova request builder always
// emits a `system` array entry, and when there's no system message its text is empty, producing
// a malformed empty object that Bedrock rejects with "required key [content] not found".
// Supplying a real system message keeps that field non-empty for every Bedrock model family.
func (p *LangchainProvider) callBedrockDirect(ctx context.Context, prompt string, maxTokens int, temperature float64) (string, error) {
	messages := []llms.MessageContent{
		{
			Role:  llms.ChatMessageTypeSystem,
			Parts: []llms.ContentPart{llms.TextContent{Text: "You are an expert code reviewer."}},
		},
		{
			Role:  llms.ChatMessageTypeHuman,
			Parts: []llms.ContentPart{llms.TextContent{Text: prompt}},
		},
	}

	resp, err := p.llm.GenerateContent(ctx, messages,
		llms.WithTemperature(temperature),
		llms.WithMaxTokens(maxTokens),
	)
	if err != nil {
		return "", err
	}
	if len(resp.Choices) == 0 {
		return "", errors.New("empty response from bedrock model")
	}
	return resp.Choices[0].Content, nil
}

func (p *LangchainProvider) getLoggedModelName() string {
	if p.providerName == aidefault.ProviderName {
		return aidefault.ProviderName
	}
	return p.modelName
}

// ReviewCode is the legacy method for backwards compatibility
func (p *LangchainProvider) ReviewCode(ctx context.Context, diffs []*models.CodeDiff) (*models.ReviewResult, error) {
	// Convert to the newer batch-based approach
	batchProcessor := batch.DefaultBatchProcessor()
	return p.ReviewCodeWithBatching(ctx, diffs, batchProcessor)
}

// ReviewCodeBatch processes a single batch of code diffs
func (p *LangchainProvider) ReviewCodeBatch(ctx context.Context, diffs []models.CodeDiff) (*batch.BatchResult, error) {
	if p.llm == nil {
		return nil, fmt.Errorf("LLM not initialized")
	}

	// Generate unique timestamp for this batch
	timestamp := time.Now().Format("20060102_150405_000")
	batchId := fmt.Sprintf("batch_%s", timestamp)

	// Get global logger
	// Logger accessed via p.logger

	// CRITICAL: Add line numbers to hunks BEFORE creating prompt
	// This is essential for proper comment positioning
	if p.logger != nil {
		p.logger.LogSection(fmt.Sprintf("LINE NUMBERING - Batch %s", batchId))
		p.logger.Log("Adding line numbers to %d diffs before prompt creation", len(diffs))
	}

	// Process each diff to add line numbers (FIRST STEP - before batching/splitting)
	for i, diff := range diffs {
		if p.logger != nil {
			p.logger.Log("Processing diff %d: %s (%d hunks)", i+1, diff.FilePath, len(diff.Hunks))
		}

		var originalHunks []string
		var formattedHunks []string

		for j, hunk := range diff.Hunks {
			// Save original content for logging
			originalHunks = append(originalHunks, hunk.Content)

			// Format the hunk with line numbers (RESTORE CRITICAL FUNCTIONALITY)
			formattedContent := p.formatHunkWithLineNumbers(hunk)
			formattedHunks = append(formattedHunks, formattedContent)

			// Update the hunk content with the formatted version
			diff.Hunks[j].Content = formattedContent

			if p.logger != nil {
				p.logger.Log("  Hunk %d: Added line numbers (old: %d-%d, new: %d-%d)",
					j+1, hunk.OldStartLine, hunk.OldStartLine+hunk.OldLineCount-1,
					hunk.NewStartLine, hunk.NewStartLine+hunk.NewLineCount-1)
			}
		}

		// Log the transformation for debugging
		if p.logger != nil && len(originalHunks) > 0 {
			p.logger.Log("Line numbering transformation for %s:", diff.FilePath)
			p.logger.Log("--- ORIGINAL HUNK ---")
			p.logger.LogDiff(diff.FilePath, originalHunks[0][:minInt(200, len(originalHunks[0]))]+"...")
			p.logger.Log("--- FORMATTED HUNK ---")
			p.logger.LogDiff(diff.FilePath, formattedHunks[0][:minInt(200, len(formattedHunks[0]))]+"...")
		}
	}

	// Now process the batch with already-formatted diffs
	return p.reviewCodeBatchFormatted(ctx, diffs, batchId)
}

// reviewCodeBatchFormatted processes diffs that already have line numbers formatted
// This is used for recursive batch processing to avoid double line numbering
func (p *LangchainProvider) reviewCodeBatchFormatted(ctx context.Context, diffs []models.CodeDiff, batchId string) (*batch.BatchResult, error) {
	// Logger accessed via p.logger

	// Generate the review prompt using Manager.Render + code changes section
	// Build manager with stub/real vendor pack (no DB store required for org-global defaults)
	basePack := vendorpack.New()
	mgr := prompts.NewManager(nil, basePack)
	base, err := mgr.Render(ctx, prompts.Context{OrgID: 0}, "code_review", nil)
	if err != nil {
		return nil, fmt.Errorf("build prompt failed: %w", err)
	}
	// Convert diffs slice to pointer slice for helper if needed
	diffPointers := make([]*models.CodeDiff, len(diffs))
	for i := range diffs {
		diffPointers[i] = &diffs[i]
	}
	prompt := base + "\n\n" + prompts.BuildConciseModeSection(ctx) + prompts.BuildRepoRulesSection(ctx) + prompts.BuildSecurityStandardsSection(ctx) + prompts.BuildCodeChangesSectionWithContext(ctx, diffPointers)

	// Log request to global logger and emit batch started event
	if p.logger != nil {
		p.logger.LogRequest(batchId, p.getLoggedModelName(), prompt)
		p.logger.Log("Processing batch %s with %d diffs", batchId, len(diffs))
		// Emit batch event so UI can show progress
		p.logger.EmitBatchStart(batchId, len(diffs))
	}

	// TEMP DEBUG: Write prompt to /tmp/ for inspection
	/*
		tmpPromptPath := fmt.Sprintf("/tmp/livereview_prompt_batch_%s.txt", batchId)
		if err := os.WriteFile(tmpPromptPath, []byte(prompt), 0644); err != nil {
			fmt.Printf("[DEBUG] Failed to write prompt to %s: %v\n", tmpPromptPath, err)
		} else {
			fmt.Printf("[DEBUG] Wrote prompt to %s (%d bytes)\n", tmpPromptPath, len(prompt))
		}
	*/

	// Extra defensive logging to help diagnose empty prompts in some environments
	// Only print a safe preview (head/tail) to avoid flooding logs
	safeHead := truncateString(prompt, 1200)
	safeTail := getLastChars(prompt, 600)
	fmt.Printf("[LLM PROMPT] Batch %s | length=%d chars\n", batchId, len(prompt))
	if len(prompt) == 0 {
		fmt.Printf("[LLM PROMPT] WARNING: Prompt is EMPTY — aborting early to avoid a no-op call.\n")
		return nil, fmt.Errorf("empty prompt produced; aborting")
	}
	fmt.Printf("[LLM PROMPT PREVIEW - HEAD]\n%s\n", safeHead)
	if len(prompt) > len(safeHead) {
		fmt.Printf("[LLM PROMPT PREVIEW - TAIL]\n%s\n", safeTail)
	}

	// Call the LLM with streaming
	fmt.Printf("[LANGCHAIN REQUEST] Calling LLM for batch %s with streaming...\n", batchId)
	fmt.Printf("[LANGCHAIN DEBUG] Provider type: %s, Model: %s, Base URL: %s\n",
		p.providerType, p.getLoggedModelName(), p.baseURL)

	// Create a timeout context. Previously 5 minutes (8 for Ollama) - cut to
	// 90s so one slow batch can't stall the whole review: with up to
	// batch.DefaultMaxConcurrentBatches batches now running concurrently (see
	// internal/batch/config.go), a single batch sitting on a 5-8 minute call
	// no longer just delays itself, it risks starving the retry budget before
	// review.Config.ReviewTimeout (4 minutes) fires. 90s is a real tradeoff,
	// not a free win: a genuinely-slow-but-otherwise-fine response is now cut
	// off more readily. Override via LIVEREVIEW_AI_STREAM_TIMEOUT_SECONDS (all
	// providers) or LIVEREVIEW_OLLAMA_STREAM_TIMEOUT_SECONDS (Ollama only,
	// takes precedence for Ollama) for self-hosted setups with slower models.
	streamTimeout := 90 * time.Second
	if v := os.Getenv("LIVEREVIEW_AI_STREAM_TIMEOUT_SECONDS"); v != "" {
		if secs, err := strconv.Atoi(v); err == nil && secs > 0 {
			streamTimeout = time.Duration(secs) * time.Second
		}
	}
	if strings.EqualFold(p.providerType, "ollama") {
		// Allow override via env var LIVEREVIEW_OLLAMA_STREAM_TIMEOUT_SECONDS
		if v := os.Getenv("LIVEREVIEW_OLLAMA_STREAM_TIMEOUT_SECONDS"); v != "" {
			if secs, err := strconv.Atoi(v); err == nil && secs > 0 {
				streamTimeout = time.Duration(secs) * time.Second
			}
		}
	}
	timeoutCtx, cancel := context.WithTimeout(ctx, streamTimeout)
	defer cancel()

	// Variables to collect the streaming response
	var responseBuilder strings.Builder
	var lastActivity time.Time = time.Now()
	var totalChunks int = 0
	var lastChunkPreview string

	// Create streaming function that prints chunks as they arrive
	streamingFunc := func(ctx context.Context, chunk []byte) error {
		chunkStr := string(chunk)
		totalChunks++
		lastActivity = time.Now()

		// Debug: Log raw chunk info to diagnose streaming issues
		fmt.Printf("[STREAM DEBUG] Received chunk %d: length=%d, content=%q\n", totalChunks, len(chunk), chunkStr)

		// For Ollama /api/chat endpoint, we might receive JSON chunks that need parsing
		if strings.EqualFold(p.providerType, "ollama") && strings.Contains(chunkStr, `"message"`) {
			// Try to parse as Ollama chat response
			var ollamaResp struct {
				Message struct {
					Content string `json:"content"`
				} `json:"message"`
				Done bool `json:"done"`
			}
			if err := json.Unmarshal(chunk, &ollamaResp); err == nil {
				// Successfully parsed - extract just the content
				content := ollamaResp.Message.Content
				if len(content) > 0 {
					lastChunkPreview = content
					fmt.Printf("[STREAM OLLAMA] Extracted content: %q\n", content)
					// Add the extracted content to response builder
					responseBuilder.WriteString(content)

					// Log to review logger
					if p.logger != nil {
						p.logger.Log("Streaming chunk %d (parsed): %q", totalChunks, content)
					}
					return nil
				}
			}
		}

		// Fallback: treat as plain text
		if len(chunkStr) > 0 {
			lastChunkPreview = chunkStr
		}

		// Print the chunk in real-time
		fmt.Printf("[STREAM] %s", chunkStr)

		// Also log to the review logger
		if p.logger != nil && len(chunkStr) > 0 {
			// Only log non-empty chunks to avoid spam
			if strings.TrimSpace(chunkStr) != "" {
				p.logger.Log("Streaming chunk %d: %q", totalChunks, chunkStr)
			}
		}

		// Add to response builder
		responseBuilder.WriteString(chunkStr)

		return nil
	}

	// Start activity monitor in a separate goroutine
	activityDone := make(chan bool)
	go func() {
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		start := time.Now()
		for {
			select {
			case <-activityDone:
				return
			case <-ticker.C:
				elapsed := time.Since(start)
				timeSinceActivity := time.Since(lastActivity)
				chunkPreview := lastChunkPreview
				if len(chunkPreview) > 40 {
					chunkPreview = chunkPreview[:40] + "..."
				}
				fmt.Printf("\n[STREAM PROGRESS] Elapsed: %v | Chunks: %d | Last activity: %v ago | Last chunk: %q\n", elapsed.Truncate(time.Second), totalChunks, timeSinceActivity.Truncate(time.Second), chunkPreview)
				if timeSinceActivity > 30*time.Second {
					fmt.Printf("[STREAM MONITOR] No activity for %v (chunks received: %d)\n", timeSinceActivity, totalChunks)
				}
			}
		}
	}()

	// Determine if we should force non-streaming mode
	// Ollama: opt-in via env var (useful behind proxies)
	// anthropic-compatible: always non-streaming (ClaudeAPI SSE delivers 0 chunks via langchaingo streaming path)
	// bedrock: always non-streaming (langchaingo's llms/bedrock only implements streaming for
	// the Anthropic family; Nova errors outright and other families silently ignore it)
	forceNonStreaming := (strings.EqualFold(p.providerType, "ollama") && strings.EqualFold(os.Getenv("LIVEREVIEW_OLLAMA_FORCE_NON_STREAMING"), "true")) ||
		strings.EqualFold(p.providerType, "anthropic-compatible") ||
		strings.EqualFold(p.providerType, "bedrock")

	startTime := time.Now()
	effectiveTemp := p.effectiveTemperature()
	if forceNonStreaming {
		fmt.Printf("[STREAM DISABLED] Forcing non-streaming mode for %s.\n", p.providerType)
		waitingDone := make(chan struct{})
		go func() {
			ticker := time.NewTicker(10 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-waitingDone:
					return
				case <-ticker.C:
					waited := time.Since(startTime)
					fmt.Printf("[WAIT] Still waiting for %s response... elapsed=%v\n", p.providerType, waited)
					if p.logger != nil {
						p.logger.Log("Waiting for %s response... elapsed=%v (non-streaming)", p.providerType, waited)
					}
				}
			}
		}()
		maxTok := p.maxTokens
		if maxTok <= 0 {
			// anthropic-compatible: extended thinking on sonnet/opus consumes token budget;
			// use 16000 to leave headroom for the actual text response.
			if strings.EqualFold(p.providerType, "anthropic-compatible") {
				maxTok = 16000
			} else {
				maxTok = 8000
			}
		}

		var callErr error
		if strings.EqualFold(p.providerType, "anthropic-compatible") {
			// Use direct HTTP POST (stream:false) to avoid langchaingo's internal streaming,
			// which hangs for models without extended thinking (e.g. haiku) on ClaudeAPI.
			var text string
			text, callErr = p.callAnthropicDirect(timeoutCtx, prompt, maxTok, effectiveTemp)
			if callErr == nil {
				responseBuilder.WriteString(text)
			}
		} else if strings.EqualFold(p.providerType, "bedrock") {
			var text string
			text, callErr = p.callBedrockDirect(timeoutCtx, prompt, maxTok, effectiveTemp)
			if callErr == nil {
				responseBuilder.WriteString(text)
			}
		} else {
			var out string
			out, callErr = llms.GenerateFromSinglePrompt(
				timeoutCtx,
				p.llm,
				prompt,
				p.buildCallOptions()...,
			)
			if callErr == nil {
				responseBuilder.WriteString(out)
			}
		}
		close(waitingDone)
		if callErr != nil {
			err = callErr
		}
		totalChunks = 1
	} else {
		// DEBUGGING: Save the exact prompt to a file for curl testing
		promptFile := fmt.Sprintf("/tmp/livereview_prompt_%s.txt", batchId)
		if err := os.WriteFile(promptFile, []byte(prompt), 0644); err == nil {
			fmt.Printf("[DEBUG] Saved prompt to: %s\n", promptFile)
		}

		// DEBUGGING: Create the exact curl command that would replicate this request
		curlBody := map[string]interface{}{
			"model": p.getModelName(),
			"messages": []map[string]string{
				{"role": "user", "content": prompt},
			},
			"stream": true,
			"format": "",
			"options": map[string]interface{}{
				"temperature": effectiveTemp,
			},
		}
		curlBodyJSON, _ := json.MarshalIndent(curlBody, "", "  ")
		curlFile := fmt.Sprintf("/tmp/livereview_curl_%s.json", batchId)
		if err := os.WriteFile(curlFile, curlBodyJSON, 0644); err == nil {
			fmt.Printf("[DEBUG] Saved curl request body to: %s\n", curlFile)

			// Generate the exact curl command to test
			curlCmd := fmt.Sprintf(`curl -N -X POST "http://139.59.48.31/ollama/api/chat" \
  -H "Authorization: Bearer %s" \
  -H "Content-Type: application/json" \
  -H "Accept: application/x-ndjson" \
  -d @%s \
  --max-time 300`, p.apiKey, curlFile)

			curlCmdFile := fmt.Sprintf("/tmp/livereview_curl_cmd_%s.sh", batchId)
			if err := os.WriteFile(curlCmdFile, []byte(curlCmd), 0755); err == nil {
				fmt.Printf("[DEBUG] Saved curl command to: %s\n", curlCmdFile)
				fmt.Printf("[DEBUG] Run this to test: bash %s\n", curlCmdFile)
			}
		}

		// Call the LLM with streaming
		fmt.Printf("[STREAM START] Beginning streaming response...\n")
		fmt.Printf("[STREAM DEBUG] Calling GenerateFromSinglePrompt with streaming function\n")
		_, err = llms.GenerateFromSinglePrompt(
			timeoutCtx,
			p.llm,
			prompt,
			p.buildCallOptions(llms.WithStreamingFunc(streamingFunc))...,
		)
		fmt.Printf("[STREAM DEBUG] GenerateFromSinglePrompt returned, err=%v\n", err)
	}

	// Stop activity monitor
	close(activityDone)

	// Get the complete response
	response := responseBuilder.String()

	// If streaming produced no chunks, treat as an error so we can fallback (common when proxies buffer SSE)
	if err == nil && totalChunks == 0 && strings.EqualFold(p.providerType, "ollama") {
		err = fmt.Errorf("no streaming chunks received from Ollama within %v", time.Since(startTime))
	}

	if err != nil {
		if p.logger != nil {
			p.logger.LogError(fmt.Sprintf("LLM call batch %s", batchId), err)
		}
		fmt.Printf("\n[LANGCHAIN ERROR] LLM call failed for batch %s: %v\n", batchId, err)
		fmt.Printf("[LANGCHAIN ERROR] Provider: %s, Model: %s, Base URL: %s\n",
			p.providerType, p.getLoggedModelName(), p.baseURL)
		p.logLLMErrorDetails(err, batchId)

		// Fallback for Ollama: retry once without streaming (some reverse proxies buffer/block streams)
		if strings.EqualFold(p.providerType, "ollama") {
			fmt.Printf("[LANGCHAIN FALLBACK] Retrying Ollama request without streaming...\n")
			// Cut from 8 minutes to 90s, same rationale as streamTimeout above.
			fbTimeout := 90 * time.Second
			if v := os.Getenv("LIVEREVIEW_OLLAMA_REQUEST_TIMEOUT_SECONDS"); v != "" {
				if secs, err := strconv.Atoi(v); err == nil && secs > 0 {
					fbTimeout = time.Duration(secs) * time.Second
				}
			}
			fbCtx, fbCancel := context.WithTimeout(ctx, fbTimeout)
			defer fbCancel()

			// Non-streaming retry
			startFB := time.Now()
			waitingDone := make(chan struct{})
			go func() {
				ticker := time.NewTicker(10 * time.Second)
				defer ticker.Stop()
				for {
					select {
					case <-waitingDone:
						return
					case <-ticker.C:
						waited := time.Since(startFB)
						fmt.Printf("[WAIT] Fallback request in progress... elapsed=%v\n", waited)
						if p.logger != nil {
							p.logger.Log("Fallback Ollama request in progress... elapsed=%v", waited)
						}
					}
				}
			}()
			out, fbErr := llms.GenerateFromSinglePrompt(
				fbCtx,
				p.llm,
				prompt,
				p.buildCallOptions()...,
			)
			close(waitingDone)

			if fbErr != nil {
				if p.logger != nil {
					p.logger.LogError(fmt.Sprintf("LLM non-streaming fallback batch %s", batchId), fbErr)
				}
				fmt.Printf("[LANGCHAIN FALLBACK ERROR] Non-streaming attempt failed after %v: %v\n", time.Since(startFB), fbErr)
				p.logLLMErrorDetails(fbErr, batchId+"-fallback")
				return nil, fmt.Errorf("LLM call failed (streaming + fallback): %w | fallback: %v", err, fbErr)
			}

			// Use the fallback output (non-streaming returns a single string)
			response = out
			fmt.Printf("\n[STREAM COMPLETE - FALLBACK] Received non-streamed response after %v (%d chars)\n", time.Since(startFB), len(response))
			if p.logger != nil {
				p.logger.LogResponse(batchId+"-fallback", response)
			}
		} else {
			return nil, fmt.Errorf("LLM call failed: %w", err)
		}
	}

	fmt.Printf("\n[STREAM COMPLETE] Full response received after %v (%d chunks, %d chars)\n",
		time.Since(startTime), totalChunks, len(response))

	// TEMP DEBUG: Write response to /tmp/ for inspection
	tmpResponsePath := fmt.Sprintf("/tmp/livereview_response_batch_%s.txt", batchId)
	if err := os.WriteFile(tmpResponsePath, []byte(response), 0644); err != nil {
		fmt.Printf("[DEBUG] Failed to write response to %s: %v\n", tmpResponsePath, err)
	} else {
		fmt.Printf("[DEBUG] Wrote response to %s (%d bytes)\n", tmpResponsePath, len(response))
	}

	// Log response to global logger
	if p.logger != nil {
		p.logger.LogResponse(batchId, response)
	}

	// Parse the response with enhanced JSON repair
	fmt.Printf("[LANGCHAIN PARSE] Starting to parse response for batch %s with JSON repair...\n", batchId)
	result, err := p.parseResponseWithRepair(ctx, response, diffs, 0, 0, batchId, p.logger)
	if err != nil {
		if p.logger != nil {
			p.logger.LogError(fmt.Sprintf("JSON parsing batch %s", batchId), err)
		}
		fmt.Printf("[LANGCHAIN PARSE ERROR] Failed to parse response for batch %s: %v\n", batchId, err)
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}

	// Log parsed comments to global logger and emit batch completion event
	if p.logger != nil {
		p.logger.LogComments(batchId, result.Comments)
		p.logger.Log("Batch %s completed successfully with %d comments", batchId, len(result.Comments))
		// Emit batch completion event with actual comments so UI can display them progressively
		p.logger.EmitBatchComplete(batchId, len(result.Comments), result.Comments)
	}

	fmt.Printf("[LANGCHAIN SUCCESS] Batch %s completed with %d comments\n", batchId, len(result.Comments))

	legacySummary := collapseSummariesForLegacy(result.TechnicalSummaries)

	// Convert to BatchResult
	return &batch.BatchResult{
		Summary:            legacySummary,
		FileSummary:        legacySummary,
		TechnicalSummaries: result.TechnicalSummaries,
		Comments:           result.Comments,
		DiffClassification: result.DiffClassification,
		Error:              nil,
		BatchID:            batchId,
	}, nil
}

// ReviewCodeWithBatching processes code diffs using the batch processor
func (p *LangchainProvider) ReviewCodeWithBatching(ctx context.Context, diffs []*models.CodeDiff, batchProcessor *batch.BatchProcessor) (*models.ReviewResult, error) {
	if p.llm == nil {
		if err := p.initializeLLM(); err != nil {
			return nil, fmt.Errorf("failed to initialize LLM: %w", err)
		}
	}

	// Convert []*models.CodeDiff to []models.CodeDiff
	input := batchProcessor.PrepareFullInput(diffs)

	// CRITICAL: Add line numbers to ALL diffs BEFORE batching
	// This ensures line numbering happens only once, not per batch
	// Logger accessed via p.logger
	if p.logger != nil {
		p.logger.LogSection("LINE NUMBERING - Pre-Batch Processing")
		p.logger.Log("Adding line numbers to %d diffs before batching", len(input))
	}

	// Process each diff to add line numbers (BEFORE batching/splitting)
	for i, diff := range input {
		if p.logger != nil {
			p.logger.Log("Processing diff %d: %s (%d hunks)", i+1, diff.FilePath, len(diff.Hunks))
		}

		for j, hunk := range diff.Hunks {
			// Format the hunk with line numbers
			formattedContent := p.formatHunkWithLineNumbers(hunk)
			// Update the hunk content with the formatted version
			diff.Hunks[j].Content = formattedContent

			if p.logger != nil {
				p.logger.Log("  Hunk %d: Added line numbers (old: %d-%d, new: %d-%d)",
					j+1, hunk.OldStartLine, hunk.OldStartLine+hunk.OldLineCount-1,
					hunk.NewStartLine, hunk.NewStartLine+hunk.NewLineCount-1)
			}
		}
	}

	// Create batch input (AFTER line numbering)
	batchInput := batchProcessor.BatchInputs(input)

	// Process batches using task queue (following Gemini provider pattern)
	taskQueue := batch.NewTaskQueue(batch.DefaultMaxConcurrentBatches)

	// Use the batch processor's configuration for the task queue if available
	if batchProcessor.TaskQueueConfig.MaxWorkers > 0 {
		taskQueue = batch.ConfigureTaskQueue(batchProcessor.TaskQueueConfig)
	}

	// Tier 2: gate every batch's LLM call through the process-wide, self-tuning
	// limiter for this AI connector (shared across every concurrently-running
	// review that uses the same connector - a per-review semaphore alone can't
	// protect a shared provider API key). Keyed by provider type + provider
	// name, the closest thing to a connector identity available here.
	connectorLimiter := adaptivelimiter.ForConnector(
		p.providerType+":"+p.providerName,
		adaptivelimiter.Config{Floor: 2, Ceiling: 64, Initial: batch.DefaultMaxConcurrentBatches},
	)

	// Create tasks for each batch
	for i, batchDiffs := range batchInput.Batches {
		batchID := fmt.Sprintf("batch-%d", i+1)

		// Create a processor function for this batch
		// Use the formatted method to avoid double line numbering
		processor := func(ctx context.Context, batchDiffs []models.CodeDiff) (*batch.BatchResult, error) {
			return p.reviewCodeBatchFormatted(ctx, batchDiffs, batchID)
		}

		// Create and add the task
		task := batch.NewBatchTask(batchID, batchDiffs, processor)
		task.SetBatchNumber(i + 1)
		task.SetLogger(batchProcessor.Logger)
		task.SetLimiter(connectorLimiter)
		task.SetProviderType(p.providerType)
		taskQueue.AddTask(task)
	}

	// Execute all tasks
	taskResults := taskQueue.ProcessAll(ctx)

	// Collect results - TOLERATE PARTIAL FAILURES
	// Instead of failing on first error, collect successful batches and warn about failures
	var successfulBatches []*batch.BatchResult
	var failedBatches []string
	var partialFailure bool

	for i := range batchInput.Batches {
		batchID := fmt.Sprintf("batch-%d", i+1)
		taskResult, ok := taskResults[batchID]

		if !ok || taskResult.Error != nil {
			// Log failure but CONTINUE collecting other batches
			failedBatches = append(failedBatches, batchID)
			partialFailure = true

			var batchErr error
			if taskResult != nil {
				batchErr = taskResult.Error
			} else {
				batchErr = fmt.Errorf("batch not found in results")
			}

			if p.logger != nil {
				p.logger.Log("⚠️ Batch %s failed: %v (continuing with other batches)", batchID, batchErr)
				// Emit an explicit terminal failure event - distinct from a
				// per-attempt retry log - so the frontend can render this
				// batch as genuinely Failed instead of falling back to a
				// stale fileCount and rendering fake success.
				p.logger.EmitBatchFailed(batchID, batchErr)
			}

			// Log to console as well
			if !ok {
				fmt.Printf("[PARTIAL FAILURE] Batch %s not found in results, skipping\n", batchID)
			} else {
				fmt.Printf("[PARTIAL FAILURE] Batch %s failed: %v, skipping\n", batchID, taskResult.Error)
			}
			continue // KEY CHANGE: Don't return error, continue collecting
		}

		batchResult, ok := taskResult.Result.(*batch.BatchResult)
		if !ok {
			failedBatches = append(failedBatches, batchID)
			partialFailure = true
			invalidTypeErr := fmt.Errorf("invalid result type")
			if p.logger != nil {
				p.logger.Log("⚠️ Batch %s: invalid result type, skipping", batchID)
				p.logger.EmitBatchFailed(batchID, invalidTypeErr)
			}
			fmt.Printf("[PARTIAL FAILURE] Batch %s: invalid result type, skipping\n", batchID)
			continue
		}

		successfulBatches = append(successfulBatches, batchResult)
	}

	// If NO batches succeeded, THEN fail the entire review
	if len(successfulBatches) == 0 {
		return nil, fmt.Errorf("all %d batches failed: %v", len(batchInput.Batches), failedBatches)
	}

	// Aggregate ONLY successful batches
	result, err := batchProcessor.AggregateAndCombineOutputs(
		ctx,
		p.llm,
		successfulBatches,
		p.buildCallOptions()...,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to aggregate results from %d successful batches: %w", len(successfulBatches), err)
	}

	// Add warning about partial results to the summary
	if partialFailure {
		warningMsg := fmt.Sprintf("\n\n---\n\n⚠️ **Partial Review Results**\n\nThis review completed with partial results: **%d out of %d batches** processed successfully.\n\n**Failed batches:** %v\n\nThe comments and analysis shown are based only on the files that were successfully reviewed. Some files may have been skipped due to batch processing errors.",
			len(successfulBatches), len(batchInput.Batches), failedBatches)

		result.Summary = result.Summary + warningMsg

		if p.logger != nil {
			p.logger.Log("⚠️ Review completed with partial results: %d/%d batches succeeded (%v failed)",
				len(successfulBatches), len(batchInput.Batches), failedBatches)
		}
		fmt.Printf("\n[PARTIAL SUCCESS] Review completed with %d/%d successful batches (failed: %v)\n",
			len(successfulBatches), len(batchInput.Batches), failedBatches)
	}

	return result, nil
}

// parseResponse parses the LLM response into a structured result
func (p *LangchainProvider) parseResponse(response string, diffs []models.CodeDiff) (*ParsedResult, error) {
	// Logger accessed via p.logger
	// Define JSON structures for response
	type Comment struct {
		FilePath    string         `json:"filePath"`
		LineNumber  int            `json:"lineNumber"`
		Content     string         `json:"content"`
		Severity    string         `json:"severity"`
		Confidence  string         `json:"confidence"`
		Type        string         `json:"type"`
		Category    string         `json:"category"`
		Subcategory string         `json:"subcategory"`
		Suggestions []string       `json:"suggestions"`
		IsInternal  bool           `json:"isInternal"`
		CWE         models.CWEList `json:"cwe"`
	}

	type Response struct {
		FileSummaries []aiResponseFileSummary `json:"fileSummaries"`
		FileSummary   string                  `json:"fileSummary"` // legacy fallback
		Comments      []Comment               `json:"comments"`
		// DiffClassification is the diff-level semantic classification
		// (docs/risk-policy-engine.md §5).
		DiffClassification *models.DiffClassification `json:"diffClassification"`
	}

	// Try to extract JSON from the response
	jsonStr := p.extractJSONFromResponse(response)
	if jsonStr == "" {
		if p.logger != nil {
			p.logger.Log("No JSON detected in model response; using graceful fallback with raw excerpt")
		}
		return p.fallbackParsedResult(response, diffs, "no JSON detected"), nil
	}

	// Check if the JSON appears to be truncated
	if !strings.HasSuffix(strings.TrimSpace(jsonStr), "}") {
		// Try to repair truncated JSON by attempting to close incomplete structures
		repairedJSON := p.attemptJSONRepair(jsonStr)
		if repairedJSON != jsonStr {
			fmt.Printf("[LANGCHAIN REPAIR] Detected truncated JSON, attempting repair\n")
			fmt.Printf("[LANGCHAIN REPAIR] Original length: %d, Repaired length: %d\n", len(jsonStr), len(repairedJSON))
			jsonStr = repairedJSON
		} else {
			if p.logger != nil {
				p.logger.Log("JSON appears truncated and could not be repaired; falling back to raw excerpt")
			}
			return p.fallbackParsedResult(response, diffs, "truncated JSON unrecoverable"), nil
		}
	}

	var resp Response
	if err := json.Unmarshal([]byte(jsonStr), &resp); err != nil {
		// Return the error instead of falling back - this will trigger the repair logic
		if p.logger != nil {
			p.logger.Log("Failed to parse JSON: %v; will attempt repair (resp=%d chars, json=%d chars)", err, len(response), len(jsonStr))
		}
		return nil, fmt.Errorf("json unmarshal error: %w", err)
	}

	// Convert to our models
	summaries := normalizeFileSummaries(resp.FileSummaries, resp.FileSummary)

	var comments []*models.ReviewComment
	for _, comment := range resp.Comments {
		// TODO: Fix line validation logic - currently too restrictive
		// For now, trust the LLM's line numbers since we provide formatted line numbers
		validLine := p.isLineInDiff(comment.FilePath, comment.LineNumber, diffs)
		if !validLine {
			fmt.Printf("[LANGCHAIN WARNING] Line validation failed for line %d in %s - but proceeding anyway\n",
				comment.LineNumber, comment.FilePath)
			// Continue instead of skipping - trust the line numbering we provided to LLM
		}

		// Convert severity
		severity := p.convertSeverity(comment.Severity)

		// Determine if this is a deleted line based on the diff content
		isDeletedLine := p.isDeletedLine(comment.FilePath, comment.LineNumber, diffs)

		reviewComment := &models.ReviewComment{
			FilePath:      comment.FilePath,
			Line:          comment.LineNumber,
			Content:       comment.Content,
			Severity:      severity,
			Confidence:    comment.Confidence,
			Type:          comment.Type,
			Suggestions:   comment.Suggestions,
			Category:      comment.Category,
			Subcategory:   comment.Subcategory,
			IsInternal:    comment.IsInternal,
			IsDeletedLine: isDeletedLine,
			CWE:           comment.CWE,
		}

		comments = append(comments, reviewComment)
	}

	return &ParsedResult{
		TechnicalSummaries: summaries,
		Comments:           comments,
		DiffClassification: resp.DiffClassification,
	}, nil
}

type ParsedResult struct {
	TechnicalSummaries []prompts.TechnicalSummary
	Comments           []*models.ReviewComment
	DiffClassification *models.DiffClassification
}

// fallbackParsedResult builds a minimal, user-visible result when the model response is empty/invalid
// so the user doesn't see a "nothing happened" outcome.
func (p *LangchainProvider) fallbackParsedResult(response string, diffs []models.CodeDiff, cause string) *ParsedResult {
	// Prefer to show a concise excerpt that helps the user understand what happened
	trimmed := strings.TrimSpace(response)
	if trimmed == "" {
		trimmed = "(empty response)"
	}
	const maxPreview = 1500
	if len(trimmed) > maxPreview {
		trimmed = trimmed[:maxPreview] + "\n… (truncated)"
	}

	summary := fmt.Sprintf("AI returned an unstructured/invalid response (%s). Showing raw excerpt below for visibility.\n\n%s", cause, trimmed)

	return &ParsedResult{
		TechnicalSummaries: []prompts.TechnicalSummary{{
			FilePath: "",
			Summary:  summary,
		}},
		Comments: []*models.ReviewComment{},
	}
}

// extractJSONFromResponse extracts JSON from the LLM response
func (p *LangchainProvider) extractJSONFromResponse(response string) string {
	// Try to extract JSON from markdown code blocks
	start := strings.Index(response, "```json")
	if start == -1 {
		start = strings.Index(response, "```")
	}
	if start == -1 {
		// Check if the whole response is JSON
		trimmed := strings.TrimSpace(response)
		if strings.HasPrefix(trimmed, "{") && strings.HasSuffix(trimmed, "}") {
			return trimmed
		}
		return ""
	}

	start = strings.Index(response[start:], "{")
	if start == -1 {
		return ""
	}
	start += strings.Index(response, "```")

	end := strings.LastIndex(response, "}")
	if end == -1 || end <= start {
		return ""
	}

	return response[start : end+1]
}

// convertSeverity converts string severity to models.CommentSeverity
func (p *LangchainProvider) convertSeverity(severity string) models.CommentSeverity {
	switch strings.ToLower(severity) {
	case "critical":
		return models.SeverityCritical
	case "warning":
		return models.SeverityWarning
	case "info":
		return models.SeverityInfo
	default:
		return models.SeverityInfo
	}
}

// isDeletedLine determines if a line comment is on a deleted line
func (p *LangchainProvider) isDeletedLine(filePath string, lineNumber int, diffs []models.CodeDiff) bool {
	for _, diff := range diffs {
		if diff.FilePath == filePath {
			for _, hunk := range diff.Hunks {
				if p.lineInHunk(lineNumber, hunk) {
					return p.lineIsDeleted(lineNumber, hunk)
				}
			}
		}
	}
	return false // Default to false if we can't determine
}

// isLineInDiff checks if a line number is actually part of any diff hunk
func (p *LangchainProvider) isLineInDiff(filePath string, lineNumber int, diffs []models.CodeDiff) bool {
	for _, diff := range diffs {
		if diff.FilePath == filePath {
			for _, hunk := range diff.Hunks {
				if p.lineInHunk(lineNumber, hunk) {
					return true
				}
			}
		}
	}
	return false
}

// lineInHunk checks if a line number is within the range of the given hunk
func (p *LangchainProvider) lineInHunk(lineNumber int, hunk models.DiffHunk) bool {
	return lineNumber >= hunk.OldStartLine && lineNumber <= hunk.OldStartLine+hunk.OldLineCount ||
		lineNumber >= hunk.NewStartLine && lineNumber <= hunk.NewStartLine+hunk.NewLineCount
}

// lineIsDeleted analyzes hunk content to determine if a line is deleted
func (p *LangchainProvider) lineIsDeleted(lineNumber int, hunk models.DiffHunk) bool {
	lines := strings.Split(hunk.Content, "\n")

	for _, line := range lines {
		// Skip table header rows, blank lines, raw hunk headers, and the
		// fixed separator row "----|-----|--------".
		// NOTE: do NOT use strings.HasPrefix(line, "---") here — that would
		// incorrectly swallow table rows whose CONTENT column starts with
		// "---" (e.g. deleted lines containing "---old-value").
		if strings.HasPrefix(line, "OLD") || line == "----|-----|--------" || strings.HasPrefix(line, "@@") || line == "" {
			continue
		}

		oldNum, newNum, _, isDeleted, isAdded, err := parseHunkLine(line)
		if err != nil {
			continue
		}

		if isDeleted {
			if oldNum == lineNumber {
				return true
			}
		} else if isAdded {
			if newNum == lineNumber {
				return false
			}
		} else {
			// Context line
			if oldNum == lineNumber || newNum == lineNumber {
				return false
			}
		}
	}

	return false
}

// parseHunkLine parses a formatted table row "OLD | NEW | CONTENT"
func parseHunkLine(line string) (oldNum int, newNum int, content string, isDeleted bool, isAdded bool, err error) {
	parts := strings.SplitN(line, " | ", 3)
	if len(parts) != 3 {
		return 0, 0, "", false, false, fmt.Errorf("invalid table row format")
	}

	oldStr := strings.TrimSpace(parts[0])
	newStr := strings.TrimSpace(parts[1])
	content = parts[2]

	var oldErr, newErr error
	oldNum, oldErr = strconv.Atoi(oldStr)
	newNum, newErr = strconv.Atoi(newStr)

	if oldErr == nil && newErr != nil {
		isDeleted = true
	} else if oldErr != nil && newErr == nil {
		isAdded = true
	} else if oldErr != nil && newErr != nil {
		// Neither column is a valid integer — this is not a recognisable row.
		// Return an error so the caller skips it rather than treating it as a
		// phantom context line at position 0.
		return 0, 0, "", false, false, fmt.Errorf("unparseable table row: both OLD=%q and NEW=%q are non-numeric", oldStr, newStr)
	}

	return oldNum, newNum, content, isDeleted, isAdded, nil
}

// Helper functions for logging
func truncateString(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen]
}

func getLastChars(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[len(s)-maxLen:]
}

func normalizeFileSummaries(raw []aiResponseFileSummary, legacy string) []prompts.TechnicalSummary {
	var out []prompts.TechnicalSummary
	seen := make(map[string]struct{})

	for _, entry := range raw {
		summary := strings.TrimSpace(entry.Summary)
		keyChanges := normalizeKeyChanges(entry.KeyChanges)
		if summary == "" && len(keyChanges) == 0 {
			continue
		}

		filePath := strings.TrimSpace(entry.FilePath)
		out = append(out, prompts.TechnicalSummary{
			FilePath:   filePath,
			Summary:    summary,
			KeyChanges: keyChanges,
		})
		seen[filePath] = struct{}{}
	}

	legacy = strings.TrimSpace(legacy)
	if legacy != "" {
		if _, exists := seen[""]; !exists {
			out = append(out, prompts.TechnicalSummary{Summary: legacy})
		}
	}

	return out
}

func normalizeKeyChanges(changes []string) []string {
	if len(changes) == 0 {
		return nil
	}
	seen := make(map[string]struct{})
	var out []string
	for _, change := range changes {
		trimmed := strings.TrimSpace(change)
		if trimmed == "" {
			continue
		}
		key := strings.ToLower(trimmed)
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, trimmed)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func collapseSummariesForLegacy(entries []prompts.TechnicalSummary) string {
	if len(entries) == 0 {
		return ""
	}
	var sections []string
	for _, entry := range entries {
		summary := strings.TrimSpace(entry.Summary)
		if summary == "" && len(entry.KeyChanges) == 0 {
			continue
		}
		if len(entry.KeyChanges) > 0 {
			bulletPrefix := "- "
			if summary != "" {
				summary += "\n"
			}
			summary += bulletPrefix + strings.Join(entry.KeyChanges, "\n"+bulletPrefix)
		}
		if entry.FilePath != "" {
			summary = fmt.Sprintf("%s: %s", entry.FilePath, summary)
		}
		sections = append(sections, summary)
	}
	return strings.Join(sections, "\n\n")
}

// logLLMErrorDetails attempts to surface structured details from provider-specific errors
// so failures like OpenRouter 400s include status codes and bodies in review logs.
func (p *LangchainProvider) logLLMErrorDetails(err error, batchID string) {
	if err == nil {
		return
	}

	prefix := "LLM error"
	if batchID != "" {
		prefix = fmt.Sprintf("LLM error for batch %s", batchID)
	}

	seen := make(map[error]struct{})
	for depth, current := 0, err; current != nil; depth, current = depth+1, errors.Unwrap(current) {
		if _, exists := seen[current]; exists {
			break
		}
		seen[current] = struct{}{}

		baseMsg := fmt.Sprintf("%s (cause %d): type=%T msg=%v", prefix, depth, current, current)
		fmt.Printf("[LANGCHAIN ERROR DETAIL] %s\n", baseMsg)
		if p.logger != nil {
			p.logger.Log("%s", baseMsg)
		}

		if extra := describeStructuredError(current); extra != "" {
			detailMsg := fmt.Sprintf("%s (cause %d) detail: %s", prefix, depth, extra)
			fmt.Printf("[LANGCHAIN ERROR DETAIL] %s\n", detailMsg)
			if p.logger != nil {
				p.logger.Log("%s", detailMsg)
			}
		}
	}
}

// describeStructuredError inspects common HTTP/API error fields via reflection to avoid
// tight coupling to provider-specific error types while still surfacing useful data.
func describeStructuredError(err error) string {
	rv := reflect.ValueOf(err)
	for rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return ""
		}
		rv = rv.Elem()
	}

	if !rv.IsValid() || rv.Kind() != reflect.Struct {
		return ""
	}

	fields := []string{
		"HTTPStatusCode",
		"StatusCode",
		"Status",
		"Type",
		"Code",
		"Param",
		"Message",
		"Body",
		"RawBody",
		"ResponseBody",
		"RequestID",
	}

	var parts []string
	for _, name := range fields {
		field := rv.FieldByName(name) // nosemgrep: go.lang.security.audit.unsafe-reflect-by-name.unsafe-reflect-by-name - `name` comes from the local static allowlist above.
		if !field.IsValid() || !field.CanInterface() {
			continue
		}

		if formatted := formatErrorFieldValue(field); formatted != "" {
			parts = append(parts, fmt.Sprintf("%s=%s", strings.ToLower(name), formatted))
		}
	}

	return strings.Join(parts, ", ")
}

// formatErrorFieldValue safely stringifies error fields and truncates large bodies.
func formatErrorFieldValue(v reflect.Value) string {
	const bodyPreviewLimit = 800

	switch v.Kind() {
	case reflect.String:
		return truncateString(v.String(), bodyPreviewLimit)
	case reflect.Int, reflect.Int64, reflect.Int32, reflect.Int16, reflect.Int8:
		return fmt.Sprintf("%d", v.Int())
	case reflect.Uint, reflect.Uint64, reflect.Uint32, reflect.Uint16, reflect.Uint8:
		return fmt.Sprintf("%d", v.Uint())
	case reflect.Float32, reflect.Float64:
		return fmt.Sprintf("%.3f", v.Float())
	case reflect.Slice:
		if v.Type().Elem().Kind() == reflect.Uint8 {
			return truncateString(string(v.Bytes()), bodyPreviewLimit)
		}
	}

	if v.CanInterface() {
		return truncateString(fmt.Sprintf("%v", v.Interface()), bodyPreviewLimit)
	}

	return ""
}

// (removed unused writeLogFile helper)

// attemptJSONRepair tries to repair truncated JSON by closing incomplete structures
func (p *LangchainProvider) attemptJSONRepair(jsonStr string) string {
	// Remove any trailing incomplete content after the last complete comment
	lines := strings.Split(jsonStr, "\n")
	var repairedLines []string

	bracketCount := 0
	inString := false
	escapeNext := false
	lastCompleteIndex := -1

	for i, line := range lines {
		// Track brackets and strings to find the last complete structure
		for _, char := range line {
			if escapeNext {
				escapeNext = false
				continue
			}

			if char == '\\' {
				escapeNext = true
				continue
			}

			if char == '"' && !escapeNext {
				inString = !inString
				continue
			}

			if !inString {
				if char == '{' || char == '[' {
					bracketCount++
				} else if char == '}' || char == ']' {
					bracketCount--
				}
			}
		}

		repairedLines = append(repairedLines, line)

		// If we have balanced brackets and this line ends with } or ], this might be a good stopping point
		if bracketCount == 0 && (strings.HasSuffix(strings.TrimSpace(line), "}") || strings.HasSuffix(strings.TrimSpace(line), "]")) {
			lastCompleteIndex = i
		}
	}

	// If we found a good stopping point and there's more content after it, truncate there
	if lastCompleteIndex >= 0 && lastCompleteIndex < len(repairedLines)-1 {
		// Check if the content after the stopping point looks incomplete
		remainingContent := strings.Join(repairedLines[lastCompleteIndex+1:], "\n")
		if strings.TrimSpace(remainingContent) != "" {
			fmt.Printf("[LANGCHAIN REPAIR] Truncating at line %d, removing: %s\n", lastCompleteIndex+1, strings.TrimSpace(remainingContent))
			repairedLines = repairedLines[:lastCompleteIndex+1]
		}
	}

	return strings.Join(repairedLines, "\n")
}
