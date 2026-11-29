import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { ColumnDef, PaginationState, getCoreRowModel, useReactTable } from '@tanstack/react-table';
import apiClient from '../../api/apiClient';
import { Button } from '../UIPrimitives';
import { ClientTable } from '../DataTable/ClientTable';
import { ConfirmModal } from '../ConfirmModal';
import { useToast } from '../NotificationToast';

// Super admin (Cloud): every AppSumo license, with the support actions that would otherwise need SQL —
// unbind (org back to Free), move to another org, and correct the tier. Server-side pagination.

type AdminLicense = {
    license_key: string;
    tier: number | null;
    status: string;
    org_id: number | null;
    org_name: string;
    superseded_by: string;
    claimed_at: string | null;
    source: string;
    test: boolean;
    updated_at: string;
};

const COLUMN_WIDTHS = ['24%', '8%', '12%', '22%', '14%', '20%'];
const pageSizeOptions = [20, 50, 100];
const chip = 'inline-flex items-center px-2.5 py-0.5 rounded-full text-xs font-medium';
const statusChip: Record<string, string> = {
    active: 'bg-green-900/20 text-green-300',
    inactive: 'bg-amber-900/20 text-amber-300',
    deactivated: 'bg-red-900/20 text-red-300',
};
const headerLabel = (text: string) => () => <span className="font-semibold text-slate-300 uppercase tracking-wide text-xs">{text}</span>;

type PendingAction =
    | { kind: 'unbind'; row: AdminLicense }
    | { kind: 'rebind'; row: AdminLicense; orgId: string }
    | { kind: 'tier'; row: AdminLicense; tier: string };

