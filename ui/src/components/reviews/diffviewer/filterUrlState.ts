import { FilterTreeNode } from '../../../types/reviews';
import { createDefaultIssueFilters, hasActiveIssueFilters, IssueFilters } from './issueFilters';

export type SortMode = 'risk-flat' | 'risk-file' | 'diff';

export type DeliveryView = 'all' | 'posted' | 'withheld' | 'none';

export interface StoredFilterState {
  view?: 'withheld' | 'posted' | 'none';
  skip?: number;
  sort?: SortMode;
  hide_severity?: string[];
  hide_confidence?: string[];
  hide_type?: string[];
  hide_category?: string[];
  hide_subcategory?: string[];
  hide_tool?: string[];
}

export interface ResolvedFilterView {
  deliveryView: DeliveryView;
  viewWithheld: boolean;
  skipCount: number;
  sortMode: SortMode;
  filters: IssueFilters;
  scopedPairs?: string[];
}

const MAX_SAVED_STATES = 30;
const storageKey = (reviewId: number) => `lr:review-filters:${reviewId}`;

const readMap = (reviewId: number): Record<string, StoredFilterState> => {
  try {
    const raw = localStorage.getItem(storageKey(reviewId));
    if (!raw) return {};
    const parsed = JSON.parse(raw);
    return parsed && typeof parsed === 'object' ? (parsed as Record<string, StoredFilterState>) : {};
  } catch {
    return {};
  }
};

const writeMap = (reviewId: number, map: Record<string, StoredFilterState>) => {
  try {
    const keys = Object.keys(map);
    if (keys.length > MAX_SAVED_STATES) {
      const trimmed: Record<string, StoredFilterState> = {};
      for (const k of keys.slice(keys.length - MAX_SAVED_STATES)) {
        trimmed[k] = map[k];
      }
      localStorage.setItem(storageKey(reviewId), JSON.stringify(trimmed));
      return;
    }
    localStorage.setItem(storageKey(reviewId), JSON.stringify(map));
  } catch {
    // Ignore storage quota/privacy-mode errors.
  }
};

const toSortedArray = (set: Set<string>): string[] | undefined => {
  if (set.size === 0) return undefined;
  return Array.from(set).sort();
};

const parseCsv = (raw: string | null): Set<string> => {
  if (!raw) return new Set();
  return new Set(raw.split(',').map((s) => s.trim()).filter(Boolean));
};

export function isFilterViewEmpty(view: ResolvedFilterView): boolean {
  return (
    view.deliveryView === 'all' &&
    view.skipCount === 0 &&
    view.sortMode === 'risk-flat' &&
    !hasActiveIssueFilters(view.filters)
  );
}

function parseCommonViewParams(searchParams: URLSearchParams): {
  deliveryView: DeliveryView;
  viewWithheld: boolean;
  skipCount: number;
  sortMode: SortMode;
} {
  const rawView = searchParams.get('view');
  const deliveryView: DeliveryView =
    rawView === 'withheld' || rawView === 'posted' || rawView === 'none' ? rawView : 'all';
  const viewWithheld = deliveryView === 'withheld';
  const rawSkip = parseInt(searchParams.get('skip') || '0', 10);
  const skipCount = viewWithheld && Number.isFinite(rawSkip) && rawSkip > 0 ? rawSkip : 0;
  const sortParam = searchParams.get('sort');
  const sortMode: SortMode =
    sortParam === 'risk-file' || sortParam === 'diff' || sortParam === 'risk-flat'
      ? sortParam
      : 'risk-flat';
  return { deliveryView, viewWithheld, skipCount, sortMode };
}

