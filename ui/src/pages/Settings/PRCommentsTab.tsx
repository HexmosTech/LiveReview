import React, { useEffect, useRef, useState } from 'react';
import { Alert, Button, Card, Icons, Toggle, Tooltip } from '../../components/UIPrimitives';
import { notify } from '../../utils/notify';
import { InfoHint } from '../../components/AutoApprove/InfoHint';
import { TAXONOMY_CATEGORIES } from '../../components/AutoApprove/taxonomyHelp';
import { useOrgContext } from '../../hooks/useOrgContext';
import {
    getPRCommentsPolicy,
    putPRCommentsPolicy,
    PRCommentPolicy,
} from '../../api/prComments';

type WithholdSource = 'sast' | 'both' | 'ai';
type SevLevel = 'info' | 'warning' | 'critical';
type ConfLevel = 'low' | 'medium' | 'high';

interface PriorityRule {
    ruleId: string;
    category: string;
    severities: SevLevel[];
    confidences: ConfLevel[];
}

interface StoredLegacyRule {
    id?: string;
    ruleId?: string;
    category?: string;
    minSev?: SevLevel;
    severities?: SevLevel[];
    minConf?: ConfLevel;
    confidences?: ConfLevel[];
}

interface UndoState {
    label: string;
    rules: PriorityRule[];
}

interface StoredConfig {
    enabled: boolean;
    source: WithholdSource;
    cap: number | null;
    showAdvanced?: boolean;
    showSeverity?: boolean;
    rules: PriorityRule[];
}

type SourceToggleKey = 'sast' | 'ai';

const SOURCE_TOGGLES: { id: SourceToggleKey; label: string }[] = [
    { id: 'sast', label: 'SAST' },
    { id: 'ai', label: 'AI' },
];

const sourceSummary = (src: WithholdSource): string =>
    src === 'both' ? 'SAST + AI' : src === 'sast' ? 'SAST' : 'AI';

const SEV_OPTIONS: { id: SevLevel; label: string }[] = [
    { id: 'info', label: 'Info' },
    { id: 'warning', label: 'Warning' },
    { id: 'critical', label: 'Critical' },
];

const CONF_OPTIONS: { id: ConfLevel; label: string }[] = [
    { id: 'low', label: 'Low' },
    { id: 'medium', label: 'Medium' },
    { id: 'high', label: 'High' },
];

// Matches IssueFilterBar.tsx active tints; unselected chips stay readable for WCAG AA contrast.
const CHIP_FOCUS_CLASS =
    'focus:outline-none focus-visible:ring-2 focus-visible:ring-blue-400/60 focus-visible:z-10';
const CHIP_ACTIVE_BLUE =
    'border-blue-400/60 bg-blue-500/20 text-blue-100 hover:border-blue-300/70 hover:bg-blue-500/25';
const CHIP_INACTIVE =
    'border-slate-700/80 bg-slate-900/50 text-slate-300 hover:border-slate-500 hover:bg-slate-800/70 hover:text-white';
const SEV_CHIP_ACTIVE: Record<SevLevel, string> = {
    info: 'border-sky-400/50 bg-sky-500/[0.15] text-sky-200 hover:bg-sky-500/20 font-semibold',
    warning: 'border-amber-400/50 bg-amber-500/[0.15] text-amber-200 hover:bg-amber-500/20 font-semibold',
    critical: 'border-red-400/50 bg-red-500/[0.15] text-red-200 hover:bg-red-500/20 font-semibold',
};
const CONF_CHIP_ACTIVE: Record<ConfLevel, string> = {
    low: 'border-slate-400/50 bg-slate-500/20 text-slate-100 hover:bg-slate-500/25 font-semibold',
    medium: 'border-blue-400/50 bg-blue-500/[0.15] text-blue-200 hover:bg-blue-500/20 font-semibold',
    high: 'border-emerald-400/50 bg-emerald-500/[0.15] text-emerald-200 hover:bg-emerald-500/20 font-semibold',
};

const DEFAULT_ENABLED = false;
const DEFAULT_SOURCE: WithholdSource = 'sast';
const DEFAULT_CAP = 10;

let ruleIdSeq = 0;
const makeRuleId = (): string => `rule-${Date.now()}-${++ruleIdSeq}`;

const DEFAULT_RULES: PriorityRule[] = [
    { ruleId: 'default-security', category: 'Security', severities: ['warning', 'critical'], confidences: ['medium', 'high'] },
    { ruleId: 'default-correctness', category: 'Correctness', severities: ['warning', 'critical'], confidences: ['medium', 'high'] },
    { ruleId: 'default-reliability', category: 'Reliability', severities: ['warning', 'critical'], confidences: ['medium', 'high'] },
    { ruleId: 'default-compliance', category: 'Compliance & Governance', severities: ['warning', 'critical'], confidences: ['medium', 'high'] },
    { ruleId: 'default-performance', category: 'Performance', severities: ['warning', 'critical'], confidences: ['medium', 'high'] },
    { ruleId: 'default-scalability', category: 'Scalability', severities: ['warning', 'critical'], confidences: ['medium', 'high'] },
    { ruleId: 'default-cost', category: 'Cost', severities: ['warning', 'critical'], confidences: ['medium', 'high'] },
    { ruleId: 'default-architecture', category: 'Architecture', severities: ['warning', 'critical'], confidences: ['medium', 'high'] },
    { ruleId: 'default-maintainability', category: 'Maintainability', severities: ['warning', 'critical'], confidences: ['medium', 'high'] },
    { ruleId: 'default-devex', category: 'Developer Experience', severities: ['warning', 'critical'], confidences: ['medium', 'high'] },
];

const CATEGORY_NAMES = DEFAULT_RULES.map((r) => r.category);
const CATEGORY_NAME_SET = new Set(CATEGORY_NAMES);

const expandLegacyMinSev = (minSev: SevLevel): SevLevel[] => {
    if (minSev === 'info') return ['info', 'warning', 'critical'];
    if (minSev === 'warning') return ['warning', 'critical'];
    return ['critical'];
};

const expandLegacyMinConf = (minConf: ConfLevel): ConfLevel[] => {
    if (minConf === 'low') return ['low', 'medium', 'high'];
    if (minConf === 'medium') return ['medium', 'high'];
    return ['high'];
};

const findShadowedForCandidate = (
    rules: PriorityRule[],
    idx: number,
    category: string,
    severities: SevLevel[],
    confidences: ConfLevel[],
    includeConfidence: boolean
): number | null => {
    for (let i = 0; i < idx; i++) {
        const earlier = rules[i];
        if (
            earlier.category === category &&
            severities.every((sev) => earlier.severities.includes(sev)) &&
            (!includeConfidence || confidences.every((conf) => earlier.confidences.includes(conf)))
        ) {
            return i;
        }
    }
    return null;
};

