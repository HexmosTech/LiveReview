import React, { useState, useEffect, useCallback } from 'react';
import { useOrgContext } from '../../hooks/useOrgContext';
import apiClient from '../../api/apiClient';
import { queryClient } from '../../api/queryClient';
import { DASHBOARD_QUERY_KEY } from '../../api/dashboard';
import { Alert, Button } from '../../components/UIPrimitives';
import ToolsConfigTable from '../../components/tools/ToolsConfigTable';

export interface Tool {
	id: number;
	name: string;
	description: string;
	lambda_arn: string;
	multiplier: number;
	use_case: string;
	category?: string;
	docs_url?: string;
	enabled: boolean;
}

interface ListToolsResponse {
	tools: Tool[];
}

const DEFAULT_TOOL_CREDITS_LIMIT = 50000;

const formatCompactNumber = (num: number): string => {
	return num.toLocaleString(undefined, { notation: 'compact', maximumFractionDigits: 1 });
};

const ThirdPartyToolsTab: React.FC = () => {
	const { currentOrg, canManageCurrentOrg } = useOrgContext();
	const isOwner = Boolean(canManageCurrentOrg);

	const [tools, setTools] = useState<Tool[]>([]);
	const [loading, setLoading] = useState(true);
	const [saving, setSaving] = useState(false);
	const [error, setError] = useState<string | null>(null);
	const [success, setSuccess] = useState<string | null>(null);
	const [localEnabled, setLocalEnabled] = useState<Record<number, boolean>>({});
	const [creditUsage, setCreditUsage] = useState<{ used: number; limit: number } | null>(null);

	useEffect(() => {
		loadTools();
	}, [currentOrg?.id]);

	const loadTools = async () => {
		if (!currentOrg) return;
		setLoading(true);
		setError(null);
		try {
			const [toolsRes, usageRes] = await Promise.all([
				apiClient.get<ListToolsResponse>(`/orgs/${currentOrg.id}/tools`),
				apiClient.get<any>('/billing/usage/summary', { headers: { 'X-Org-Context': String(currentOrg.id) } }).catch((): null => null),
			]);
			const fetchedTools = toolsRes.tools || [];
			setTools(fetchedTools);

			const initialMap: Record<number, boolean> = {};
			fetchedTools.forEach(t => {
				initialMap[t.id] = t.enabled;
			});
			setLocalEnabled(initialMap);
			if (usageRes && typeof usageRes.tool_credits_used_month === 'number') {
				setCreditUsage({
					used: usageRes.tool_credits_used_month,
					limit: typeof usageRes.tool_credits_limit_month === 'number' ? usageRes.tool_credits_limit_month : DEFAULT_TOOL_CREDITS_LIMIT,
				});
			} else {
				setCreditUsage({
					used: 0,
					limit: DEFAULT_TOOL_CREDITS_LIMIT,
				});
			}
		} catch (err: any) {
			setError(err.message || 'Failed to load tools');
		} finally {
			setLoading(false);
		}
	};

	const isToolEnabled = useCallback((tool: Tool) => Boolean(localEnabled[tool.id]), [localEnabled]);

	const handleToggleTool = useCallback((tool: Tool) => {
		setLocalEnabled(prev => ({
			...prev,
			[tool.id]: !prev[tool.id]
		}));
	}, []);

	const handleSaveChanges = async () => {
		if (!currentOrg || !isOwner) return;

		setSaving(true);
		setError(null);
		setSuccess(null);

		const changedTools = tools.filter(t => localEnabled[t.id] !== t.enabled);

		try {
			await Promise.all(
				changedTools.map(t =>
					apiClient.put(`/orgs/${currentOrg.id}/tools/${t.id}`, {
						enabled: localEnabled[t.id]
					})
				)
			);

			setTools(prev => prev.map(t => ({
				...t,
				enabled: localEnabled[t.id]
			})));
			queryClient.invalidateQueries({ queryKey: DASHBOARD_QUERY_KEY });

			setSuccess('Successfully saved tool configurations');
			setTimeout(() => setSuccess(null), 3000);
		} catch (err: any) {
			setError(err.message || 'Failed to save tool configurations. Please reload.');
		} finally {
			setSaving(false);
		}
	};

	if (!currentOrg) {
		return (
			<div className="p-4">
				<Alert variant="warning">
					Please select an organization to view tools.
				</Alert>
			</div>
		);
	}

	const enabledToolsCount = tools.filter(t => localEnabled[t.id]).length;
	const rawTotalMultiplier = tools.reduce((acc, t) => acc + (localEnabled[t.id] ? Number(t.multiplier) : 0), 0);
	const totalMultiplier = Number(rawTotalMultiplier.toFixed(2));
	const totalCreditPool = creditUsage?.limit ?? DEFAULT_TOOL_CREDITS_LIMIT;
	const creditsUsed = creditUsage?.used ?? 0;
	const remainingCredits = Math.max(0, totalCreditPool - creditsUsed);
	const estimatedReviews = totalMultiplier > 0 ? Math.floor(remainingCredits / totalMultiplier) : 0;
	const hasChanges = tools.some(t => localEnabled[t.id] !== t.enabled);
	const remainingLabel = formatCompactNumber(remainingCredits);
	const exampleTool = tools.find(t => Math.abs(t.multiplier - 1.0) < 0.01)
		|| (tools.length > 0 ? tools.reduce((min, t) => t.multiplier < min.multiplier ? t : min, tools[0]) : null);
	const exampleToolLabel = exampleTool ? `${exampleTool.name} at ` : 'baseline ';
	const exampleToolMultiplier = exampleTool ? Number(exampleTool.multiplier) : 1.0;
	const exampleToolCapacity = exampleToolMultiplier > 0 ? Math.floor(remainingCredits / exampleToolMultiplier) : Math.floor(remainingCredits);

	return (
		<div className="space-y-6">
			<div>
				<h3 className="text-lg font-medium text-white mb-2">SAST Tools</h3>
				<p className="text-sm text-slate-300">
					Enable external linters and security scanners to run concurrently as parallel Lambda functions alongside your AI reviews.
				</p>
			</div>

			{/* Cost Explanation Card */}
			<div className="bg-[#1F2836] border border-slate-700 rounded-lg p-5 shadow-sm">
				<div className="flex flex-wrap items-center justify-between gap-2 mb-2">
					<h4 className="text-sm font-semibold text-white flex items-center">
						<svg className="w-4 h-4 mr-2 text-blue-400" fill="none" viewBox="0 0 24 24" stroke="currentColor">
							<path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M13 16h-1v-4h-1m1-4h.01M21 12a9 9 0 11-18 0 9 9 0 0118 0z" />
						</svg>
						Credit Pool & Limits
					</h4>
					<span className="text-xs text-slate-400">
						<strong className="text-white font-medium">{remainingCredits.toLocaleString(undefined, { minimumFractionDigits: 1, maximumFractionDigits: 1 })}</strong> / {totalCreditPool.toLocaleString()} credits remaining
					</span>
				</div>
				<p className="text-xs text-slate-300 leading-relaxed mb-3">
					Each tool invocation deducts credits from your organization's monthly <strong>{totalCreditPool.toLocaleString()} credit budget</strong>. 
					The credit cost of a review is equal to the sum of the multipliers of all enabled tools (<strong>Total Multiplier: {totalMultiplier.toFixed(1)}×</strong>). 
					Based on your current configuration and credit balance ({creditsUsed.toLocaleString(undefined, { minimumFractionDigits: 1, maximumFractionDigits: 1 })} credits used this month), your remaining pool allows for up to{' '}
					<strong className="text-amber-400">
						{totalMultiplier > 0 
							? `~${estimatedReviews.toLocaleString()} overall reviews with this setting` 
							: `~${exampleToolCapacity.toLocaleString()} tool runs (e.g. ${exampleToolLabel}${exampleToolMultiplier.toFixed(1)}×)`}
					</strong>{' '}
					before exhausting the budget.
				</p>
				<div className="w-full bg-slate-900 rounded-full h-1.5 overflow-hidden">
					<div
						className="bg-blue-500 h-1.5 rounded-full transition-all duration-300"
						style={{ width: `${Math.min(100, Math.max(0, (creditsUsed / totalCreditPool) * 100))}%` }}
					/>
				</div>
			</div>

			{error && (
				<Alert variant="error" onClose={() => setError(null)}>
					{error}
				</Alert>
			)}

			{success && (
				<Alert variant="success" onClose={() => setSuccess(null)}>
					{success}
				</Alert>
			)}

			{/* Cost Summary Bar */}
			<div className="grid grid-cols-1 md:grid-cols-3 gap-4 bg-[#1F2836] border border-slate-700 rounded-lg p-5 shadow-sm">
				<div className="flex flex-col justify-between space-y-1.5">
					<span className="text-xs font-semibold text-slate-400 uppercase tracking-wider">Enabled Tools</span>
					<div className="flex items-baseline space-x-1.5">
						<span className="text-3xl font-bold text-white transition-all duration-300 tabular-nums">
							{enabledToolsCount}
						</span>
						<span className="text-sm font-medium text-slate-400 tabular-nums">/ {tools.length}</span>
					</div>
					<span className="text-xs text-slate-400 block">
						{enabledToolsCount === 0 ? 'No tools selected' : `${enabledToolsCount} of ${tools.length} active`}
					</span>
				</div>
				<div className="flex flex-col justify-between space-y-1.5 border-t md:border-t-0 md:border-l border-slate-700 pt-3 md:pt-0 md:pl-5">
					<span className="text-xs font-semibold text-slate-400 uppercase tracking-wider">Total Multiplier</span>
					<div className="flex items-baseline space-x-1">
						<span className="text-3xl font-bold text-blue-400 transition-all duration-300 tabular-nums">
							{totalMultiplier.toFixed(1)}
						</span>
						<span className="text-lg font-medium text-blue-400">×</span>
					</div>
					<span className="text-xs text-slate-400 block">
						{totalMultiplier > 0 ? `${totalMultiplier.toFixed(1)} credits / review` : '0 credits deducted / review'}
					</span>
				</div>
				<div className="flex flex-col justify-between space-y-1.5 border-t md:border-t-0 md:border-l border-slate-700 pt-3 md:pt-0 md:pl-5">
					<span className="text-xs font-semibold text-slate-400 uppercase tracking-wider">Estimated Reviews</span>
					{totalMultiplier > 0 ? (
						<div>
							<div className="flex items-baseline space-x-2">
								<span className="text-3xl font-bold text-amber-400 transition-all duration-300 tabular-nums">
									~{estimatedReviews.toLocaleString()}
								</span>
								<span className="text-sm font-medium text-slate-400">reviews</span>
							</div>
							<span className="text-xs text-slate-400 block mt-0.5">
								Overall reviews with this setting ({totalMultiplier.toFixed(1)}× cost · {remainingLabel} remaining)
							</span>
						</div>
					) : (
						<div>
							<div className="flex items-baseline space-x-2">
								<span className="text-3xl font-bold text-amber-400 transition-all duration-300 tabular-nums">
									~{exampleToolCapacity.toLocaleString()}
								</span>
								<span className="text-sm font-medium text-slate-400">tool runs</span>
							</div>
							<span className="text-xs text-slate-400 block mt-0.5">
								{exampleTool
									? `e.g. ~${exampleToolCapacity.toLocaleString()} ${exampleTool.name} tool runs (${exampleToolMultiplier.toFixed(1)}× cost · ${remainingLabel} remaining)`
									: `~${exampleToolCapacity.toLocaleString()} 1.0× tool runs (${remainingLabel} remaining)`}
							</span>
						</div>
					)}
				</div>
			</div>

			{/* Action Toolbar */}
			{tools.length > 0 && !loading && (
				<div className="flex justify-between items-center bg-[#1F2836] border border-slate-700 p-4 rounded-lg">
					<span className="text-sm text-slate-300">
						{hasChanges ? (
							<span className="text-amber-400 font-medium flex items-center">
								<span className="w-2 h-2 rounded-full bg-amber-400 animate-pulse mr-2"></span>
								Unsaved changes
							</span>
						) : (
							<span className="text-emerald-400 font-medium flex items-center">
								<span className="w-2 h-2 rounded-full bg-emerald-400 mr-2"></span>
								All configurations saved
							</span>
						)}
					</span>
					{isOwner && (
						<Button
							variant="primary"
							size="md"
							onClick={handleSaveChanges}
							disabled={loading || !hasChanges || saving}
							isLoading={saving}
						>
							{saving ? 'Saving Changes...' : 'Save Changes'}
						</Button>
					)}
				</div>
			)}

			<ToolsConfigTable
				tools={tools}
				loading={loading}
				loadingLabel="Loading available tools..."
				error={null}
				onRetry={loadTools}
				emptyTitle="No tools registered"
				emptyDescription="Tools are not available at the moment."
				isEnabled={isToolEnabled}
				onToggle={handleToggleTool}
				canEdit={isOwner}
				disabled={saving}
				multiplierHeader="Cost Multiplier"
			/>
		</div>
	);
};

export default ThirdPartyToolsTab;
