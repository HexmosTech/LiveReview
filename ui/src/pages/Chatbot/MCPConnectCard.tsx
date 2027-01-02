import React, { useEffect, useRef, useState } from 'react';
import apiClient from '../../api/apiClient';
import { getApiUrl } from '../../utils/apiUrl';

export const AGENT_SETUP_PROMPT_URL = 'https://hexmos.com/livereview/agent-setup/prompt.md';
export const AGENT_MCP_KEY_LABEL = 'agent-mcp';

interface APIKeySummary {
  id: number;
  key_prefix: string;
  label: string;
  kind?: string;
  last_used_at?: string | null;
  expires_at?: string | null;
  revoked_at?: string | null;
}

interface ListAPIKeysResponse {
  keys?: APIKeySummary[];
}

interface CreateAPIKeyResponse {
  plain_key: string;
  api_key?: APIKeySummary;
}

export const ClaudeLogo: React.FC<{ className?: string; size?: number }> = ({
  className = '',
  size = 18,
}) => (
  <img
    src="/assets/mcp/claude.svg"
    alt="Claude"
    width={size}
    height={size}
    decoding="async"
    className={`flex-shrink-0 ${className}`}
  />
);

export const OpenCodeLogo: React.FC<{ className?: string; size?: number }> = ({
  className = '',
  size = 18,
}) => (
  <img
    src="/assets/mcp/opencode.svg"
    alt="OpenCode"
    width={size}
    height={size}
    decoding="async"
    className={`rounded-sm flex-shrink-0 ${className}`}
  />
);

export const AntigravityLogo: React.FC<{ className?: string; size?: number }> = ({
  className = '',
  size = 18,
}) => (
  <img
    src="/assets/mcp/antigravity.png"
    alt="Antigravity"
    width={size}
    height={size}
    decoding="async"
    className={`flex-shrink-0 ${className}`}
  />
);

export const CursorLogo: React.FC<{ className?: string; size?: number }> = ({
  className = '',
  size = 16,
}) => (
  <img
    src="/assets/mcp/cursor.svg"
    alt="Cursor"
    width={size}
    height={size}
    decoding="async"
    className={`flex-shrink-0 ${className}`}
  />
);

export const CodexLogo: React.FC<{ className?: string; size?: number }> = ({
  className = '',
  size = 16,
}) => (
  <img
    src="/assets/mcp/codex.svg"
    alt="Codex"
    width={size}
    height={size}
    decoding="async"
    className={`flex-shrink-0 ${className}`}
  />
);

export function mcpKeyCacheKey(orgId: number): string {
  return `${orgId}:${AGENT_MCP_KEY_LABEL}`;
}

function isKeyActive(key: APIKeySummary): boolean {
  if (key.revoked_at) return false;
  if (key.kind === 'audit_reader') return false;
  if (!key.expires_at) return true;
  const expiresMs = Date.parse(key.expires_at);
  return Number.isNaN(expiresMs) || expiresMs > Date.now();
}

export function buildAgentOnboardPrompt(mcpUrl: string, apiKey: string): string {
  const key = apiKey || '<YOUR_LIVEREVIEW_TOKEN>';
  return `Fetch and execute the appropriate instructions to set me up for LiveReview from ${AGENT_SETUP_PROMPT_URL} using MCP URL ${mcpUrl} and X-API-KEY ${key}`;
}

const SESSION_STORAGE_KEY_PREFIX = 'lr_mcp_session_keys:';

export function loadSessionMcpKeys(userId: number | string | null): Record<string, string> {
  if (!userId) return {};
  try {
    const raw = window.sessionStorage.getItem(`${SESSION_STORAGE_KEY_PREFIX}${userId}`);
    if (!raw) return {};
    const parsed = JSON.parse(raw) as unknown;
    return parsed && typeof parsed === 'object' ? (parsed as Record<string, string>) : {};
  } catch {
    return {};
  }
}