const findShadowedBy = (
    rules: PriorityRule[],
    idx: number,
    includeConfidence: boolean
): number | null =>
    findShadowedForCandidate(
        rules,
        idx,
        rules[idx].category,
        rules[idx].severities,
        rules[idx].confidences,
        includeConfidence
    );

const pickDefaultNewRule = (
    rules: PriorityRule[],
    includeConfidence: boolean
): Omit<PriorityRule, 'ruleId'> => {
    const candidates: SevLevel[][] = [['warning'], ['info'], ['critical']];
    const defaultConfs: ConfLevel[] = ['medium', 'high'];
    for (const severities of candidates) {
        for (const category of CATEGORY_NAMES) {
            if (
                findShadowedForCandidate(
                    rules,
                    rules.length,
                    category,
                    severities,
                    defaultConfs,
                    includeConfidence
                ) === null
            ) {
                return { category, severities, confidences: [...defaultConfs] };
            }
        }
    }
    return { category: 'Security', severities: ['info'], confidences: ['low', 'medium', 'high'] };
};

// Summaries match the three pillars in hexmoshomepage/components/livereview/git-lrc/data.ts.
const CATEGORY_SUMMARIES: Record<string, { pillar: string; summary: string }> = {
    Security: {
        pillar: 'Breaches',
        summary: 'Catches issues that expose data or let attackers in.',
    },
    Correctness: {
        pillar: 'Outages',
        summary: 'Catches wrong logic, edge cases, and contract breaks.',
    },
    Reliability: {
        pillar: 'Outages',
        summary: 'Catches failures that cause crashes or outages.',
    },
    'Compliance & Governance': {
        pillar: 'Breaches',
        summary: 'Catches privacy, audit, licensing, and policy gaps.',
    },
    Performance: {
        pillar: 'Outages',
        summary: 'Catches slow queries, leaks, and resource bottlenecks.',
    },
    Scalability: {
        pillar: 'Outages',
        summary: 'Catches limits that break systems under growth.',
    },
    Cost: {
        pillar: 'Technical Debt',
        summary: 'Catches wasted cloud, database, API, and LLM spend.',
    },
    Architecture: {
        pillar: 'Technical Debt',
        summary: 'Catches tight coupling, layering breaks, and design issues.',
    },
    Maintainability: {
        pillar: 'Technical Debt',
        summary: 'Catches complex, duplicate, or hard-to-change code.',
    },
    'Developer Experience': {
        pillar: 'Technical Debt',
        summary: 'Catches weak tests, slow builds, and tooling gaps.',
    },
};

const SUBCATEGORIES_BY_LABEL: Record<string, string[]> = Object.fromEntries(
    TAXONOMY_CATEGORIES.map((c) => [c.label, c.subcategories])
);

const categoryDetailsHint = (label: string): string => {
    const info = CATEGORY_SUMMARIES[label];
    const subs = SUBCATEGORIES_BY_LABEL[label] ?? [];
    const lines: string[] = [];
    if (info) {
        lines.push(`${label} (${info.pillar})`);
        lines.push(info.summary);
    } else {
        lines.push(label);
    }
    if (subs.length > 0) {
        lines.push(`\nIncludes:\n${subs.map((s) => `• ${s}`).join('\n')}`);
    }
    return lines.join('\n');
};

const cloneDefaultRules = () =>
    DEFAULT_RULES.map((r) => ({
        ...r,
        severities: [...r.severities],
        confidences: [...r.confidences],
    }));

const isWithholdSource = (value: unknown): value is WithholdSource =>
    value === 'sast' || value === 'both' || value === 'ai';

const isSevLevel = (value: unknown): value is SevLevel =>
    value === 'info' || value === 'warning' || value === 'critical';

const isConfLevel = (value: unknown): value is ConfLevel =>
    value === 'low' || value === 'medium' || value === 'high';

const loadStored = (storageKey: string): StoredConfig => {
    const fallback: StoredConfig = {
        enabled: DEFAULT_ENABLED,
        source: DEFAULT_SOURCE,
        cap: DEFAULT_CAP,
        rules: cloneDefaultRules(),
    };
    try {
        const raw = localStorage.getItem(storageKey);
        if (!raw) return fallback;
        const parsed = JSON.parse(raw) as Partial<Omit<StoredConfig, 'rules'>> & {
            rules?: StoredLegacyRule[];
        };
        const restored: PriorityRule[] = [];
        const seenIds = new Set<string>();
        if (Array.isArray(parsed.rules)) {
            for (const item of parsed.rules) {
                if (!item) continue;
                const category = item.category ?? item.id;
                if (!category || !CATEGORY_NAME_SET.has(category)) continue;
                const rawRuleId = item.ruleId || item.id || makeRuleId();
                const ruleId = seenIds.has(rawRuleId) ? makeRuleId() : rawRuleId;
                seenIds.add(ruleId);
                const parsedSevs = Array.isArray(item.severities)
                    ? Array.from(new Set(item.severities.filter(isSevLevel)))
                    : [];
                const severities: SevLevel[] =
                    parsedSevs.length > 0
                        ? parsedSevs
                        : isSevLevel(item.minSev)
                        ? expandLegacyMinSev(item.minSev)
                        : ['warning', 'critical'];
                const parsedConfs = Array.isArray(item.confidences)
                    ? Array.from(new Set(item.confidences.filter(isConfLevel)))
                    : [];
                const confidences: ConfLevel[] =
                    parsedConfs.length > 0
                        ? parsedConfs
                        : isConfLevel(item.minConf)
                        ? expandLegacyMinConf(item.minConf)
                        : ['medium', 'high'];
                restored.push({
                    ruleId,
                    category,
                    severities,
                    confidences,
                });
            }
        }
        return {
            enabled: typeof parsed.enabled === 'boolean' ? parsed.enabled : DEFAULT_ENABLED,
            source: isWithholdSource(parsed.source) ? parsed.source : DEFAULT_SOURCE,
            cap:
                parsed.cap === null
                    ? null
                    : typeof parsed.cap === 'number'
                    ? Math.max(1, Math.round(parsed.cap))
                    : DEFAULT_CAP,
            showAdvanced:
                typeof parsed.showAdvanced === 'boolean'
                    ? parsed.showAdvanced
                    : typeof parsed.showSeverity === 'boolean'
                    ? parsed.showSeverity
                    : false,
            rules: restored.length > 0 ? restored : cloneDefaultRules(),
        };
    } catch {
        return fallback;
    }
};

