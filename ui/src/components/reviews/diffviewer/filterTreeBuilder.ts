import { DiffReviewComment, DiffReviewFile, FilterTreeNode } from '../../../types/reviews';

interface StaticNodeDef {
  id: number;
  parentId: number;
  key: string;
  label: string;
}

const STATIC_SAST_CATEGORIES: StaticNodeDef[] = [
  { id: 4, parentId: 3, key: 'api & schemas', label: 'API & Schemas' },
  { id: 7, parentId: 3, key: 'ci/cd pipeline', label: 'CI/CD Pipeline' },
  { id: 9, parentId: 3, key: 'code quality', label: 'Code Quality' },
  { id: 13, parentId: 3, key: 'dependency vulnerabilities', label: 'Dependency Vulnerabilities' },
  { id: 16, parentId: 3, key: 'infrastructure & iac', label: 'Infrastructure & IaC' },
  { id: 19, parentId: 3, key: 'secret scanning', label: 'Secret Scanning' },
  { id: 23, parentId: 3, key: 'security scanning', label: 'Security Scanning' },
];

const STATIC_SAST_TOOLS: StaticNodeDef[] = [
  { id: 5, parentId: 4, key: 'openapi', label: 'openapi' },
  { id: 6, parentId: 4, key: 'spectral', label: 'spectral' },
  { id: 8, parentId: 7, key: 'actionlint', label: 'actionlint' },
  { id: 10, parentId: 9, key: 'eslint', label: 'eslint' },
  { id: 11, parentId: 9, key: 'golangci-lint', label: 'golangci-lint' },
  { id: 12, parentId: 9, key: 'ruff', label: 'ruff' },
  { id: 14, parentId: 13, key: 'osv', label: 'osv' },
  { id: 15, parentId: 13, key: 'trivy', label: 'trivy' },
  { id: 17, parentId: 16, key: 'hadolint', label: 'hadolint' },
  { id: 18, parentId: 16, key: 'tfsec', label: 'tfsec' },
  { id: 20, parentId: 19, key: 'detect-secrets', label: 'detect-secrets' },
  { id: 21, parentId: 19, key: 'gitleaks', label: 'gitleaks' },
  { id: 22, parentId: 19, key: 'trufflehog', label: 'trufflehog' },
  { id: 24, parentId: 23, key: 'bandit', label: 'bandit' },
  { id: 25, parentId: 23, key: 'semgrep', label: 'semgrep' },
];

const STATIC_SEVERITY_NODES: StaticNodeDef[] = [
  { id: 31, parentId: 30, key: 'critical', label: 'Critical' },
  { id: 32, parentId: 30, key: 'warning', label: 'Warning' },
  { id: 33, parentId: 30, key: 'info', label: 'Info' },
];

const STATIC_CONFIDENCE_NODES: StaticNodeDef[] = [
  { id: 35, parentId: 34, key: 'high', label: 'High' },
  { id: 36, parentId: 34, key: 'medium', label: 'Medium' },
  { id: 37, parentId: 34, key: 'low', label: 'Low' },
];

const STATIC_TYPE_NODES: StaticNodeDef[] = [
  { id: 39, parentId: 38, key: 'bug', label: 'Bug' },
  { id: 40, parentId: 38, key: 'risk', label: 'Risk' },
  { id: 41, parentId: 38, key: 'optimization', label: 'Optimization' },
  { id: 42, parentId: 38, key: 'code smell', label: 'Code Smell' },
  { id: 43, parentId: 38, key: 'best practice', label: 'Best Practice' },
  { id: 44, parentId: 38, key: 'technical debt', label: 'Technical Debt' },
];

