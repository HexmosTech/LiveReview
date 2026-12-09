import apiClient, { authFetch } from './apiClient';

// Mirrors internal/securitystandards and internal/api/security_standards_handlers.go.

export interface SecurityStandard {
  id: number;
  slug: string;
  name: string;
  version: string;
  coverage: 'full' | 'partial';
}

export interface EffectiveStandard {
  standard: SecurityStandard;
  enabled: boolean;
  /** Which layer decided this: a repo override, the org toggle, the instance default, or nothing (off). */
  source: 'repo' | 'org' | 'instance' | 'none';
}

export interface SecurityStandardsView {
  org: EffectiveStandard[];
  repository?: EffectiveStandard[];
}

export type RepoMode = 'inherit' | 'enabled' | 'disabled';

export const getSecurityStandards = (repositoryId?: number): Promise<SecurityStandardsView> =>
  apiClient.get<SecurityStandardsView>(
    `/api/v1/security-standards${repositoryId ? `?repository_id=${repositoryId}` : ''}`
  );

export const putOrgSecurityStandards = (
  standards: { standard_id: number; enabled: boolean }[]
): Promise<SecurityStandardsView> => apiClient.put<SecurityStandardsView>('/api/v1/security-standards/org', { standards });

export const putRepoSecurityStandards = (
  repositoryId: number,
  standards: { standard_id: number; mode: RepoMode }[]
): Promise<SecurityStandardsView> =>
  apiClient.put<SecurityStandardsView>(`/api/v1/security-standards/repositories/${repositoryId}`, { standards });

export const getInstanceSecurityStandardsDefault = (): Promise<{ enabled_slugs: string[] }> =>
  apiClient.get<{ enabled_slugs: string[] }>('/api/v1/admin/settings/security-standards');

export const putInstanceSecurityStandardsDefault = (enabledSlugs: string[]): Promise<{ enabled_slugs: string[] }> =>
  apiClient.put<{ enabled_slugs: string[] }>('/api/v1/admin/settings/security-standards', { enabled_slugs: enabledSlugs });

// ---- per-review report + certificates -------------------------------------

export interface StandardSummary extends SecurityStandard {
  violations: number;
}

export interface Violation {
  standard_slug: string;
  control_ref: string;
  control_title: string;
  cwe: number;
  basis: 'official' | 'derived';
  source_url: string;
  file_path: string;
  line: number;
  severity: string;
}

export interface ReviewSecurityReport {
  review_id: number;
  repository: string;
  /** LiveReview repository record, when resolvable; used to link to its settings. */
  repository_id?: number;
  commit_hash: string;
  status: string;
  checked_at: string;
  sources: string[];
  result: 'NO_VIOLATIONS_DETECTED' | 'VIOLATIONS_DETECTED' | 'NOT_CHECKED';
  standards: StandardSummary[];
  violations: Violation[];
  unmapped_weaknesses: { cwe: number; file_path: string; line: number; severity: string }[];
}

export interface CertificateListItem {
  id: string;
  issued_at: string;
  content_hash: string;
  result: string;
}

export const getReviewSecurityReport = (
  reviewId: number
): Promise<{ report: ReviewSecurityReport; certificates: CertificateListItem[] }> =>
  apiClient.get(`/api/v1/security-standards/reviews/${reviewId}`);

export const issueReviewCertificate = (reviewId: number): Promise<{ certificate: { id: string } }> =>
  apiClient.post(`/api/v1/security-standards/reviews/${reviewId}/certificate`, {});

/** Fetches a certificate file through the authenticated client and triggers a browser download. */
export const downloadCertificate = async (id: string, format: 'json' | 'pdf'): Promise<void> => {
  const res = await authFetch(`/api/v1/security-standards/certificates/${id}${format === 'pdf' ? '?format=pdf' : ''}`);
  if (!res.ok) throw new Error('Certificate download failed');
  const blob = await res.blob();
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url;
  a.download = `scan-certificate-${id}.${format}`;
  document.body.appendChild(a);
  a.click();
  a.remove();
  URL.revokeObjectURL(url);
};
