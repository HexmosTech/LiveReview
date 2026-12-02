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

func TestPostEachStopsOnRateLimitOrPermission(t *testing.T) {
	cs := []*models.ReviewComment{{Line: 1}, {Line: 2}, {Line: 3}, {Line: 4}}
	for _, stop := range []error{
		errors.New("API request failed with status 429: Rate limit exceeded"),
		errors.New("GitHub line comment failed: 403 Forbidden"),
		&RateLimitedError{Provider: "gitlab"},
	} {
		var sent int
		err := PostEach(context.Background(), cs, func(c *models.ReviewComment) error {
			sent++
			if c.Line == 2 {
				return stop
			}
			return nil
		})
		var perr *CommentPostError
		if !errors.As(err, &perr) || perr.Posted != 1 || perr.Failed != 3 || sent != 2 {
			t.Fatalf("%v: err %v sent %d, want a stop after comment 2 with the rest counted failed", stop, err, sent)
		}
	}
}

func TestPostEachSkipsNilComment(t *testing.T) {
	err := PostEach(context.Background(), []*models.ReviewComment{{Line: 1}, nil}, func(*models.ReviewComment) error { return nil })
	var perr *CommentPostError
	if !errors.As(err, &perr) || perr.Posted != 1 || perr.Failed != 1 {
		t.Fatalf("err %v, want the nil comment counted failed, not a panic", err)
	}
}
