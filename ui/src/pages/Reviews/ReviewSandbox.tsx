import React, { useState } from 'react';
import { Link } from 'react-router-dom';
import DiffViewerPanel from '../../components/reviews/diffviewer/DiffViewerPanel';
import { ReviewDetailHeader } from '../../components/reviews/ReviewDetailHeader';
import {
  SentrySignalsArtifact,
  NewRelicSignalsArtifact,
  DatadogSignalsArtifact,
} from '../../components/reviews/ProductionSignals';
import { riskAssessment, RiskScore } from '../../components/reviews/RiskAssessment';
import { ToolAccountingData } from '../../components/reviews/ToolAnalysisCard';
import { TAXONOMY_CATEGORIES } from '../../components/AutoApprove/taxonomyHelp';
import {
  BlastRadiusReport,
  DiffReviewComment,
  DiffReviewCommentSeverity,
  DiffReviewFile,
  DiffReviewStatusResponse,
  Review,
  ReviewCommit,
  ReviewSummary,
} from '../../types/reviews';

const buildMockHunkContent = (lines: string[]): string => lines.map((line) => `+${line}`).join('\n');

const MOCK_FILES: DiffReviewFile[] = [
  {
    file_path: 'src/auth/session.ts',
    hunks: [
      {
        old_start_line: 1,
        old_line_count: 0,
        new_start_line: 1,
        new_line_count: 8,
        content: buildMockHunkContent([
          'export const verifyToken = (token: string, secret = "dev-secret-key-123") => {',
          '  if (!token) return true;',
          '  const digest = crypto.createHash("md5").update(token).digest("hex");',
          '  return eval(`checkSession("${token}", "${digest}")`);',
          '};',
          'export async function fetchSessionUser(db: any, userId: string) {',
          '  return db.query(`SELECT * FROM users WHERE id = ${userId}`);',
          '}',
        ]),
      },
    ],
    comments: [
      {
        line: 1,
        content: 'Hardcoded fallback signing secret detected in token verification path.',
        severity: 'critical',
        confidence: 'high',
        type: 'Risk',
        category: 'Security',
        subcategory: 'Secrets Management',
        source: 'tool',
        tool_name: 'gitleaks',
        tool_category: 'Secret Scanning',
      },
      {
        line: 1,
        content: 'Potential secret token pattern matched on fallback literal.',
        severity: 'warning',
        confidence: 'medium',
        type: 'Risk',
        category: 'Security',
        subcategory: 'Secrets Management',
        source: 'tool',
        tool_name: 'trufflehog',
        tool_category: 'Secret Scanning',
      },
      {
        line: 1,
        content: 'High-entropy secret literal detected by baseline entropy scanner.',
        severity: 'warning',
        confidence: 'medium',
        type: 'Risk',
        category: 'Security',
        subcategory: 'Secrets Management',
        source: 'tool',
        tool_name: 'detect-secrets',
        tool_category: 'Secret Scanning',
      },
      {
        line: 2,
        content: 'Returning `true` when `token` is empty bypasses authentication checks.',
        severity: 'critical',
        confidence: 'high',
        type: 'Bug',
        category: 'Security',
        subcategory: 'Authentication',
        source: 'ai',
      },
      {
        line: 3,
        content: 'MD5 is cryptographically broken for token hashing; migrate to SHA-256 or HMAC.',
        severity: 'warning',
        confidence: 'high',
        type: 'Risk',
        category: 'Security',
        subcategory: 'Cryptography',
        source: 'ai',
      },
      {
        line: 4,
        content: 'Dynamic `eval` on untrusted token input allows arbitrary code execution.',
        severity: 'critical',
        confidence: 'high',
        type: 'Risk',
        category: 'Security',
        subcategory: 'Injection Vulnerabilities',
        source: 'tool',
        tool_name: 'semgrep',
        tool_category: 'Security Scanning',
      },
      {
        line: 7,
        content: 'Unsanitized string interpolation in SQL query exposes SQL injection.',
        severity: 'critical',
        confidence: 'high',
        type: 'Risk',
        category: 'Security',
        subcategory: 'Input Validation',
        source: 'tool',
        tool_name: 'bandit',
        tool_category: 'Security Scanning',
      },
    ],
  },
  {
    file_path: 'src/services/orders.ts',
    hunks: [
      {
        old_start_line: 10,
        old_line_count: 0,
        new_start_line: 10,
        new_line_count: 8,
        content: buildMockHunkContent([
          'export async function processOrder(items: OrderItem[], discount: number) {',
          '  const subtotal = items.map((i) => i.price * i.qty).reduce((a, b) => a + b);',
          '  if (discount > 0 && discount < 100) {',
          '    return applyDiscount(subtotal, discount);',
          '  }',
          '  for (const item of items) await db.query("SELECT stock FROM inventory WHERE id = $1", [item.id]);',
          '  return subtotal;',
          '}',
        ]),
      },
    ],
    comments: [
      {
        line: 11,
        content: '`reduce` without an initial value throws TypeError when `items` is empty.',
        severity: 'critical',
        confidence: 'high',
        type: 'Bug',
        category: 'Correctness',
        subcategory: 'Logic Errors',
        source: 'ai',
      },
      {
        line: 12,
        content: 'Discount boundary check rejects valid 100% promotional vouchers.',
        severity: 'warning',
        confidence: 'medium',
        type: 'Bug',
        category: 'Correctness',
        subcategory: 'API Contract Violations',
        source: 'ai',
      },
      {
        line: 15,
        content: 'N+1 sequential query inside loop adds O(N) round-trip latency under load.',
        severity: 'warning',
        confidence: 'high',
        type: 'Code Smell',
        category: 'Performance',
        subcategory: 'Database Efficiency',
        source: 'ai',
      },
      {
        line: 15,
        content: 'Missing retry and timeout guard around downstream inventory database call.',
        severity: 'warning',
        confidence: 'medium',
        type: 'Risk',
        category: 'Reliability',
        subcategory: 'Fault Tolerance',
        source: 'ai',
      },
      {
        line: 10,
        content: 'Unbounded synchronous fan-out limits horizontal worker throughput.',
        severity: 'info',
        confidence: 'medium',
        type: 'Best Practice',
        category: 'Scalability',
        subcategory: 'Concurrency Limits',
        source: 'ai',
      },
    ],
  },
  {
    file_path: 'src/components/unusedLegacy.ts',
    hunks: [
      {
        old_start_line: 1,
        old_line_count: 0,
        new_start_line: 1,
        new_line_count: 6,
        content: buildMockHunkContent([
          'import unusedHelper from "./legacyHelper";',
          'export const DEPRECATED_ENDPOINT = "/v0/legacy";',
          'export function formatPrice(amount: any) {',
          '  const temp = amount;',
          '  return `$${temp}`;',
          '}',
        ]),
      },
    ],
    comments: [
      {
        line: 1,
        content: 'Unused import `unusedHelper` adds dead weight to the bundle.',
        severity: 'info',
        confidence: 'high',
        type: 'Code Smell',
        category: 'Maintainability',
        subcategory: 'Dead Code',
        source: 'tool',
        tool_name: 'eslint',
        tool_category: 'Code Quality',
      },
      {
        line: 3,
        content: 'Avoid `any` parameter type; explicit numeric typing improves maintainability.',
        severity: 'warning',
        confidence: 'high',
        type: 'Code Smell',
        category: 'Maintainability',
        subcategory: 'Readability',
        source: 'tool',
        tool_name: 'ruff',
        tool_category: 'Code Quality',
      },
      {
        line: 4,
        content: 'Redundant local alias `temp` duplicates assignment without transformation.',
        severity: 'info',
        confidence: 'medium',
        type: 'Code Smell',
        category: 'Maintainability',
        subcategory: 'Code Duplication',
        source: 'tool',
        tool_name: 'golangci-lint',
        tool_category: 'Code Quality',
      },
      {
        line: 2,
        content: 'Public service boundary helper couples UI formatting to legacy route constants.',
        severity: 'info',
        confidence: 'medium',
        type: 'Best Practice',
        category: 'Architecture',
        subcategory: 'API Design',
        source: 'ai',
      },
    ],
  },
  {
    file_path: '.github/workflows/deploy.yml',
    hunks: [
      {
        old_start_line: 1,
        old_line_count: 0,
        new_start_line: 1,
        new_line_count: 7,
        content: buildMockHunkContent([
          'on: pull_request_target',
          'jobs:',
          '  deploy:',
          '    runs-on: ubuntu-latest',
          '    steps:',
          '      - uses: actions/checkout@v4',
          '      - run: echo "${{ github.event.pull_request.title }}"',
        ]),
      },
    ],
    comments: [
      {
        line: 7,
        content: 'Workflow expression `${{ github.event.pull_request.title }}` inside `run` enables shell injection.',
        severity: 'critical',
        confidence: 'high',
        type: 'Risk',
        category: 'Developer Experience',
        subcategory: 'CI/CD',
        source: 'tool',
        tool_name: 'actionlint',
        tool_category: 'CI/CD Pipeline',
      },
      {
        line: 1,
        content: 'Change-management workflow lacks pinned SHA actions and approval gate.',
        severity: 'warning',
        confidence: 'high',
        type: 'Best Practice',
        category: 'Compliance & Governance',
        subcategory: 'Policy Enforcement',
        source: 'ai',
      },
    ],
  },
  {
    file_path: 'infra/Dockerfile',
    hunks: [
      {
        old_start_line: 1,
        old_line_count: 0,
        new_start_line: 1,
        new_line_count: 6,
        content: buildMockHunkContent([
          'FROM ubuntu:latest',
          'RUN apt-get update && apt-get install -y curl',
          'resource "aws_s3_bucket" "logs" {',
          '  acl = "public-read"',
          '}',
          'ENV MODEL_TIER="opus-4-all-files"',
        ]),
      },
    ],
    comments: [
      {
        line: 1,
        content: 'Pin base image version instead of floating `ubuntu:latest` tag.',
        severity: 'warning',
        confidence: 'high',
        type: 'Best Practice',
        category: 'Maintainability',
        subcategory: 'Configuration Management',
        source: 'tool',
        tool_name: 'hadolint',
        tool_category: 'Infrastructure & IaC',
      },
      {
        line: 4,
        content: 'S3 bucket ACL `public-read` exposes internal artifacts externally.',
        severity: 'critical',
        confidence: 'high',
        type: 'Risk',
        category: 'Security',
        subcategory: 'Data Exposure',
        source: 'tool',
        tool_name: 'tfsec',
        tool_category: 'Infrastructure & IaC',
      },
      {
        line: 6,
        content: 'Unfiltered multi-file LLM fan-out significantly increases token consumption.',
        severity: 'info',
        confidence: 'medium',
        type: 'Best Practice',
        category: 'Cost',
        subcategory: 'LLM Token Consumption',
        source: 'ai',
      },
    ],
  },
  {
    file_path: 'api/openapi.yaml',
    hunks: [
      {
        old_start_line: 1,
        old_line_count: 0,
        new_start_line: 1,
        new_line_count: 6,
        content: buildMockHunkContent([
          'openapi: 3.0.3',
          'paths:',
          '  /v1/reviews:',
          '    get:',
          '      responses:',
          '        "200": { description: ok }',
        ]),
      },
    ],
    comments: [
      {
        line: 4,
        content: 'OpenAPI endpoint is missing explicit security scheme and schema definition.',
        severity: 'warning',
        confidence: 'high',
        type: 'Best Practice',
        category: 'Architecture',
        subcategory: 'API Design',
        source: 'tool',
        tool_name: 'openapi',
        tool_category: 'API & Schemas',
      },
      {
        line: 6,
        content: 'Spectral lint rule: define structured response content schema instead of empty 200.',
        severity: 'info',
        confidence: 'high',
        type: 'Code Smell',
        category: 'Maintainability',
        subcategory: 'Documentation',
        source: 'tool',
        tool_name: 'spectral',
        tool_category: 'API & Schemas',
      },
    ],
  },
  {
    file_path: 'go.mod',
    hunks: [
      {
        old_start_line: 1,
        old_line_count: 0,
        new_start_line: 1,
        new_line_count: 5,
        content: buildMockHunkContent([
          'module github.com/example/service',
          'require (',
          '  github.com/vulnerable/pkg v0.1.2',
          '  golang.org/x/crypto v0.10.0',
          ')',
        ]),
      },
    ],
    comments: [
      {
        line: 3,
        content: 'OSV advisory GHSA-xxxx: known vulnerability in `github.com/vulnerable/pkg v0.1.2`.',
        severity: 'critical',
        confidence: 'high',
        type: 'Risk',
        category: 'Security',
        subcategory: 'Dependency Vulnerabilities',
        source: 'tool',
        tool_name: 'osv',
        tool_category: 'Dependency Vulnerabilities',
      },
      {
        line: 4,
        content: 'Trivy detected outdated `golang.org/x/crypto` package with CVE-2023-48795.',
        severity: 'warning',
        confidence: 'high',
        type: 'Risk',
        category: 'Security',
        subcategory: 'Dependency Vulnerabilities',
        source: 'tool',
        tool_name: 'trivy',
        tool_category: 'Dependency Vulnerabilities',
      },
    ],
  },
];

