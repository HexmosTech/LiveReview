package teamsbot

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/livereview/internal/aiconnectors"
	"github.com/livereview/internal/aiselection"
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
	b := NewBot(context.Background(), []BotConfig{{OrgID: 1, MessageConnector: needsOwnKey}}, "http://localhost")
	b.client = &http.Client{Transport: rec}
	if err := b.handleMessage(context.Background(), &Activity{
		Text: "hello", ServiceURL: "https://smba.trafficmanager.net/test",
		Conversation: &ConversationAccount{ID: "c1", ConversationType: ConversationTypePersonal},
	}); err != nil {
		t.Fatal(err)
	}
	if len(rec.bodies) != 1 || !strings.Contains(rec.bodies[0], "add+your+own+AI+key") && !strings.Contains(rec.bodies[0], "add your own AI key") {
		t.Fatalf("replies = %q", rec.bodies)
	}
}
