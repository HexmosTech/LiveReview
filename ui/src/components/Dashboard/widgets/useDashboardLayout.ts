import { useCallback, useEffect, useRef, useState } from 'react';
import type { Layout } from 'react-grid-layout/legacy';
import { WIDGET_REGISTRY, WidgetDefinition } from './registry';
import { useOrgContext } from '../../../hooks/useOrgContext';
import { isCloudMode } from '../../../utils/deploymentMode';

const STORAGE_VERSION = 2;

interface StoredDashboardLayout {
    version: number;
    layout: Layout;
    widgetIds: string[];
}

// Matches the existing `lr_<feature>_${user.id}` localStorage convention already used
// elsewhere on the Dashboard (see onboarding-stepper / connector-warning dismissal).
const storageKeyFor = (userId?: number | string): string =>
    userId ? `lr_dashboard_layout_${userId}` : 'lr_dashboard_layout';

const defaultLayout = (): Layout =>
    WIDGET_REGISTRY.map((widget) => ({
        i: widget.id,
        x: widget.defaultLayout.x,
        y: widget.defaultLayout.y,
        w: widget.defaultLayout.w,
        h: widget.defaultLayout.h,
        minW: widget.minW,
        minH: widget.minH,
    }));

const defaultWidgetIds = (): string[] => WIDGET_REGISTRY.map((widget) => widget.id);

function loadStored(key: string): StoredDashboardLayout | null {
    try {
        const raw = localStorage.getItem(key);
        if (!raw) return null;
        const parsed = JSON.parse(raw);
        if (
            !parsed ||
            parsed.version !== STORAGE_VERSION ||
            !Array.isArray(parsed.layout) ||
            !Array.isArray(parsed.widgetIds)
        ) {
            return null;
        }
        return parsed as StoredDashboardLayout;
    } catch {
        return null;
    }
}

function saveStored(key: string, data: StoredDashboardLayout): void {
    try {
        localStorage.setItem(key, JSON.stringify(data));
    } catch {
        // no-op: keep the dashboard functional when localStorage is unavailable
    }
}

// Merge any new widgets (or widgets whose layout entry was dropped/corrupted) from the registry.
function resolveLayout(stored: StoredDashboardLayout | null): Layout {
    if (!stored) return defaultLayout();
    const registryById = new Map(WIDGET_REGISTRY.map((w) => [w.id, w]));
    const repaired = stored.layout
        .filter((item) => registryById.has(item.i))
        .map((item) => {
            const def = registryById.get(item.i)!;
            const minW = def.minW ?? 1;
            const minH = def.minH ?? 1;
            return {
                ...item,
                w: item.w < minW ? def.defaultLayout.w : item.w,
                h: item.h < minH ? def.defaultLayout.h : item.h,
                minW,
                minH,
            };
        });
    const layoutIds = new Set(repaired.map((item) => item.i));
    const missingWidgets = WIDGET_REGISTRY.filter((w) => !layoutIds.has(w.id));
    if (missingWidgets.length === 0) return repaired;
    return [
        ...repaired,
        ...missingWidgets.map((w) => ({
            i: w.id,
            x: w.defaultLayout.x,
            y: w.defaultLayout.y,
            w: w.defaultLayout.w,
            h: w.defaultLayout.h,
            minW: w.minW,
            minH: w.minH,
        })),
    ];
}

// Merge new registry widget IDs into the saved list, then sort to match
// registry order so new widgets appear at their intended position (not appended at end).
function resolveWidgetIds(stored: StoredDashboardLayout | null): string[] {
    if (!stored) return defaultWidgetIds();
    const savedIds = new Set(stored.widgetIds);
    const newIds = WIDGET_REGISTRY.filter((w) => !savedIds.has(w.id)).map((w) => w.id);
    if (newIds.length === 0) return stored.widgetIds;
    const merged = [...stored.widgetIds, ...newIds];
    const registryOrder = WIDGET_REGISTRY.map((w) => w.id);
    merged.sort((a, b) => registryOrder.indexOf(a) - registryOrder.indexOf(b));
    return merged;
}