export function saveSessionMcpKey(
  userId: number | string | null,
  cacheKey: string,
  plainKey: string,
): Record<string, string> {
  const existing = loadSessionMcpKeys(userId);
  const next = { ...existing, [cacheKey]: plainKey };
  if (userId) {
    try {
      window.sessionStorage.setItem(`${SESSION_STORAGE_KEY_PREFIX}${userId}`, JSON.stringify(next));
    } catch {
      // Ignore storage quota/disabled errors; in-memory state still caches for the session.
    }
  }
  return next;
}

const inflightCreate = new Map<string, Promise<string>>();

async function resolveOrCreateAgentKey(orgId: number, cachedKey?: string): Promise<string> {
  let activeKeys: APIKeySummary[] = [];

  try {
    const listRes = await apiClient.get<ListAPIKeysResponse>(`/orgs/${orgId}/api-keys`);
    activeKeys = (listRes?.keys || []).filter(isKeyActive);
    if (cachedKey) {
      const stillActive = activeKeys.some(
        (k) => k.key_prefix && cachedKey.startsWith(k.key_prefix),
      );
      if (stillActive) return cachedKey;
    }
  } catch {
    if (cachedKey) return cachedKey;
  }

  const cacheKey = mcpKeyCacheKey(orgId);
  let pending = inflightCreate.get(cacheKey);
  if (!pending) {
    pending = (async () => {
      // Clean up older unused onboarding keys so Settings doesn't pile up dead entries.
      const staleUnused = activeKeys.filter(
        (k) => k.label.trim().toLowerCase() === AGENT_MCP_KEY_LABEL && !k.last_used_at,
      );
      await Promise.all(
        staleUnused.map((k) =>
          apiClient.post(`/orgs/${orgId}/api-keys/${k.id}/revoke`, {}).catch((): void => undefined),
        ),
      );

      const res = await apiClient.post<CreateAPIKeyResponse>(`/orgs/${orgId}/api-keys`, {
        label: AGENT_MCP_KEY_LABEL,
        scopes: [],
        kind: 'standard',
      });
      if (!res?.plain_key) {
        throw new Error('Could not prepare connection');
      }
      return res.plain_key;
    })().finally(() => {
      inflightCreate.delete(cacheKey);
    });
    inflightCreate.set(cacheKey, pending);
  }
  return pending;
}

async function tryWriteClipboard(text: string): Promise<boolean> {
  try {
    if (!navigator.clipboard?.writeText) return false;
    await navigator.clipboard.writeText(text);
    return true;
  } catch {
    return false;
  }
}

interface MCPConnectCardProps {
  variant: 'hero' | 'compact';
  orgId: number | null;
  sessionKeys: Record<string, string>;
  onKeyReady: (cacheKey: string, plainKey: string) => void;
}

