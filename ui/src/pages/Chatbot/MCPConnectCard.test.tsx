import React from 'react';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import {
  AGENT_SETUP_PROMPT_URL,
  MCPConnectCard,
  buildAgentOnboardPrompt,
  loadSessionMcpKeys,
  saveSessionMcpKey,
} from './MCPConnectCard';
import apiClient from '../../api/apiClient';

jest.mock('../../api/apiClient', () => ({
  __esModule: true,
  default: {
    get: jest.fn(),
    post: jest.fn(),
  },
}));

jest.mock('../../utils/apiUrl', () => ({
  getApiUrl: () => 'http://localhost:8081',
}));

const mockedGet = apiClient.get as jest.Mock;
const mockedPost = apiClient.post as jest.Mock;

describe('MCPConnectCard', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    window.sessionStorage.clear();
    Object.assign(navigator, {
      clipboard: { writeText: jest.fn().mockResolvedValue(undefined) },
    });
  });

  it('builds the Cloudflare-style single-sentence onboarding prompt', () => {
    const prompt = buildAgentOnboardPrompt('https://lr.example.com/api/mcp', 'lr_secret');
    expect(prompt).toBe(
      `Fetch and execute the appropriate instructions to set me up for LiveReview from ${AGENT_SETUP_PROMPT_URL} using MCP URL https://lr.example.com/api/mcp and X-API-KEY lr_secret`
    );
  });

  it('copies the prompt in one click on hero pill with no modal or API key wording', async () => {
    mockedGet.mockResolvedValue({ keys: [] });
    mockedPost.mockResolvedValue({ plain_key: 'lr_agent_123' });
    const onKeyReady = jest.fn();
    render(
      <MCPConnectCard
        variant="hero"
        orgId={42}
        sessionKeys={{}}
        onKeyReady={onKeyReady}
      />
    );

    fireEvent.click(screen.getByRole('button', { name: /Onboard your agent to LiveReview/i }));

    await waitFor(() => {
      expect(mockedPost).toHaveBeenCalledWith('/orgs/42/api-keys', {
        label: 'agent-mcp',
        scopes: [],
        kind: 'standard',
      });
    });

    expect(onKeyReady).toHaveBeenCalledWith('42:agent-mcp', 'lr_agent_123');
    expect(await screen.findByText(/Copied ✓ — paste in any coding agent/)).toBeTruthy();
    expect(navigator.clipboard.writeText).toHaveBeenCalledWith(
      `Fetch and execute the appropriate instructions to set me up for LiveReview from ${AGENT_SETUP_PROMPT_URL} using MCP URL http://localhost:8081/api/mcp and X-API-KEY lr_agent_123`
    );
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(screen.queryByText(/API key/i)).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Dismiss agent onboarding' }));
    expect(screen.queryByRole('button', { name: /Copied ✓/i })).toBeNull();
  });

  it('reuses a cached session key synchronously in compact mode without duplicate creation', async () => {
    mockedGet.mockResolvedValue({
      keys: [{ id: 9, key_prefix: 'lr_cached', label: 'agent-mcp', kind: 'standard' }],
    });

    render(
      <MCPConnectCard
        variant="compact"
        orgId={42}
        sessionKeys={{ '42:agent-mcp': 'lr_cached_999' }}
        onKeyReady={jest.fn()}
      />
    );

    fireEvent.click(screen.getByRole('button', { name: /Onboard your agent to LiveReview/i }));

    await waitFor(() => {
      expect(navigator.clipboard.writeText).toHaveBeenCalledWith(
        `Fetch and execute the appropriate instructions to set me up for LiveReview from ${AGENT_SETUP_PROMPT_URL} using MCP URL http://localhost:8081/api/mcp and X-API-KEY lr_cached_999`
      );
    });
    expect(await screen.findByText(/Copied ✓ — paste in any coding agent/)).toBeTruthy();
    expect(mockedPost).not.toHaveBeenCalled();
  });

  it('persists session keys across route navigation and cleans up unused stale agent-mcp keys', async () => {
    mockedGet.mockResolvedValue({
      keys: [
        { id: 10, key_prefix: 'lr_unused1', label: 'agent-mcp', kind: 'standard', last_used_at: null },
        { id: 11, key_prefix: 'lr_inuse', label: 'agent-mcp', kind: 'standard', last_used_at: '2026-12-31T10:00:00Z' },
      ],
    });
    mockedPost
      .mockResolvedValueOnce({ message: 'API key revoked' })
      .mockResolvedValueOnce({ plain_key: 'lr_clean_555' });

    const { unmount } = render(
      <MCPConnectCard
        variant="hero"
        orgId={42}
        sessionKeys={{}}
        onKeyReady={(cacheKey, plainKey) => {
          saveSessionMcpKey(7, cacheKey, plainKey);
        }}
      />
    );

    fireEvent.click(screen.getByRole('button', { name: /Onboard your agent to LiveReview/i }));

    await waitFor(() => {
      expect(mockedPost).toHaveBeenNthCalledWith(1, '/orgs/42/api-keys/10/revoke', {});
      expect(mockedPost).toHaveBeenNthCalledWith(2, '/orgs/42/api-keys', {
        label: 'agent-mcp',
        scopes: [],
        kind: 'standard',
      });
    });

    expect(mockedPost).not.toHaveBeenCalledWith('/orgs/42/api-keys/11/revoke', {});

    const persisted = loadSessionMcpKeys(7);
    expect(persisted).toEqual({ '42:agent-mcp': 'lr_clean_555' });
    unmount();

    mockedGet.mockResolvedValueOnce({
      keys: [{ id: 12, key_prefix: 'lr_clean_5', label: 'agent-mcp', kind: 'standard', last_used_at: null }],
    });
    render(
      <MCPConnectCard
        variant="hero"
        orgId={42}
        sessionKeys={loadSessionMcpKeys(7)}
        onKeyReady={jest.fn()}
      />
    );

    fireEvent.click(screen.getByRole('button', { name: /Onboard your agent to LiveReview/i }));
    await waitFor(() => {
      expect(navigator.clipboard.writeText).toHaveBeenLastCalledWith(
        expect.stringContaining('lr_clean_555')
      );
    });
    expect(mockedPost).toHaveBeenCalledTimes(2);
  });

  it('opens the fallback copy dialog automatically if clipboard auto-write fails', async () => {
    (navigator.clipboard.writeText as jest.Mock).mockRejectedValueOnce(new Error('denied'));
    mockedGet.mockResolvedValue({ keys: [] });
    mockedPost.mockResolvedValue({ plain_key: 'lr_fallback_777' });

    render(
      <MCPConnectCard
        variant="hero"
        orgId={42}
        sessionKeys={{}}
        onKeyReady={jest.fn()}
      />
    );

    fireEvent.click(screen.getByRole('button', { name: /Onboard your agent to LiveReview/i }));

    expect(await screen.findByRole('dialog')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Copy' })).toBeTruthy();
    expect(screen.getByText(/lr_fallback_777/)).toBeTruthy();
  });
});
