package bitbucket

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

type bbLRCSrcEntry struct {
	Type  string `json:"type"` // "commit_file" or "commit_directory"
	Path  string `json:"path"`
}

type bbLRCSrcResponse struct {
	Values []bbLRCSrcEntry `json:"values"`
}

// GetRepoConfigFiles fetches .lrc/ from Bitbucket at the given ref.
// Implements lrcfetch.Provider. Returns (nil, false, nil) when .lrc/ does not exist.
func (p *BitbucketProvider) GetRepoConfigFiles(ctx context.Context, repoFullName, ref string) (map[string][]byte, bool, error) {
	// repoFullName is "workspace/repo" — split it
	parts := strings.SplitN(repoFullName, "/", 2)
	if len(parts) != 2 {
		return nil, false, fmt.Errorf("bitbucket lrc: invalid repoFullName %q", repoFullName)
	}
	workspace, repoSlug := parts[0], parts[1]

	// Bitbucket Cloud REST API v2 /src/{commit}/{path} truncates refs containing slashes
	// (treating the first segment as the commit and returning 404). If ref has a slash and
	// is not a 40-char commit SHA, resolve it to target commit SHA first via the branches API.
	resolvedRef := resolveBitbucketRef(ctx, p.httpClient, workspace, repoSlug, ref, p.token, p.email)

	rootEntries, found, err := bbLRCListDir(ctx, p.httpClient, workspace, repoSlug, resolvedRef, ".lrc", p.token, p.email)
	if err != nil {
		return nil, false, err
	}
	if !found {
		return nil, false, nil
	}

	files := make(map[string][]byte)
	hasRulesDir := false
	hasPolicyDir := false

	for _, entry := range rootEntries {
		name := entry.Path[strings.LastIndex(entry.Path, "/")+1:]
		switch {
		case entry.Type == "commit_file" && name == "ignore":
			data, err := bbLRCFetchRaw(ctx, p.httpClient, workspace, repoSlug, resolvedRef, ".lrc/ignore", p.token, p.email)
			if err != nil {
				return nil, false, err
			}
			files["ignore"] = data
		case entry.Type == "commit_file" && lrcfetch.IsToolsPolicyFileName(name):
			data, err := bbLRCFetchRaw(ctx, p.httpClient, workspace, repoSlug, resolvedRef, ".lrc/"+name, p.token, p.email)
			if err != nil {
				return nil, false, err
			}
			files[name] = data
		case entry.Type == "commit_directory" && name == "policy":
			hasPolicyDir = true
		case entry.Type == "commit_directory" && name == "rules":
			hasRulesDir = true
		}
	}

	if hasPolicyDir {
		policyEntries, found, err := bbLRCListDir(ctx, p.httpClient, workspace, repoSlug, resolvedRef, ".lrc/policy", p.token, p.email)
		if err != nil {
			return nil, false, err
		}
		if found {
			for _, entry := range policyEntries {
				if entry.Type != "commit_file" {
					continue
				}
				name := entry.Path[strings.LastIndex(entry.Path, "/")+1:]
				if lrcfetch.IsToolsPolicyFileName(name) {
					data, err := bbLRCFetchRaw(ctx, p.httpClient, workspace, repoSlug, resolvedRef, entry.Path, p.token, p.email)
					if err != nil {
						return nil, false, err
					}
					files["policy/"+name] = data
				}
			}
		}
	}

	if hasRulesDir {
		rulesEntries, found, err := bbLRCListDir(ctx, p.httpClient, workspace, repoSlug, resolvedRef, ".lrc/rules", p.token, p.email)
		if err != nil {
			return nil, false, err
		}
		if found {
			for _, entry := range rulesEntries {
				if entry.Type != "commit_file" {
					continue
				}
				name := entry.Path[strings.LastIndex(entry.Path, "/")+1:]
				if !strings.HasSuffix(name, ".md") || strings.Contains(strings.TrimPrefix(entry.Path, ".lrc/rules/"), "/") {
					continue
				}
				data, err := bbLRCFetchRaw(ctx, p.httpClient, workspace, repoSlug, resolvedRef, entry.Path, p.token, p.email)
				if err != nil {
					return nil, false, err
				}
				files[strings.TrimPrefix(entry.Path, ".lrc/")] = data
			}
		}
	}

	return files, true, nil
}

func bbLRCListDir(ctx context.Context, client *http.Client, workspace, repo, ref, path, token, email string) ([]bbLRCSrcEntry, bool, error) {
	reqURL := fmt.Sprintf("https://api.bitbucket.org/2.0/repositories/%s/%s/src/%s/%s/?pagelen=100",
		workspace, repo, ref, path)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, false, fmt.Errorf("bitbucket lrc: create request: %w", err)
	}
	req.SetBasicAuth(email, token)
	req.Header.Set("User-Agent", "LiveReview-Bot")

	resp, err := client.Do(req)
	if err != nil {
		return nil, false, fmt.Errorf("bitbucket lrc: list %s: %w", path, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return nil, false, nil
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, false, fmt.Errorf("bitbucket lrc: list %s status %d: %s", path, resp.StatusCode, string(body))
	}

	var result bbLRCSrcResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, false, fmt.Errorf("bitbucket lrc: decode %s: %w", path, err)
	}
	if len(result.Values) == 0 {
		return nil, false, nil
	}
	return result.Values, true, nil
}