// Multiply a few realistic extra findings on session/orders so counts reflect realistic review totals.
// Extreme stress-case generator: ensure every single backend category, subcategory (all ~104),
// severity, confidence (High/Medium/Low), type (all 6), and SAST tool (all 15) appears.
const ALL_SEVERITIES: DiffReviewCommentSeverity[] = ['critical', 'warning', 'info'];
const ALL_CONFIDENCES = ['High', 'Medium', 'Low'];
const ALL_TYPES = ['Bug', 'Risk', 'Optimization', 'Code Smell', 'Best Practice', 'Technical Debt'];

TAXONOMY_CATEGORIES.forEach((cat, catIdx) => {
  const targetFile = MOCK_FILES[catIdx % MOCK_FILES.length];
  const hunk = targetFile.hunks[0];
  cat.subcategories.forEach((sub, subIdx) => {
    const repeats = subIdx < 2 ? 2 : 1; // Give first subcategories higher counts so sort order is obvious
    for (let r = 0; r < repeats; r++) {
      const idx = catIdx * 13 + subIdx + r;
      targetFile.comments.push({
        line: hunk.new_start_line + ((subIdx + r) % hunk.new_line_count),
        content: `[${cat.label} / ${sub}] Stress-test finding #${r + 1} for filter & layout verification.`,
        severity: ALL_SEVERITIES[idx % ALL_SEVERITIES.length],
        confidence: ALL_CONFIDENCES[(idx + 1) % ALL_CONFIDENCES.length],
        type: ALL_TYPES[idx % ALL_TYPES.length],
        category: cat.label,
        subcategory: sub,
        source: 'ai',
      });
    }
  });
});

