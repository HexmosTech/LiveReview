package bitbucket

import "testing"

// pullrequest:updated rewrites the stored PR, so it must carry the avatar or the sync's value is blanked.
func TestConvertPullRequestStateEvent_UpdatedKeepsAvatar(t *testing.T) {
	event, matched, err := (&BitbucketV2Provider{}).ConvertPullRequestStateEvent(
		map[string]string{"X-Event-Key": "pullrequest:updated"},
		[]byte(`{"pullrequest":{"id":3,"state":"OPEN","author":{"nickname":"ann","links":{"avatar":{"href":"https://i/a.png"}}}}}`))
	if err != nil || !matched {
		t.Fatalf("matched=%v err=%v", matched, err)
	}
	if event.AuthorAvatarURL != "https://i/a.png" {
		t.Fatalf("avatar = %q", event.AuthorAvatarURL)
	}
}
