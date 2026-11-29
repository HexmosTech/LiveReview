import React, { createContext, useContext, useEffect, useMemo, useRef, useState } from 'react';
import {
  ColumnDef,
  ColumnFiltersState,
  OnChangeFn,
  PaginationState,
  SortingState,
  getCoreRowModel,
  getFilteredRowModel,
  getPaginationRowModel,
  getSortedRowModel,
  useReactTable,
} from '@tanstack/react-table';
import { LuSearch } from 'react-icons/lu';
import { Badge, Icons, Input, MultiSelectPanel } from '../UIPrimitives';
import { ClientTable } from '../DataTable/ClientTable';
import {
  HeaderFilterPopover,
  SortIcon,
  SortableHeaderLabel,
  TruncatedWithTooltip,
  multiSelectFilterFn,
} from '../DataTable/HeaderControls';
import ToolInfoPopover, { ToolInfoItem } from './ToolInfoPopover';

export interface ToolsConfigTableItem extends ToolInfoItem {
  multiplier: number;
}

export interface ToolsConfigTableProps<T extends ToolsConfigTableItem> {
  tools: T[];
  loading: boolean;
  loadingLabel?: string;
  error?: string | null;
  onRetry?: () => void;
  emptyTitle?: string;
  emptyDescription?: string;
  isEnabled: (tool: T) => boolean;
  onToggle?: (tool: T) => void;
  canEdit: boolean;
  disabled?: boolean;
  multiplierHeader?: string;
  renderToolExtra?: (tool: T) => React.ReactNode;
}

const TOOL_COLUMN_WIDTHS = ['25%', '25%', '21%', '14%', '15%'];
const PAGE_SIZE_OPTIONS = [10, 20, 50];
const TEXT_MAX = 80;
const UNCATEGORIZED_VALUE = '__uncategorized__';

const truncate = (text: string, max: number): string =>
  text.length > max ? `${text.slice(0, max - 1)}…` : text;

interface ToolPopoverContextValue {
  hoveredInfoId: number | null;
  pinnedInfoId: number | null;
  openInfoOnHover: (toolId: number) => void;
  closeInfoOnLeave: (toolId: number) => void;
  togglePin: (toolId: number) => void;
}

const ToolPopoverContext = createContext<ToolPopoverContextValue | null>(null);

const ToolInfoTriggerCell: React.FC<{
  tool: ToolsConfigTableItem;
  openUpward: boolean;
}> = ({ tool, openUpward }) => {
  const ctx = useContext(ToolPopoverContext);
  if (!ctx) return null;
  return (
    <ToolInfoPopover
      tool={tool}
      openUpward={openUpward}
      isHovered={ctx.hoveredInfoId === tool.id}
      isPinned={ctx.pinnedInfoId === tool.id}
      onHoverStart={() => ctx.openInfoOnHover(tool.id)}
      onHoverEnd={() => ctx.closeInfoOnLeave(tool.id)}
      onTogglePin={() => ctx.togglePin(tool.id)}
    />
  );
};

/**
 * Shared client-side tools configuration table using the same ClientTable,
 * header filter popovers, sorting controls, and slate/blue color system as /reviews.
 */