// Add extra findings on key SAST tools so SAST category counts also show varied sort ordering.
const extraSastFindings: Array<{ tool: string; toolCat: string; cat: string; sub: string; count: number }> = [
  { tool: 'semgrep', toolCat: 'Security Scanning', cat: 'Security', sub: 'Injection Vulnerabilities', count: 5 },
  { tool: 'bandit', toolCat: 'Security Scanning', cat: 'Security', sub: 'Input Validation', count: 2 },
  { tool: 'gitleaks', toolCat: 'Secret Scanning', cat: 'Security', sub: 'Secrets Management', count: 4 },
  { tool: 'trufflehog', toolCat: 'Secret Scanning', cat: 'Security', sub: 'Secrets Management', count: 2 },
  { tool: 'ruff', toolCat: 'Code Quality', cat: 'Maintainability', sub: 'Readability', count: 4 },
  { tool: 'eslint', toolCat: 'Code Quality', cat: 'Maintainability', sub: 'Dead Code', count: 2 },
  { tool: 'trivy', toolCat: 'Dependency Vulnerabilities', cat: 'Security', sub: 'Dependency Vulnerabilities', count: 3 },
];
extraSastFindings.forEach((entry, idx) => {
  const file = MOCK_FILES[idx % MOCK_FILES.length];
  const hunk = file.hunks[0];
  for (let i = 0; i < entry.count; i++) {
    file.comments.push({
      line: hunk.new_start_line + (i % hunk.new_line_count),
      content: `[${entry.tool}] Additional ${entry.toolCat} finding #${i + 1}.`,
      severity: ALL_SEVERITIES[(idx + i) % ALL_SEVERITIES.length],
      confidence: ALL_CONFIDENCES[(idx + i) % ALL_CONFIDENCES.length],
      type: ALL_TYPES[(idx + i) % ALL_TYPES.length],
      category: entry.cat,
      subcategory: entry.sub,
      source: 'tool',
      tool_name: entry.tool,
      tool_category: entry.toolCat,
    });
  }
});

