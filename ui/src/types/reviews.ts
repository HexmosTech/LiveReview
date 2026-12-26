// TypeScript interfaces for Reviews API, matching backend Go structs

export interface Review {
  id: number;
  repository: string;
  branch?: string;
  commitHash?: string;
  prMrUrl?: string;
  connectorId?: number;
  status: ReviewStatus;
  triggerType: string;
  userEmail?: string;
  provider?: string;
  mrTitle?: string;
  friendlyName?: string;
  aiSummaryTitle?: string;
  authorName?: string;
  authorUsername?: string;
  createdAt: string;
  startedAt?: string;
  completedAt?: string;
  metadata?: Record<string, any>;
  orgId: number;
}

export type ReviewStatus = 'created' | 'in_progress' | 'completed' | 'failed';

export interface ReviewsListResponse {
  reviews: Review[];
  total: number;
  page: number;
  perPage: number;
  totalPages: number;
  hasNext: boolean;
  hasPrevious: boolean;
}

export interface ReviewEvent {
  id: number;
  reviewId: number;
  orgId: number;
  time: string;
  type: ReviewEventType;
  level?: ReviewEventLevel;
  batchId?: string;
  data: ReviewEventData;
}

export type ReviewEventType = 'status' | 'log' | 'batch' | 'artifact' | 'completion' | 'tool_dispatch' | 'tool_result';
export type ReviewEventLevel = 'info' | 'warn' | 'error' | 'debug';

export interface ReviewEventData {
  // For "status" events
  status?: string;
  startedAt?: string;
  finishedAt?: string;
  durationMs?: number;

  // For "log" events
  message?: string;

  // For "batch" events
  tokenEstimate?: number;
  fileCount?: number;

  // For "artifact" events
  kind?: string;
  sizeBytes?: number;
  previewHead?: string;
  previewTail?: string;
  url?: string;

  // For "completion" events
  resultSummary?: string;
  commentCount?: number;
  errorSummary?: string;
}

export interface ReviewEventsResponse {
  events: ReviewEvent[];
  meta: {
    reviewId: number;
    count: number;
    limit: number;
    since?: string;
    eventType?: string;
  };
}

export interface SeverityCounts {
  high: number;
  medium: number;
  low: number;
}

export interface ToolsConfigSource {
  sources?: string[];
  conflict_winner?: 'repo_ui' | 'lrc_policy' | string;
  repo_updated_at?: string;
  lrc_updated_at?: string;
  lrc_policy_path?: string;
  repo_matched?: boolean;
  repository_id?: number;
}

export interface ToolSummary {
  toolsExecuted: number;
  totalCommentsGenerated: number;
  totalCostUsd?: number;
  toolBreakdown: {
    toolName: string;
    creditsUsed: number;
    commentsGenerated: number;
    status: 'pending' | 'running' | 'clean' | 'completed' | 'failed' | string;
  }[];
}

export interface ReviewSummary {
  reviewId: number;
  currentStatus: string;
  lastActivity: string;
  eventCounts: Record<string, number>;
  batchCount: number;
  severityCounts?: SeverityCounts;
  toolSummary?: ToolSummary;
}

export interface ReviewAccountingOperation {
  operationType: string;
  triggerSource: string;
  operationId: string;
  idempotencyKey: string;
  billableLoc: number;
  accountedAt: string;
  provider?: string;
  model?: string;
  pricingVersion?: string;
  inputTokens?: number;
  outputTokens?: number;
  costUsd?: number;
  metadata?: string;
}

export interface ReviewAccountingStage {
  stage: string;
  provider?: string;
  model?: string;
  pricingVersion?: string;
  inputTokens?: number;
  outputTokens?: number;
  costUsd?: number;
}

export interface ReviewAccounting {
  reviewId: number;
  totalBillableLoc: number;
  accountedOperations: number;
  tokenTrackedOperations: number;
  lastAccountedAt?: string;
  totalInputTokens?: number;
  totalOutputTokens?: number;
  totalCostUsd?: number;
  toolCreditsDeducted?: number;
  helperEnabled?: boolean;
  helperMode?: string;
  stageBreakdown?: ReviewAccountingStage[];
  latestOperation?: ReviewAccountingOperation;
}

