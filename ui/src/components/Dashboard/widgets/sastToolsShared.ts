import { SastToolSummaryRow, SastToolUsageRow } from '../../../api/dashboard';

export type MergedSastToolRow = {
    key: string;
    name: string;
    category?: string;
    multiplier: number;
    enabled: boolean;
    runs: number;
    findings: number;
    credits: number;
};

export const SAST_FINDINGS_COLOR = '#3B82F6';
export const SAST_CREDITS_COLOR = '#7C3AED';

export function mergeSastToolRows(
    configured: SastToolSummaryRow[],
    usage: SastToolUsageRow[]
): MergedSastToolRow[] {
    const safeUsage = Array.isArray(usage) ? usage : [];
    const safeConfigured = Array.isArray(configured) ? configured : [];
    const usageByTool = new Map<string, SastToolUsageRow>();
    for (const u of safeUsage) {
        if (!u?.tool) continue;
        usageByTool.set(u.tool.toLowerCase(), u);
    }
    const seen = new Set<string>();
    const rows: MergedSastToolRow[] = [];

    for (const tool of safeConfigured) {
        if (!tool?.name) continue;
        const key = tool.name.toLowerCase();
        const stats = usageByTool.get(key);
        if (!tool.enabled && !stats) continue;
        seen.add(key);
        rows.push({
            key,
            name: tool.name,
            category: tool.category || tool.use_case || stats?.category,
            multiplier: Number(tool.multiplier) || 0,
            enabled: Boolean(tool.enabled),
            runs: Number(stats?.runs) || 0,
            findings: Number(stats?.findings) || 0,
            credits: Number(stats?.credits) || 0,
        });
    }

    for (const stats of safeUsage) {
        if (!stats?.tool) continue;
        const key = stats.tool.toLowerCase();
        if (seen.has(key)) continue;
        rows.push({
            key,
            name: stats.tool,
            category: stats.category,
            multiplier: 0,
            enabled: false,
            runs: Number(stats.runs) || 0,
            findings: Number(stats.findings) || 0,
            credits: Number(stats.credits) || 0,
        });
    }

    return rows;
}

export function escapeTooltipHtml(value: string): string {
    return value
        .replace(/&/g, '&amp;')
        .replace(/</g, '&lt;')
        .replace(/>/g, '&gt;')
        .replace(/"/g, '&quot;')
        .replace(/'/g, '&#39;');
}

export function quotaBarColor(pct: number, fallbackClass: string): string {
    if (pct >= 100) return 'bg-red-500';
    if (pct >= 90) return 'bg-amber-500';
    return fallbackClass;
}

export function quotaStatusLabel(pct: number): string | null {
    if (pct >= 100) return 'Limit reached';
    if (pct >= 90) return 'Near limit';
    return null;
}