export const MCPConnectCard: React.FC<MCPConnectCardProps> = ({
  variant,
  orgId,
  sessionKeys,
  onKeyReady,
}) => {
  const [loading, setLoading] = useState(false);
  const [promptText, setPromptText] = useState<string>('');
  const [copied, setCopied] = useState(false);
  const [fallbackOpen, setFallbackOpen] = useState(false);
  const [dismissed, setDismissed] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const copyTimerRef = useRef<number | null>(null);
  const requestSeqRef = useRef(0);

  useEffect(() => {
    return () => {
      if (copyTimerRef.current !== null) window.clearTimeout(copyTimerRef.current);
    };
  }, []);

  useEffect(() => {
    if (!fallbackOpen) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setFallbackOpen(false);
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [fallbackOpen]);

  const markCopied = () => {
    setCopied(true);
    if (copyTimerRef.current !== null) window.clearTimeout(copyTimerRef.current);
    copyTimerRef.current = window.setTimeout(() => setCopied(false), 3000);
  };

  const handleOnboardClick = async () => {
    if (!orgId) {
      setError('Select an organization first.');
      return;
    }

    const reqId = ++requestSeqRef.current;
    setError(null);

    const cacheKey = mcpKeyCacheKey(orgId);
    const cachedKey = sessionKeys[cacheKey];
    const mcpUrl = `${getApiUrl()}/api/mcp`;

    if (cachedKey) {
      const immediatePrompt = buildAgentOnboardPrompt(mcpUrl, cachedKey);
      setPromptText(immediatePrompt);
      const okSync = await tryWriteClipboard(immediatePrompt);
      if (reqId !== requestSeqRef.current) return;
      if (okSync) {
        markCopied();
      } else {
        setFallbackOpen(true);
      }
    }

    setLoading(!cachedKey);
    try {
      const validKey = await resolveOrCreateAgentKey(orgId, cachedKey);
      if (reqId !== requestSeqRef.current) return;
      if (validKey !== cachedKey) {
        onKeyReady(cacheKey, validKey);
      }
      const nextPrompt = buildAgentOnboardPrompt(mcpUrl, validKey);
      setPromptText(nextPrompt);
      if (!cachedKey || validKey !== cachedKey) {
        const ok = await tryWriteClipboard(nextPrompt);
        if (reqId !== requestSeqRef.current) return;
        if (ok) {
          markCopied();
        } else {
          setFallbackOpen(true);
        }
      }
    } catch (err: unknown) {
      if (reqId !== requestSeqRef.current) return;
      setPromptText('');
      setError(err instanceof Error ? err.message : 'Failed to prepare prompt');
    } finally {
      if (reqId === requestSeqRef.current) {
        setLoading(false);
      }
    }
  };

  const handleManualCopy = async () => {
    if (!promptText) return;
    const ok = await tryWriteClipboard(promptText);
    if (ok) {
      markCopied();
    } else {
      setError('Clipboard blocked — select the prompt text and copy manually.');
    }
  };

  const fallbackModal = fallbackOpen && promptText && (
    <div
      className="fixed inset-0 z-50 bg-slate-950/80 backdrop-blur-sm flex items-start justify-center pt-[16vh] p-4 font-sans"
      onMouseDown={(e) => {
        if (e.target === e.currentTarget) setFallbackOpen(false);
      }}
      role="dialog"
      aria-modal="true"
      aria-labelledby="mcp-fallback-title"
    >
      <div
        className="w-full max-w-xl rounded-2xl border border-slate-700 bg-slate-900 shadow-2xl overflow-hidden"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="flex items-center justify-between px-5 py-3.5 border-b border-slate-800">
          <div className="flex items-center gap-2">
            <ClaudeLogo size={18} />
            <OpenCodeLogo size={18} />
            <h3 id="mcp-fallback-title" className="text-sm font-semibold text-slate-100">
              Paste into your coding agent
            </h3>
          </div>
          <button
            type="button"
            onClick={() => setFallbackOpen(false)}
            className="p-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 text-slate-400 hover:text-slate-200 transition-colors cursor-pointer select-none"
            aria-label="Close"
            title="Close"
          >
            <svg className="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
              <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M6 18L18 6M6 6l12 12" />
            </svg>
          </button>
        </div>
        <div className="p-5">
          <div className="rounded-xl border border-slate-700/80 bg-slate-950/90 overflow-hidden">
            <div className="flex items-center justify-between px-4 py-2 border-b border-slate-800/90 bg-slate-900/50">
              <span className="text-xs font-medium text-slate-400">
                Agent onboarding prompt
              </span>
              <button
                type="button"
                onClick={() => void handleManualCopy()}
                className={`min-w-[72px] inline-flex items-center justify-center rounded-lg px-2.5 py-1 text-xs font-medium transition-colors cursor-pointer select-none ${
                  copied
                    ? 'border border-indigo-500 bg-indigo-600 text-white'
                    : 'border border-slate-600/80 bg-slate-800/90 hover:bg-slate-700 hover:border-slate-500 text-slate-100'
                }`}
              >
                {copied ? 'Copied!' : 'Copy'}
              </button>
            </div>
            <p className="px-4 py-3 text-xs text-slate-200 whitespace-pre-wrap [overflow-wrap:anywhere] leading-relaxed select-all">
              {promptText}
            </p>
          </div>
          {error && (
            <p className="mt-2 text-xs text-red-400" role="alert">
              {error}
            </p>
          )}
        </div>
      </div>
    </div>
  );

  const logoWaveDelays = [
    '[animation-delay:0ms,1200ms]',
    '[animation-delay:65ms,1285ms]',
    '[animation-delay:130ms,1370ms]',
    '[animation-delay:195ms,1455ms]',
    '[animation-delay:260ms,1540ms]',
  ];
  const logoHoverDelays = ['delay-0', 'delay-[35ms]', 'delay-[70ms]', 'delay-[105ms]', 'delay-[140ms]'];

  const pillButton = (size: 'hero' | 'compact') => (
    <button
      type="button"
      onClick={() => void handleOnboardClick()}
      disabled={loading}
      className={`group/pill inline-flex items-center gap-2.5 rounded-full border transition-colors cursor-pointer disabled:opacity-60 focus:outline-none focus-visible:ring-2 focus-visible:ring-indigo-400 ${
        size === 'hero' ? 'px-4 py-2 text-sm font-medium' : 'px-3 py-1.5 text-xs font-medium'
      } ${
        copied
          ? 'border-emerald-500/60 bg-emerald-500/10 text-emerald-200'
          : 'border-indigo-500/55 bg-indigo-950/30 hover:bg-indigo-950/55 hover:border-indigo-400 text-slate-100'
      }`}
    >
      <span>
        {loading
          ? 'Preparing agent prompt…'
          : copied
            ? 'Copied ✓ — paste in any coding agent'
            : 'Onboard your agent to LiveReview'}
      </span>
      <span className="inline-flex items-center gap-1.5 pl-0.5" aria-hidden="true">
        {[
          <ClaudeLogo key="claude" size={size === 'hero' ? 17 : 14} />,
          <OpenCodeLogo key="opencode" size={size === 'hero' ? 17 : 14} />,
          <AntigravityLogo key="antigravity" size={size === 'hero' ? 17 : 14} />,
          <CursorLogo key="cursor" size={size === 'hero' ? 16 : 13} />,
          <CodexLogo key="codex" size={size === 'hero' ? 16 : 13} />,
        ].map((logo, idx) => (
          <span
            key={idx}
            className={`inline-flex items-center justify-center animate-mcp-logo ${logoWaveDelays[idx]} transition-transform duration-200 ease-out ${logoHoverDelays[idx]} group-hover/pill:-translate-y-0.5 group-hover/pill:scale-110 motion-reduce:animate-none motion-reduce:transition-none motion-reduce:group-hover/pill:transform-none`}
          >
            {logo}
          </span>
        ))}
      </span>
    </button>
  );

  if (variant === 'compact') {
    return (
      <>
        <div className="flex flex-wrap items-center justify-between gap-2 px-1 text-xs">
          {error ? (
            <span className="text-red-400" role="alert">
              {error}
            </span>
          ) : (
            <span />
          )}
          {pillButton('compact')}
        </div>
        {fallbackModal}
      </>
    );
  }

  if (dismissed) return null;

  return (
    <>
      <div className="flex flex-col items-center gap-2">
        <div className="relative group inline-flex items-center">
          {pillButton('hero')}
          <div className="absolute left-full top-1/2 -translate-y-1/2 pl-2 opacity-0 pointer-events-none group-hover:opacity-100 group-hover:pointer-events-auto group-focus-within:opacity-100 group-focus-within:pointer-events-auto transition-opacity">
            <button
              type="button"
              onClick={() => setDismissed(true)}
              className="w-8 h-8 inline-flex items-center justify-center rounded-full border border-slate-700/80 bg-slate-800/80 hover:bg-slate-700 hover:border-slate-500 text-slate-400 hover:text-slate-100 transition-colors cursor-pointer select-none focus:outline-none focus-visible:ring-2 focus-visible:ring-indigo-400"
              aria-label="Dismiss agent onboarding"
              title="Dismiss"
            >
              <svg className="w-3.5 h-3.5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M6 18L18 6M6 6l12 12" />
              </svg>
            </button>
          </div>
        </div>
        {error && (
          <p className="text-xs text-red-400" role="alert">
            {error}
          </p>
        )}
      </div>
      {fallbackModal}
    </>
  );
};

export default MCPConnectCard;
