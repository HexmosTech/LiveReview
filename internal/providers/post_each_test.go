package providers

import (
	"context"
	"errors"
	"testing"

	"github.com/livereview/pkg/models"
)

func TestPostEach(t *testing.T) {
	cs := []*models.ReviewComment{{Line: 1}, {Line: 2}, {Line: 3}, {Line: 4}}

	if err := PostEach(context.Background(), cs, func(*models.ReviewComment) error { return nil }); err != nil {
		t.Fatalf("all posted: %v", err)
	}

	boom := errors.New("boom")
	var seen int
	err := PostEach(context.Background(), cs, func(c *models.ReviewComment) error {
		seen++
		if c.Line == 2 {
			return boom
		}
		return nil
	})
	var perr *CommentPostError
	if !errors.As(err, &perr) || perr.Posted != 3 || perr.Failed != 1 || !errors.Is(err, boom) || seen != 4 {
		t.Fatalf("err %v seen %d, want every comment tried, 3 posted, 1 failed", err, seen)
	}

	// A cancelled context stops the run and counts the rest as failed.
	ctx, cancel := context.WithCancel(context.Background())
	err = PostEach(ctx, cs, func(c *models.ReviewComment) error {
		if c.Line == 2 {
			cancel()
		}
		return nil
	})
	if !errors.As(err, &perr) || perr.Posted != 2 || perr.Failed != 2 {
		t.Fatalf("cancelled: %v", err)
	}
}