export function useDashboardLayout(userId?: number | string) {
    const storageKey = storageKeyFor(userId);
    const [layout, setLayout] = useState<Layout>(() => resolveLayout(loadStored(storageKey)));
    const [widgetIds, setWidgetIds] = useState<string[]>(() => resolveWidgetIds(loadStored(storageKey)));
    const loadedKeyRef = useRef(storageKey);

    // userId is undefined until /auth/me resolves, so re-read once the real
    // per-user key is known - otherwise the saved layout is never restored.
    useEffect(() => {
        if (loadedKeyRef.current === storageKey) return;
        loadedKeyRef.current = storageKey;
        const stored = loadStored(storageKey);
        setLayout(resolveLayout(stored));
        setWidgetIds(resolveWidgetIds(stored));
    }, [storageKey]);

    const [editMode, setEditMode] = useState(false);
    const saveTimerRef = useRef<number | null>(null);

    const persist = useCallback((nextLayout: Layout, nextWidgetIds: string[]) => {
        if (saveTimerRef.current) window.clearTimeout(saveTimerRef.current);
        saveTimerRef.current = window.setTimeout(() => {
            saveStored(storageKey, { version: STORAGE_VERSION, layout: nextLayout, widgetIds: nextWidgetIds });
        }, 300);
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [storageKey]);

    const handleLayoutChange = useCallback((nextLayout: Layout) => {
        setLayout((prev) => {
            const allowedIds = new Set(widgetIds);
            const byId = new Map(prev.map((item) => [item.i, item]));
            nextLayout.forEach((item) => byId.set(item.i, item));
            const merged = Array.from(byId.values()).filter((item) => allowedIds.has(item.i));
            persist(merged, widgetIds);
            return merged;
        });
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [persist, widgetIds]);

    const removeWidget = useCallback((id: string) => {
        setWidgetIds((prev) => {
            const next = prev.filter((widgetId) => widgetId !== id);
            persist(layout, next);
            return next;
        });
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [layout, persist]);

    const addWidget = useCallback((id: string) => {
        setWidgetIds((prev) => {
            if (prev.includes(id)) return prev;
            const next = [...prev, id];
            const definition = WIDGET_REGISTRY.find((widget) => widget.id === id);
            const nextLayout: Layout = definition
                ? [...layout, {
                    i: id,
                    x: definition.defaultLayout.x,
                    y: definition.defaultLayout.y,
                    w: definition.defaultLayout.w,
                    h: definition.defaultLayout.h,
                    minW: definition.minW,
                    minH: definition.minH,
                }]
                : layout;
            setLayout(nextLayout);
            persist(nextLayout, next);
            return next;
        });
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [layout, persist]);

    const resetLayout = useCallback(() => {
        try { localStorage.removeItem(storageKey); } catch { /* no-op */ }
        setLayout(defaultLayout());
        setWidgetIds(defaultWidgetIds());
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [storageKey]);

    const { isPaidPlan } = useOrgContext();
    const isCloud = isCloudMode();
    const isToolsVisible = isCloud && Boolean(isPaidPlan);
    const isWidgetAllowed = (id: string): boolean => {
        if (id === 'tools-usage-widget' || id === 'sast-credits-widget') return isToolsVisible;
        if (id === 'loc-quota-widget') return isCloud;
        return true;
    };

    const activeWidgets: WidgetDefinition[] = widgetIds
        .map((id) => WIDGET_REGISTRY.find((widget) => widget.id === id))
        .filter((widget): widget is WidgetDefinition => Boolean(widget))
        .filter((widget) => isWidgetAllowed(widget.id));

    const activeWidgetIds = new Set(activeWidgets.map((widget) => widget.id));
    const layoutById = new Map(layout.map((item) => [item.i, item]));
    const activeLayout: Layout = activeWidgets.map((widget) => {
        const existing = layoutById.get(widget.id);
        if (existing) return existing;
        return {
            i: widget.id,
            x: widget.defaultLayout.x,
            y: widget.defaultLayout.y,
            w: widget.defaultLayout.w,
            h: widget.defaultLayout.h,
            minW: widget.minW,
            minH: widget.minH,
        };
    });

    const hiddenWidgets: WidgetDefinition[] = WIDGET_REGISTRY.filter(
        (widget) => !activeWidgetIds.has(widget.id) && !widgetIds.includes(widget.id)
    ).filter((widget) => isWidgetAllowed(widget.id));

    return {
        layout: activeLayout,
        activeWidgets,
        hiddenWidgets,
        editMode,
        setEditMode,
        handleLayoutChange,
        removeWidget,
        addWidget,
        resetLayout,
    };
}