export function resolveFilterViewFromParams(
  reviewId: number,
  searchParams: URLSearchParams,
  filterTree?: FilterTreeNode[]
): ResolvedFilterView {
  const fParam = searchParams.get('f');
  const hideRaw = searchParams.get('hide');
  const bitmaskRaw =
    fParam ||
    (hideRaw && /^[0-9a-z]+(\.(w|p|n)(\.[0-9a-z]+)?)?$/i.test(hideRaw.trim()) && !hideRaw.includes(',') && !hideRaw.includes(':')
      ? hideRaw
      : null);

  const resolveFromIds = (
    ids: string[],
    tokenDelivery: DeliveryView = 'all',
    tokenSkip = 0
  ): ResolvedFilterView => {
    const common = parseCommonViewParams(searchParams);
    const deliveryView: DeliveryView = common.deliveryView !== 'all' ? common.deliveryView : tokenDelivery;
    const viewWithheld = deliveryView === 'withheld';
    const skipCount = viewWithheld ? (tokenSkip > 0 ? tokenSkip : common.skipCount) : 0;
    const { filters, scopedPairs } = decodeTreeHideToFilters(filterTree || [], ids);
    return { deliveryView, viewWithheld, skipCount, sortMode: common.sortMode, filters, scopedPairs };
  };

  if (bitmaskRaw && filterTree && filterTree.length > 0) {
    const { ids, deliveryView, skipCount: tokenSkip } = decodeHideToken(bitmaskRaw);
    return resolveFromIds(ids, deliveryView, tokenSkip);
  }

  if (hideRaw && filterTree && filterTree.length > 0) {
    const tokens = hideRaw.split(',').map((s) => s.trim()).filter(Boolean);
    return resolveFromIds(tokens);
  }

  const id = searchParams.get('id') || searchParams.get('fid');
  if (id) {
    const saved = readMap(reviewId)[id];
    if (saved) {
      const deliveryView: DeliveryView =
        saved.view === 'withheld' || saved.view === 'posted' ? saved.view : 'all';
      const viewWithheld = deliveryView === 'withheld';
      const skipCount = viewWithheld && typeof saved.skip === 'number' && saved.skip > 0 ? saved.skip : 0;
      const sortMode: SortMode =
        saved.sort === 'risk-file' || saved.sort === 'diff' || saved.sort === 'risk-flat'
          ? saved.sort
          : 'risk-flat';
      return {
        deliveryView,
        viewWithheld,
        skipCount,
        sortMode,
        filters: {
          disabledSeverities: new Set(saved.hide_severity || []),
          disabledConfidences: new Set(saved.hide_confidence || []),
          disabledTypes: new Set(saved.hide_type || []),
          disabledCategories: new Set(saved.hide_category || []),
          disabledSubcategories: new Set(saved.hide_subcategory || []),
          disabledTools: new Set(saved.hide_tool || []),
        },
      };
    }
  }

  const { deliveryView, viewWithheld, skipCount, sortMode } = parseCommonViewParams(searchParams);

  return {
    deliveryView,
    viewWithheld,
    skipCount,
    sortMode,
    filters: {
      disabledSeverities: parseCsv(searchParams.get('hide_severity')),
      disabledConfidences: parseCsv(searchParams.get('hide_confidence')),
      disabledTypes: parseCsv(searchParams.get('hide_type')),
      disabledCategories: parseCsv(searchParams.get('hide_category')),
      disabledSubcategories: parseCsv(searchParams.get('hide_subcategory')),
      disabledTools: parseCsv(searchParams.get('hide_tool')),
    },
  };
}

export function saveFilterViewToStorage(reviewId: number, view: ResolvedFilterView): string {
  const payload: StoredFilterState = {};
  if (view.deliveryView !== 'all') payload.view = view.deliveryView;
  if (view.deliveryView === 'withheld' && view.skipCount > 0) payload.skip = view.skipCount;
  if (view.sortMode !== 'risk-flat') payload.sort = view.sortMode;
  const hs = toSortedArray(view.filters.disabledSeverities);
  const hc = toSortedArray(view.filters.disabledConfidences);
  const ht = toSortedArray(view.filters.disabledTypes);
  const hcat = toSortedArray(view.filters.disabledCategories);
  const hsub = toSortedArray(view.filters.disabledSubcategories);
  const htl = toSortedArray(view.filters.disabledTools);
  if (hs) payload.hide_severity = hs;
  if (hc) payload.hide_confidence = hc;
  if (ht) payload.hide_type = ht;
  if (hcat) payload.hide_category = hcat;
  if (hsub) payload.hide_subcategory = hsub;
  if (htl) payload.hide_tool = htl;

  const serialized = JSON.stringify(payload);
  const map = readMap(reviewId);
  for (const [existingId, existingVal] of Object.entries(map)) {
    if (JSON.stringify(existingVal) === serialized) {
      return existingId;
    }
  }

  let nextNum = Object.keys(map).length + 1;
  while (map[String(nextNum)]) {
    nextNum += 1;
  }
  const newId = String(nextNum);
  map[newId] = payload;
  writeMap(reviewId, map);
  return newId;
}

export function defaultFilterView(): ResolvedFilterView {
  return {
    deliveryView: 'all',
    viewWithheld: false,
    skipCount: 0,
    sortMode: 'risk-flat',
    filters: createDefaultIssueFilters(),
  };
}

interface FlatTreeIndex {
  nodeMap: Map<number, Set<number>>;
  nodeById: Map<number, FilterTreeNode>;
  groupKeyById: Map<number, string>;
  leafByGroupAndKey: Map<string, number>;
}

const flatTreeCache = new WeakMap<FilterTreeNode[], FlatTreeIndex>();

