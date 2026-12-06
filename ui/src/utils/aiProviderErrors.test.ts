import { findProviderOverload, isFreeAllowanceUsedError, isProviderOverloadError, reviewAIModelLabel } from './aiProviderErrors';

describe('isProviderOverloadError', () => {
  it('recognises the Google high-demand 503 from review #14801', () => {
    expect(
      isProviderOverloadError(
        'ERROR in LLM call batch batch-1: error in stream mode: googleapi: Error 503: This model is currently experiencing high demand. Spikes in demand are usually temporary. Please try again later',
      ),
    ).toBe(true);
  });

  it.each([
    'googleapi: Error 429: Resource has been exhausted (e.g. check quota).',
    'RESOURCE_EXHAUSTED',
    'anthropic: overloaded_error',
    'openai: Rate limit reached for gpt-5',
    '503 Service Unavailable',
  ])('recognises %s', (message) => {
    expect(isProviderOverloadError(message)).toBe(true);
  });

  it.each([
    'failed to parse JSON from model response',
    'the Free plan requires you to configure your own LLM API key (BYOK) for your organization.',
    'Processing batch 3 of 5',
    '',
    null,
  ])('ignores %s', (message) => {
    expect(isProviderOverloadError(message)).toBe(false);
  });
});

describe('findProviderOverload', () => {
  it('returns the first overload text', () => {
    expect(findProviderOverload([undefined, 'parse error', 'Error 503: high demand'])).toBe('Error 503: high demand');
    expect(findProviderOverload(['parse error'])).toBeNull();
  });
});

describe('reviewAIModelLabel', () => {
  it('prefers the model, then the connector, then the provider', () => {
    expect(reviewAIModelLabel({ leader_ai_model: 'gemini-3-flash', leader_ai_connector_name: 'My key' })).toBe('gemini-3-flash');
    expect(reviewAIModelLabel({ leader_ai_connector_name: 'My key', leader_ai_provider_name: 'gemini' })).toBe('My key');
    expect(reviewAIModelLabel({ leader_ai_provider_name: 'gemini' })).toBe('gemini');
    expect(reviewAIModelLabel({})).toBe('Your AI model');
    expect(reviewAIModelLabel(undefined)).toBe('Your AI model');
  });
});

describe('isFreeAllowanceUsedError', () => {
  it("recognises Livi's answer once the free LOC on our model is used up", () => {
    expect(isFreeAllowanceUsedError('Your free LOC on our model is used up, so add your own AI key in Settings → AI Settings.')).toBe(true);
  });
  it('ignores other errors', () => {
    expect(isFreeAllowanceUsedError('No active AI Connector configured for your organization.')).toBe(false);
    expect(isFreeAllowanceUsedError(undefined)).toBe(false);
  });
});