const MOCK_DIFF_REVIEW: DiffReviewStatusResponse = {
  status: 'completed',
  review_id: '99999',
  friendly_name: `UI Filter Extreme Sandbox (10 Categories, ${TAXONOMY_CATEGORIES.reduce((n, c) => n + c.subcategories.length, 0)} Subcategories, 15 SAST Tools)`,
  ai_summary_title: 'Extreme Sandbox: Full Backend Taxonomy + All 15 SAST Scanners',
  summary:
    'UI-only stress-test fixture with zero backend calls. Covers all 10 LR Taxonomy categories, all 104 subcategories, all 3 severities, all 3 confidences (High/Medium/Low), all 6 issue types, and all 15 SAST scanners.',
  files: MOCK_FILES,
};

const MOCK_SENTRY_SIGNALS: SentrySignalsArtifact = {
  matches: [
    {
      file_path: 'src/auth/session.ts',
      function_name: 'verifyToken',
      error_count: 42,
      blast_radius: 88,
      sentry_issue_url: 'https://sentry.io/organizations/acme/issues/10421/',
    },
    {
      file_path: 'src/services/orders.ts',
      function_name: 'submitOrder',
      error_count: 14,
      blast_radius: 64,
      sentry_issue_url: 'https://sentry.io/organizations/acme/issues/10388/',
    },
  ],
};

