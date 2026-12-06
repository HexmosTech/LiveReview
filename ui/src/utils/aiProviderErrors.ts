// Where to get a free Gemini API key (shown wherever we ask the user to add an AI provider).
export const GEMINI_API_KEYS_URL = 'https://aistudio.google.com/api-keys';

// The review pipeline answers with this text when the org has no AI provider and the Free plan needs one
// (see internal/aiselection/aiselection.go); it can arrive wrapped inside longer "failed to ..." messages.
export const isMissingAIProviderError = (message?: string | null): boolean =>
    !!message && /configure your own LLM API key|\(BYOK\)/i.test(message);

// Livi's answer when an AppSumo org has used its free LOC on our model and has no AI key of its own
// (aiselection.ChatNeedsOwnKeyReply in internal/aiselection/chat.go).
export const isFreeAllowanceUsedError = (message?: string | null): boolean =>
    !!message && /free LOC on our model is used up/i.test(message);

// The AI provider was overloaded or rate limited (e.g. Google's "Error 503: This model is currently experiencing
// high demand"). Mirrors the string fallback of CategorizeLLMError's "overloaded" category in
// internal/aiconnectors/errors.go, plus the bare status codes the provider SDKs print.
const PROVIDER_OVERLOAD_PATTERN =
    /high demand|overloaded|resource[_ ]exhausted|rate[ _-]?limit|too many requests|service unavailable|temporarily unavailable|\bunavailable\b|quota|bad gateway|\berror:? (429|500|502|503|504)\b|\b(429|503)\b/i;

export const isProviderOverloadError = (message?: string | null): boolean =>
    !!message && PROVIDER_OVERLOAD_PATTERN.test(message);

// Is any of these (error) texts a provider overload? Takes several because a review's failure detail is spread
// over its failure_reason and its error events.
export const findProviderOverload = (texts: Array<string | null | undefined>): string | null =>
    texts.find((t) => isProviderOverloadError(t)) ?? null;

// What to call the review's AI in a message: the model when the review recorded it (leader_ai_model), else the
// connector or provider name, so reviews from before the model was recorded still read well.
export const reviewAIModelLabel = (metadata?: Record<string, unknown> | null): string => {
    for (const key of ['leader_ai_model', 'leader_ai_connector_name', 'leader_ai_provider_name']) {
        const value = metadata?.[key];
        if (typeof value === 'string' && value.trim()) return value.trim();
    }
    return 'Your AI model';
};

// What the Findings banner and the Events tab need to say about a failed review.
export interface ProviderIssue {
    overloaded: boolean;
    modelLabel: string;
}