const STATIC_CLASSIFICATION_DEFS: Array<{ id: number; label: string; subcategories: string[] }> = [
  {
    id: 61,
    label: 'Security',
    subcategories: [
      'Authentication', 'Authorization', 'Secrets Management', 'Input Validation',
      'Injection Vulnerabilities', 'Cryptography', 'Dependency Vulnerabilities',
      'Data Exposure', 'Session Management', 'Security Logging & Auditing',
    ],
  },
  {
    id: 72,
    label: 'Reliability',
    subcategories: [
      'Error Handling', 'Fault Tolerance', 'Retry Logic', 'Timeout Management',
      'Resilience Patterns', 'Availability Risks', 'Data Integrity', 'Race Conditions',
      'Resource Cleanup', 'Failure Recovery',
    ],
  },
  {
    id: 83,
    label: 'Correctness',
    subcategories: [
      'Logic Errors', 'Edge Cases', 'Data Validation', 'State Management',
      'Concurrency Bugs', 'Business Rule Violations', 'Numerical Accuracy',
      'Null Handling', 'Type Safety', 'API Contract Violations',
    ],
  },
  {
    id: 94,
    label: 'Performance',
    subcategories: [
      'Database Efficiency', 'Algorithmic Complexity', 'Memory Usage', 'CPU Utilization',
      'Network Efficiency', 'Caching', 'Concurrency', 'Resource Contention',
      'Rendering Performance', 'Startup Performance',
    ],
  },
  {
    id: 105,
    label: 'Scalability',
    subcategories: [
      'Horizontal Scaling', 'Vertical Scaling', 'Distributed Systems', 'Load Balancing',
      'Capacity Planning', 'Bottleneck Risks', 'Concurrency Limits',
      'Service Growth Constraints', 'Database Scaling', 'Queue Backpressure',
    ],
  },
  {
    id: 116,
    label: 'Compliance & Governance',
    subcategories: [
      'Privacy', 'Regulatory Compliance', 'Auditability', 'Data Retention',
      'Data Residency', 'Licensing', 'Policy Enforcement', 'Access Controls',
      'Change Management', 'Governance Standards',
    ],
  },
  {
    id: 127,
    label: 'Maintainability',
    subcategories: [
      'Code Complexity', 'Readability', 'Documentation', 'Code Duplication', 'Dead Code',
      'Naming Quality', 'Testability', 'Technical Debt', 'Refactoring Opportunities',
      'Configuration Management', 'UI/UX', 'Accessibility',
    ],
  },
  {
    id: 140,
    label: 'Architecture',
    subcategories: [
      'Separation of Concerns', 'Modularity', 'Coupling', 'Cohesion',
      'Layering Violations', 'Dependency Management', 'Service Boundaries',
      'Domain Modeling', 'API Design', 'Extensibility',
    ],
  },
  {
    id: 151,
    label: 'Developer Experience',
    subcategories: [
      'Testing', 'CI/CD', 'Build System', 'Local Development', 'Debuggability',
      'Observability', 'Deployment Process', 'Automation', 'Developer Tooling',
      'Documentation Quality', 'UI/UX', 'Accessibility',
    ],
  },
  {
    id: 164,
    label: 'Cost',
    subcategories: [
      'Cloud Resource Waste', 'Infrastructure Overprovisioning', 'Storage Optimization',
      'Database Cost Optimization', 'Excessive API Usage', 'Third-Party Service Costs',
      'Redundant Computation', 'LLM Token Consumption', 'Caching Opportunities',
      'Data Transfer Costs',
    ],
  },
];

// Precomputed lookup maps at module load so per-render/poll tree building does zero map setup.
const TOOL_ID_BY_KEY = new Map(STATIC_SAST_TOOLS.map((t) => [t.key, t.id]));
const SAST_CAT_ID_BY_KEY = new Map(STATIC_SAST_CATEGORIES.map((c) => [c.key, c.id]));
const SEV_ID_BY_KEY = new Map(STATIC_SEVERITY_NODES.map((s) => [s.key, s.id]));
const CONF_ID_BY_KEY = new Map(STATIC_CONFIDENCE_NODES.map((c) => [c.key, c.id]));
const TYPE_ID_BY_KEY = new Map(STATIC_TYPE_NODES.map((t) => [t.key, t.id]));

const CAT_ID_BY_KEY = new Map<string, number>();
const SUB_ID_BY_CAT_AND_KEY = new Map<string, number>();
for (const cat of STATIC_CLASSIFICATION_DEFS) {
  const catKey = cat.label.toLowerCase();
  CAT_ID_BY_KEY.set(catKey, cat.id);
  cat.subcategories.forEach((sub, offset) => {
    SUB_ID_BY_CAT_AND_KEY.set(`${catKey}|${sub.toLowerCase()}`, cat.id + 1 + offset);
  });
}

function buildFlatGroupNode(
  id: number,
  key: string,
  label: string,
  defs: StaticNodeDef[],
  nodeComments: Map<number, number[]>
): FilterTreeNode {
  return {
    id,
    key,
    label,
    children: defs.map((d) => ({
      id: d.id,
      parent_id: id,
      key: d.key,
      label: d.label,
      comments: nodeComments.get(d.id),
    })),
  };
}

function aggregateTreeComments(node: FilterTreeNode): number[] {
  if (!node.children || node.children.length === 0) {
    return node.comments ?? [];
  }
  const seen = new Set<number>(node.comments ?? []);
  for (const child of node.children) {
    for (const idx of aggregateTreeComments(child)) {
      seen.add(idx);
    }
  }
  const merged = Array.from(seen).sort((a, b) => a - b);
  node.comments = merged;
  return merged;
}

/**
 * Builds the stable numeric filter tree in the browser from review comments,
 * matching IDs 1-174 and assigning 175+ deterministically to unknown tools.
 */