const AppSumoLicensesAdmin: React.FC = () => {
    const { showToast, ToastContainer } = useToast();
    const [rows, setRows] = useState<AdminLicense[]>([]);
    const [total, setTotal] = useState(0);
    const [loading, setLoading] = useState(true);
    const [error, setError] = useState<string | null>(null);
    const [pagination, setPagination] = useState<PaginationState>({ pageIndex: 0, pageSize: pageSizeOptions[0] });
    const [pending, setPending] = useState<PendingAction | null>(null);
    const paginationRef = useRef(pagination);
    paginationRef.current = pagination;

    const load = useCallback(async () => {
        const { pageIndex, pageSize } = paginationRef.current;
        setLoading(true);
        setError(null);
        try {
            const res = await apiClient.get<{ licenses: AdminLicense[]; total: number }>(
                `/admin/appsumo/licenses?limit=${pageSize}&offset=${pageIndex * pageSize}`,
            );
            setRows(res.licenses || []);
            setTotal(res.total || 0);
        } catch (err: any) {
            setError(err?.message || 'Failed to load AppSumo licenses');
        } finally {
            setLoading(false);
        }
    }, []);

    useEffect(() => {
        load();
    }, [load, pagination.pageIndex, pagination.pageSize]);

    const runPending = async () => {
        if (!pending) return;
        const key = encodeURIComponent(pending.row.license_key);
        try {
            if (pending.kind === 'unbind') {
                await apiClient.post(`/admin/appsumo/licenses/${key}/unbind`, {});
                showToast('License unbound successfully', 'success');
            } else if (pending.kind === 'rebind') {
                await apiClient.post(`/admin/appsumo/licenses/${key}/rebind`, { org_id: Number(pending.orgId) });
                showToast('License moved successfully', 'success');
            } else {
                await apiClient.post(`/admin/appsumo/licenses/${key}/tier`, { tier: Number(pending.tier) });
                showToast('Tier updated successfully', 'success');
            }
            setPending(null);
            load();
        } catch (err: any) {
            showToast(err?.data?.message || err?.message || 'Failed to update license', 'error');
        }
    };

    const columns = useMemo<ColumnDef<AdminLicense>[]>(
        () => [
            {
                id: 'key',
                header: headerLabel('License'),
                cell: ({ row }) => (
                    <span className="font-mono text-xs text-slate-300" title={row.original.license_key}>
                        …{row.original.license_key.slice(-12)}
                        {row.original.test && <span className={`${chip} ml-2 bg-blue-900/20 text-blue-300`}>test</span>}
                    </span>
                ),
            },
            { id: 'tier', header: headerLabel('Tier'), cell: ({ row }) => <span className="text-white">{row.original.tier ?? '—'}</span> },
            {
                id: 'status',
                header: headerLabel('Status'),
                cell: ({ row }) => (
                    <span className={`${chip} ${statusChip[row.original.status] || 'bg-slate-700 text-slate-300'}`}>
                        {row.original.superseded_by ? 'superseded' : row.original.status}
                    </span>
                ),
            },
            {
                id: 'org',
                header: headerLabel('Organization'),
                cell: ({ row }) =>
                    row.original.org_id ? (
                        <span className="text-slate-200">
                            {row.original.org_name || 'Org'} <span className="text-slate-500">#{row.original.org_id}</span>
                        </span>
                    ) : (
                        <span className="text-slate-500">Not claimed</span>
                    ),
            },
            {
                id: 'claimed',
                header: headerLabel('Claimed'),
                cell: ({ row }) => <span className="text-slate-400 text-xs">{row.original.claimed_at ? new Date(row.original.claimed_at).toLocaleDateString() : '—'}</span>,
            },
            {
                id: 'actions',
                header: headerLabel('Actions'),
                cell: ({ row }) => {
                    const r = row.original;
                    const usable = r.status !== 'deactivated' && !r.superseded_by;
                    return (
                        <div className="flex flex-wrap gap-2">
                            {r.org_id && usable && (
                                <Button size="sm" variant="ghost" onClick={() => setPending({ kind: 'unbind', row: r })}>
                                    Unbind
                                </Button>
                            )}
                            {usable && (
                                <Button size="sm" variant="ghost" onClick={() => setPending({ kind: 'rebind', row: r, orgId: '' })}>
                                    Move
                                </Button>
                            )}
                            <Button size="sm" variant="ghost" onClick={() => setPending({ kind: 'tier', row: r, tier: String(r.tier || 1) })}>
                                Tier
                            </Button>
                        </div>
                    );
                },
            },
        ],
        [],
    );

    const table = useReactTable({
        data: rows,
        columns,
        getCoreRowModel: getCoreRowModel(),
        manualPagination: true,
        pageCount: Math.max(1, Math.ceil(total / pagination.pageSize)),
        state: { pagination },
        onPaginationChange: setPagination,
    });

    return (
        <div className="space-y-3">
            <ToastContainer />
            <div>
                <h2 className="text-lg font-semibold text-white">AppSumo licenses</h2>
                <p className="text-sm text-slate-400">Lifetime licenses sold on AppSumo. Support actions are audited.</p>
            </div>
            {pending && pending.kind !== 'unbind' && (
                <div className="bg-slate-800 border border-slate-700 rounded-lg p-4 space-y-3">
                    <p className="text-sm text-slate-300">
                        {pending.kind === 'rebind'
                            ? 'Attach this license to another organization. If it is bound now, its current organization moves to the Free plan.'
                            : 'Correct this license’s tier. A bound organization moves to the matching plan immediately.'}{' '}
                        <span className="font-mono text-xs text-slate-400">…{pending.row.license_key.slice(-12)}</span>
                    </p>
                    <div className="flex flex-wrap items-center gap-3">
                        {pending.kind === 'rebind' ? (
                            <input
                                type="number"
                                min={1}
                                placeholder="Organization ID"
                                className="w-48 rounded-md bg-slate-900 border border-slate-600 px-3 py-2 text-sm text-white"
                                value={pending.orgId}
                                onChange={(e) => setPending({ ...pending, orgId: e.target.value })}
                            />
                        ) : (
                            <select
                                className="w-48 rounded-md bg-slate-900 border border-slate-600 px-3 py-2 text-sm text-white"
                                value={pending.tier}
                                onChange={(e) => setPending({ ...pending, tier: e.target.value })}
                            >
                                {[1, 2, 3, 4].map((t) => (
                                    <option key={t} value={t}>
                                        Tier {t}
                                    </option>
                                ))}
                            </select>
                        )}
                        <Button
                            size="sm"
                            variant="primary"
                            disabled={pending.kind === 'rebind' && !(Number(pending.orgId) > 0)}
                            onClick={runPending}
                        >
                            Save
                        </Button>
                        <Button size="sm" variant="ghost" onClick={() => setPending(null)}>
                            Cancel
                        </Button>
                    </div>
                </div>
            )}
            <ClientTable
                table={table}
                columnWidths={COLUMN_WIDTHS}
                loading={loading}
                loadingLabel="Loading AppSumo licenses..."
                error={error}
                onRetry={load}
                isEmpty={!loading && total === 0}
                empty={{ title: 'No AppSumo licenses yet', description: 'Licenses appear here once AppSumo sends a purchase or a buyer redeems.' }}
                pageSizeOptions={pageSizeOptions}
                manualTotal={total}
            />
            <ConfirmModal
                show={pending?.kind === 'unbind'}
                title="Unbind AppSumo license"
                message={`Detach this license from "${pending?.row.org_name || 'its organization'}"? That organization moves to the Free plan, and the license can be claimed again.`}
                confirmText="Unbind"
                type="danger"
                onConfirm={runPending}
                onCancel={() => setPending(null)}
            />
        </div>
    );
};

export default AppSumoLicensesAdmin;