export interface ReviewCommit {
  ref: string;
  refType: 'commit' | 'range';
  createdAt: string;
  message?: string;
}

export interface ReviewCommitsResponse {
  reviewId: number;
  commits: ReviewCommit[];
}

export type ReviewsSort = 'review' | 'branch' | 'repository' | 'source' | 'status' | 'author' | 'last_activity';

export interface ReviewsFilters {
  /** Comma-separated for multi-select (backend: multiValueFilterClause). */
  status?: string;
  /** Comma-separated short provider keys (backend: providerFilterClause prefix-matches compound values). */
  provider?: string;
  search?: string;
  sort?: ReviewsSort;
  order?: 'asc' | 'desc';
  page?: number;
  perPage?: number;
  /** Internal pull_requests.id; limits the list to that PR's reviews. */
  pullRequestId?: number;
}

export interface CreateReviewRequest {
  url: string;
}

export interface CreateReviewResponse {
  message: string;
  url: string;
  reviewId: string;
  ai_execution_mode?: string;
  ai_execution_source?: string;
}

// API Error interface
export interface APIError {
  error: string;
  message?: string;
  status?: number;
}

// ===== Diff/findings viewer (GET /api/v1/diff-review/:review_id) =====
// Mirrors internal/api/diff_review.go's GetDiffReviewStatus response shape
// (marshalHunks/filterCommentsForFile), which reuses the same
// {files: [{file_path, hunks, comments}]} contract the git-lrc CLI already
// consumes via internal/reviewmodel.DiffReviewResponse.

export interface DiffReviewHunk {
  old_start_line: number;
  old_line_count: number;
  new_start_line: number;
  new_line_count: number;
  content: string;
  // Client-side only — attached by lib/blastRadius.ts's attachBlastData() by
  // joining against the blast-radius artifact; never part of the
  // GetDiffReviewStatus response itself. Mirrors git-lrc's
  // reviewmodel.DiffReviewHunk.BlastRadius / app.js's hunk.BlastDetail.
  BlastRadius?: number;
  BlastDetail?: BlastRadiusHunkReport;
}

export type DiffReviewCommentSeverity = 'info' | 'warning' | 'critical';

// Field list matches filterCommentsForFile in internal/api/diff_review.go
// exactly — comments are always matched against a hunk's new-side line range
// (lineWithinHunks), so `line` is always a new_start_line-relative number.
export interface DiffReviewComment {
  line: number;
  content: string;
  severity?: DiffReviewCommentSeverity;
  confidence?: string;
  type?: string;
  category?: string;
  subcategory?: string;
  /** MITRE CWE ids the reviewer reported for a security finding. */
  cwe?: number[];
  /** Standard controls those CWEs map to, resolved server-side. */
  security_refs?: SecurityRef[];
  source?: string;
  tool_name?: string;
  tool_category?: string;
  delivery_status?: 'posted' | 'withheld';
}

export interface SecurityRef {
  cwe: number;
  standard_id: number;
  standard_slug: string;
  standard_name: string;
  version: string;
  control_id: number;
  control_ref: string;
  title: string;
  source_url: string;
  /** 'official' = the publisher lists this CWE; 'derived' = LiveReview-authored mapping. */
  basis: 'official' | 'derived';
}

export interface DiffReviewFile {
  file_path: string;
  hunks: DiffReviewHunk[];
  comments: DiffReviewComment[];
  // Client-side only — set by lib/blastRadius.ts's flattenFilesByRisk() when
  // dissolving file boundaries into one globally-ranked single-hunk stream
  // (the "Risk score: whole diff" sort mode). A real file has neither field;
  // a synthetic per-hunk entry has both, disambiguating it from every other
  // synthetic entry sharing the same file_path. Mirrors git-lrc's
  // FileBlock.ID/SourceHunkNumber (blast_radius_sort_state.mjs's
  // flattenFilesByRisk).
  syntheticId?: string;
  sourceHunkNumber?: number;
}

export interface DiffReviewQuizQuestion {
  type: string;
  question: string;
  options: string[];
  correctIndex: number;
  explanation?: string;
}