export function ToolsConfigTable<T extends ToolsConfigTableItem>({
  tools,
  loading,
  loadingLabel = 'Loading available tools...',
  error = null,
  onRetry = () => {},
  emptyTitle = 'No tools registered',
  emptyDescription = 'Tools are not available at the moment.',
  isEnabled,
  onToggle,
  canEdit,
  disabled = false,
  multiplierHeader = 'Cost Multiplier',
  renderToolExtra,
}: ToolsConfigTableProps<T>) {
  const [sorting, setSorting] = useState<SortingState>([{ id: 'name', desc: false }]);
  const [columnFilters, setColumnFilters] = useState<ColumnFiltersState>([]);
  const [pagination, setPagination] = useState<PaginationState>({
    pageIndex: 0,
    pageSize: PAGE_SIZE_OPTIONS[0],
  });

  const [hoveredInfoId, setHoveredInfoId] = useState<number | null>(null);
  const [pinnedInfoId, setPinnedInfoId] = useState<number | null>(null);
  const closeHoverTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  const clearHoverTimer = () => {
    if (closeHoverTimerRef.current) {
      clearTimeout(closeHoverTimerRef.current);
      closeHoverTimerRef.current = null;
    }
  };

  useEffect(() => {
    const handleDocMouseDown = (event: MouseEvent) => {
      const target = event.target as HTMLElement | null;
      if (target && target.closest('[data-tool-info-root="true"]')) {
        return;
      }
      setPinnedInfoId(null);
      setHoveredInfoId(null);
    };
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        setPinnedInfoId(null);
        setHoveredInfoId(null);
      }
    };
    document.addEventListener('mousedown', handleDocMouseDown);
    document.addEventListener('keydown', handleKeyDown);
    return () => {
      clearHoverTimer();
      document.removeEventListener('mousedown', handleDocMouseDown);
      document.removeEventListener('keydown', handleKeyDown);
    };
  }, []);

  const categoryOptions = useMemo(() => {
    const unique = new Set<string>();
    let hasUncategorized = false;
    tools.forEach((tool) => {
      const cat = tool.category?.trim();
      if (cat) {
        unique.add(cat);
      } else {
        hasUncategorized = true;
      }
    });
    const opts = Array.from(unique)
      .sort((a, b) => a.localeCompare(b))
      .map((cat) => ({ value: cat, label: cat }));
    if (hasUncategorized) {
      opts.push({ value: UNCATEGORIZED_VALUE, label: 'Uncategorized' });
    }
    return opts;
  }, [tools]);

  const handleSortingChange: OnChangeFn<SortingState> = (updater) => {
    setSorting((prev) => (typeof updater === 'function' ? updater(prev) : updater));
    setPagination((prev) => ({ ...prev, pageIndex: 0 }));
  };

  const handleColumnFiltersChange: OnChangeFn<ColumnFiltersState> = (updater) => {
    setColumnFilters((prev) => (typeof updater === 'function' ? updater(prev) : updater));
    setPagination((prev) => ({ ...prev, pageIndex: 0 }));
  };

  const popoverContextValue = useMemo<ToolPopoverContextValue>(
    () => ({
      hoveredInfoId,
      pinnedInfoId,
      openInfoOnHover: (toolId: number) => {
        clearHoverTimer();
        setHoveredInfoId(toolId);
      },
      closeInfoOnLeave: (toolId: number) => {
        clearHoverTimer();
        closeHoverTimerRef.current = setTimeout(() => {
          setHoveredInfoId((prev) => (prev === toolId ? null : prev));
        }, 150);
      },
      togglePin: (toolId: number) => {
        setPinnedInfoId((prev) => (prev === toolId ? null : toolId));
      },
    }),
    [hoveredInfoId, pinnedInfoId],
  );

  const columns = useMemo<ColumnDef<T>[]>(
    () => [
      {
        id: 'name',
        size: 25,
        accessorFn: (tool) => tool.name.toLowerCase(),
        filterFn: (row, _columnId, filterValue: string) => {
          const q = (filterValue || '').trim().toLowerCase();
          if (!q) return true;
          const tool = row.original;
          return [tool.name, tool.use_case, tool.description, tool.category]
            .filter((v): v is string => Boolean(v))
            .some((v) => v.toLowerCase().includes(q));
        },
        header: ({ column }) => (
          <div className="flex items-center justify-between gap-2">
            <SortableHeaderLabel
              label="Tool"
              onToggle={column.getToggleSortingHandler()}
            />
            <div className="flex items-center gap-2">
              <SortIcon
                sorted={column.getIsSorted()}
                onToggle={column.getToggleSortingHandler()}
              />
              <HeaderFilterPopover icon={LuSearch} label="Search tools">
                <Input
                  placeholder="Search tool or use case..."
                  value={(column.getFilterValue() as string) ?? ''}
                  onChange={(e) => column.setFilterValue(e.target.value || undefined)}
                  icon={<Icons.Search />}
                  aria-label="Search tools"
                  className="text-sm"
                />
              </HeaderFilterPopover>
            </div>
          </div>
        ),
        cell: ({ row, table }) => {
          const tool = row.original;
          const visibleRows = table.getRowModel().rows;
          const visibleIdx = visibleRows.findIndex((r) => r.id === row.id);
          const openUpward = visibleRows.length > 3 && visibleIdx >= visibleRows.length - 2;
          return (
            <div className="flex items-center gap-2 min-w-0">
              <span className="font-medium text-white text-sm truncate">
                {tool.name}
              </span>
              <ToolInfoTriggerCell tool={tool} openUpward={openUpward} />
              {renderToolExtra?.(tool)}
            </div>
          );
        },
      },
      {
        id: 'use_case',
        size: 25,
        accessorFn: (tool) => (tool.use_case || '').toLowerCase(),
        enableColumnFilter: false,
        header: ({ column }) => (
          <div className="flex items-center justify-between gap-2">
            <SortableHeaderLabel
              label="Use Case"
              onToggle={column.getToggleSortingHandler()}
            />
            <SortIcon
              sorted={column.getIsSorted()}
              onToggle={column.getToggleSortingHandler()}
            />
          </div>
        ),
        cell: ({ row }) => {
          const text = row.original.use_case || 'General Analysis';
          return (
            <TruncatedWithTooltip text={text} max={TEXT_MAX}>
              <div className="min-w-0 truncate text-sm text-slate-300">
                {truncate(text, TEXT_MAX)}
              </div>
            </TruncatedWithTooltip>
          );
        },
      },
      {
        id: 'category',
        size: 21,
        accessorFn: (tool) => tool.category?.trim() || UNCATEGORIZED_VALUE,
        filterFn: multiSelectFilterFn,
        header: ({ column }) => (
          <div className="flex items-center justify-between gap-2">
            <SortableHeaderLabel
              label="Category"
              onToggle={column.getToggleSortingHandler()}
            />
            <div className="flex items-center gap-2">
              <SortIcon
                sorted={column.getIsSorted()}
                onToggle={column.getToggleSortingHandler()}
              />
              <HeaderFilterPopover label="Filter categories">
                <MultiSelectPanel
                  label="Categories"
                  value={(column.getFilterValue() as string) ?? ''}
                  onChange={(v) => column.setFilterValue(v || undefined)}
                  options={categoryOptions}
                />
              </HeaderFilterPopover>
            </div>
          </div>
        ),
        cell: ({ row }) => {
          const cat = row.original.category?.trim();
          if (!cat) {
            return <span className="text-slate-500">—</span>;
          }
          return (
            <span className="inline-flex items-center rounded-md border border-slate-600 bg-slate-800/70 px-2.5 py-0.5 text-xs font-medium text-slate-200">
              {cat}
            </span>
          );
        },
      },
      {
        id: 'multiplier',
        size: 14,
        accessorFn: (tool) => Number(tool.multiplier),
        enableColumnFilter: false,
        header: ({ column }) => (
          <div className="flex items-center justify-between gap-2">
            <SortableHeaderLabel
              label={multiplierHeader}
              onToggle={column.getToggleSortingHandler()}
            />
            <SortIcon
              sorted={column.getIsSorted()}
              onToggle={column.getToggleSortingHandler()}
            />
          </div>
        ),
        cell: ({ row }) => (
          <span className="text-sm font-semibold text-slate-300 tabular-nums">
            {Number(row.original.multiplier).toFixed(1)}×
          </span>
        ),
      },
      {
        id: 'status',
        size: 15,
        accessorFn: (tool) => (isEnabled(tool) ? 'enabled' : 'disabled'),
        filterFn: multiSelectFilterFn,
        header: ({ column }) => (
          <div className="flex items-center justify-between gap-2">
            <SortableHeaderLabel
              label="Status"
              onToggle={column.getToggleSortingHandler()}
            />
            <div className="flex items-center gap-2">
              <SortIcon
                sorted={column.getIsSorted()}
                onToggle={column.getToggleSortingHandler()}
              />
              <HeaderFilterPopover label="Filter statuses">
                <MultiSelectPanel
                  label="Statuses"
                  value={(column.getFilterValue() as string) ?? ''}
                  onChange={(v) => column.setFilterValue(v || undefined)}
                  options={[
                    { value: 'enabled', label: 'Enabled' },
                    { value: 'disabled', label: 'Disabled' },
                  ]}
                />
              </HeaderFilterPopover>
            </div>
          </div>
        ),
        cell: ({ row }) => {
          const tool = row.original;
          const active = isEnabled(tool);
          return (
            <div className="flex justify-end">
              {canEdit && onToggle ? (
                <button
                  type="button"
                  role="switch"
                  aria-checked={active}
                  aria-label={`Toggle ${tool.name}`}
                  onClick={() => onToggle(tool)}
                  disabled={disabled}
                  className={`relative inline-flex h-6 w-11 items-center rounded-full transition-colors duration-200 focus:outline-none focus:ring-2 focus:ring-blue-500 focus:ring-offset-2 focus:ring-offset-[#1F2836] ${
                    active ? 'bg-blue-600' : 'bg-slate-700'
                  } ${disabled ? 'opacity-50 cursor-not-allowed' : 'cursor-pointer'}`}
                >
                  <span
                    className={`inline-block h-4 w-4 transform rounded-full bg-white transition-transform duration-200 ${
                      active ? 'translate-x-6' : 'translate-x-1'
                    }`}
                  />
                </button>
              ) : (
                <Badge variant={active ? 'success' : 'default'}>
                  {active ? 'Enabled' : 'Disabled'}
                </Badge>
              )}
            </div>
          );
        },
      },
    ],
    [
      canEdit,
      categoryOptions,
      disabled,
      isEnabled,
      multiplierHeader,
      onToggle,
      renderToolExtra,
    ],
  );

  const table = useReactTable({
    data: tools,
    columns,
    getCoreRowModel: getCoreRowModel(),
    getFilteredRowModel: getFilteredRowModel(),
    getSortedRowModel: getSortedRowModel(),
    getPaginationRowModel: getPaginationRowModel(),
    autoResetPageIndex: false,
    state: { sorting, columnFilters, pagination },
    onSortingChange: handleSortingChange,
    onColumnFiltersChange: handleColumnFiltersChange,
    onPaginationChange: setPagination,
    columnResizeMode: 'onChange',
    enableColumnResizing: true,
  });

  return (
    <ToolPopoverContext.Provider value={popoverContextValue}>
      <ClientTable
        table={table}
        columnWidths={TOOL_COLUMN_WIDTHS}
        enableColumnResizing
        loading={loading}
        loadingLabel={loadingLabel}
        error={error}
        onRetry={onRetry}
        isEmpty={!loading && tools.length === 0}
        empty={{
          title: emptyTitle,
          description: emptyDescription,
        }}
        pageSizeOptions={PAGE_SIZE_OPTIONS}
      />
    </ToolPopoverContext.Provider>
  );
}

export default ToolsConfigTable;