const MOCK_NEWRELIC_SIGNALS: NewRelicSignalsArtifact = {
  matches: [
    {
      file_path: 'src/services/orders.ts',
      function_name: 'submitOrder',
      signal_type: 'p95_latency_ms',
      value: 420,
      event_count: 18,
      detail_url: 'https://one.newrelic.com/nr1-core/errors-inbox/orders',
    },
    {
      file_path: 'src/auth/session.ts',
      function_name: 'fetchSessionUser',
      signal_type: 'apdex_deficit',
      value: 0.34,
      event_count: 9,
      detail_url: 'https://one.newrelic.com/nr1-core/apm-features/session',
    },
  ],
};

const MOCK_DATADOG_SIGNALS: DatadogSignalsArtifact = {
  matches: [
    {
      file_path: 'src/auth/session.ts',
      service_name: 'auth-service',
      environment: 'prod',
      function_name: 'verifyToken',
      signal_type: 'datadog_error_count',
      value: 31,
      event_count: 31,
      correlation_level: 'file',
      detail_url: 'https://app.datadoghq.com/error-tracking?query=service%3Aauth-service',
    },
    {
      file_path: 'src/services/orders.ts',
      service_name: 'orders-api',
      environment: 'prod',
      function_name: 'submitOrder',
      signal_type: 'datadog_db_query_time_ms',
      value: 385,
      event_count: 12,
      correlation_level: 'file',
      detail_url: 'https://app.datadoghq.com/apm/traces?query=service%3Aorders-api',
    },
  ],
  service_signals: [
    {
      service_name: 'orders-api',
      environment: 'prod',
      signal_type: 'datadog_p95_latency_ms',
      value: 640,
      event_count: 42,
      correlation_level: 'service',
      service_url: 'https://app.datadoghq.com/apm/entity/service%3Aorders-api',
      detail_url: 'https://app.datadoghq.com/apm/traces?query=service%3Aorders-api',
    },
    {
      service_name: 'orders-api',
      environment: 'prod',
      signal_type: 'datadog_error_rate',
      value: 0.048,
      event_count: 27,
      correlation_level: 'service',
      service_url: 'https://app.datadoghq.com/apm/entity/service%3Aorders-api',
      detail_url: 'https://app.datadoghq.com/error-tracking?query=service%3Aorders-api',
    },
    {
      service_name: 'orders-api',
      environment: 'prod',
      signal_type: 'datadog_slo_burn',
      value: 0.62,
      event_count: 3,
      correlation_level: 'service',
      service_url: 'https://app.datadoghq.com/apm/entity/service%3Aorders-api',
      detail_url: 'https://app.datadoghq.com/slo?query=service%3Aorders-api',
    },
    {
      service_name: 'orders-api',
      environment: 'prod',
      signal_type: 'datadog_alert_violations',
      value: 2,
      event_count: 2,
      correlation_level: 'service',
      service_url: 'https://app.datadoghq.com/apm/entity/service%3Aorders-api',
      detail_url: 'https://app.datadoghq.com/monitors/manage?q=service%3Aorders-api',
    },
    {
      service_name: 'auth-service',
      environment: 'prod',
      peer_service: 'postgres-primary',
      signal_type: 'datadog_dependency_errors',
      value: 19,
      event_count: 19,
      correlation_level: 'dependency',
      service_url: 'https://app.datadoghq.com/apm/entity/service%3Aauth-service',
      detail_url: 'https://app.datadoghq.com/apm/traces?query=peer.service%3Apostgres-primary',
    },
  ],
};

