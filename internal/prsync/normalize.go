package prsync

import "strings"

// NormalizeGitHubState maps GitHub's PR state fields to the canonical
// "open" | "closed" | "merged" values stored in pull_requests.state.
// GitHub reports state as "open"/"closed" plus a separate merged boolean;
// merged always wins regardless of the state field.
func NormalizeGitHubState(state string, merged bool) string {
	if merged {
		return "merged"
	}
	if state == "closed" {
		return "closed"
	}
	return "open"
}

// NormalizeGitLabState maps GitLab's MR state field to the canonical
// "open" | "closed" | "merged" values stored in pull_requests.state.
// "locked" is not a terminal state in GitLab (it's an orthogonal flag on
// newer payloads) but is treated conservatively as closed if ever seen as
// a bare state value.
func NormalizeGitLabState(state string) string {
	switch state {
	case "opened", "open":
		return "open"
	case "merged":
		return "merged"
	case "closed", "locked":
		return "closed"
	default:
		return "open"
	}
}

// NormalizeBitbucketState maps a Bitbucket Cloud pull request state (OPEN, MERGED, DECLINED, SUPERSEDED) to
// "open" | "closed" | "merged". Shared by the webhook converter and the bulk listing so both agree.
func NormalizeBitbucketState(state string) string {
	switch strings.ToUpper(state) {
	case "MERGED":
		return "merged"
	case "DECLINED", "SUPERSEDED":
		return "closed"
	default:
		return "open"
	}
}

// NormalizeAzureDevOpsState maps an Azure DevOps pull request status (active, completed, abandoned) to
// "open" | "closed" | "merged". Shared by the webhook converter and the bulk listing so both agree.
func NormalizeAzureDevOpsState(status string) string {
	switch strings.ToLower(status) {
	case "completed":
		return "merged"
	case "abandoned":
		return "closed"
	default:
		return "open"
	}
}

// BitbucketUsername picks the handle to show for a Bitbucket user. Bitbucket Cloud no longer returns
// "username" for most accounts, so the nickname comes first; the display name is the last resort.
func BitbucketUsername(nickname, username, displayName string) string {
	for _, v := range []string{nickname, username, displayName} {
		if v != "" {
			return v
		}
	}
	return ""
}
