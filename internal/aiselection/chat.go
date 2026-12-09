package aiselection

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/livereview/internal/aiconnectors"
	"github.com/livereview/internal/aidefault"
	"github.com/livereview/internal/license"
	storagelicense "github.com/livereview/storage/license"
)

// ErrChatNeedsOwnKey: an AppSumo org's free LOC on our model is used up and it has no AI key of its own.
var ErrChatNeedsOwnKey = errors.New("no AI connectors configured in this organization: your free LOC on our model is used up, so add your own AI key")

// ChatNeedsOwnKeyReply is what web chat, Slack, Discord and Teams answer then.
const ChatNeedsOwnKeyReply = "Your free LOC on our model is used up, so add your own AI key in Settings → AI Settings."

// ChatConnectors applies the AppSumo AI rules to connectors that a non-review path (chat, chat bots, PR comment
// replies) picks from itself: the org's own key comes first, and our model is dropped once the free allowance is
// used up. isAppSumo is false for every other plan, whose connectors come back unchanged.
func ChatConnectors(ctx context.Context, db *sql.DB, orgID int64, connectors []*aiconnectors.ConnectorRecord) (_ []*aiconnectors.ConnectorRecord, isAppSumo bool, _ error) {
	state, err := storagelicense.NewPlanChangeStore(db).GetOrgBillingState(ctx, orgID)
	if errors.Is(err, sql.ErrNoRows) {
		return connectors, false, nil
	}
	if err != nil {
		// Unknown plan: failing is safer than possibly serving an AppSumo org on our model for free.
		return nil, false, fmt.Errorf("failed to read the organization's plan: %w", err)
	}
	plan := license.PlanType(state.CurrentPlanCode)
	if !plan.IsAppSumo() {
		return connectors, false, nil
	}
	filtered, err := WithoutManagedUnlessAllowance(ctx, db, orgID, plan, connectors)
	if err != nil {
		return nil, true, err
	}
	if len(filtered) == 0 {
		return nil, true, ErrChatNeedsOwnKey
	}
	ordered := withoutManaged(filtered)
	for _, c := range filtered {
		if c.ProviderName == aidefault.ProviderName {
			ordered = append(ordered, c)
		}
	}
	return ordered, true, nil
}

// MessageConnector returns what a chat bot calls for each message it handles. A bot picks its connector when it
// starts, so without this an AppSumo org would stay on our model after its allowance ran out. It returns nil, nil
// for every other plan (the bot keeps its own connector), otherwise the connector to answer this message with.
func MessageConnector(db *sql.DB, orgID int64) func(context.Context) (*aiconnectors.Connector, error) {
	return func(ctx context.Context) (*aiconnectors.Connector, error) {
		storage := aiconnectors.NewStorage(db)
		records, err := storage.GetAllConnectors(ctx, orgID)
		if err != nil {
			return nil, fmt.Errorf("failed to query AI connectors: %w", err)
		}
		records, isAppSumo, err := ChatConnectors(ctx, db, orgID, records)
		if err != nil || !isAppSumo {
			return nil, err
		}
		var lastErr error
		for _, record := range records {
			options, err := storage.ResolveConnectorOptions(ctx, record)
			if err != nil {
				lastErr = err
				continue
			}
			c, err := aiconnectors.NewConnector(ctx, options)
			if err == nil {
				return c, nil
			}
			lastErr = err
		}
		return nil, fmt.Errorf("all AI connectors failed to initialize: %w", lastErr)
	}
}