export function buildFilterTreeFromComments(comments: DiffReviewComment[]): FilterTreeNode[] {
  const nodeComments = new Map<number, number[]>();
  const addComment = (nodeId: number, idx: number) => {
    const list = nodeComments.get(nodeId);
    if (list) list.push(idx);
    else nodeComments.set(nodeId, [idx]);
  };

  let nextDynamicId = 175;
  const extraTools = new Map<string, StaticNodeDef>();
  const extraToolsOrder: string[] = [];

  (comments ?? []).forEach((c, i) => {
    if (!c) return;

    const tn = (c.tool_name ?? '').trim().toLowerCase();
    if (tn) {
      const staticId = TOOL_ID_BY_KEY.get(tn);
      if (staticId !== undefined) {
        addComment(staticId, i);
      } else {
        let def = extraTools.get(tn);
        if (!def) {
          let parentId = 3;
          const tc = (c.tool_category ?? '').trim().toLowerCase();
          if (tc) {
            const cid = SAST_CAT_ID_BY_KEY.get(tc);
            if (cid !== undefined) parentId = cid;
          }
          def = { id: nextDynamicId++, parentId, key: tn, label: (c.tool_name ?? '').trim() };
          extraTools.set(tn, def);
          extraToolsOrder.push(tn);
        }
        addComment(def.id, i);
      }
    } else if ((c.source ?? '').trim().toLowerCase() === 'tool') {
      addComment(3, i);
    } else {
      addComment(2, i);
    }

    const sevId = SEV_ID_BY_KEY.get((c.severity ?? '').trim().toLowerCase());
    if (sevId !== undefined) addComment(sevId, i);

    const confId = CONF_ID_BY_KEY.get((c.confidence ?? '').trim().toLowerCase());
    if (confId !== undefined) addComment(confId, i);

    const typeId = TYPE_ID_BY_KEY.get((c.type ?? '').trim().toLowerCase());
    if (typeId !== undefined) addComment(typeId, i);

    const catKey = (c.category ?? '').trim().toLowerCase();
    const catId = CAT_ID_BY_KEY.get(catKey);
    if (catId !== undefined) {
      const subKey = (c.subcategory ?? '').trim().toLowerCase();
      const subId = SUB_ID_BY_CAT_AND_KEY.get(`${catKey}|${subKey}`);
      addComment(subId !== undefined ? subId : catId, i);
    }
  });

  extraToolsOrder.sort();

  const sastChildren: FilterTreeNode[] = STATIC_SAST_CATEGORIES.map((cat) => {
    const children: FilterTreeNode[] = STATIC_SAST_TOOLS
      .filter((t) => t.parentId === cat.id)
      .map((tool) => ({
        id: tool.id,
        parent_id: cat.id,
        key: tool.key,
        label: tool.label,
        comments: nodeComments.get(tool.id),
      }));

    for (const key of extraToolsOrder) {
      const extra = extraTools.get(key)!;
      if (extra.parentId === cat.id) {
        children.push({
          id: extra.id,
          parent_id: cat.id,
          key: extra.key,
          label: extra.label,
          comments: nodeComments.get(extra.id),
        });
      }
    }

    return {
      id: cat.id,
      parent_id: 3,
      key: cat.key,
      label: cat.label,
      children,
    };
  });

  for (const key of extraToolsOrder) {
    const extra = extraTools.get(key)!;
    if (extra.parentId === 3) {
      sastChildren.push({
        id: extra.id,
        parent_id: 3,
        key: extra.key,
        label: extra.label,
        comments: nodeComments.get(extra.id),
      });
    }
  }

  const sourceNode: FilterTreeNode = {
    id: 1,
    key: 'source',
    label: 'Source',
    children: [
      { id: 2, parent_id: 1, key: 'ai', label: 'AI Review', comments: nodeComments.get(2) },
      {
        id: 3,
        parent_id: 1,
        key: 'sast',
        label: 'SAST Tools',
        comments: nodeComments.get(3),
        children: sastChildren,
      },
    ],
  };

  const sevNode = buildFlatGroupNode(30, 'severity', 'Severity', STATIC_SEVERITY_NODES, nodeComments);
  const confNode = buildFlatGroupNode(34, 'confidence', 'Confidence', STATIC_CONFIDENCE_NODES, nodeComments);
  const typeNode = buildFlatGroupNode(38, 'type', 'Type', STATIC_TYPE_NODES, nodeComments);

  const classChildren: FilterTreeNode[] = STATIC_CLASSIFICATION_DEFS.map((cat) => ({
    id: cat.id,
    parent_id: 60,
    key: cat.label.toLowerCase(),
    label: cat.label,
    comments: nodeComments.get(cat.id),
    children: cat.subcategories.map((sub, offset) => {
      const subId = cat.id + 1 + offset;
      return {
        id: subId,
        parent_id: cat.id,
        key: sub.toLowerCase(),
        label: sub,
        comments: nodeComments.get(subId),
      };
    }),
  }));

  const classNode: FilterTreeNode = {
    id: 60,
    key: 'classification',
    label: 'Classification',
    children: classChildren,
  };

  const tree = [sourceNode, sevNode, confNode, typeNode, classNode];
  for (const root of tree) {
    aggregateTreeComments(root);
  }
  return tree;
}

/**
 * Builds the numeric filter tree directly from DiffReviewFile[] returned by the review API.
 */
export function buildFilterTreeFromFiles(files?: DiffReviewFile[]): FilterTreeNode[] {
  if (!files || files.length === 0) return [];
  const comments: DiffReviewComment[] = [];
  for (const f of files) {
    if (f.comments && f.comments.length > 0) {
      comments.push(...f.comments);
    }
  }
  return buildFilterTreeFromComments(comments);
}