export function flattenFilterTree(tree: FilterTreeNode[]): FlatTreeIndex {
  const cached = flatTreeCache.get(tree);
  if (cached) return cached;

  const nodeMap = new Map<number, Set<number>>();
  const nodeById = new Map<number, FilterTreeNode>();
  const groupKeyById = new Map<number, string>();
  const leafByGroupAndKey = new Map<string, number>();

  const walk = (node: FilterTreeNode, rootGroupKey: string) => {
    nodeById.set(node.id, node);
    groupKeyById.set(node.id, rootGroupKey);
    const set = new Set<number>(node.comments || []);
    if (node.children && node.children.length > 0) {
      for (const child of node.children) {
        const childSet = walk(child, rootGroupKey);
        childSet.forEach((idx) => set.add(idx));
      }
    }
    nodeMap.set(node.id, set);
    if (node.id !== 1 && node.id !== 30 && node.id !== 34 && node.id !== 38 && node.id !== 60) {
      leafByGroupAndKey.set(`${rootGroupKey}|${node.key.toLowerCase()}`, node.id);
    }
    return set;
  };

  for (const root of tree) {
    walk(root, root.key.toLowerCase());
  }
  const result = { nodeMap, nodeById, groupKeyById, leafByGroupAndKey };
  flatTreeCache.set(tree, result);
  return result;
}

export function computeScopedHiddenIndexes(
  tree: FilterTreeNode[] | undefined,
  scopedPairs: string[] | undefined
): Set<number> {
  const hidden = new Set<number>();
  if (!tree || tree.length === 0 || !scopedPairs || scopedPairs.length === 0) {
    return hidden;
  }
  const { nodeMap } = flattenFilterTree(tree);
  for (const pair of scopedPairs) {
    const parts = pair.split(':').map((p) => parseInt(p.trim(), 10));
    if (parts.length !== 2 || !Number.isFinite(parts[0]) || !Number.isFinite(parts[1])) {
      continue;
    }
    const left = nodeMap.get(parts[0]);
    const right = nodeMap.get(parts[1]);
    if (!left || !right) continue;
    left.forEach((idx) => {
      if (right.has(idx)) hidden.add(idx);
    });
  }
  return hidden;
}

export function encodeIdsToBase36Bitmask(ids: number[]): string {
  let mask = BigInt(0);
  for (const id of ids) {
    if (Number.isInteger(id) && id >= 0) {
      mask |= BigInt(1) << BigInt(id);
    }
  }
  return mask === BigInt(0) ? '' : mask.toString(36);
}

export function decodeBase36BitmaskToIds(encoded: string): string[] {
  const clean = encoded.trim().toLowerCase();
  if (!/^[0-9a-z]+$/.test(clean)) return [];
  try {
    let mask = BigInt(0);
    for (const ch of clean) {
      const digit = parseInt(ch, 36);
      if (Number.isNaN(digit)) return [];
      mask = mask * BigInt(36) + BigInt(digit);
    }
    const ids: string[] = [];
    let bit = 0;
    while (mask > BigInt(0)) {
      if ((mask & BigInt(1)) === BigInt(1)) {
        ids.push(String(bit));
      }
      mask >>= BigInt(1);
      bit += 1;
    }
    return ids;
  } catch {
    return [];
  }
}

export function encodeHideToken(
  numericIds: number[],
  deliveryView: DeliveryView = 'all',
  skipCount = 0
): string {
  const base = encodeIdsToBase36Bitmask(numericIds);
  if (deliveryView === 'all') {
    return base;
  }
  const maskPart = base || '0';
  const viewCode = deliveryView === 'withheld' ? 'w' : deliveryView === 'posted' ? 'p' : 'n';
  if (deliveryView === 'withheld' && skipCount > 0) {
    return `${maskPart}.${viewCode}.${skipCount.toString(36)}`;
  }
  return `${maskPart}.${viewCode}`;
}

export function decodeHideToken(encoded: string): {
  ids: string[];
  deliveryView: DeliveryView;
  skipCount: number;
} {
  const parts = encoded.trim().toLowerCase().split('.');
  if (parts.length > 3) {
    return { ids: [], deliveryView: 'all', skipCount: 0 };
  }
  const [maskPart = '', viewPart = '', skipPart = ''] = parts;
  if (viewPart && viewPart !== 'w' && viewPart !== 'p' && viewPart !== 'n') {
    return { ids: [], deliveryView: 'all', skipCount: 0 };
  }
  const ids = maskPart && maskPart !== '0' ? decodeBase36BitmaskToIds(maskPart) : [];
  const deliveryView: DeliveryView =
    viewPart === 'w' ? 'withheld' : viewPart === 'p' ? 'posted' : viewPart === 'n' ? 'none' : 'all';
  let skipCount = 0;
  if (deliveryView === 'withheld' && skipPart && /^[0-9a-z]+$/.test(skipPart)) {
    const parsed = parseInt(skipPart, 36);
    if (Number.isFinite(parsed) && parsed > 0) {
      skipCount = parsed;
    }
  }
  return { ids, deliveryView, skipCount };
}

