import apiClient from './apiClient';

export type PRCommentWithholdSource = 'sast' | 'both' | 'ai';
export type PRCommentPolicyMode = 'simple' | 'advanced';
export type PRCommentSeverity = 'info' | 'warning' | 'critical';
export type PRCommentConfidence = 'low' | 'medium' | 'high';

export interface PRCommentPriorityRule {
  rule_id: string;
  category: string;
  severities: PRCommentSeverity[];
  confidences?: PRCommentConfidence[];
}

export interface PRCommentPolicy {
  enabled: boolean;
  source: PRCommentWithholdSource;
  cap: number | null;
  mode: PRCommentPolicyMode;
  rules: PRCommentPriorityRule[];
}

export const getPRCommentsPolicy = (orgId: number): Promise<PRCommentPolicy> =>
  apiClient.get<PRCommentPolicy>(`/api/v1/orgs/${orgId}/pr-comments-policy`);

export const putPRCommentsPolicy = (
  orgId: number,
  policy: PRCommentPolicy
): Promise<PRCommentPolicy> =>
  apiClient.put<PRCommentPolicy>(`/api/v1/orgs/${orgId}/pr-comments-policy`, policy);
