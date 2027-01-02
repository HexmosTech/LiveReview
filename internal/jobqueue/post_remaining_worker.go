package jobqueue

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/livereview/internal/providers"
	"github.com/livereview/internal/review"
	reviewprocessor "github.com/livereview/internal/review_processor"
	"github.com/livereview/pkg/models"
	"github.com/riverqueue/river"
)

// PostRemainingCommentsJobArgs enqueues background posting of withheld PR comments.
type PostRemainingCommentsJobArgs struct {
	OrgID          int64                  `json:"org_id"`
	ReviewID       int64                  `json:"review_id"`
	ReviewURL      string                 `json:"review_url"`
	ProviderConfig *review.ProviderConfig `json:"provider_config,omitempty"`
}

func (PostRemainingCommentsJobArgs) Kind() string {
	return "post_remaining_comments"
}

// PostRemainingCommentsWorker posts withheld comments to the Git provider without
// applying the org cap, reusing per-comment markers so retries never duplicate.
type PostRemainingCommentsWorker struct {
	river.WorkerDefaults[PostRemainingCommentsJobArgs]
	db *sql.DB
}

func (w *PostRemainingCommentsWorker) Timeout(job *river.Job[PostRemainingCommentsJobArgs]) time.Duration {
	return 5 * time.Minute
}

func (w *PostRemainingCommentsWorker) Work(ctx context.Context, job *river.Job[PostRemainingCommentsJobArgs]) error {
	args := job.Args
	if w.db == nil || args.OrgID <= 0 || args.ReviewID <= 0 {
		log.Printf("[WARN] PostRemainingCommentsWorker: skipping job %d due to invalid args/db (org=%d review=%d)", job.ID, args.OrgID, args.ReviewID)
		return nil
	}
	if args.ProviderConfig == nil || args.ProviderConfig.Type == "" || args.ProviderConfig.Type == "cli" {
		return fmt.Errorf("missing provider config for review %d", args.ReviewID)
	}

	var reviewURL sql.NullString
	var rawResult []byte
	err := w.db.QueryRowContext(
		ctx,
		`SELECT review_url, metadata->'review_result' FROM public.reviews WHERE id = $1 AND org_id = $2`,
		args.ReviewID, args.OrgID,
	).Scan(&reviewURL, &rawResult)
	if err != nil {
		return fmt.Errorf("load review %d for post remaining comments: %w", args.ReviewID, err)
	}

	targetURL := strings.TrimSpace(args.ReviewURL)
	if targetURL == "" {
		targetURL = strings.TrimSpace(reviewURL.String)
	}
	if targetURL == "" || strings.HasPrefix(targetURL, "cli-diff:") {
		return nil
	}

	var parsed struct {
		Comments []*models.ReviewComment `json:"comments"`
	}
	if len(rawResult) > 0 {
		if err := json.Unmarshal(rawResult, &parsed); err != nil {
			return fmt.Errorf("unmarshal review_result for review %d: %w", args.ReviewID, err)
		}
	}

	var remainingSAST []*models.ReviewComment
	var remainingAI []*models.ReviewComment
	for _, c := range parsed.Comments {
		if c == nil || c.IsInternal || !strings.EqualFold(c.DeliveryStatus, "withheld") {
			continue
		}
		if strings.EqualFold(c.Source, "tool") || strings.TrimSpace(c.ToolName) != "" {
			remainingSAST = append(remainingSAST, c)
		} else {
			remainingAI = append(remainingAI, c)
		}
	}

	if len(remainingSAST) == 0 && len(remainingAI) == 0 {
		return nil
	}

	eventSink := reviewprocessor.NewDatabaseEventSink(w.db)
	if len(remainingSAST) > 0 {
		cfg := DefaultToolsExecutionConfig()
		reviewprocessor.PostToolCommentsToProvider(ctx, w.db, args.OrgID, args.ReviewID, remainingSAST, reviewprocessor.ToolPostConfig{
			ProviderConfig: args.ProviderConfig,
			ReviewURL:      targetURL,
			PacingDelay:    cfg.PostPacingDelay,
			MaxRetries:     cfg.PostMaxRetries,
			SkipPolicy:     true,
		}, eventSink)
	}

	if len(remainingAI) > 0 {
		provider, pErr := review.NewStandardProviderFactory().CreateProvider(ctx, *args.ProviderConfig)
		if pErr != nil {
			log.Printf("[WARN] PostRemainingCommentsWorker: failed to create provider for review %d: %v", args.ReviewID, pErr)
			return pErr
		}
		details, dErr := provider.GetMergeRequestDetails(ctx, targetURL)
		if dErr != nil {
			return fmt.Errorf("load MR details for review %d: %w", args.ReviewID, dErr)
		}
		postingID := providers.ResolveMRID(details)
		if postingID == "" {
			return fmt.Errorf("empty posting ID for review %d", args.ReviewID)
		}
		if err := provider.PostComments(ctx, postingID, remainingAI); err != nil {
			return fmt.Errorf("post remaining AI comments for review %d: %w", args.ReviewID, err)
		}
		findingWord := "findings"
		if len(remainingAI) == 1 {
			findingWord = "finding"
		}
		_ = eventSink.EmitLogEvent(ctx, args.ReviewID, args.OrgID, "success",
			fmt.Sprintf("Posted %d remaining AI %s to the pull request.", len(remainingAI), findingWord), "")
	}

	allPosted := append(remainingSAST, remainingAI...)
	if err := reviewprocessor.PersistCommentDeliveryStatuses(ctx, w.db, args.OrgID, args.ReviewID, allPosted, nil); err != nil {
		log.Printf("[WARN] PostRemainingCommentsWorker: failed to update delivery_status for review %d: %v", args.ReviewID, err)
	}
	return nil
}

// QueuePostRemainingComments enqueues a background job to post withheld PR comments.
func (jq *JobQueue) QueuePostRemainingComments(
	ctx context.Context,
	orgID, reviewID int64,
	reviewURL string,
	providerConfig *review.ProviderConfig,
) error {
	if jq == nil || jq.client == nil {
		return fmt.Errorf("job queue is not initialized")
	}
	_, err := jq.client.Insert(ctx, PostRemainingCommentsJobArgs{
		OrgID:          orgID,
		ReviewID:       reviewID,
		ReviewURL:      reviewURL,
		ProviderConfig: providerConfig,
	}, &river.InsertOpts{
		MaxAttempts: 3,
	})
	return err
}