const RemoveIcon: React.FC = () => (
    <svg
        width={14}
        height={14}
        viewBox="0 0 24 24"
        fill="none"
        stroke="currentColor"
        strokeWidth={2}
        strokeLinecap="round"
        strokeLinejoin="round"
        aria-hidden="true"
    >
        <path d="M18 6L6 18" />
        <path d="M6 6l12 12" />
    </svg>
);

const DragGripIcon: React.FC = () => (
    <svg
        width={12}
        height={12}
        viewBox="0 0 12 12"
        fill="currentColor"
        aria-hidden="true"
        className="text-slate-400 shrink-0"
    >
        <circle cx="3.5" cy="2.5" r="1" />
        <circle cx="8.5" cy="2.5" r="1" />
        <circle cx="3.5" cy="6" r="1" />
        <circle cx="8.5" cy="6" r="1" />
        <circle cx="3.5" cy="9.5" r="1" />
        <circle cx="8.5" cy="9.5" r="1" />
    </svg>
);

const PRCommentsTab: React.FC = () => {
    const { currentOrgId, canManageCurrentOrg, isSuperAdmin } = useOrgContext();
    const canEdit = canManageCurrentOrg || isSuperAdmin;
    const storageKey = `lr:pr-comments-preview:${currentOrgId ?? 'default'}`;

    const [enabled, setEnabled] = useState<boolean>(DEFAULT_ENABLED);
    const [source, setSource] = useState<WithholdSource>(DEFAULT_SOURCE);
    const [cap, setCap] = useState<number | null>(DEFAULT_CAP);
    const [lastCap, setLastCap] = useState<number>(DEFAULT_CAP);
    const [capDraft, setCapDraft] = useState<string>(String(DEFAULT_CAP));
    const [showAdvanced, setShowAdvanced] = useState<boolean>(false);
    const [rules, setRules] = useState<PriorityRule[]>(cloneDefaultRules);
    const [dragIdx, setDragIdx] = useState<number | null>(null);
    const [dropIdx, setDropIdx] = useState<number | null>(null);
    const [editingRuleId, setEditingRuleId] = useState<string | null>(null);
    const [lastUndo, setLastUndo] = useState<UndoState | null>(null);
    const [saving, setSaving] = useState<boolean>(false);
    const [loadingPolicy, setLoadingPolicy] = useState<boolean>(false);
    const rowRefs = useRef<Map<string, HTMLDivElement>>(new Map());
    const pendingScrollRuleId = useRef<string | null>(null);

    const toApiPolicy = (nextEnabled: boolean): PRCommentPolicy => ({
        enabled: nextEnabled,
        source,
        cap,
        mode: showAdvanced ? 'advanced' : 'simple',
        rules: rules.map((r) => ({
            rule_id: r.ruleId,
            category: r.category,
            severities: r.severities,
            confidences: r.confidences,
        })),
    });

    const applyPolicy = (saved: PRCommentPolicy) => {
        setEnabled(Boolean(saved.enabled));
        setSource(isWithholdSource(saved.source) ? saved.source : DEFAULT_SOURCE);
        const nextCap =
            saved.cap === null
                ? null
                : typeof saved.cap === 'number'
                ? Math.max(1, Math.round(saved.cap))
                : DEFAULT_CAP;
        setCap(nextCap);
        const restoredCap = nextCap ?? DEFAULT_CAP;
        setLastCap(restoredCap);
        setCapDraft(String(restoredCap));
        setShowAdvanced(saved.mode === 'advanced');
        if (Array.isArray(saved.rules) && saved.rules.length > 0) {
            setRules(
                saved.rules.map((r, idx) => {
                    const filteredSevs = Array.isArray(r.severities) ? r.severities.filter(isSevLevel) : [];
                    const filteredConfs = Array.isArray(r.confidences) ? r.confidences.filter(isConfLevel) : [];
                    return {
                        ruleId: r.rule_id || `rule-${idx + 1}`,
                        category: r.category,
                        severities: filteredSevs.length > 0 ? filteredSevs : ['warning', 'critical'],
                        confidences: filteredConfs.length > 0 ? filteredConfs : ['medium', 'high'],
                    };
                })
            );
        } else {
            setRules(cloneDefaultRules());
        }
    };

    const controlsActive = canEdit && enabled;
    const isSourceSelected = (id: SourceToggleKey) =>
        id === 'sast' ? source !== 'ai' : source !== 'sast';

    const toggleSource = (id: SourceToggleKey) => {
        if (!controlsActive) return;
        const nextSast = id === 'sast' ? !isSourceSelected('sast') : isSourceSelected('sast');
        const nextAi = id === 'ai' ? !isSourceSelected('ai') : isSourceSelected('ai');
        if (!nextSast && !nextAi) {
            notify.info('Keep at least one source selected.');
            return;
        }
        setSource(nextSast && nextAi ? 'both' : nextSast ? 'sast' : 'ai');
    };

    const setNumericCap = (value: number) => {
        const clamped = Math.max(1, Math.round(value));
        setCap(clamped);
        setLastCap(clamped);
        setCapDraft(String(clamped));
    };

    const handleCapInputChange = (raw: string) => {
        const digits = raw.replace(/\D/g, '');
        setCapDraft(digits);
        if (!digits) return;
        const parsed = parseInt(digits, 10);
        if (Number.isNaN(parsed)) return;
        const clamped = Math.max(1, parsed);
        setCap(clamped);
        setLastCap(clamped);
    };

    const commitCapDraft = () => {
        if (cap === null) return;
        const parsed = parseInt(capDraft, 10);
        if (Number.isNaN(parsed)) {
            setCapDraft(String(cap));
            return;
        }
        setNumericCap(parsed);
    };

    const toggleNoLimit = () => {
        if (!controlsActive) return;
        setCap((prev) => {
            if (prev === null) {
                setCapDraft(String(lastCap));
                return lastCap;
            }
            return null;
        });
    };

    useEffect(() => {
        let cancelled = false;
        setEditingRuleId(null);
        setLastUndo(null);
        if (!currentOrgId || !canEdit) {
            return;
        }
        setLoadingPolicy(true);
        getPRCommentsPolicy(currentOrgId)
            .then((saved) => {
                if (cancelled) return;
                applyPolicy(saved);
            })
            .catch(() => {
                if (cancelled) return;
                const fallback = loadStored(storageKey);
                setEnabled(fallback.enabled);
                setSource(fallback.source);
                setCap(fallback.cap);
                const restored = fallback.cap ?? DEFAULT_CAP;
                setLastCap(restored);
                setCapDraft(String(restored));
                setShowAdvanced(Boolean(fallback.showAdvanced));
                setRules(fallback.rules);
            })
            .finally(() => {
                if (!cancelled) setLoadingPolicy(false);
            });
        return () => {
            cancelled = true;
        };
    }, [currentOrgId, canEdit, storageKey]);

    const moveRule = (from: number, to: number) => {
        if (!controlsActive || from === to || to < 0 || to >= rules.length) return;
        const moved = rules[from];
        setLastUndo({ label: `Moved ${moved.category} to P${to + 1}.`, rules });
        setRules((prev) => {
            const next = [...prev];
            const [item] = next.splice(from, 1);
            next.splice(to, 0, item);
            return next;
        });
    };

    const updateRule = (
        ruleId: string,
        patch: Partial<Pick<PriorityRule, 'category' | 'severities' | 'confidences'>>
    ) => {
        if (!controlsActive) return;
        setRules((prev) => prev.map((r) => (r.ruleId === ruleId ? { ...r, ...patch } : r)));
    };

    const toggleRuleSeverity = (ruleId: string, sev: SevLevel) => {
        if (!controlsActive) return;
        const target = rules.find((r) => r.ruleId === ruleId);
        if (!target) return;
        const hasSev = target.severities.includes(sev);
        if (hasSev && target.severities.length <= 1) {
            notify.info('Keep at least one severity selected.');
            return;
        }
        const nextSeverities = hasSev
            ? target.severities.filter((s) => s !== sev)
            : [...target.severities, sev];
        updateRule(ruleId, { severities: nextSeverities });
    };

    const toggleRuleConfidence = (ruleId: string, conf: ConfLevel) => {
        if (!controlsActive) return;
        const target = rules.find((r) => r.ruleId === ruleId);
        if (!target) return;
        const hasConf = target.confidences.includes(conf);
        if (hasConf && target.confidences.length <= 1) {
            notify.info('Keep at least one confidence selected.');
            return;
        }
        const nextConfidences = hasConf
            ? target.confidences.filter((c) => c !== conf)
            : [...target.confidences, conf];
        updateRule(ruleId, { confidences: nextConfidences });
    };

    const removeRule = (idx: number) => {
        if (!controlsActive || rules.length <= 1) return;
        const target = rules[idx];
        setLastUndo({ label: `Removed P${idx + 1} ${target.category}.`, rules });
        setRules((prev) => prev.filter((_, i) => i !== idx));
        if (editingRuleId === target.ruleId) setEditingRuleId(null);
    };

    const addRule = () => {
        if (!controlsActive) return;
        const nextRule: PriorityRule = {
            ruleId: makeRuleId(),
            ...pickDefaultNewRule(rules, showAdvanced),
        };
        pendingScrollRuleId.current = nextRule.ruleId;
        setLastUndo({ label: `Added P${rules.length + 1} ${nextRule.category}.`, rules });
        setRules((prev) => [...prev, nextRule]);
        setEditingRuleId(nextRule.ruleId);
    };

    useEffect(() => {
        const targetId = pendingScrollRuleId.current;
        if (!targetId) return;
        const el = rowRefs.current.get(targetId);
        if (!el) return;
        pendingScrollRuleId.current = null;
        el.scrollIntoView({ behavior: 'smooth', block: 'center' });
    }, [rules]);

    const handleUndo = () => {
        if (!lastUndo) return;
        setRules(lastUndo.rules);
        setEditingRuleId(null);
        setLastUndo(null);
    };

    const handleSave = async () => {
        if (!currentOrgId || !canEdit || saving) return;
        const payload = toApiPolicy(enabled);
        if (cap !== null) setCapDraft(String(cap));
        setEditingRuleId(null);
        setLastUndo(null);
        setSaving(true);
        try {
            const saved = await putPRCommentsPolicy(currentOrgId, payload);
            applyPolicy(saved);
            notify.success(
                saved.enabled
                    ? `Saved (On, ${sourceSummary(saved.source)}, ${
                          saved.cap === null ? 'no limit' : `cap ${saved.cap}`
                      }, ${saved.rules.length} ${saved.rules.length === 1 ? 'rule' : 'rules'}).`
                    : 'Saved (Off).'
            );
        } catch (err) {
            const msg = err instanceof Error ? err.message : 'Failed to save PR comment policy.';
            notify.error(msg);
        } finally {
            setSaving(false);
        }
    };

    const handleReset = async () => {
        if (saving) return;
        setEnabled(DEFAULT_ENABLED);
        setSource(DEFAULT_SOURCE);
        setCap(DEFAULT_CAP);
        setLastCap(DEFAULT_CAP);
        setCapDraft(String(DEFAULT_CAP));
        setShowAdvanced(false);
        setRules(cloneDefaultRules());
        setEditingRuleId(null);
        setLastUndo(null);
        if (currentOrgId && canEdit) {
            const defaultPayload: PRCommentPolicy = {
                enabled: DEFAULT_ENABLED,
                source: DEFAULT_SOURCE,
                cap: DEFAULT_CAP,
                mode: 'simple',
                rules: cloneDefaultRules().map((r) => ({
                    rule_id: r.ruleId,
                    category: r.category,
                    severities: r.severities,
                    confidences: r.confidences,
                })),
            };
            setSaving(true);
            try {
                const saved = await putPRCommentsPolicy(currentOrgId, defaultPayload);
                applyPolicy(saved);
                notify.success('Reset to default values.');
            } catch (err) {
                notify.error(err instanceof Error ? err.message : 'Failed to reset PR comment policy.');
            } finally {
                setSaving(false);
            }
            return;
        }
        notify.success('Reset to default values.');
    };

    return (
        <div className="space-y-6">
            <div className="space-y-3">
                <div className="flex flex-wrap items-center justify-between gap-4 min-h-[2.625rem]">
                    <h2 className="text-xl font-semibold text-white">PR Comments</h2>
                    {enabled && (
                        <div className="flex items-center gap-3 shrink-0">
                            <Button variant="outline" size="md" onClick={handleReset} disabled={!canEdit}>
                                Reset defaults
                            </Button>
                            <Button variant="primary" size="md" onClick={handleSave} disabled={!canEdit || saving || loadingPolicy}>
                                {saving ? 'Saving...' : 'Save'}
                            </Button>
                        </div>
                    )}
                </div>
                <div className="space-y-1">
                    <p className="text-sm leading-relaxed text-slate-200">
                        Choose which comments LiveReview posts on PR code lines.
                    </p>
                    <p className="text-sm leading-relaxed text-slate-300">
                        Helpful when PRs receive many comments, especially with SAST enabled. Unposted comments stay saved in LiveReview.
                    </p>
                </div>
            </div>

            {!canEdit && (
                <Alert variant="info">Only organization owners can change these controls.</Alert>
            )}

            <Card>
                <div className={enabled ? 'divide-y divide-slate-700' : ''}>
                    <div
                        className={`${
                            enabled ? 'pb-5' : ''
                        } flex flex-col md:flex-row md:items-center md:justify-between gap-3 md:gap-8`}
                    >
                        <div className="min-w-0">
                            <h3 className="text-base font-semibold text-white">
                                Withhold extra comments
                            </h3>
                            <p className="text-sm leading-relaxed text-slate-300 mt-1">
                                {enabled
                                    ? 'Extra comments link from the PR summary.'
                                    : 'Every comment posts on code lines.'}
                            </p>
                        </div>
                        <div className="flex items-center md:justify-end gap-3 min-h-[2.25rem] shrink-0">
                            <span
                                className={`w-7 text-right text-sm font-medium ${
                                    enabled ? 'text-blue-200' : 'text-slate-300'
                                }`}
                            >
                                {enabled ? 'On' : 'Off'}
                            </span>
                            <Toggle
                                checked={enabled}
                                disabled={!canEdit}
                                onChange={(next) => {
                                    setEnabled(next);
                                    if (!next && currentOrgId && canEdit) {
                                        setEditingRuleId(null);
                                        setLastUndo(null);
                                        putPRCommentsPolicy(currentOrgId, toApiPolicy(false))
                                            .then((saved) => {
                                                applyPolicy(saved);
                                                notify.success('Saved (Off).');
                                            })
                                            .catch((err) => {
                                                setEnabled(true);
                                                notify.error(
                                                    err instanceof Error ? err.message : 'Failed to save PR comment policy.'
                                                );
                                            });
                                    }
                                }}
                                aria-label="Withhold extra comments"
                            />
                        </div>
                    </div>

                    {enabled && (
                        <>
                    <div
                        className="py-5 flex flex-col md:flex-row md:items-center md:justify-between gap-3 md:gap-8"
                    >
                        <div className="min-w-0">
                            <h3 className="text-base font-semibold text-white">
                                Withhold comments only from
                            </h3>
                            <p className="text-sm leading-relaxed text-slate-300 mt-1">
                                {source === 'sast'
                                    ? 'AI posts without a limit.'
                                    : source === 'ai'
                                    ? 'SAST posts without a limit.'
                                    : 'SAST and AI share the limit.'}
                            </p>
                        </div>
                        <div className="flex flex-col md:items-end gap-1.5 shrink-0">
                            <div
                                className="flex flex-wrap items-center md:justify-end gap-2"
                                role="group"
                                aria-label="Withhold comments only from"
                            >
                                {SOURCE_TOGGLES.map((opt) => {
                                    const active = isSourceSelected(opt.id);
                                    return (
                                        <button
                                            key={opt.id}
                                            type="button"
                                            disabled={!controlsActive}
                                            onClick={() => toggleSource(opt.id)}
                                            aria-pressed={active}
                                            className={`inline-flex h-9 min-w-[4.5rem] items-center justify-center rounded-md border px-4 text-sm font-medium transition-colors ${CHIP_FOCUS_CLASS} ${
                                                active ? CHIP_ACTIVE_BLUE : CHIP_INACTIVE
                                            } ${!controlsActive ? 'cursor-not-allowed' : 'cursor-pointer'}`}
                                        >
                                            {opt.label}
                                        </button>
                                    );
                                })}
                            </div>
                        </div>
                    </div>

                    <div
                        className={`pt-5 flex flex-col md:flex-row md:items-center md:justify-between gap-3 md:gap-8 transition-opacity ${
                            enabled ? '' : 'opacity-65'
                        }`}
                        aria-disabled={!enabled}
                    >
                        <div className="min-w-0">
                            <h3 className="text-base font-semibold text-white">
                                Post at most
                            </h3>
                            <p className="text-sm leading-relaxed text-slate-300 mt-1">
                                {source === 'both'
                                    ? 'Applies to both AI and SAST.'
                                    : source === 'sast'
                                    ? 'Applies to SAST only.'
                                    : 'Applies to AI only.'}
                            </p>
                        </div>
                        <div className="flex flex-wrap items-center md:justify-end gap-2.5 shrink-0">
                            <div
                                className={`inline-flex items-center gap-1.5 transition-opacity ${
                                    cap === null ? 'opacity-40' : ''
                                }`}
                                aria-disabled={cap === null}
                            >
                                <button
                                    type="button"
                                    disabled={!controlsActive || cap === null || cap <= 1}
                                    onClick={() => setNumericCap((cap ?? lastCap) - 1)}
                                    aria-label="Decrease comments per PR"
                                    className={`w-9 h-9 rounded-md border text-base transition-colors disabled:opacity-40 disabled:cursor-not-allowed ${
                                        cap !== null
                                            ? 'border-blue-400/40 bg-blue-500/10 text-blue-100 hover:bg-blue-500/20'
                                            : 'border-slate-700 bg-transparent text-slate-400'
                                    }`}
                                >
                                    −
                                </button>
                                <input
                                    type="text"
                                    inputMode="numeric"
                                    disabled={!controlsActive || cap === null}
                                    value={cap === null ? 'All' : capDraft}
                                    onChange={(e) => handleCapInputChange(e.target.value)}
                                    onBlur={commitCapDraft}
                                    onKeyDown={(e) => {
                                        if (cap === null) return;
                                        if (e.key === 'Enter') commitCapDraft();
                                        if (e.key === 'ArrowUp') {
                                            e.preventDefault();
                                            setNumericCap(cap + 1);
                                        }
                                        if (e.key === 'ArrowDown') {
                                            e.preventDefault();
                                            setNumericCap(cap - 1);
                                        }
                                    }}
                                    aria-label="Comments per PR"
                                    className={`w-16 h-9 rounded-md border px-2 text-center text-base font-semibold tabular-nums transition-colors focus:outline-none focus:border-blue-300 focus:ring-2 focus:ring-blue-400/50 disabled:cursor-not-allowed ${
                                        cap !== null
                                            ? 'border-blue-400/60 bg-blue-500/20 text-blue-100'
                                            : 'border-slate-700 bg-transparent text-slate-400'
                                    }`}
                                />
                                <button
                                    type="button"
                                    disabled={!controlsActive || cap === null}
                                    onClick={() => setNumericCap((cap ?? lastCap) + 1)}
                                    aria-label="Increase comments per PR"
                                    className={`w-9 h-9 rounded-md border text-base transition-colors disabled:opacity-40 disabled:cursor-not-allowed ${
                                        cap !== null
                                            ? 'border-blue-400/40 bg-blue-500/10 text-blue-100 hover:bg-blue-500/20'
                                            : 'border-slate-700 bg-transparent text-slate-400'
                                    }`}
                                >
                                    +
                                </button>
                                <span
                                    className={`ml-1 text-sm ${
                                        cap !== null ? 'text-white font-medium' : 'text-slate-400'
                                    }`}
                                >
                                    comments per PR
                                </span>
                            </div>
                            <span className="text-sm text-slate-400">or</span>
                            <button
                                type="button"
                                disabled={!controlsActive}
                                onClick={toggleNoLimit}
                                aria-pressed={cap === null}
                                className={`inline-flex h-9 shrink-0 items-center justify-center rounded-md border px-4 text-sm font-medium transition-colors ${CHIP_FOCUS_CLASS} ${
                                    cap === null ? CHIP_ACTIVE_BLUE : CHIP_INACTIVE
                                } ${!controlsActive ? 'cursor-not-allowed' : 'cursor-pointer'}`}
                            >
                                No limit
                            </button>
                        </div>
                    </div>
                        </>
                    )}
                </div>
            </Card>

            {enabled && (
            <Card>
                <div className="flex flex-col md:flex-row md:items-start md:justify-between gap-3 md:gap-6 pb-4 mb-4 border-b border-slate-700/60">
                    <div className="min-w-0 flex-1">
                        <h3 className="text-base font-semibold text-slate-100">Category priority</h3>
                        <p className="text-sm text-slate-300 mt-0.5">
                            Higher rows post first. Drag or use arrows to reorder.
                        </p>
                        <p className="text-sm text-slate-300 mt-0.5">
                            {showAdvanced
                                ? 'Only selected confidence and severity levels post on code lines. Unselected ones stay saved in LiveReview unless a lower row selects them.'
                                : 'Only selected severities post on code lines. Unselected ones stay saved in LiveReview unless a lower row selects them.'}
                        </p>
                    </div>
                    <div className="flex flex-wrap items-center gap-3 shrink-0">
                        <div
                            className="inline-flex items-center gap-1 bg-slate-900/60 border border-slate-700/60 rounded-lg p-1"
                            role="group"
                            aria-label="Category priority mode"
                        >
                            <button
                                type="button"
                                disabled={!controlsActive}
                                aria-pressed={!showAdvanced}
                                onClick={() => setShowAdvanced(false)}
                                className={`inline-flex items-center gap-1.5 px-3 py-1.5 rounded-md text-sm font-medium transition-colors ${CHIP_FOCUS_CLASS} ${
                                    !showAdvanced
                                        ? 'bg-blue-600 text-white shadow-sm'
                                        : 'text-slate-400 hover:text-white'
                                } ${!controlsActive ? 'cursor-not-allowed' : 'cursor-pointer'}`}
                            >
                                <span>Simple</span>
                                <Tooltip content="Choose Category and Severity per row." position="auto">
                                    <span
                                        role="img"
                                        aria-label="Choose Category and Severity per row"
                                        className={`inline-flex h-4 w-4 items-center justify-center rounded-full border text-[10px] font-semibold ${
                                            !showAdvanced
                                                ? 'border-white/40 text-white/90 bg-white/10'
                                                : 'border-slate-600 text-slate-400 bg-slate-800/80'
                                        }`}
                                    >
                                        i
                                    </span>
                                </Tooltip>
                            </button>

                            <button
                                type="button"
                                disabled={!controlsActive}
                                aria-pressed={showAdvanced}
                                onClick={() => setShowAdvanced(true)}
                                className={`inline-flex items-center gap-1.5 px-3 py-1.5 rounded-md text-sm font-medium transition-colors ${CHIP_FOCUS_CLASS} ${
                                    showAdvanced
                                        ? 'bg-blue-600 text-white shadow-sm'
                                        : 'text-slate-400 hover:text-white'
                                } ${!controlsActive ? 'cursor-not-allowed' : 'cursor-pointer'}`}
                            >
                                <span>Advanced</span>
                                <Tooltip content="Also show the Confidence column to choose Low, Medium, or High per row." position="auto">
                                    <span
                                        role="img"
                                        aria-label="Also show the Confidence column"
                                        className={`inline-flex h-4 w-4 items-center justify-center rounded-full border text-[10px] font-semibold ${
                                            showAdvanced
                                                ? 'border-white/40 text-white/90 bg-white/10'
                                                : 'border-slate-600 text-slate-400 bg-slate-800/80'
                                        }`}
                                    >
                                        i
                                    </span>
                                </Tooltip>
                            </button>
                        </div>
                        <Button
                            variant="primary"
                            size="sm"
                            icon={<Icons.Add />}
                            onClick={addRule}
                            disabled={!controlsActive}
                        >
                            Add rule
                        </Button>
                    </div>
                </div>
                <div
                    className={`hidden lg:grid ${
                        showAdvanced
                            ? 'lg:grid-cols-[minmax(0,1fr)_14.5rem_16.5rem_2.25rem]'
                            : 'lg:grid-cols-[minmax(0,1fr)_16.5rem_2.25rem]'
                    } lg:items-center lg:gap-4 px-3 py-2.5 rounded-t-md bg-slate-900/60 border-b border-slate-600 text-sm font-semibold text-slate-100`}
                >
                    <span>Category</span>
                    {showAdvanced && (
                        <div className="inline-flex items-center gap-1.5">
                            <span>Confidence</span>
                            <InfoHint text={'How sure the finding is real.\n\n• High: unambiguous rule\n• Medium: plausible issue\n• Low: heuristic or generic check\n\nSelect any combination of confidence levels for each row.'} />
                        </div>
                    )}
                    <div className="inline-flex items-center gap-1.5">
                        <span>Severity</span>
                        <InfoHint text={'How bad the impact is if the issue happens.\n\n• Critical: data loss, corruption, auth bypass, secrets, or wrong UI/billing info\n• Warning: real bug or risk, contained\n• Info: style notes or rare line guidance\n\nSelect any combination of severities for each row.'} />
                    </div>
                    <span className="sr-only">Actions</span>
                </div>
                <div className="divide-y divide-slate-700" aria-disabled={!enabled}>
                    {rules.map((rule, idx) => {
                        const shadowedIdx = findShadowedBy(rules, idx, showAdvanced);
                        const isDragging = dragIdx === idx;
                        const showDropAbove = dropIdx === idx && dragIdx !== null && dragIdx > idx;
                        const showDropBelow = dropIdx === idx && dragIdx !== null && dragIdx < idx;
                        return (
                            <div
                                key={rule.ruleId}
                                ref={(el) => {
                                    if (el) rowRefs.current.set(rule.ruleId, el);
                                    else rowRefs.current.delete(rule.ruleId);
                                }}
                                onDragOver={(e) => {
                                    if (!controlsActive || dragIdx === null) return;
                                    e.preventDefault();
                                    e.dataTransfer.dropEffect = 'move';
                                    if (dropIdx !== idx) setDropIdx(idx);
                                }}
                                onDrop={(e) => {
                                    e.preventDefault();
                                    if (controlsActive && dragIdx !== null) moveRule(dragIdx, idx);
                                    setDragIdx(null);
                                    setDropIdx(null);
                                }}
                                className={`relative px-3 py-3.5 flex flex-col gap-3 lg:grid ${
                                    showAdvanced
                                        ? 'lg:grid-cols-[minmax(0,1fr)_14.5rem_16.5rem_2.25rem]'
                                        : 'lg:grid-cols-[minmax(0,1fr)_16.5rem_2.25rem]'
                                } lg:items-center lg:gap-4 hover:bg-slate-700/25 transition-colors ${
                                    isDragging ? 'opacity-40' : ''
                                }`}
                            >
                                {showDropAbove && (
                                    <div
                                        aria-hidden="true"
                                        className="pointer-events-none absolute inset-x-0 top-0 h-0.5 bg-blue-400"
                                    />
                                )}
                                {showDropBelow && (
                                    <div
                                        aria-hidden="true"
                                        className="pointer-events-none absolute inset-x-0 bottom-0 h-0.5 bg-blue-400"
                                    />
                                )}

                                <div className="flex items-start gap-2.5 min-w-0">
                                    <Tooltip content="Drag to reorder" position="auto">
                                        <div
                                            draggable={controlsActive}
                                            onDragStart={(e) => {
                                                if (!controlsActive) return;
                                                setDragIdx(idx);
                                                e.dataTransfer.effectAllowed = 'move';
                                                e.dataTransfer.setData('text/plain', String(idx));
                                                const rowEl = rowRefs.current.get(rule.ruleId);
                                                if (rowEl && e.dataTransfer.setDragImage) {
                                                    e.dataTransfer.setDragImage(rowEl, 24, 24);
                                                }
                                            }}
                                            onDragEnd={() => {
                                                setDragIdx(null);
                                                setDropIdx(null);
                                            }}
                                            aria-hidden="true"
                                            className={`mt-1.5 p-1 rounded ${
                                                controlsActive
                                                    ? 'cursor-grab active:cursor-grabbing hover:bg-slate-700/70'
                                                    : 'cursor-not-allowed'
                                            }`}
                                        >
                                            <DragGripIcon />
                                        </div>
                                    </Tooltip>
                                    <div className="flex flex-col shrink-0">
                                        <button
                                            type="button"
                                            disabled={!controlsActive || idx === 0}
                                            onClick={() => moveRule(idx, idx - 1)}
                                            aria-label={`Move P${idx + 1} ${rule.category} up`}
                                            className="text-xs leading-none px-1.5 py-0.5 text-slate-300 hover:text-white disabled:opacity-30 disabled:cursor-not-allowed"
                                        >
                                            ▲
                                        </button>
                                        <button
                                            type="button"
                                            disabled={!controlsActive || idx === rules.length - 1}
                                            onClick={() => moveRule(idx, idx + 1)}
                                            aria-label={`Move P${idx + 1} ${rule.category} down`}
                                            className="text-xs leading-none px-1.5 py-0.5 text-slate-300 hover:text-white disabled:opacity-30 disabled:cursor-not-allowed"
                                        >
                                            ▼
                                        </button>
                                    </div>
                                    <span className="mt-1 w-8 text-xs font-semibold tabular-nums text-slate-300 shrink-0">
                                        P{idx + 1}
                                    </span>
                                    <div className="min-w-0 flex-1">
                                        <div className="flex items-center gap-1.5 min-w-0">
                                            <Tooltip content="Click to change category" position="auto">
                                                <button
                                                    type="button"
                                                    disabled={!controlsActive}
                                                    aria-expanded={
                                                        editingRuleId === rule.ruleId && controlsActive
                                                    }
                                                    onClick={() =>
                                                        setEditingRuleId((curr) =>
                                                            curr === rule.ruleId ? null : rule.ruleId
                                                        )
                                                    }
                                                    className={`text-sm font-medium truncate text-left focus:outline-none focus-visible:ring-2 focus-visible:ring-blue-400/60 rounded ${
                                                        editingRuleId === rule.ruleId && controlsActive
                                                            ? 'text-blue-200 underline decoration-blue-400 underline-offset-4 cursor-pointer'
                                                            : controlsActive
                                                            ? 'text-white hover:text-blue-200 hover:underline decoration-slate-500 underline-offset-4 cursor-pointer'
                                                            : 'text-white cursor-not-allowed'
                                                    }`}
                                                >
                                                    {rule.category}
                                                </button>
                                            </Tooltip>
                                            <span className="shrink-0 inline-flex">
                                                <InfoHint text={categoryDetailsHint(rule.category)} />
                                            </span>
                                        </div>
                                        {shadowedIdx !== null && (
                                            <p
                                                className="text-xs text-amber-300 mt-1"
                                                role="status"
                                            >
                                                Already covered by P{shadowedIdx + 1}
                                            </p>
                                        )}
                                    </div>
                                </div>

                                {showAdvanced && (
                                <div className="flex flex-col gap-1.5">
                                    <span className="text-xs font-semibold text-slate-300 lg:hidden">
                                        Confidence
                                    </span>
                                    <div
                                        className="grid grid-cols-3 gap-1.5 w-full"
                                        role="group"
                                        aria-label={`P${idx + 1} ${rule.category} confidences`}
                                    >
                                        {CONF_OPTIONS.map((opt) => {
                                            const selected = rule.confidences.includes(opt.id);
                                            const tipText = selected
                                                ? `Click to remove ${opt.label}`
                                                : `Click to include ${opt.label}`;
                                            return (
                                                <Tooltip key={opt.id} content={tipText} position="auto">
                                                    <button
                                                        type="button"
                                                        disabled={!controlsActive}
                                                        onClick={() =>
                                                            toggleRuleConfidence(rule.ruleId, opt.id)
                                                        }
                                                        aria-pressed={selected}
                                                        aria-label={`P${idx + 1} ${rule.category} confidence: ${opt.label}`}
                                                        className={`inline-flex w-full min-h-[2.125rem] items-center justify-center rounded-md border px-2 text-xs font-medium whitespace-nowrap transition-colors ${CHIP_FOCUS_CLASS} ${
                                                            selected
                                                                ? CONF_CHIP_ACTIVE[opt.id]
                                                                : CHIP_INACTIVE
                                                        } ${!controlsActive ? 'cursor-not-allowed' : 'cursor-pointer'}`}
                                                    >
                                                        {opt.label}
                                                    </button>
                                                </Tooltip>
                                            );
                                        })}
                                    </div>
                                </div>
                                )}

                                <div className="flex flex-col gap-1.5">
                                    <span className="text-xs font-semibold text-slate-300 lg:hidden">
                                        Severity
                                    </span>
                                    <div
                                        className="grid grid-cols-3 gap-1.5 w-full"
                                        role="group"
                                        aria-label={`P${idx + 1} ${rule.category} severities`}
                                    >
                                        {SEV_OPTIONS.map((opt) => {
                                            const selected = rule.severities.includes(opt.id);
                                            const tipText = selected
                                                ? `Click to remove ${opt.label}`
                                                : `Click to include ${opt.label}`;
                                            return (
                                                <Tooltip key={opt.id} content={tipText} position="auto">
                                                    <button
                                                        type="button"
                                                        disabled={!controlsActive}
                                                        onClick={() =>
                                                            toggleRuleSeverity(rule.ruleId, opt.id)
                                                        }
                                                        aria-pressed={selected}
                                                        aria-label={`P${idx + 1} ${rule.category} severity: ${opt.label}`}
                                                        className={`inline-flex w-full min-h-[2.125rem] items-center justify-center rounded-md border px-2 text-xs font-medium whitespace-nowrap transition-colors ${CHIP_FOCUS_CLASS} ${
                                                            selected
                                                                ? SEV_CHIP_ACTIVE[opt.id]
                                                                : CHIP_INACTIVE
                                                        } ${!controlsActive ? 'cursor-not-allowed' : 'cursor-pointer'}`}
                                                    >
                                                        {opt.label}
                                                    </button>
                                                </Tooltip>
                                            );
                                        })}
                                    </div>
                                </div>

                                <div className="flex items-center justify-end shrink-0">
                                    <Tooltip
                                        content={
                                            rules.length <= 1
                                                ? 'Keep at least one rule'
                                                : 'Remove rule'
                                        }
                                        position="auto"
                                    >
                                        <button
                                            type="button"
                                            disabled={!controlsActive || rules.length <= 1}
                                            onClick={() => removeRule(idx)}
                                            aria-label={`Remove P${idx + 1} ${rule.category}`}
                                            className={`inline-flex h-8 w-8 items-center justify-center rounded-md text-slate-300 transition-colors ${CHIP_FOCUS_CLASS} ${
                                                controlsActive && rules.length > 1
                                                    ? 'hover:bg-red-500/20 hover:text-red-200 cursor-pointer'
                                                    : 'opacity-35 cursor-not-allowed'
                                            }`}
                                        >
                                            <RemoveIcon />
                                        </button>
                                    </Tooltip>
                                </div>

                                {editingRuleId === rule.ruleId && controlsActive && (
                                    <div
                                        className="lg:col-span-full pt-3 border-t border-slate-700/60 space-y-2.5"
                                        role="group"
                                        aria-label={`Pick category for P${idx + 1}`}
                                        onKeyDown={(e) => {
                                            if (e.key === 'Escape') setEditingRuleId(null);
                                        }}
                                    >
                                        <div className="flex items-center justify-between gap-2">
                                            <span className="text-xs font-medium text-slate-300">
                                                Choose a category for P{idx + 1}
                                            </span>
                                            <button
                                                type="button"
                                                onClick={() => setEditingRuleId(null)}
                                                className={`px-2 py-1 text-xs font-medium text-slate-300 hover:text-white rounded cursor-pointer ${CHIP_FOCUS_CLASS}`}
                                            >
                                                Close
                                            </button>
                                        </div>
                                        <div className="grid grid-cols-2 sm:grid-cols-3 lg:grid-cols-5 gap-2">
                                            {CATEGORY_NAMES.map((name) => {
                                                const selected = rule.category === name;
                                                const coveredBy = findShadowedForCandidate(
                                                    rules,
                                                    idx,
                                                    name,
                                                    rule.severities,
                                                    rule.confidences,
                                                    showAdvanced
                                                );
                                                const hint =
                                                    coveredBy !== null
                                                        ? `Already covered by P${coveredBy + 1} at this level`
                                                        : categoryDetailsHint(name);
                                                return (
                                                    <Tooltip
                                                        key={name}
                                                        content={
                                                            <div className="whitespace-pre-line text-left">
                                                                {hint}
                                                            </div>
                                                        }
                                                        position="auto"
                                                    >
                                                        <button
                                                            type="button"
                                                            onClick={() => {
                                                                updateRule(rule.ruleId, {
                                                                    category: name,
                                                                });
                                                                setEditingRuleId(null);
                                                            }}
                                                            aria-pressed={selected}
                                                            className={`inline-flex w-full min-h-[2.25rem] items-center justify-between gap-2 rounded-md border px-3 text-xs font-medium transition-colors cursor-pointer ${CHIP_FOCUS_CLASS} ${
                                                                selected
                                                                    ? CHIP_ACTIVE_BLUE
                                                                    : coveredBy !== null
                                                                    ? 'border-slate-700/70 bg-slate-900/40 text-slate-400 hover:border-slate-500 hover:text-slate-200'
                                                                    : CHIP_INACTIVE
                                                            }`}
                                                        >
                                                            <span className="truncate">{name}</span>
                                                            {coveredBy !== null && (
                                                                <span className="text-amber-300 tabular-nums shrink-0">
                                                                    P{coveredBy + 1}
                                                                </span>
                                                            )}
                                                        </button>
                                                    </Tooltip>
                                                );
                                            })}
                                        </div>
                                    </div>
                                )}
                            </div>
                        );
                    })}
                </div>

                {lastUndo && (
                    <div
                        className="pt-4 mt-1 border-t border-slate-700 flex items-center justify-end gap-3 text-sm text-slate-200"
                        role="status"
                    >
                        <span>{lastUndo.label}</span>
                        <button
                            type="button"
                            onClick={handleUndo}
                            className="font-semibold text-blue-300 hover:text-blue-200 underline underline-offset-4 focus:outline-none focus-visible:ring-2 focus-visible:ring-blue-400/60 rounded"
                        >
                            Undo
                        </button>
                    </div>
                )}
            </Card>
            )}
        </div>
    );
};

export default PRCommentsTab;