export interface FilterTreeNode {
  id: number;
  parent_id?: number;
  key: string;
  label: string;
  comments?: number[];
  children?: FilterTreeNode[];
}

export interface DiffReviewStatusResponse {
  status: 'created' | 'in_progress' | 'completed' | 'failed';
  review_id: string;
  message?: string;
  friendly_name?: string;
  summary?: string;
  files?: DiffReviewFile[];
  filter_tree?: FilterTreeNode[];
  excluded_files?: string[];
  ai_summary_title?: string;
  quiz?: DiffReviewQuizQuestion[];
  // Set when the review finished but not everything reached the PR (no permission, a rate limit, a provider
  // error); the findings are always shown here. title/message come from the server. can_install: the user can fix
  // a GitHub permission problem by installing the LiveReview GitHub App.
  comments_not_posted?: { title?: string; message: string; repository?: string; can_install: boolean };
}

// ===== Blast radius artifact (GET /api/v1/diff-review/:review_id/artifacts/blast-radius) =====
// Mirrors git-lrc's blastradius.Report struct (blastradius/blastradius.go) field-for-field
// (Go's default JSON marshaling keeps the exact PascalCase field names, no json tags) — this
// is the report git-lrc's CLI uploads verbatim via PutDiffReviewArtifact, so these types are
// the wire contract, not a LiveReview-side reinterpretation.

export interface BlastRadiusSignal {
  Name: string;
  Detail?: string;
  Points: number;
  Category: 'architecture' | 'graph' | 'duplication' | 'code-metrics' | 'diff-shape' | string;
  // Added client-side by allSignals() (ui/src/lib/blastRadius.ts) when
  // flattening a symbol's own signals into the hunk-level list — never part
  // of the server's JSON.
  _symbolName?: string;
}

export interface BlastRadiusCallerRef {
  QualifiedName: string;
  Depth: number;
  Weight: number;
  Path?: string[];
  PreRename?: boolean;
}

// BlastRadiusCrossRepoImpact is one cross-repo call linking a symbol to a
// route/handler in a related repo, set by the server's cross_repo_link job
// (see docs/multi-repo-blast-radius-plan.md). Mirrors Go's CrossRepoImpact
// (internal/blastradius/types.go) field-for-field.
export interface BlastRadiusCrossRepoImpact {
  /** Engine project id. Older artifacts only have this field. */
  RelatedRepo: string;
  /** LiveReview repository row, used for a friendly name + in-app link. */
  RelatedRepoID?: number;
  RelatedRepoName?: string;
  RelatedRepoWebURL?: string;
  CallSite: string;
  EdgeType: string;
  Confidence?: number;
  /** "exact" or "version-alias" (URI version segment normalized by LiveReview). */
  MatchKind?: string;
}

export interface BlastRadiusCrossRepoHop {
  RelatedRepo: string;
  RelatedRepoID?: number;
  RelatedRepoName?: string;
  RelatedRepoWebURL?: string;
  CallSite: string;
  Handler?: string;
  EdgeType: string;
}

export interface BlastRadiusCrossRepoChain {
  Hops: BlastRadiusCrossRepoHop[];
}

export interface BlastRadiusSymbolContribution {
  QualifiedName: string;
  Name: string;
  Label: string;
  Method: 'calls' | 'text-references' | string;
  Signals: BlastRadiusSignal[];
  BlastRadiusRaw: number;
  ReviewPriorityRaw: number;
  DirectCount: number;
  TransitiveCount: number;
  Callers?: BlastRadiusCallerRef[];
  RenamedFrom?: string;
  ImpactedPackages?: string[];
  MethodBlastRadius?: number;
  IsEntryPoint?: boolean;
  Complexity?: number;
  Cognitive?: number;
  LoopDepth?: number;
  OutDegree?: number;
  TestCount?: number;
  ImpactedRelatedRepos?: BlastRadiusCrossRepoImpact[];
  ImpactedRepoChains?: BlastRadiusCrossRepoChain[];
}

export interface BlastRadiusWeights {
  BlastRadius: number;
  ReviewPriority: number;
}