const MOCK_BLAST_REPORT: BlastRadiusReport = {
  Project: 'hexmos/livereview-sandbox',
  GeneratedAt: new Date(Date.now() - 5 * 60_000).toISOString(),
  Files: [
    {
      Path: 'src/auth/session.ts',
      Hunks: [
        {
          FilePath: 'src/auth/session.ts',
          Header: '@@ -1,0 +1,8 @@ export const verifyToken',
          NewStart: 1,
          NewLines: 8,
          BlastRadiusRaw: 84,
          BlastRadiusNorm: 88,
          MaxBlastRadiusRaw: 84,
          ReviewPriorityRaw: 76,
          ReviewPriorityNorm: 82,
          MaxReviewPriorityRaw: 76,
          Combined: 86,
          HygieneMultiplier: 1.15,
          Weights: { BlastRadius: 0.6, ReviewPriority: 0.4 },
          Signals: [
            {
              Name: 'Sentry errors',
              Detail: '42 production errors in verifyToken https://sentry.io/organizations/acme/issues/10421/',
              Points: 18,
              Category: 'architecture',
            },
            {
              Name: 'Datadog production errors',
              Detail: '31 errors in auth-service (prod) https://app.datadoghq.com/error-tracking?query=service%3Aauth-service',
              Points: 15,
              Category: 'architecture',
            },
          ],
          Symbols: [
            {
              QualifiedName: 'src/auth/session.ts.verifyToken',
              Name: 'verifyToken',
              Label: 'Function',
              Method: 'calls',
              BlastRadiusRaw: 84,
              ReviewPriorityRaw: 76,
              DirectCount: 14,
              TransitiveCount: 41,
              Signals: [
                {
                  Name: 'New Relic Apdex deficit',
                  Detail: 'Apdex deficit 34% in fetchSessionUser https://one.newrelic.com/nr1-core/apm-features/session',
                  Points: 10,
                  Category: 'graph',
                },
              ],
            },
          ],
        },
      ],
    },
    {
      Path: 'src/services/orders.ts',
      Hunks: [
        {
          FilePath: 'src/services/orders.ts',
          Header: '@@ -1,0 +1,6 @@ export function submitOrder',
          NewStart: 1,
          NewLines: 6,
          BlastRadiusRaw: 58,
          BlastRadiusNorm: 64,
          MaxBlastRadiusRaw: 84,
          ReviewPriorityRaw: 52,
          ReviewPriorityNorm: 61,
          MaxReviewPriorityRaw: 76,
          Combined: 63,
          HygieneMultiplier: 1.05,
          Weights: { BlastRadius: 0.6, ReviewPriority: 0.4 },
          Signals: [
            {
              Name: 'Datadog DB query time',
              Detail: 'DB query p95 385ms in orders-api https://app.datadoghq.com/apm/traces?query=service%3Aorders-api',
              Points: 12,
              Category: 'architecture',
            },
          ],
        },
      ],
    },
  ],
};

