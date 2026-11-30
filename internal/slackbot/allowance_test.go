package slackbot

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/livereview/internal/aiconnectors"
	"github.com/livereview/internal/aiselection"
	"github.com/slack-go/slack"
)

type replyRecorder struct{ bodies []string }

func (r *replyRecorder) RoundTrip(req *http.Request) (*http.Response, error) {
	body, _ := io.ReadAll(req.Body)
	r.bodies = append(r.bodies, string(body))
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"ok":true,"id":"1"}`))}, nil
}

func needsOwnKey(context.Context) (*aiconnectors.Connector, error) {
	return nil, aiselection.ErrChatNeedsOwnKey
}

// Each message asks for a connector; with none left the bot answers without calling any model.
func TestMessageAsksForOwnKeyWhenAllowanceIsUsed(t *testing.T) {
	rec := &replyRecorder{}
	oh := &orgHandler{
		orgID: 1, conversations: map[string]*conversation{}, messageConnector: needsOwnKey,
		slackClient: slack.New("xoxb-test", slack.OptionHTTPClient(&http.Client{Transport: rec})),
	}
	oh.processMessage("C1", "1.0", "", "hello")
	if len(rec.bodies) != 1 || !strings.Contains(rec.bodies[0], "add+your+own+AI+key") && !strings.Contains(rec.bodies[0], "add your own AI key") {
		t.Fatalf("replies = %q", rec.bodies)
	}
}
