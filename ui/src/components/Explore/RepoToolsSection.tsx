import React, { useCallback, useEffect, useRef, useState } from 'react';
import { Alert, Button, Spinner } from '../UIPrimitives';
import ToolsConfigTable from '../tools/ToolsConfigTable';
import { useOrgContext } from '../../hooks/useOrgContext';
import {
  RepoToolRuleConfig,
  RepoToolView,
  getRepositoryTools,
  updateRepositoryTools,
} from '../../api/repositories';
import { Repository } from '../../types/explore';
import ToolsTomlEditor from './ToolsTomlEditor';

// Repository settings -> Third-Party Tools (Cloud paid plans only; applies only to PR reviews).

function normalizeRuleConfig(cfg?: RepoToolRuleConfig): RepoToolRuleConfig {
  return {
    ...(cfg?.include?.length ? { include: cfg.include } : {}),
    ...(cfg?.exclude?.length ? { exclude: cfg.exclude } : {}),
  };
}

function configsEqual(a?: RepoToolRuleConfig, b?: RepoToolRuleConfig): boolean {
  const na = normalizeRuleConfig(a);
  const nb = normalizeRuleConfig(b);
  return JSON.stringify(na.include || []) === JSON.stringify(nb.include || [])
    && JSON.stringify(na.exclude || []) === JSON.stringify(nb.exclude || []);
}