func bbLRCFetchRaw(ctx context.Context, client *http.Client, workspace, repo, ref, filePath, token, email string) ([]byte, error) {
	segs := strings.Split(strings.TrimPrefix(filePath, "/"), "/")
	for i, seg := range segs {
		segs[i] = url.PathEscape(seg)
	}
	reqURL := fmt.Sprintf("https://api.bitbucket.org/2.0/repositories/%s/%s/src/%s/%s",
		workspace, repo, url.PathEscape(ref), strings.Join(segs, "/"))

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("bitbucket lrc: create file request for %s: %w", filePath, err)
	}
	req.SetBasicAuth(email, token)
	req.Header.Set("User-Agent", "LiveReview-Bot")

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("bitbucket lrc: fetch %s: %w", filePath, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("bitbucket lrc: fetch %s status %d: %s", filePath, resp.StatusCode, string(body))
	}
	return io.ReadAll(resp.Body)
}

func isHexSHA(s string) bool {
	if len(s) != 40 {
		return false
	}
	for _, c := range s {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func resolveBitbucketRef(ctx context.Context, client *http.Client, workspace, repoSlug, ref, token, email string) string {
	if err := ctx.Err(); err != nil {
		return ref
	}
	if !strings.Contains(ref, "/") || isHexSHA(ref) {
		return ref
	}

	filter := url.QueryEscape(fmt.Sprintf("name = %q", ref))

	// 1. Try branch lookup
	branchURL := fmt.Sprintf("https://api.bitbucket.org/2.0/repositories/%s/%s/refs/branches?q=%s", workspace, repoSlug, filter)
	if hash := queryBitbucketRefTarget(ctx, client, branchURL, token, email); hash != "" {
		return hash
	}

	// 2. Fallback to tag lookup in case ref is a tag containing slashes
	tagURL := fmt.Sprintf("https://api.bitbucket.org/2.0/repositories/%s/%s/refs/tags?q=%s", workspace, repoSlug, filter)
	if hash := queryBitbucketRefTarget(ctx, client, tagURL, token, email); hash != "" {
		return hash
	}

	return ref
}

func queryBitbucketRefTarget(ctx context.Context, client *http.Client, queryURL, token, email string) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, queryURL, nil)
	if err != nil {
		return ""
	}
	req.SetBasicAuth(email, token)
	req.Header.Set("User-Agent", "LiveReview-Bot")

	resp, err := client.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return ""
	}

	var branchResp struct {
		Values []struct {
			Name   string `json:"name"`
			Target struct {
				Hash string `json:"hash"`
			} `json:"target"`
		} `json:"values"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&branchResp); err == nil && len(branchResp.Values) > 0 {
		return branchResp.Values[0].Target.Hash
	}
	return ""
}

// GetRepoFileLastModified fetches the latest commit timestamp for filePath at ref.
// Implements lrcfetch.PolicyTimestampProvider.
func (p *BitbucketProvider) GetRepoFileLastModified(ctx context.Context, repoFullName, ref, filePath string) (time.Time, bool, error) {
	if repoFullName == "" || filePath == "" {
		return time.Time{}, false, nil
	}
	parts := strings.SplitN(repoFullName, "/", 2)
	if len(parts) != 2 {
		return time.Time{}, false, fmt.Errorf("bitbucket lrc: invalid repoFullName %q", repoFullName)
	}
	workspace, repoSlug := parts[0], parts[1]
	resolvedRef := resolveBitbucketRef(ctx, p.httpClient, workspace, repoSlug, ref, p.token, p.email)

	q := url.Values{}
	q.Set("path", filePath)
	q.Set("pagelen", "1")
	var reqURL string
	if strings.TrimSpace(resolvedRef) != "" {
		reqURL = fmt.Sprintf("https://api.bitbucket.org/2.0/repositories/%s/%s/commits/%s?%s",
			workspace, repoSlug, url.PathEscape(resolvedRef), q.Encode())
	} else {
		reqURL = fmt.Sprintf("https://api.bitbucket.org/2.0/repositories/%s/%s/commits?%s",
			workspace, repoSlug, q.Encode())
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return time.Time{}, false, fmt.Errorf("bitbucket lrc: create commits request for %s: %w", filePath, err)
	}
	req.SetBasicAuth(p.email, p.token)
	req.Header.Set("User-Agent", "LiveReview-Bot")

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return time.Time{}, false, fmt.Errorf("bitbucket lrc: fetch commits for %s: %w", filePath, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return time.Time{}, false, nil
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return time.Time{}, false, fmt.Errorf("bitbucket lrc: commits status %d for %s: %s", resp.StatusCode, filePath, string(body))
	}

	var commitsResp struct {
		Values []struct {
			Date string `json:"date"`
		} `json:"values"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&commitsResp); err != nil {
		return time.Time{}, false, fmt.Errorf("bitbucket lrc: decode commits for %s: %w", filePath, err)
	}
	if len(commitsResp.Values) == 0 {
		return time.Time{}, false, nil
	}
	ts := lrcfetch.ParseCommitTimestamp(commitsResp.Values[0].Date)
	if ts.IsZero() {
		return time.Time{}, false, nil
	}
	return ts, true, nil
}
