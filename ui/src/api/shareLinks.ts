import apiClient from './apiClient';

export interface ShareLink {
  id: number;
  review_id: number;
  created_by_user_id: number;
  created_by_name: string;
  created_at: string;
  expires_at: string | null;
  last_viewed_at: string | null;
  view_count: number;
  /** Absent for links made before URLs were kept, and for API-key callers. */
  token?: string;
  can_revoke: boolean;
}

export interface ShareSettings {
  enabled: boolean;
  default_expiry_days: number | null;
}

export const listReviewShareLinks = (reviewId: number) =>
  apiClient.get<{ links: ShareLink[]; settings: ShareSettings }>(`/api/v1/reviews/${reviewId}/share-links`);

// expiresInDays: undefined = organization default, 0 = never.
export const createShareLink = (reviewId: number, expiresInDays?: number) =>
  apiClient.post<{ link: ShareLink; token: string; diff_available: boolean }>(
    `/api/v1/reviews/${reviewId}/share-links`,
    { expires_in_days: expiresInDays },
  );

export const revokeShareLink = (reviewId: number, linkId: number) =>
  apiClient.delete(`/api/v1/reviews/${reviewId}/share-links/${linkId}`);

export const listOrgShareLinks = (orgId: number) =>
  apiClient.get<{ links: ShareLink[] }>(`/api/v1/orgs/${orgId}/share-links`);

export const getShareSettings = (orgId: number) =>
  apiClient.get<{ settings: ShareSettings }>(`/api/v1/orgs/${orgId}/share-settings`);

export const putShareSettings = (orgId: number, settings: ShareSettings) =>
  apiClient.put<{ settings: ShareSettings }>(`/api/v1/orgs/${orgId}/share-settings`, settings);

export const getSharedLink = () =>
  apiClient.get<{ review_id: number; expires_at: string | null }>('/api/v1/shared/link');

export const shareUrl = (token: string) => `${window.location.origin}${window.location.pathname}#/share/${token}`;

/** The link for people who must sign in: the ordinary review page. */
export const orgReviewUrl = (orgId: number, reviewId: number) =>
  `${window.location.origin}${window.location.pathname}#/reviews/${reviewId}?org=${orgId}`;