export function encodeFiltersToTreeHide(tree: FilterTreeNode[], filters: IssueFilters): string[] {
  const { leafByGroupAndKey, nodeById } = flattenFilterTree(tree);
  const tokens: string[] = [];

  const pushMatched = (groupKey: string, values: Set<string>) => {
    values.forEach((val) => {
      const id = leafByGroupAndKey.get(`${groupKey}|${val.toLowerCase()}`);
      if (id !== undefined) tokens.push(String(id));
    });
  };

  pushMatched('severity', filters.disabledSeverities);
  pushMatched('confidence', filters.disabledConfidences);
  pushMatched('type', filters.disabledTypes);

  // Collapse Category -> Subcategories: if the parent category is disabled,
  // emit only the parent category ID and skip its child subcategory IDs.
  const coveredSubIDs = new Set<number>();
  filters.disabledCategories.forEach((catVal) => {
    const catID = leafByGroupAndKey.get(`classification|${catVal.toLowerCase()}`);
    if (catID !== undefined) {
      tokens.push(String(catID));
      const catNode = nodeById.get(catID);
      catNode?.children?.forEach((sub) => coveredSubIDs.add(sub.id));
    }
  });
  filters.disabledSubcategories.forEach((subVal) => {
    const subID = leafByGroupAndKey.get(`classification|${subVal.toLowerCase()}`);
    if (subID !== undefined && !coveredSubIDs.has(subID)) {
      tokens.push(String(subID));
    }
  });

  // Collapse SAST Tools parent (id 3) or individual SAST Category nodes when all children are disabled.
  const sastNode = nodeById.get(3);
  const sastToolIDs: number[] = [];
  const collectToolLeafs = (n: FilterTreeNode) => {
    if (!n.children || n.children.length === 0) {
      if (n.id !== 3) sastToolIDs.push(n.id);
      return;
    }
    n.children.forEach(collectToolLeafs);
  };
  if (sastNode) collectToolLeafs(sastNode);

  const disabledToolIDs: number[] = [];
  filters.disabledTools.forEach((val) => {
    const id = leafByGroupAndKey.get(`source|${val.toLowerCase()}`);
    if (id !== undefined) disabledToolIDs.push(id);
  });

  if (
    sastToolIDs.length > 0 &&
    sastToolIDs.every((id) => disabledToolIDs.includes(id))
  ) {
    tokens.push('3');
    for (const id of disabledToolIDs) {
      if (!sastToolIDs.includes(id)) tokens.push(String(id));
    }
  } else {
    for (const id of disabledToolIDs) tokens.push(String(id));
  }

  return Array.from(new Set(tokens));
}

export function decodeTreeHideToFilters(
  tree: FilterTreeNode[],
  tokens: string[]
): { filters: IssueFilters; scopedPairs: string[] } {
  const filters = createDefaultIssueFilters();
  const scopedPairs: string[] = [];
  const { nodeById, groupKeyById } = flattenFilterTree(tree);

  const applyNode = (node: FilterTreeNode, groupKey: string) => {
    if (groupKey === 'severity') {
      if (node.children && node.children.length > 0) {
        node.children.forEach((c) => applyNode(c, groupKey));
      } else {
        filters.disabledSeverities.add(node.key.toLowerCase());
      }
      return;
    }
    if (groupKey === 'confidence') {
      if (node.children && node.children.length > 0) {
        node.children.forEach((c) => applyNode(c, groupKey));
      } else {
        filters.disabledConfidences.add(node.key.toLowerCase());
      }
      return;
    }
    if (groupKey === 'type') {
      if (node.children && node.children.length > 0) {
        node.children.forEach((c) => applyNode(c, groupKey));
      } else {
        filters.disabledTypes.add(node.key.toLowerCase());
      }
      return;
    }
    if (groupKey === 'classification') {
      if (node.id === 60 && node.children) {
        node.children.forEach((c) => applyNode(c, groupKey));
        return;
      }
      if (node.children && node.children.length > 0) {
        filters.disabledCategories.add(node.key.toLowerCase());
        node.children.forEach((sub) => filters.disabledSubcategories.add(sub.key.toLowerCase()));
      } else {
        filters.disabledSubcategories.add(node.key.toLowerCase());
      }
      return;
    }
    if (groupKey === 'source') {
      if (node.children && node.children.length > 0) {
        node.children.forEach((c) => applyNode(c, groupKey));
      } else {
        filters.disabledTools.add(node.key.toLowerCase());
      }
    }
  };

  for (const tok of tokens) {
    if (tok.includes(':')) {
      scopedPairs.push(tok);
      continue;
    }
    const id = parseInt(tok, 10);
    if (!Number.isFinite(id)) continue;
    const node = nodeById.get(id);
    const groupKey = groupKeyById.get(id);
    if (node && groupKey) {
      applyNode(node, groupKey);
    }
  }

  return { filters, scopedPairs };
}
