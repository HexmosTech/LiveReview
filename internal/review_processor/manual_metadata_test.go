package reviewprocessor

import (
	"testing"

	reviewpkg "github.com/livereview/internal/review"
)

func TestQueuedReviewStartAIMetadataRecordsModel(t *testing.T) {
	request := &reviewpkg.ReviewRequest{
		AI: reviewpkg.AIConfig{
			Model: "gemini-3-flash",
			Config: map[string]interface{}{
				"provider_name":       "gemini",
				"connector_name":      "My Gemini",
				"ai_execution_mode":   "byok_required",
				"ai_execution_source": "connector",
			},
		},
		HelperAI: &reviewpkg.AIConfig{Model: "gpt-5-mini", Config: map[string]interface{}{"provider_name": "openai"}},
	}

	meta := queuedReviewStartAIMetadata(request)

	want := map[string]string{
		"leader_ai_model":            "gemini-3-flash",
		"leader_ai_provider_name":    "gemini",
		"leader_ai_connector_name":   "My Gemini",
		"leader_ai_execution_mode":   "byok_required",
		"leader_ai_execution_source": "connector",
		"helper_ai_model":            "gpt-5-mini",
		"helper_ai_provider_name":    "openai",
	}
	for k, v := range want {
		if got, _ := meta[k].(string); got != v {
			t.Errorf("%s = %q, want %q", k, got, v)
		}
	}
}

func TestQueuedAIExecutionMetadataForRoleEmpty(t *testing.T) {
	if meta := queuedAIExecutionMetadataForRole("leader", reviewpkg.AIConfig{}); len(meta) != 0 {
		t.Errorf("empty AI config gave %v, want no metadata", meta)
	}
}