export interface BlastRadiusHunkReport {
  FilePath: string;
  Header: string;
  NewStart: number;
  NewLines: number;
  Content?: string;
  Signals?: BlastRadiusSignal[];
  BlastRadiusRaw: number;
  BlastRadiusNorm: number;
  MaxBlastRadiusRaw: number;
  MaxBlastRadiusHunkFile?: string;
  MaxBlastRadiusHunkHeader?: string;
  ReviewPriorityRaw: number;
  ReviewPriorityNorm: number;
  MaxReviewPriorityRaw: number;
  MaxReviewPriorityHunkFile?: string;
  MaxReviewPriorityHunkHeader?: string;
  Combined: number;
  HygieneMultiplier: number;
  Weights: BlastRadiusWeights;
  Symbols?: BlastRadiusSymbolContribution[];
  // Roll-up formula the generator used: "sqrt" (git-lrc since 2026-10-01) or
  // "linear" (older artifacts, field absent). Math Mode infers the mode from
  // the recorded raw score when absent.
  SymbolCombine?: 'linear' | 'sqrt' | string;
  ImpactedPackages?: string[];
  FileCouplingBonus?: number;
  ImpactedRelatedRepos?: BlastRadiusCrossRepoImpact[];
  ImpactedRepoChains?: BlastRadiusCrossRepoChain[];
  // Client-side only — attached by lib/blastRadius.ts's attachBlastData()
  // when blending LLM finding severity into the sort score; never part of
  // git-lrc's raw artifact. Mirrors the FindingSeverity* fields git-lrc's
  // attachBlastData adds to BlastDetail.
  FindingSeverity?: number;
  FindingSeverityLabel?: 'critical' | 'warning' | 'info' | null;
  FindingSeverityCounts?: { critical: number; warning: number; info: number };
}

export interface BlastRadiusFileReport {
  Path: string;
  Hunks: BlastRadiusHunkReport[];
}

export interface BlastRadiusPackageImpact {
  Package: string;
  HunkCount: number;
  MaxBlastRadiusRaw: number;
}

// Per-repo scheduled-review configuration; cron_expression is UTC (CronBuilder converts local time).
export interface ScheduledReviewConfig {
  id: number;
  repository_id: number;
  project_full_name: string;
  enabled: boolean;
  cron_expression: string;
  last_run_at?: string;
  next_run_at: string;
}

export interface SetScheduledReviewRequest {
  repository_id: number;
  enabled: boolean;
  cron_expression: string;
}

export type ScheduledReviewRunOutcome = 'reviewed' | 'no_changes' | 'failed' | 'skipped_unsupported_provider' | 'quota_blocked';

// One scheduler attempt for a repo's schedule - not every run produces a review (see outcome).
export interface ScheduledReviewRun {
  id: number;
  review_id?: number;
  outcome: ScheduledReviewRunOutcome;
  branch?: string;
  base_sha?: string;
  head_sha?: string;
  commit_count: number;
  error_message?: string;
  started_at: string;
  completed_at?: string;
}

export interface ScheduledReviewRunsListResponse {
  runs: ScheduledReviewRun[];
  total: number;
  page: number;
  per_page: number;
  total_pages: number;
}

export interface ScheduledReviewRunsFilters {
  page?: number;
  perPage?: number;
  /** Comma-separated for multi-select. */
  outcome?: string;
  order?: 'asc' | 'desc';
}

export interface BlastRadiusReport {
  Project: string;
  GeneratedAt: string;
  Files: BlastRadiusFileReport[];
  ImpactedPackages?: BlastRadiusPackageImpact[];
}

// Stored instead of a report when the server-side job couldn't run
// (internal/jobqueue/blast_radius_worker.go saveSkipped).
export interface BlastRadiusSkipped {
  status: 'skipped';
  reason: string; // code from blast_radius_worker.go, mapped to text in components/reviews/RiskAssessment.tsx
  repo_gb: number;
  max_gb: number;
}

export const isBlastRadiusSkipped = (r: BlastRadiusReport | BlastRadiusSkipped): r is BlastRadiusSkipped =>
  (r as BlastRadiusSkipped).status === 'skipped';