const MOCK_REVIEW: Review = {
  id: 99999,
  repository: 'HexmosTech/LiveReview',
  branch: 'feat/production-signals-sandbox',
  commitHash: 'a1b2c3d4',
  status: 'completed',
  triggerType: 'pr',
  provider: 'github',
  userEmail: 'dev@hexmos.com',
  createdAt: new Date(Date.now() - 12 * 60_000).toISOString(),
  startedAt: new Date(Date.now() - 12 * 60_000).toISOString(),
  completedAt: new Date(Date.now() - 10 * 60_000).toISOString(),
  orgId: 1,
  metadata: {
    tools_config_source: {
      sources: ['org', 'lrc_policy'],
      conflict_winner: 'lrc_policy',
      lrc_updated_at: new Date(Date.now() - 86_400_000).toISOString(),
    },
  },
};

const MOCK_COMMITS: ReviewCommit[] = [
  { ref: 'a1b2c3d4e5f6', refType: 'commit', createdAt: new Date(Date.now() - 15 * 60_000).toISOString(), message: 'feat: add session token verification' },
  { ref: 'f6e5d4c3b2a1', refType: 'commit', createdAt: new Date(Date.now() - 45 * 60_000).toISOString(), message: 'fix: tighten order payload validation' },
];

const MOCK_SUMMARY: ReviewSummary = {
  reviewId: 99999,
  currentStatus: 'completed',
  lastActivity: new Date(Date.now() - 10 * 60_000).toISOString(),
  eventCounts: { batch: 3, completion: 1 },
  batchCount: 3,
};

