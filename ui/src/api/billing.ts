// Shared billing/quota query hooks. Several independent components (Navbar, Dashboard,
// NewReview, TeamCheckout, SubscriptionTab) each need billing/quota data and previously fetched
// it themselves on mount - on a single page load that meant the same endpoint firing 2-3x with
// no caching. These hooks route every consumer through react-query's shared cache instead, so
// they coalesce into one request/result. Each hook stays generic over its response type so
// existing call sites can keep their own locally-defined response shape.
// See docs/perf-improvement.md ("Fix 2").
import { useQuery, UseQueryOptions } from '@tanstack/react-query';
import apiClient from './apiClient';
import { appSumoTierLabel, isAppSumoPlanCode } from './appsumo';

const PLAN_LABELS: Record<string, { full: string; compact: string }> = {
    free_30k: { full: 'Free (30k LOC)', compact: 'Free 30k' },
    free: { full: 'Free (30k LOC)', compact: 'Free 30k' },
    team_32usd: { full: 'Team (100k LOC)', compact: 'Team 100k' },
    team: { full: 'Team (100k LOC)', compact: 'Team 100k' },
    loc_200k: { full: 'Team (200k LOC)', compact: 'Team 200k' },
    loc_400k: { full: 'Team (400k LOC)', compact: 'Team 400k' },
    loc_800k: { full: 'Team (800k LOC)', compact: 'Team 800k' },
    loc_1600k: { full: 'Team (1.6M LOC)', compact: 'Team 1.6M' },
    loc_3200k: { full: 'Team (3.2M LOC)', compact: 'Team 3.2M' },
};

export function getPlanLabel(planCode?: string | null, opts?: { compact?: boolean }): string {
    const raw = String(planCode || '').trim();
    if (!raw) return 'Plan';
    const normalized = raw.toLowerCase();
    const mapped = PLAN_LABELS[normalized];
    if (mapped) return opts?.compact ? mapped.compact : mapped.full;
    if (isAppSumoPlanCode(normalized)) return appSumoTierLabel(normalized);
    return raw.replace(/[_-]+/g, ' ').replace(/\b\w/g, (c) => c.toUpperCase());
}

export function getPlanDisplayName(plan?: string | null): string {
    const raw = String(plan || '').trim();
    if (!raw) return '';
    const normalized = raw.toLowerCase();
    if (isAppSumoPlanCode(normalized)) return appSumoTierLabel(normalized);
    if (normalized === 'team_32usd') return 'Team 32 USD (100k LOC)';
    if (normalized === 'loc_200k') return 'Team 64 USD (200k LOC)';
    if (normalized === 'loc_400k') return 'Team 128 USD (400k LOC)';
    if (normalized === 'loc_800k') return 'Team 256 USD (800k LOC)';
    if (normalized === 'loc_1600k') return 'Team 512 USD (1.6M LOC)';
    if (normalized === 'loc_3200k') return 'Team 1024 USD (3.2M LOC)';
    if (normalized === 'team' || normalized.includes('team')) return 'Team Plan';
    if (normalized === 'free_30k' || normalized === 'free') return 'Free 30k BYOK';
    return raw;
}

type QueryOpts<T> = Omit<UseQueryOptions<T>, 'queryKey' | 'queryFn'>;

export const BILLING_STATUS_QUERY_KEY = ['billing-status'] as const;
export const QUOTA_STATUS_QUERY_KEY = ['quota-status'] as const;
export const BILLING_UPGRADE_STATUS_QUERY_KEY = ['billing-upgrade-request-status'] as const;
export const BILLING_USAGE_ME_QUERY_KEY = ['billing-usage-me'] as const;

export function useBillingStatusQuery<T = unknown>(options?: QueryOpts<T>) {
    return useQuery<T>({
        queryKey: BILLING_STATUS_QUERY_KEY,
        queryFn: () => apiClient.get<T>('/billing/status'),
        ...options,
    });
}

export function useQuotaStatusQuery<T = unknown>(options?: QueryOpts<T>) {
    return useQuery<T>({
        queryKey: QUOTA_STATUS_QUERY_KEY,
        queryFn: () => apiClient.get<T>('/quota/status'),
        ...options,
    });
}

export function useBillingUpgradeStatusQuery<T = unknown>(options?: QueryOpts<T>) {
    return useQuery<T>({
        queryKey: BILLING_UPGRADE_STATUS_QUERY_KEY,
        queryFn: () => apiClient.get<T>('/billing/upgrade/request-status'),
        ...options,
    });
}

export function useBillingUsageMeQuery<T = unknown>(options?: QueryOpts<T>) {
    return useQuery<T>({
        queryKey: BILLING_USAGE_ME_QUERY_KEY,
        queryFn: () => apiClient.get<T>('/billing/usage/me'),
        ...options,
    });
}

export function useBillingUsageMembersQuery<T = unknown>(limit = 3, offset = 0, options?: QueryOpts<T>) {
    return useQuery<T>({
        queryKey: ['billing-usage-members', limit, offset],
        queryFn: () => apiClient.get<T>(`/billing/usage/members?limit=${limit}&offset=${offset}`),
        ...options,
    });
}
