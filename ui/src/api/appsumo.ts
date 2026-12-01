// AppSumo licensing (Cloud only). The redemption token comes from the OAuth callback redirect
// (/#/appsumo/redeem?token=...) and is sent in request bodies only, never in a URL path.
import { useQuery } from '@tanstack/react-query';
import apiClient from './apiClient';

export const APPSUMO_TOKEN_STORAGE_KEY = 'appsumoRedemptionToken';
export const APPSUMO_LICENSE_QUERY_KEY = ['appsumo-license'] as const;

export type AppSumoClaimableOrg = {
  id: number;
  name: string;
  role: string;
  current_plan_code: string;
  has_appsumo_license: boolean;
};

export type AppSumoRedemptionInfo = {
  tier: number;
  plan_code: string;
  monthly_loc_limit: number;
  managed_loc_allowance: number;
  orgs: AppSumoClaimableOrg[];
  // True only in the browser that came through AppSumo's sign-in redirect for this token.
  same_browser: boolean;
};

export type AppSumoClaimResult = {
  plan_code: string;
  tier: number;
  monthly_loc_limit: number;
  managed_loc_allowance: number;
  cancelled_unpaid_checkouts: number;
};

export type AppSumoOrgLicense = {
  linked: boolean;
  tier: number;
  plan_code: string;
  status: string;
  change_plan_url: string;
  managed_allowance_granted: boolean;
  appsumo_managed_loc_allowance: number;
  appsumo_managed_loc_remaining: number;
};

export const lookupAppSumoRedemption = (token: string) =>
  apiClient.post<AppSumoRedemptionInfo>('/appsumo/redemptions/lookup', { token });

// The org is taken from the X-Org-Context header, so switch to the chosen org before calling this.
export const claimAppSumoLicense = (token: string) =>
  apiClient.post<AppSumoClaimResult>('/appsumo/redemptions/claim', { token });

export const getAppSumoOrgLicense = () => apiClient.get<AppSumoOrgLicense>('/appsumo/license');

export function useAppSumoOrgLicenseQuery(enabled: boolean, orgId?: number | null) {
  return useQuery<AppSumoOrgLicense>({
    queryKey: [...APPSUMO_LICENSE_QUERY_KEY, orgId ?? null],
    queryFn: getAppSumoOrgLicense,
    enabled,
    staleTime: 60_000,
  });
}

export const isAppSumoPlanCode = (code?: string | null): boolean =>
  /^appsumo_t\d+$/.test(String(code || '').trim().toLowerCase());

export const appSumoTierLabel = (code?: string | null): string => {
  const m = /^appsumo_t(\d+)$/.exec(String(code || '').trim().toLowerCase());
  return m ? `AppSumo Tier ${m[1]}` : '';
};

export const formatLOC = (loc: number): string =>
  loc >= 1000 ? `${Math.round(loc / 1000)}K` : String(loc);

// Error codes returned by the callback redirect (?error=...) and the API (error field).
export const appSumoErrorMessage = (code: string, fallback?: string): string => {
  switch (code) {
    case 'not_configured':
      return 'AppSumo licensing is not set up yet. Please try again shortly or contact support.';
    case 'license_deactivated':
      return 'This AppSumo license has been deactivated (for example refunded), so it cannot be redeemed.';
    case 'tier_unknown':
      return 'AppSumo has not finished activating this license yet. Wait a minute, then click Redeem on AppSumo again.';
    case 'token_used':
    case 'token_expired':
    case 'token_invalid':
      return 'This redemption link has expired or was already used. Click Redeem on AppSumo again to get a new one.';
    case 'busy':
      return 'Too many redemptions are being processed right now. Please try again in a minute.';
    case 'already_linked':
      return 'This AppSumo license is already linked to an organization.';
    default:
      return fallback || 'Something went wrong while redeeming your AppSumo license. Please try again from AppSumo.';
  }
};
