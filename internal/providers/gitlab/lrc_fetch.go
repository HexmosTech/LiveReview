package gitlab

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/livereview/internal/lrcfetch"
)

type glLRCTreeEntry struct {
	Type string `json:"type"` // "blob" or "tree"
	Name string `json:"name"`
	Path string `json:"path"`
}

func (p *GitLabProvider) lrcHTTPClient() *http.Client {
	if p.httpClient != nil && p.httpClient.client != nil {
		return p.httpClient.client
	}
	return &http.Client{Timeout: 15 * time.Second}
}

// GetRepoConfigFiles fetches .lrc/ from GitLab at the given ref.
// Implements lrcfetch.Provider. Returns (nil, false, nil) when .lrc/ does not exist.
func (p *GitLabProvider) GetRepoConfigFiles(ctx context.Context, repoFullName, ref string) (map[string][]byte, bool, error) {
	instanceURL := strings.TrimSuffix(p.config.URL, "/")
	if instanceURL == "" {
		instanceURL = "https://gitlab.com"
	}
	token := p.config.Token

	client := p.lrcHTTPClient()
	encodedProject := url.PathEscape(repoFullName)

	treeURL := fmt.Sprintf("%s/api/v4/projects/%s/repository/tree?path=.lrc&ref=%s&recursive=true&per_page=100",
		instanceURL, encodedProject, url.QueryEscape(ref))

	entries, found, err := glLRCFetchTree(ctx, client, treeURL, token)
	if err != nil {
		return nil, false, err
	}
	if !found {
		return nil, false, nil
	}

	files := make(map[string][]byte)

	for _, entry := range entries {
		if entry.Type != "blob" {
			continue
		}
		relPath := strings.TrimPrefix(entry.Path, ".lrc/")
		switch {
		case relPath == "ignore":
			// ok
		case lrcfetch.IsToolsPolicyRelPath(relPath):
			// ok
		case strings.HasPrefix(relPath, "rules/") && strings.HasSuffix(entry.Name, ".md"):
			if strings.Contains(strings.TrimPrefix(relPath, "rules/"), "/") {
				continue
			}
		default:
			continue
		}

		content, err := glLRCFetchFileRaw(ctx, client, instanceURL, encodedProject, entry.Path, ref, token)
		if err != nil {
			return nil, false, err
		}
		files[relPath] = content
	}

	return files, true, nil
}

func glLRCFetchTree(ctx context.Context, client *http.Client, treeURL, token string) ([]glLRCTreeEntry, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, treeURL, nil)
	if err != nil {
		return nil, false, fmt.Errorf("gitlab lrc: create tree request: %w", err)
	}
	setGitLabLRCAuthHeader(req, token)
	req.Header.Set("User-Agent", "LiveReview-Bot")

	resp, err := client.Do(req)
	if err != nil {
		return nil, false, fmt.Errorf("gitlab lrc: tree request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return nil, false, nil
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, false, fmt.Errorf("gitlab lrc: tree status %d: %s", resp.StatusCode, string(body))
	}

	var entries []glLRCTreeEntry
	if err := json.NewDecoder(resp.Body).Decode(&entries); err != nil {
		return nil, false, fmt.Errorf("gitlab lrc: decode tree: %w", err)
	}
	if len(entries) == 0 {
		return nil, false, nil
	}
	return entries, true, nil
}

func glLRCFetchFileRaw(ctx context.Context, client *http.Client, baseURL, encodedProject, filePath, ref, token string) ([]byte, error) {
	fileURL := fmt.Sprintf("%s/api/v4/projects/%s/repository/files/%s/raw?ref=%s",
		baseURL, encodedProject, url.PathEscape(filePath), url.QueryEscape(ref))

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fileURL, nil)
	if err != nil {
		return nil, fmt.Errorf("gitlab lrc: create file request for %s: %w", filePath, err)
	}
	setGitLabLRCAuthHeader(req, token)
	req.Header.Set("User-Agent", "LiveReview-Bot")

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("gitlab lrc: fetch %s: %w", filePath, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("gitlab lrc: fetch %s status %d: %s", filePath, resp.StatusCode, string(body))
	}
	return io.ReadAll(resp.Body)
}

func setGitLabLRCAuthHeader(req *http.Request, token string) {
	if strings.HasPrefix(token, "glpat-") {
		req.Header.Set("PRIVATE-TOKEN", token)
		return
	}
	req.Header.Set("Authorization", "Bearer "+token)
}

// GetRepoFileLastModified fetches the latest commit timestamp for filePath at ref.
// Implements lrcfetch.PolicyTimestampProvider.
func (p *GitLabProvider) GetRepoFileLastModified(ctx context.Context, repoFullName, ref, filePath string) (time.Time, bool, error) {
	if repoFullName == "" || filePath == "" {
		return time.Time{}, false, nil
	}
	instanceURL := strings.TrimSuffix(p.config.URL, "/")
	if instanceURL == "" {
		instanceURL = "https://gitlab.com"
	}
	client := p.lrcHTTPClient()
	encodedProject := url.PathEscape(repoFullName)

	q := url.Values{}
	q.Set("path", filePath)
	q.Set("per_page", "1")
	if strings.TrimSpace(ref) != "" {
		q.Set("ref_name", ref)
	}
	reqURL := fmt.Sprintf("%s/api/v4/projects/%s/repository/commits?%s", instanceURL, encodedProject, q.Encode())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return time.Time{}, false, fmt.Errorf("gitlab lrc: create commits request for %s: %w", filePath, err)
	}
	setGitLabLRCAuthHeader(req, p.config.Token)
	req.Header.Set("User-Agent", "LiveReview-Bot")

	resp, err := client.Do(req)
	if err != nil {
		return time.Time{}, false, fmt.Errorf("gitlab lrc: fetch commits for %s: %w", filePath, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return time.Time{}, false, nil
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return time.Time{}, false, fmt.Errorf("gitlab lrc: commits status %d for %s: %s", resp.StatusCode, filePath, string(body))
	}

	var commits []struct {
		CommittedDate string `json:"committed_date"`
		AuthoredDate  string `json:"authored_date"`
		CreatedAt     string `json:"created_at"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&commits); err != nil {
		return time.Time{}, false, fmt.Errorf("gitlab lrc: decode commits for %s: %w", filePath, err)
	}
	if len(commits) == 0 {
		return time.Time{}, false, nil
	}
	ts := lrcfetch.ParseCommitTimestamp(commits[0].CommittedDate)
	if ts.IsZero() {
		ts = lrcfetch.ParseCommitTimestamp(commits[0].AuthoredDate)
	}
	if ts.IsZero() {
		ts = lrcfetch.ParseCommitTimestamp(commits[0].CreatedAt)
	}
	if ts.IsZero() {
		return time.Time{}, false, nil
	}
	return ts, true, nil
}
