// Package lrcfetch defines the interface for fetching a repository's .lrc/
// directory from a remote git host (GitHub, GitLab, Bitbucket, Gitea).
//
// This package is intentionally dependency-free so that provider_input
// packages can implement Provider without creating an import cycle via
// lrcconfig (which depends on cmd/mrmodel/lib, which in turn imports
// provider_input packages).
//
// Callers that need lrcconfig.Bundle wrap the returned map:
//
//	files, ok, err := p.GetRepoConfigFiles(ctx, repoFullName, ref)
//	bundle := lrcconfig.Bundle{Files: files}
package lrcfetch

import (
	"context"
	"strings"
	"time"
)

// Provider is an optional capability for fetching a repository's .lrc/
// directory at a given ref, for non-CLI (PR/MR) triggered reviews.
//
// repoFullName is "owner/repo" for GitHub/Gitea, "namespace/project" for
// GitLab, and "workspace/repo" for Bitbucket.
// ref is a branch name or commit SHA (e.g. the PR's target branch).
//
// Returns (files, true, nil) when .lrc/ is present and successfully fetched.
// Returns (nil, false, nil) when .lrc/ does not exist on the repo (404).
// Returns (nil, false, err) for unexpected API errors.
type Provider interface {
	GetRepoConfigFiles(ctx context.Context, repoFullName, ref string) (files map[string][]byte, ok bool, err error)
}

// PolicyTimestampProvider is an optional extension to Provider that resolves
// the latest git commit timestamp for a specific file (e.g. ".lrc/policy/sast.toml")
// at a given ref so LiveReview can merge Repo UI and .lrc configs by recency.
type PolicyTimestampProvider interface {
	GetRepoFileLastModified(ctx context.Context, repoFullName, ref, filePath string) (modifiedAt time.Time, ok bool, err error)
}

// IsToolsPolicyFileName reports whether name is a supported .lrc SAST policy filename.
func IsToolsPolicyFileName(name string) bool {
	return name == "sast.toml" || name == "tools.toml"
}

// IsToolsPolicyRelPath reports whether relPath (relative to .lrc/) is a supported SAST policy file.
func IsToolsPolicyRelPath(relPath string) bool {
	return relPath == "policy/sast.toml" || relPath == "sast.toml" ||
		relPath == "policy/tools.toml" || relPath == "tools.toml"
}

// ParseCommitTimestamp parses an RFC3339/RFC3339Nano commit timestamp into UTC.
func ParseCommitTimestamp(raw string) time.Time {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t.UTC()
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.UTC()
	}
	return time.Time{}
}