const RepoToolsSection: React.FC<{ repo: Repository }> = ({ repo }) => {
  const { isSuperAdmin, currentOrg, canManageCurrentOrg } = useOrgContext();
  const canEdit = Boolean(canManageCurrentOrg || currentOrg?.role === 'owner' || isSuperAdmin);

  const [tools, setTools] = useState<RepoToolView[]>([]);
  const [savedEnabled, setSavedEnabled] = useState<Record<string, boolean>>({});
  const [savedConfigs, setSavedConfigs] = useState<Record<string, RepoToolRuleConfig>>({});
  const [draftEnabled, setDraftEnabled] = useState<Record<string, boolean>>({});
  const [draftConfigs, setDraftConfigs] = useState<Record<string, RepoToolRuleConfig>>({});

  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [success, setSuccess] = useState<string | null>(null);

  const [viewMode, setViewMode] = useState<'simple' | 'advanced'>('simple');
  const [tomlSyncVersion, setTomlSyncVersion] = useState(0);
  const [tomlValid, setTomlValid] = useState(true);

  const saveSuccessTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  useEffect(() => {
    return () => {
      if (saveSuccessTimerRef.current) {
        clearTimeout(saveSuccessTimerRef.current);
        saveSuccessTimerRef.current = null;
      }
    };
  }, []);

  const syncFromResponse = (list: RepoToolView[]) => {
    setTools(list);
    const nextEnabled: Record<string, boolean> = {};
    const nextConfigs: Record<string, RepoToolRuleConfig> = {};
    list.forEach((t) => {
      const key = t.name.toLowerCase();
      nextEnabled[key] = typeof t.repo_enabled === 'boolean' ? t.repo_enabled : false;
      const cfg = normalizeRuleConfig(t.config_json);
      if (cfg.include?.length || cfg.exclude?.length) {
        nextConfigs[key] = cfg;
      }
    });
    setSavedEnabled(nextEnabled);
    setSavedConfigs(nextConfigs);
    setDraftEnabled(nextEnabled);
    setDraftConfigs(nextConfigs);
    setTomlValid(true);
    setTomlSyncVersion((v) => v + 1);
  };

  useEffect(() => {
    let active = true;
    setLoading(true);
    setError(null);
    setSuccess(null);
    getRepositoryTools(repo.id)
      .then((res) => {
        if (!active) return;
        syncFromResponse(res.tools || []);
      })
      .catch((e: any) => {
        if (!active) return;
        setError(e?.message || 'Failed to load repository tool settings');
      })
      .finally(() => {
        if (active) setLoading(false);
      });
    return () => {
      active = false;
    };
  }, [repo.id]);

  const handleToggleTool = useCallback((toolName: string) => {
    if (!canEdit || saving) return;
    const key = toolName.toLowerCase();
    setDraftEnabled((prev) => ({
      ...prev,
      [key]: !prev[key],
    }));
    setTomlSyncVersion((v) => v + 1);
    setSuccess(null);
  }, [canEdit, saving]);

  const handleToggleRow = useCallback((tool: RepoToolView) => {
    handleToggleTool(tool.name);
  }, [handleToggleTool]);

  const handleTomlStateChange = (
    enabledMap: Record<string, boolean> | null,
    ruleConfigs?: Record<string, RepoToolRuleConfig>,
  ) => {
    setTomlValid(enabledMap !== null);
    if (!enabledMap) return;
    const syncedEnabled: Record<string, boolean> = {};
    const syncedConfigs: Record<string, RepoToolRuleConfig> = {};
    tools.forEach((t) => {
      const key = t.name.toLowerCase();
      syncedEnabled[key] = key in enabledMap ? enabledMap[key] : false;
      if (ruleConfigs && ruleConfigs[key]) {
        const cfg = normalizeRuleConfig(ruleConfigs[key]);
        if (cfg.include?.length || cfg.exclude?.length) {
          syncedConfigs[key] = cfg;
        }
      }
    });
    setDraftEnabled(syncedEnabled);
    setDraftConfigs(syncedConfigs);
    setSuccess(null);
  };

  const isToolActive = useCallback((tool: RepoToolView): boolean => {
    const key = tool.name.toLowerCase();
    return Boolean(draftEnabled[key]);
  }, [draftEnabled]);

  const renderToolExtra = useCallback((tool: RepoToolView) => {
    const toolCfg = draftConfigs[tool.name.toLowerCase()];
    const hasFilters = Boolean(toolCfg?.include?.length || toolCfg?.exclude?.length);
    if (!hasFilters) return null;
    return (
      <button
        type="button"
        onClick={() => setViewMode('advanced')}
        className="text-[11px] rounded-md border border-blue-500/40 bg-blue-500/10 px-2 py-0.5 text-blue-300 hover:bg-blue-500/20 flex-shrink-0"
        title="Path globs active — click to edit in Advanced mode"
      >
        filtered
      </button>
    );
  }, [draftConfigs]);

  const hasChanges = tools.some((t) => {
    const key = t.name.toLowerCase();
    if (Boolean(draftEnabled[key]) !== Boolean(savedEnabled[key])) return true;
    if (!configsEqual(draftConfigs[key], savedConfigs[key])) return true;
    return false;
  });

  const handleSave = async () => {
    if (!canEdit || saving || (viewMode === 'advanced' && !tomlValid)) return;
    setSaving(true);
    setError(null);
    setSuccess(null);
    try {
      const payloadTools = tools.reduce<Record<string, boolean>>((acc, t) => {
        const key = t.name.toLowerCase();
        acc[key] = Boolean(draftEnabled[key]);
        return acc;
      }, {});
      const payloadConfigs = tools.reduce<Record<string, RepoToolRuleConfig>>((acc, t) => {
        const key = t.name.toLowerCase();
        const cfg = normalizeRuleConfig(draftConfigs[key]);
        if (cfg.include?.length || cfg.exclude?.length) {
          acc[key] = cfg;
        }
        return acc;
      }, {});
      const res = await updateRepositoryTools(repo.id, {
        mode: 'custom',
        tools: payloadTools,
        tool_configs: payloadConfigs,
      });
      syncFromResponse(res.tools || []);
      setSuccess('Saved repository tool settings for PR reviews');
      if (saveSuccessTimerRef.current) {
        clearTimeout(saveSuccessTimerRef.current);
      }
      saveSuccessTimerRef.current = setTimeout(() => setSuccess(null), 3000);
    } catch (e: any) {
      setError(e?.message || 'Failed to save repository tool settings');
    } finally {
      setSaving(false);
    }
  };

  if (loading) {
    return (
      <div className="flex justify-center py-16">
        <Spinner />
      </div>
    );
  }

  const activeCount = tools.filter((t) => isToolActive(t)).length;
  const activeMultiplier = tools.reduce((sum, t) => {
    if (!isToolActive(t)) return sum;
    const m = Number(t.multiplier);
    return sum + (Number.isFinite(m) ? m : 0);
  }, 0);

  return (
    <div className="p-6 space-y-6">
      <div className="space-y-1">
        <h2 className="text-lg font-semibold text-white">SAST Tools</h2>
        <p className="text-sm text-slate-400">
          Choose which static analysis tools run during pull request reviews for this repository, and optionally filter paths with include/exclude globs.
        </p>
      </div>

      {!canEdit && (
        <Alert variant="warning">
          You need the organization owner role to edit this repository&apos;s tool settings.
        </Alert>
      )}
      {error && (
        <Alert variant="error" onClose={() => setError(null)}>
          {error}
        </Alert>
      )}
      {success && (
        <Alert variant="success" onClose={() => setSuccess(null)}>
          {success}
        </Alert>
      )}

      {/* Priority A: Simple vs Advanced mode switcher + Summary & Save toolbar */}
      <div className="flex flex-wrap items-center justify-between gap-4 pb-4 border-b border-slate-800">
        <div className="inline-flex items-center gap-1 bg-slate-900/60 border border-slate-700/60 rounded-lg p-1">
          <button
            type="button"
            onClick={() => {
              setViewMode('simple');
              setTomlValid(true);
            }}
            className={`inline-flex items-center gap-1.5 px-3 py-1.5 rounded-md text-sm font-medium transition-colors ${
              viewMode === 'simple'
                ? 'bg-blue-600 text-white shadow-sm'
                : 'text-slate-400 hover:text-white'
            }`}
          >
            <span>Simple</span>
            <span className="relative group/simpleinfo inline-flex items-center" onClick={(e) => e.stopPropagation()}>
              <span
                tabIndex={0}
                role="img"
                aria-label="Configure each tool individually using toggles"
                title="Configure each tool individually using toggles"
                className={`inline-flex h-4 w-4 items-center justify-center rounded-full border text-[10px] font-semibold ${
                  viewMode === 'simple'
                    ? 'border-white/40 text-white/90 bg-white/10'
                    : 'border-slate-600 text-slate-400 bg-slate-800/80'
                }`}
              >
                i
              </span>
              <span className="pointer-events-none hidden group-hover/simpleinfo:block group-focus-within/simpleinfo:block absolute left-1/2 -translate-x-1/2 bottom-full mb-2 w-56 rounded-lg border border-slate-700 bg-slate-900 px-2.5 py-1.5 text-xs font-normal text-slate-200 shadow-xl z-30">
                Configure each tool individually with toggle switches.
              </span>
            </span>
          </button>

          <button
            type="button"
            onClick={() => setViewMode('advanced')}
            className={`inline-flex items-center gap-1.5 px-3 py-1.5 rounded-md text-sm font-medium transition-colors ${
              viewMode === 'advanced'
                ? 'bg-blue-600 text-white shadow-sm'
                : 'text-slate-400 hover:text-white'
            }`}
          >
            <span>Advanced</span>
            <span className="relative group/advinfo inline-flex items-center" onClick={(e) => e.stopPropagation()}>
              <span
                tabIndex={0}
                role="img"
                aria-label="Configure tools using rules editor with include/exclude path globs"
                title="Configure tools using rules editor with include/exclude path globs"
                className={`inline-flex h-4 w-4 items-center justify-center rounded-full border text-[10px] font-semibold ${
                  viewMode === 'advanced'
                    ? 'border-white/40 text-white/90 bg-white/10'
                    : 'border-slate-600 text-slate-400 bg-slate-800/80'
                }`}
              >
                i
              </span>
              <span className="pointer-events-none hidden group-hover/advinfo:block group-focus-within/advinfo:block absolute left-1/2 -translate-x-1/2 bottom-full mb-2 w-64 rounded-lg border border-slate-700 bg-slate-900 px-2.5 py-1.5 text-xs font-normal text-slate-200 shadow-xl z-30">
                Write tools.toml rules with include/exclude globs, category search popup, and live preview table.
              </span>
            </span>
          </button>
        </div>

        <div className="flex flex-wrap items-center gap-5 text-sm">
          <div>
            <span className="text-slate-400">Active: </span>
            <span className="font-semibold text-white tabular-nums">{activeCount}</span>
            <span className="text-slate-400 tabular-nums"> / {tools.length}</span>
          </div>
          <div>
            <span className="text-slate-400">Multiplier: </span>
            <span className="font-semibold text-blue-400 tabular-nums">{activeMultiplier.toFixed(1)}×</span>
          </div>
          <div className="text-xs">
            {hasChanges ? (
              <span className="text-amber-400 font-medium inline-flex items-center">
                <span className="w-2 h-2 rounded-full bg-amber-400 animate-pulse mr-1.5" />
                Unsaved changes
              </span>
            ) : (
              <span className="text-emerald-400 font-medium inline-flex items-center">
                <span className="w-2 h-2 rounded-full bg-emerald-400 mr-1.5" />
                Saved
              </span>
            )}
          </div>
          {canEdit && (
            <Button
              variant="primary"
              size="sm"
              onClick={handleSave}
              disabled={!hasChanges || saving || (viewMode === 'advanced' && !tomlValid)}
              isLoading={saving}
              title={viewMode === 'advanced' && !tomlValid ? 'Fix TOML syntax errors before saving' : undefined}
            >
              {saving ? 'Saving...' : 'Save Changes'}
            </Button>
          )}
        </div>
      </div>

      {/* Priority B: Simple table (with strict toggles) OR Advanced CI/CD-style tools.toml editor */}
      {viewMode === 'advanced' ? (
        <ToolsTomlEditor
          repoId={repo.id}
          repoName={repo.full_name}
          tools={tools}
          draftEnabled={draftEnabled}
          draftConfigs={draftConfigs}
          canEdit={canEdit}
          saving={saving}
          syncVersion={tomlSyncVersion}
          onTomlStateChange={handleTomlStateChange}
        />
      ) : (
        <ToolsConfigTable
          tools={tools}
          loading={false}
          error={null}
          emptyTitle="No tools registered"
          emptyDescription="SAST tools are not available at the moment."
          isEnabled={isToolActive}
          onToggle={handleToggleRow}
          canEdit={canEdit}
          disabled={saving}
          multiplierHeader="Multiplier"
          renderToolExtra={renderToolExtra}
        />
      )}

      <p className="text-xs text-slate-500">
        If the repository also contains .lrc/policy/tools.toml in git, its entries and file filters overlay on top of these settings.
      </p>
    </div>
  );
};

export default RepoToolsSection;