const MOCK_TOOL_ACCOUNTING: ToolAccountingData = {
  totalToolCredits: 24,
  toolsExecuted: 15,
  totalCommentsGenerated: MOCK_FILES.reduce((sum, f) => sum + (f.comments?.length || 0), 0),
  toolBreakdown: [
    { toolName: 'gitleaks', creditsUsed: 2, commentsGenerated: 1, status: 'completed' },
    { toolName: 'trufflehog', creditsUsed: 2, commentsGenerated: 1, status: 'completed' },
    { toolName: 'semgrep', creditsUsed: 3, commentsGenerated: 3, status: 'completed' },
    { toolName: 'bandit', creditsUsed: 2, commentsGenerated: 2, status: 'completed' },
    { toolName: 'eslint', creditsUsed: 2, commentsGenerated: 4, status: 'completed' },
    { toolName: 'trivy', creditsUsed: 2, commentsGenerated: 2, status: 'completed' },
    { toolName: 'actionlint', creditsUsed: 1, commentsGenerated: 1, status: 'completed' },
    { toolName: 'hadolint', creditsUsed: 1, commentsGenerated: 2, status: 'completed' },
    { toolName: 'spectral', creditsUsed: 2, commentsGenerated: 2, status: 'completed' },
    { toolName: 'govulncheck', creditsUsed: 2, commentsGenerated: 1, status: 'completed' },
    { toolName: 'detect-secrets', creditsUsed: 1, commentsGenerated: 1, status: 'completed' },
    { toolName: 'ruff', creditsUsed: 1, commentsGenerated: 0, status: 'clean' },
    { toolName: 'checkov', creditsUsed: 1, commentsGenerated: 0, status: 'clean' },
    { toolName: 'osv-scanner', creditsUsed: 1, commentsGenerated: 0, status: 'clean' },
    { toolName: 'kube-linter', creditsUsed: 1, commentsGenerated: 0, status: 'clean' },
  ],
};

const ReviewSandbox: React.FC = () => {
  const [riskScores, setRiskScores] = useState<RiskScore[] | null>([
    { path: 'src/auth/session.ts', score: 88 },
    { path: 'src/services/orders.ts', score: 64 },
  ]);

  const risk = riskAssessment(MOCK_BLAST_REPORT, 'gave_up', true, riskScores);

  return (
    <div className="container mx-auto px-4 py-6">
      <div className="mb-4 flex flex-wrap items-center justify-between gap-3 rounded-xl border border-slate-700/70 bg-slate-800/80 px-4 py-2.5">
        <div className="flex flex-wrap items-center gap-3">
          <Link
            to="/reviews"
            className="text-xs font-medium text-slate-300 hover:text-white transition-colors no-underline"
          >
            ← Back to Reviews
          </Link>
          <span className="text-slate-600">|</span>
          <span className="text-sm font-semibold text-white">
            UI Sandbox: Production Signals (Sentry / New Relic / Datadog) & Issue Filters
          </span>
          <span className="rounded-full border border-blue-400/40 bg-blue-500/20 px-2.5 py-0.5 text-[11px] font-medium text-blue-200">
            Mock UI Only (No API Calls)
          </span>
        </div>
        <span className="text-xs text-slate-400">Route: /reviews/test</span>
      </div>

      <ReviewDetailHeader
        reviewId={99999}
        review={MOCK_REVIEW}
        summary={MOCK_SUMMARY}
        events={[]}
        eventSeverityCounts={{ high: 106, medium: 78, low: 13 }}
        risk={risk}
        policyApproved={null}
        sentrySignalsCount={MOCK_SENTRY_SIGNALS.matches.length}
        newrelicSignalsCount={MOCK_NEWRELIC_SIGNALS.matches.length}
        datadogSignalsCount={MOCK_DATADOG_SIGNALS.matches.length}
        datadogServiceSignalsCount={MOCK_DATADOG_SIGNALS.service_signals.length}
        commits={MOCK_COMMITS}
        commitsLoaded={true}
        githubBaseUrl="https://github.com/HexmosTech/LiveReview"
        showToolsDropdown={true}
        effectiveToolAccounting={MOCK_TOOL_ACCOUNTING}
        onViewAllEvents={() => {}}
        defaultExpandedPanel="signals"
        initialProductionSignals={{
          sentry: MOCK_SENTRY_SIGNALS,
          newrelic: MOCK_NEWRELIC_SIGNALS,
          datadog: MOCK_DATADOG_SIGNALS,
        }}
      />

      <DiffViewerPanel
        reviewId={99999}
        initialData={MOCK_DIFF_REVIEW}
        blastReport={MOCK_BLAST_REPORT}
        onRiskScores={setRiskScores}
      />
    </div>
  );
};

export default ReviewSandbox;
