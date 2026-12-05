import React, { useState, useEffect, useCallback, useMemo } from 'react';
import { createPortal } from 'react-dom';
import { Link, useLocation, useNavigate } from 'react-router-dom';
import { SiSentry, SiNewrelic, SiDatadog } from 'react-icons/si';
import { LuSearch, LuExternalLink } from 'react-icons/lu';
import {
    ColumnDef,
    RowSelectionState,
    SortingState,
    getCoreRowModel,
    getFilteredRowModel,
    getPaginationRowModel,
    getSortedRowModel,
    useReactTable,
} from '@tanstack/react-table';
import { Button, Alert, Icons, Tabs, Select, Toggle, Spinner, Input } from '../../components/UIPrimitives';
import { ClientTable } from '../../components/DataTable/ClientTable';
import { SortIcon, SortableHeaderLabel, HeaderFilterPopover } from '../../components/DataTable/HeaderControls';
import apiClient, { authFetch } from '../../api/apiClient';
import { useOrgContext } from '../../hooks/useOrgContext';
import useEscapeKey from '../../hooks/useEscapeKey';
import { isCloudMode } from '../../utils/deploymentMode';
import { notify } from '../../utils/notify';
import {
    SentryOrgConfig,
    SentrySignalsPage,
    getSentryConfig,
    putSentryConfig,
    testSentryConfig,
    deleteSentryConfig,
    putSentryProjectLink,
    deleteSentryProjectLink,
    triggerSentryBackfill,
    getSentryRepoSignals,
} from '../../api/sentryIntegration';
import {
    NewRelicOrgConfig,
    NewRelicEntityLink,
    NewRelicSignalsPage,
    getNewRelicConfig,
    putNewRelicConfig,
    testNewRelicConfig,
    deleteNewRelicConfig,
    syncNewRelicNow,
    listAllNewRelicEntityLinks,
    putNewRelicEntityLink,
    deleteNewRelicEntityLink,
    triggerNewRelicBackfill,
    getNewRelicRepoSignals,
} from '../../api/newrelicIntegration';
import { getRepositories } from '../../api/repositories';
import { Repository } from '../../types/explore';
import { bestMatch } from '../../utils/fuzzyMatch';
import DatadogIntegration from '../../components/DatadogIntegration';

interface SlackConfig {
    configured: boolean;
    id?: number;
    org_id?: number;
    team_id?: string;
    enabled?: boolean;
    created_at?: string;
    updated_at?: string;
}
interface TeamsConfig {
    configured: boolean;
    bot_app_id?: string;
    tenant_id?: string;
}

interface DiscordConfig {
    configured: boolean;
    guild_id?: string;
    application_id?: string;
}

// Azure App IDs and Tenant IDs are always GUIDs. Catches the field being
// left with a browser-autofilled value (e.g. a saved email/username) that
// was never actually replaced with the real Azure value before Save.
const AZURE_GUID_RE = /^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$/;
const isValidAzureGUID = (value: string) => AZURE_GUID_RE.test(value.trim());

// One tab per connector. Slack/Teams/Discord are gated behind isCloudMode()'s Enterprise upsell
// (same as before); Sentry is a data/risk-model feature, not a chat-bot integration, so it's never
// gated and gets its own tab regardless of plan.
const INTEGRATION_TABS = [
    { id: 'slack', label: 'Slack', icon: <Icons.Slack className="w-4 h-4" /> },
    { id: 'teams', label: 'Microsoft Teams', icon: <Icons.Teams className="w-4 h-4" /> },
    { id: 'discord', label: 'Discord', icon: <Icons.Discord className="w-4 h-4" /> },
    { id: 'sentry', label: 'Sentry', icon: <Icons.Sentry className="w-4 h-4" /> },
    { id: 'newrelic', label: 'New Relic', icon: <Icons.NewRelic className="w-4 h-4" /> },
    { id: 'datadog', label: 'Datadog', icon: <Icons.Datadog className="w-4 h-4" /> },
];

const IntegrationsTab: React.FC = () => {
    const { currentOrg } = useOrgContext();
    const location = useLocation();
    const navigate = useNavigate();

    const requested = new URLSearchParams(location.search).get('section');
    const activeTab = INTEGRATION_TABS.some((t) => t.id === requested) ? requested! : INTEGRATION_TABS[0].id;
    // Keep the main Settings tab's #integrations hash; the sub-tab lives in ?section= so links
    // (including mega-menu search entries) can deep-link straight to one connector.
    const selectTab = (id: string) => navigate({ search: `?section=${id}`, hash: location.hash }, { replace: true });

    const chatEnterpriseNotice = (name: string) => (
        <div className="rounded-lg border border-slate-700 bg-slate-800/50 p-6 text-center">
            <p className="text-sm text-slate-300">
                {name} is an Enterprise feature and is not available on this plan.
            </p>
        </div>
    );

    return (
        <div className="space-y-6">
            <div>
                <div className="flex items-center gap-2 mb-1">
                    <h3 className="text-lg font-medium text-white">Integrations</h3>
                    {isCloudMode() && (
                        <span className="rounded border border-amber-700/50 bg-amber-900/30 px-1.5 py-0.5 text-[10px] font-semibold uppercase tracking-wide text-amber-400">
                            Enterprise
                        </span>
                    )}
                </div>
                <p className="text-sm text-slate-300">
                    Connect LiveReview to external services for extended functionality.
                </p>
            </div>

            <Tabs tabs={INTEGRATION_TABS} activeTab={activeTab} onChange={selectTab} />

            {activeTab === 'slack' && (isCloudMode() ? chatEnterpriseNotice('Slack') : <SlackIntegration currentOrg={currentOrg} />)}
            {activeTab === 'teams' && (isCloudMode() ? chatEnterpriseNotice('Microsoft Teams') : <TeamsIntegration currentOrg={currentOrg} />)}
            {activeTab === 'discord' && (isCloudMode() ? chatEnterpriseNotice('Discord') : <DiscordIntegration currentOrg={currentOrg} />)}
            {activeTab === 'sentry' && <SentryIntegration currentOrg={currentOrg} />}
            {activeTab === 'newrelic' && <NewRelicIntegration currentOrg={currentOrg} />}
            {activeTab === 'datadog' && <DatadogIntegration />}
        </div>
    );
};

const SlackIntegration: React.FC<{ currentOrg: any }> = ({ currentOrg }) => {
    const [config, setConfig] = useState<SlackConfig | null>(null);
    const [loading, setLoading] = useState(true);
    const [saving, setSaving] = useState(false);
    const [disconnecting, setDisconnecting] = useState(false);
    const [showDisconnectModal, setShowDisconnectModal] = useState(false);
    const [error, setError] = useState<string | null>(null);
    const [success, setSuccess] = useState<string | null>(null);
    const [editMode, setEditMode] = useState(false);
    const [botToken, setBotToken] = useState('');
    const [appToken, setAppToken] = useState('');
    const [manifestCopied, setManifestCopied] = useState(false);

    const slackManifest = `display_information:
  name: Livi
  description: LiveReview Bot
  background_color: "#001c5e"
features:
  bot_user:
    display_name: Livi
    always_online: true
oauth_config:
  scopes:
    bot:
      - channels:read
      - app_mentions:read
      - channels:history
      - chat:write
      - files:write
      - groups:history
      - im:history
      - im:read
      - im:write
      - users:read
settings:
  event_subscriptions:
    bot_events:
      - app_mention
      - message.im
  interactivity:
    is_enabled: true
  socket_mode_enabled: true
  token_rotation_enabled: false`;

    const copyManifest = () => {
        navigator.clipboard.writeText(slackManifest);
        setManifestCopied(true);
        setTimeout(() => setManifestCopied(false), 2000);
    };

    const loadConfig = useCallback(async () => {
        if (!currentOrg) return;
        setLoading(true);
        setError(null);
        try {
            const response = await apiClient.get<SlackConfig>(`/orgs/${currentOrg.id}/slack-config`);
            setConfig(response);
        } catch {
            setConfig({ configured: false });
        } finally {
            setLoading(false);
        }
    }, [currentOrg?.id]);

    useEffect(() => {
        loadConfig();
    }, [loadConfig]);

    const handleSave = async () => {
        if (!currentOrg) return;
        if (!botToken) {
            setError('Bot token is required');
            return;
        }
        if (!appToken) {
            setError('App-level token is required');
            return;
        }
        setSaving(true);
        setError(null);
        setSuccess(null);
        try {
            const response = await apiClient.put<SlackConfig>(
                `/orgs/${currentOrg.id}/slack-config`,
                { bot_token: botToken, app_token: appToken }
            );
            setConfig(response);
            setEditMode(false);
            setBotToken('');
            setAppToken('');
            setSuccess('Slack bot configured successfully.');
        } catch (err: any) {
            setError(err.message || 'Failed to save Slack configuration');
        } finally {
            setSaving(false);
        }
    };

    const handleDisconnect = () => {
        if (!currentOrg || !config?.configured) return;
        setShowDisconnectModal(true);
    };

    const confirmDisconnect = async () => {
        if (!currentOrg || !config?.configured) return;
        setDisconnecting(true);
        setError(null);
        setSuccess(null);
        try {
            await apiClient.delete(`/orgs/${currentOrg.id}/slack-config`);
            setSuccess('Slack bot disconnected successfully.');
            setConfig({ configured: false });
            setEditMode(false);
            setShowDisconnectModal(false);
        } catch (err: any) {
            setError(err.message || 'Failed to disconnect Slack bot');
        } finally {
            setDisconnecting(false);
        }
    };

    return (
        <div className="bg-slate-800 rounded-lg border border-slate-700 overflow-hidden">
            <div className="p-5">
                <div className="flex items-start space-x-4">
                    <div className="flex-shrink-0 mt-1">
                        <img src="/assets/slack-logo.png" alt="Slack" className="w-10 h-10 rounded-lg" />
                    </div>
                    <div className="flex-1 min-w-0">
                        <div className="flex items-center justify-between">
                            <div>
                                <h4 className="text-white font-medium">Slack</h4>
                                <p className="text-sm text-slate-400">
                                    Get code review insights and analytics in your Slack workspace
                                </p>
                            </div>
                            {!loading && (
                                <div className="flex-shrink-0 ml-4">
                                    {config?.configured ? (
                                        <span className="inline-flex items-center px-2.5 py-0.5 rounded-full text-xs font-medium bg-green-900 text-green-200">
                                            Connected
                                        </span>
                                    ) : (
                                        <span className="inline-flex items-center px-2.5 py-0.5 rounded-full text-xs font-medium bg-slate-700 text-slate-300">
                                            Not connected
                                        </span>
                                    )}
                                </div>
                            )}
                        </div>

                        {error && (
                            <div className="mt-3">
                                <Alert variant="error" onClose={() => setError(null)}>
                                    {error}
                                </Alert>
                            </div>
                        )}

                        {success && (
                            <div className="mt-3">
                                <Alert variant="success" onClose={() => setSuccess(null)}>
                                    {success}
                                </Alert>
                            </div>
                        )}

                        {loading ? (
                            <div className="mt-3">
                                <div className="w-5 h-5 border-2 border-blue-500 border-t-transparent rounded-full animate-spin"></div>
                            </div>
                        ) : config?.configured && !editMode ? (
                            <div className="mt-3 flex items-center justify-between gap-3 flex-wrap">
                                <div className="flex items-center space-x-3 flex-wrap gap-y-2">
                                    {config.team_id && (
                                        <span className="text-xs text-slate-500">
                                            Workspace: <code className="px-1.5 py-0.5 bg-slate-900/60 border border-slate-600 text-slate-100 rounded">{config.team_id}</code>
                                        </span>
                                    )}
                                </div>
                                <div className="flex items-center space-x-3">
                                    <Button size="sm" variant="outline" className="!px-2 !py-1 border-blue-500/60 text-blue-300 hover:border-blue-400 hover:bg-blue-500/10 hover:text-blue-200" onClick={() => setEditMode(true)}>
                                        Edit
                                    </Button>
                                    <Button size="sm" variant="outline" className="!px-2 !py-1 border-red-500/60 text-red-300 hover:border-red-400 hover:bg-red-500/10 hover:text-red-200" onClick={handleDisconnect}>
                                        Disconnect
                                    </Button>
                                </div>
                            </div>
                        ) : (
                            <div className="mt-3 space-y-3">
                                <div className="text-xs text-slate-400 space-y-3">
                                    <ol className="list-decimal list-inside space-y-1.5">
                                        <li>
                                            In{' '}
                                            <a href="https://api.slack.com/apps" target="_blank" rel="noopener noreferrer" className="text-blue-400 hover:text-blue-300 underline">
                                                Slack API Apps
                                            </a>
                                            , click <strong className="text-slate-200">Create New App</strong>, choose <strong className="text-slate-200">From manifest</strong>.
                                        </li>
                                        <li>
                                            Paste the manifest below and choose your workspace
                                        </li>

                                    </ol>
                                    <div className="relative">
                                        <pre className="bg-slate-900 rounded p-3 text-xs text-slate-200 font-mono overflow-x-auto whitespace-pre">{slackManifest}</pre>
                                        <Button
                                            size="sm"
                                            variant="ghost"
                                            className="absolute top-2 right-2"
                                            onClick={copyManifest}
                                            icon={<Icons.Copy />}
                                        >
                                            {manifestCopied ? 'Copied!' : 'Copy'}
                                        </Button>
                                    </div>
                                    <ol className="list-decimal list-inside space-y-1.5" start={3}>
                                        <li>
                                            Download the Livi icon below, then in Slack go to <strong className="text-slate-200">Basic Information &gt; Display Information</strong>, upload it as the <strong className="text-slate-200">App icon</strong>, and click <strong className="text-slate-200">Save Changes</strong>.
                                        </li>
                                    </ol>
                                    <div>
                                        <a
                                            href="/assets/lrbot/lrbot-original.png"
                                            download="livi-icon.png"
                                            className="inline-flex items-center gap-1.5 px-3 py-1.5 text-xs font-medium border border-slate-600 text-slate-200 hover:border-slate-500 hover:bg-slate-700/50 rounded-lg transition-colors"
                                        >
                                            <Icons.Download /> Download Livi icon
                                        </a>
                                    </div>
                                    <ol className="list-decimal list-inside space-y-1.5" start={4}>
                                        <li>
                                            Go to <strong className="text-slate-200">Basic Information &gt; App-Level Tokens</strong>, click <strong className="text-slate-200">Generate Token and Scopes</strong>, add the <strong className="text-slate-200">connections:write</strong> scope, then click <strong className="text-slate-200">Generate</strong>. Copy it into the <strong className="text-slate-200">App-Level Token</strong> field below.
                                        </li>
                                    </ol>
                                    <div>
                                        <label className="block text-xs font-medium text-slate-400 mb-1">App-Level Token</label>
                                        <input
                                            type="password"
                                            value={appToken}
                                            onChange={(e) => setAppToken(e.target.value)}
                                            placeholder="xapp-1-xxxxxxxxxxxxxxxx-xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"
                                            className="w-full px-3 py-2 text-sm bg-slate-700 border border-slate-600 rounded-lg text-white placeholder-slate-500 focus:outline-none focus:ring-2 focus:ring-blue-500 focus:border-transparent"
                                        />
                                    </div>
                                    <ol className="list-decimal list-inside space-y-1.5" start={5}>
                                        <li>
                                            Go to <strong className="text-slate-200">Install App</strong> in the sidebar and click <strong className="text-slate-200">Install to Workspace</strong>. When prompted <strong className="text-slate-200">Allow the "Livi" app to access Slack</strong>, click <strong className="text-slate-200">Allow</strong> to reveal the <strong className="text-slate-200">Bot Token</strong>. Copy it into the field below.
                                        </li>
                                    </ol>
                                    <div>
                                        <label className="block text-xs font-medium text-slate-400 mb-1">Bot Token</label>
                                        <input
                                            type="password"
                                            value={botToken}
                                            onChange={(e) => setBotToken(e.target.value)}
                                            placeholder="xoxb-xxxxxxxxxxxx-xxxxxxxxxxxxxxxxxxxxxxxx"
                                            className="w-full px-3 py-2 text-sm bg-slate-700 border border-slate-600 rounded-lg text-white placeholder-slate-500 focus:outline-none focus:ring-2 focus:ring-blue-500 focus:border-transparent"
                                        />
                                    </div>
                                    <ol className="list-decimal list-inside space-y-1.5" start={6}>
                                        <li>
                                            Click <strong className="text-slate-200">Save</strong>.
                                        </li>
                                    </ol>
                                </div>
                                <div className="flex items-center space-x-3">
                                    <Button
                                        size="sm"
                                        variant="primary"
                                        onClick={handleSave}
                                        disabled={saving || !botToken || !appToken}
                                        isLoading={saving}
                                    >
                                        Save
                                    </Button>
                                    {editMode && (
                                        <Button
                                            size="sm"
                                            variant="ghost"
                                            onClick={() => {
                                                setEditMode(false);
                                                setBotToken('');
                                                setAppToken('');
                                            }}
                                        >
                                            Cancel
                                        </Button>
                                    )}
                                </div>
                            </div>
                        )}
                    </div>
                </div>
            </div>
            {showDisconnectModal && createPortal(
                <div className="fixed inset-0 z-[9999] flex items-center justify-center p-4">
                    <div className="absolute inset-0 bg-black/70 backdrop-blur-sm" onClick={() => setShowDisconnectModal(false)} />
                    <div className="relative bg-slate-800 rounded-lg border border-slate-600 shadow-2xl max-w-sm w-full">
                        <div className="flex items-center justify-between p-5 border-b border-slate-700">
                            <div className="flex items-center space-x-3">
                                <div className="w-10 h-10 rounded-full bg-red-500/20 flex items-center justify-center">
                                    <svg className="w-5 h-5 text-red-400" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                                        <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M12 9v2m0 4h.01m-6.938 4h13.856c1.54 0 2.502-1.667 1.732-3L13.732 4c-.77-1.333-2.694-1.333-3.464 0L3.34 16c-.77 1.333.192 3 1.732 3z" />
                                    </svg>
                                </div>
                                <h2 className="text-lg font-semibold text-white">Disconnect Slack</h2>
                            </div>
                        </div>
                        <div className="p-5">
                            <p className="text-slate-300">Are you sure you want to disconnect the Slack bot from this workspace?</p>
                        </div>
                        <div className="flex items-center justify-end space-x-3 p-5 bg-slate-900/50 border-t border-slate-700 rounded-b-lg">
                            <button
                                type="button"
                                onClick={confirmDisconnect}
                                disabled={disconnecting}
                                className="px-4 py-2 text-sm font-medium text-red-300 bg-red-500/10 border border-red-500/40 hover:bg-red-500/20 rounded-lg transition-colors disabled:opacity-50 disabled:cursor-not-allowed flex items-center space-x-2"
                            >
                                {disconnecting ? (
                                    <>
                                        <div className="w-4 h-4 border-2 border-red-300 border-t-transparent rounded-full animate-spin"></div>
                                        <span>Disconnecting...</span>
                                    </>
                                ) : (
                                    <>
                                        <svg className="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                                            <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M6 18L18 6M6 6l12 12" />
                                        </svg>
                                        <span>Disconnect</span>
                                    </>
                                )}
                            </button>
                            <button
                                type="button"
                                onClick={() => setShowDisconnectModal(false)}
                                disabled={disconnecting}
                                autoFocus
                                className="px-4 py-2 text-sm font-medium text-white bg-blue-600 hover:bg-blue-700 rounded-lg transition-colors disabled:opacity-50 disabled:cursor-not-allowed"
                            >
                                Cancel
                            </button>
                        </div>
                    </div>
                </div>,
                document.body
            )}
        </div>
    );
};

const TeamsIntegration: React.FC<{ currentOrg: any }> = ({ currentOrg }) => {
    const [config, setConfig] = useState<TeamsConfig | null>(null);
    const [loading, setLoading] = useState(true);
    const [saving, setSaving] = useState(false);
    const [disconnecting, setDisconnecting] = useState(false);
    const [showDisconnectModal, setShowDisconnectModal] = useState(false);
    const [error, setError] = useState<string | null>(null);
    const [success, setSuccess] = useState<string | null>(null);
    const [editMode, setEditMode] = useState(false);
    const [downloadingPackage, setDownloadingPackage] = useState(false);
    const [form, setForm] = useState({ bot_app_id: '', bot_password: '', tenant_id: '' });

    const loadConfig = useCallback(async () => {
        if (!currentOrg) return;
        setLoading(true);
        setError(null);
        try {
            const response = await apiClient.get<TeamsConfig>(`/orgs/${currentOrg.id}/teams-config`);
            setConfig(response);
            if (response.configured) {
                setForm({ bot_app_id: response.bot_app_id || '', bot_password: '', tenant_id: response.tenant_id || '' });
            }
        } catch {
            setConfig({ configured: false });
        } finally {
            setLoading(false);
        }
    }, [currentOrg?.id]);

    useEffect(() => {
        loadConfig();
    }, [loadConfig]);

    const handleSave = async () => {
        if (!currentOrg) return;
        if (!form.bot_app_id || !form.bot_password) {
            setError('Both App ID and Password are required');
            return;
        }
        if (!isValidAzureGUID(form.bot_app_id)) {
            setError('Bot App ID must be a GUID from the Azure Bot resource, e.g. 12345678-1234-1234-1234-123456789012. Double check nothing else (like a saved email) got autofilled into this field.');
            return;
        }
        if (form.tenant_id && !isValidAzureGUID(form.tenant_id)) {
            setError('Tenant ID must be a GUID from the Azure Bot resource, e.g. 87654321-4321-4321-4321-210987654321.');
            return;
        }
        setSaving(true);
        setError(null);
        setSuccess(null);
        try {
            const response = await apiClient.put<TeamsConfig>(
                `/orgs/${currentOrg.id}/teams-config`,
                { bot_app_id: form.bot_app_id, bot_password: form.bot_password, tenant_id: form.tenant_id }
            );
            setConfig(response);
            setEditMode(false);
            setForm({ bot_app_id: response.bot_app_id || '', bot_password: '', tenant_id: response.tenant_id || '' });
            setSuccess('Teams bot configured successfully.');
        } catch (err: any) {
            setError(err.message || 'Failed to save Teams configuration');
        } finally {
            setSaving(false);
        }
    };

    const handleDownloadAppPackage = async () => {
        if (!currentOrg) return;
        setDownloadingPackage(true);
        setError(null);
        try {
            const response = await authFetch(`/api/v1/orgs/${currentOrg.id}/teams-config/app-package`);
            if (!response.ok) {
                const text = await response.text().catch(() => '');
                throw new Error(text || 'Failed to download Teams app package');
            }
            const blob = await response.blob();
            const objectUrl = window.URL.createObjectURL(blob);
            const a = document.createElement('a');
            a.href = objectUrl;
            a.download = 'livi-teams-app.zip';
            document.body.appendChild(a);
            a.click();
            a.remove();
            window.URL.revokeObjectURL(objectUrl);
        } catch (err: any) {
            setError(err.message || 'Failed to download Teams app package');
        } finally {
            setDownloadingPackage(false);
        }
    };

    const handleDisconnect = () => {
        if (!currentOrg || !config?.configured) return;
        setShowDisconnectModal(true);
    };

    const confirmDisconnect = async () => {
        if (!currentOrg || !config?.configured) return;
        setDisconnecting(true);
        setError(null);
        setSuccess(null);
        try {
            await apiClient.delete(`/orgs/${currentOrg.id}/teams-config`);
            setSuccess('Teams bot disconnected successfully.');
            setConfig({ configured: false });
            setEditMode(false);
            setShowDisconnectModal(false);
        } catch (err: any) {
            setError(err.message || 'Failed to disconnect Teams bot');
        } finally {
            setDisconnecting(false);
        }
    };

    return (
        <div className="bg-slate-800 rounded-lg border border-slate-700 overflow-hidden">
            <div className="p-5">
                <div className="flex items-start space-x-4">
                    <div className="flex-shrink-0 mt-1">
                        <img src="/assets/teams-logo.svg" alt="Microsoft Teams" className="w-10 h-10 rounded-lg" />
                    </div>
                    <div className="flex-1 min-w-0">
                        <div className="flex items-center justify-between">
                            <div>
                                <h4 className="text-white font-medium">Microsoft Teams</h4>
                                <p className="text-sm text-slate-400">
                                    Receive code review insights directly in your Microsoft Teams channels
                                </p>
                            </div>
                            {!loading && (
                                <div className="flex-shrink-0 ml-4">
                                    {config?.configured ? (
                                        <span className="inline-flex items-center px-2.5 py-0.5 rounded-full text-xs font-medium bg-green-900 text-green-200">
                                            Connected
                                        </span>
                                    ) : (
                                        <span className="inline-flex items-center px-2.5 py-0.5 rounded-full text-xs font-medium bg-slate-700 text-slate-300">
                                            Not connected
                                        </span>
                                    )}
                                </div>
                            )}
                        </div>

                        {error && (
                            <div className="mt-3">
                                <Alert variant="error" onClose={() => setError(null)}>
                                    {error}
                                </Alert>
                            </div>
                        )}

                        {success && (
                            <div className="mt-3">
                                <Alert variant="success" onClose={() => setSuccess(null)}>
                                    {success}
                                </Alert>
                            </div>
                        )}

                        {loading ? (
                            <div className="mt-3">
                                <div className="w-5 h-5 border-2 border-blue-500 border-t-transparent rounded-full animate-spin"></div>
                            </div>
                        ) : config?.configured && !editMode ? (
                            <div className="mt-3 space-y-3">
                                <div className="flex items-center justify-between gap-3 flex-wrap">
                                    <div className="flex items-center space-x-3 flex-wrap gap-y-2">
                                        {config.bot_app_id && (
                                            <span className="text-xs text-slate-500">
                                                App ID: <code className="px-1.5 py-0.5 bg-slate-900/60 border border-slate-600 text-slate-100 rounded">{config.bot_app_id}</code>
                                            </span>
                                        )}
                                    </div>
                                    <div className="flex items-center space-x-3">
                                        <Button size="sm" variant="outline" className="!px-2 !py-1 border-blue-500/60 text-blue-300 hover:border-blue-400 hover:bg-blue-500/10 hover:text-blue-200" onClick={() => setEditMode(true)}>
                                            Edit
                                        </Button>
                                        <Button size="sm" variant="outline" className="!px-2 !py-1 border-red-500/60 text-red-300 hover:border-red-400 hover:bg-red-500/10 hover:text-red-200" onClick={handleDisconnect}>
                                            Disconnect
                                        </Button>
                                    </div>
                                </div>
                                <div className="text-xs text-slate-400">
                                    <p>
                                        Registering the bot in Azure isn't enough on its own — Teams only lets people find and add Livi through an installed app.
                                        Download the Teams app package below and have a Teams admin upload it in the <a href="https://admin.teams.microsoft.com" target="_blank" rel="noopener noreferrer" className="text-blue-400 hover:text-blue-300 underline">Teams admin center</a> (not the general Microsoft 365 admin center) — <strong className="text-slate-200">Teams apps → Manage apps → Actions → Upload new app</strong> — to make Livi installable for your org.
                                    </p>
                                    <button
                                        type="button"
                                        onClick={handleDownloadAppPackage}
                                        disabled={downloadingPackage}
                                        className="mt-2 inline-flex items-center gap-1.5 px-3 py-1.5 text-xs font-medium border border-slate-600 text-slate-200 hover:border-slate-500 hover:bg-slate-700/50 rounded-lg transition-colors disabled:opacity-50 disabled:cursor-not-allowed"
                                    >
                                        <Icons.Download /> {downloadingPackage ? 'Preparing…' : 'Download Livi Teams App'}
                                    </button>
                                </div>
                            </div>
                        ) : (
                            <div className="mt-3 space-y-3">
                                <div className="text-xs text-slate-400 space-y-2">
                                    <p className="font-medium text-slate-300">Step-by-step setup:</p>
                                    <ol className="list-decimal list-inside space-y-1.5">
                                        <li>
                                            In the <a href="https://portal.azure.com/" target="_blank" rel="noopener noreferrer" className="text-blue-400 hover:text-blue-300 underline">Azure Portal</a>, create a new <strong className="text-slate-200">Azure Bot</strong> resource, name it <strong className="text-slate-200">Livi</strong>, and choose <strong className="text-slate-200">Single Tenant</strong>. Copy the <strong className="text-slate-200">Microsoft App ID</strong> and <strong className="text-slate-200">Directory (tenant) ID</strong> Azure shows for it into the fields below.
                                        </li>
                                    </ol>
                                    <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                                        <div>
                                            <label className="block text-xs font-medium text-slate-400 mb-1">Bot App ID</label>
                                            <input
                                                type="text"
                                                name="teams_bot_app_id"
                                                autoComplete="off"
                                                value={form.bot_app_id}
                                                onChange={(e) => setForm({ ...form, bot_app_id: e.target.value })}
                                                placeholder="e.g. 12345678-1234-1234-1234-123456789012"
                                                className="w-full px-3 py-2 text-sm bg-slate-700 border border-slate-600 rounded-lg text-white placeholder-slate-500 focus:outline-none focus:ring-2 focus:ring-blue-500 focus:border-transparent"
                                            />
                                            {form.bot_app_id && !isValidAzureGUID(form.bot_app_id) && (
                                                <p className="mt-1 text-xs text-amber-400">
                                                    This doesn't look like a GUID (e.g. 12345678-1234-1234-1234-123456789012). Double check the Azure Portal didn't autofill an email or other saved value here.
                                                </p>
                                            )}
                                        </div>
                                        <div>
                                            <label className="block text-xs font-medium text-slate-400 mb-1">Tenant ID</label>
                                            <input
                                                type="text"
                                                name="teams_tenant_id"
                                                autoComplete="off"
                                                value={form.tenant_id}
                                                onChange={(e) => setForm({ ...form, tenant_id: e.target.value })}
                                                placeholder="e.g. 87654321-4321-4321-4321-210987654321"
                                                className="w-full px-3 py-2 text-sm bg-slate-700 border border-slate-600 rounded-lg text-white placeholder-slate-500 focus:outline-none focus:ring-2 focus:ring-blue-500 focus:border-transparent"
                                            />
                                            {form.tenant_id && !isValidAzureGUID(form.tenant_id) && (
                                                <p className="mt-1 text-xs text-amber-400">
                                                    This doesn't look like a GUID (e.g. 87654321-4321-4321-4321-210987654321).
                                                </p>
                                            )}
                                        </div>
                                    </div>
                                    <ol className="list-decimal list-inside space-y-1.5" start={2}>
                                        <li>
                                            On the bot resource's <strong className="text-slate-200">Configuration</strong> page, set the <strong className="text-slate-200">Messaging endpoint</strong> to <code className="px-1.5 py-0.5 bg-slate-900/60 border border-slate-600 text-slate-100 rounded">{window.location.origin}/api/messages</code>.
                                        </li>
                                        <li>
                                            Generate a <strong className="text-slate-200">Client Secret</strong> (App registrations &gt; your bot's app &gt; <strong className="text-slate-200">Certificates &amp; secrets</strong> &gt; <strong className="text-slate-200">New client secret</strong>). Copy the value immediately — Azure only shows it once. Paste it into the field below.
                                        </li>
                                    </ol>
                                    <div>
                                        <label className="block text-xs font-medium text-slate-400 mb-1">Bot Password (Client Secret)</label>
                                        <input
                                            type="password"
                                            name="teams_bot_password"
                                            autoComplete="new-password"
                                            value={form.bot_password}
                                            onChange={(e) => setForm({ ...form, bot_password: e.target.value })}
                                            placeholder="Enter your bot client secret"
                                            className="w-full px-3 py-2 text-sm bg-slate-700 border border-slate-600 rounded-lg text-white placeholder-slate-500 focus:outline-none focus:ring-2 focus:ring-blue-500 focus:border-transparent"
                                        />
                                    </div>
                                    <ol className="list-decimal list-inside space-y-1.5" start={4}>
                                        <li>
                                            Under the bot resource's <strong className="text-slate-200">Channels</strong>, add the <strong className="text-slate-200">Microsoft Teams</strong> channel.
                                        </li>
                                        <li>
                                            Click <strong className="text-slate-200">Save</strong> below.
                                        </li>
                                        <li>
                                            After saving, come back to this page and download the <strong className="text-slate-200">Livi Teams App</strong> package, then have a Teams admin upload it via <strong className="text-slate-200">Teams admin center → Teams apps → Manage apps → Upload new app</strong> — this is what actually makes Livi installable/usable in Teams, not just reachable.
                                        </li>
                                    </ol>
                                </div>
                                <div className="flex items-center space-x-3">
                                    <Button
                                        size="sm"
                                        variant="primary"
                                        onClick={handleSave}
                                        disabled={
                                            saving ||
                                            !form.bot_app_id ||
                                            !form.bot_password ||
                                            !isValidAzureGUID(form.bot_app_id) ||
                                            (!!form.tenant_id && !isValidAzureGUID(form.tenant_id))
                                        }
                                        isLoading={saving}
                                    >
                                        Save
                                    </Button>
                                    {editMode && (
                                        <Button
                                            size="sm"
                                            variant="ghost"
                                            onClick={() => {
                                                setEditMode(false);
                                                if (config?.configured) {
                                                    setForm({ bot_app_id: config.bot_app_id || '', bot_password: '', tenant_id: config.tenant_id || '' });
                                                } else {
                                                    setForm({ bot_app_id: '', bot_password: '', tenant_id: '' });
                                                }
                                            }}
                                        >
                                            Cancel
                                        </Button>
                                    )}
                                </div>
                            </div>
                        )}
                    </div>
                </div>
            </div>
            {showDisconnectModal && createPortal(
                <div className="fixed inset-0 z-[9999] flex items-center justify-center p-4">
                    <div className="absolute inset-0 bg-black/70 backdrop-blur-sm" onClick={() => setShowDisconnectModal(false)} />
                    <div className="relative bg-slate-800 rounded-lg border border-slate-600 shadow-2xl max-w-sm w-full">
                        <div className="flex items-center justify-between p-5 border-b border-slate-700">
                            <div className="flex items-center space-x-3">
                                <div className="w-10 h-10 rounded-full bg-red-500/20 flex items-center justify-center">
                                    <svg className="w-5 h-5 text-red-400" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                                        <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M12 9v2m0 4h.01m-6.938 4h13.856c1.54 0 2.502-1.667 1.732-3L13.732 4c-.77-1.333-2.694-1.333-3.464 0L3.34 16c-.77 1.333.192 3 1.732 3z" />
                                    </svg>
                                </div>
                                <h2 className="text-lg font-semibold text-white">Disconnect Microsoft Teams</h2>
                            </div>
                        </div>
                        <div className="p-5">
                            <p className="text-slate-300">Are you sure you want to disconnect the Teams bot from this workspace?</p>
                        </div>
                        <div className="flex items-center justify-end space-x-3 p-5 bg-slate-900/50 border-t border-slate-700 rounded-b-lg">
                            <button
                                type="button"
                                onClick={confirmDisconnect}
                                disabled={disconnecting}
                                className="px-4 py-2 text-sm font-medium text-red-300 bg-red-500/10 border border-red-500/40 hover:bg-red-500/20 rounded-lg transition-colors disabled:opacity-50 disabled:cursor-not-allowed flex items-center space-x-2"
                            >
                                {disconnecting ? (
                                    <>
                                        <div className="w-4 h-4 border-2 border-red-300 border-t-transparent rounded-full animate-spin"></div>
                                        <span>Disconnecting...</span>
                                    </>
                                ) : (
                                    <>
                                        <svg className="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                                            <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M6 18L18 6M6 6l12 12" />
                                        </svg>
                                        <span>Disconnect</span>
                                    </>
                                )}
                            </button>
                            <button
                                type="button"
                                onClick={() => setShowDisconnectModal(false)}
                                disabled={disconnecting}
                                autoFocus
                                className="px-4 py-2 text-sm font-medium text-white bg-blue-600 hover:bg-blue-700 rounded-lg transition-colors disabled:opacity-50 disabled:cursor-not-allowed"
                            >
                                Cancel
                            </button>
                        </div>
                    </div>
                </div>,
                document.body
            )}
        </div>
    );
};

// Discord bot permission integer (OAuth2 permissions bitfield). This is the
// bitwise OR of the Discord permission bitflags LiveReview needs, so it can be
// recalculated if the bot's permissions ever change:
//
//	VIEW_CHANNEL            = 1024
//	SEND_MESSAGES           = 2048
//	EMBED_LINKS             = 16384
//	ATTACH_FILES            = 32768
//	READ_MESSAGE_HISTORY    = 65536
//	SEND_MESSAGES_IN_THREADS= 274877906944
//
//	1024 | 2048 | 16384 | 32768 | 65536 | 274877906944 = 274878024704
//
// Used in the generated OAuth2 invite URL (permissions=<integer>).
const DISCORD_BOT_PERMISSIONS = 274878024704;

// Base URL template for the OAuth2 bot invite link. {client_id} is replaced
// with the user's Discord Application ID.
const DISCORD_INVITE_URL = (clientId: string) =>
    `https://discord.com/oauth2/authorize?client_id=${clientId}&scope=bot+applications.commands&permissions=${DISCORD_BOT_PERMISSIONS}`;

const DiscordIntegration: React.FC<{ currentOrg: any }> = ({ currentOrg }) => {
    const [config, setConfig] = useState<DiscordConfig | null>(null);
    const [loading, setLoading] = useState(true);
    const [saving, setSaving] = useState(false);
    const [disconnecting, setDisconnecting] = useState(false);
    const [showDisconnectModal, setShowDisconnectModal] = useState(false);
    const [error, setError] = useState<string | null>(null);
    const [success, setSuccess] = useState<string | null>(null);
    const [editMode, setEditMode] = useState(false);
    const [botToken, setBotToken] = useState('');
    const [appId, setAppId] = useState('');

    const loadConfig = useCallback(async () => {
        if (!currentOrg) return;
        setLoading(true);
        setError(null);
        try {
            const response = await apiClient.get<DiscordConfig>(`/orgs/${currentOrg.id}/discord-config`);
            setConfig(response);
        } catch {
            // Treat load failures as "not configured" but surface the error so
            // network/server problems aren't silently masked.
            setConfig({ configured: false });
            setError('Failed to load Discord configuration.');
        } finally {
            setLoading(false);
        }
    }, [currentOrg?.id]);

    useEffect(() => {
        loadConfig();
    }, [loadConfig]);

    const handleSave = async () => {
        if (!currentOrg) return;
        if (!botToken) {
            setError('Bot token is required');
            return;
        }
        setSaving(true);
        setError(null);
        setSuccess(null);
        try {
            const response = await apiClient.put<DiscordConfig>(
                `/orgs/${currentOrg.id}/discord-config`,
                { bot_token: botToken, application_id: appId }
            );
            setConfig(response);
            setEditMode(false);
            setBotToken('');
            setAppId('');
            setSuccess('Discord bot configured successfully.');
        } catch (err: any) {
            setError(err.message || 'Failed to save Discord configuration');
        } finally {
            setSaving(false);
        }
    };

    const handleDisconnect = () => {
        if (!currentOrg || !config?.configured) return;
        setShowDisconnectModal(true);
    };

    const confirmDisconnect = async () => {
        if (!currentOrg || !config?.configured) return;
        setDisconnecting(true);
        setError(null);
        setSuccess(null);
        try {
            await apiClient.delete(`/orgs/${currentOrg.id}/discord-config`);
            setSuccess('Discord bot disconnected successfully.');
            setConfig({ configured: false });
            setEditMode(false);
            setShowDisconnectModal(false);
        } catch (err: any) {
            setError(err.message || 'Failed to disconnect Discord bot');
        } finally {
            setDisconnecting(false);
        }
    };

    return (
        <div className="bg-slate-800 rounded-lg border border-slate-700 overflow-hidden">
            <div className="p-5">
                <div className="flex items-start space-x-4">
                    <div className="flex-shrink-0 mt-1">
                        <img src="/assets/discord-logo.svg" alt="Discord" className="w-10 h-10 rounded-lg" />
                    </div>
                    <div className="flex-1 min-w-0">
                        <div className="flex items-center justify-between">
                            <div>
                                <h4 className="text-white font-medium">Discord</h4>
                                <p className="text-sm text-slate-400">
                                    Interact with LiveReview directly from your Discord server
                                </p>
                            </div>
                            {!loading && (
                                <div className="flex-shrink-0 ml-4">
                                    {config?.configured ? (
                                        <span className="inline-flex items-center px-2.5 py-0.5 rounded-full text-xs font-medium bg-green-900 text-green-200">
                                            Connected
                                        </span>
                                    ) : (
                                        <span className="inline-flex items-center px-2.5 py-0.5 rounded-full text-xs font-medium bg-slate-700 text-slate-300">
                                            Not connected
                                        </span>
                                    )}
                                </div>
                            )}
                        </div>

                        {error && (
                            <div className="mt-3">
                                <Alert variant="error" onClose={() => setError(null)}>
                                    {error}
                                </Alert>
                            </div>
                        )}

                        {success && (
                            <div className="mt-3">
                                <Alert variant="success" onClose={() => setSuccess(null)}>
                                    {success}
                                </Alert>
                            </div>
                        )}

                        {loading ? (
                            <div className="mt-3">
                                <div className="w-5 h-5 border-2 border-blue-500 border-t-transparent rounded-full animate-spin"></div>
                            </div>
                        ) : config?.configured && !editMode ? (
                            <div className="mt-3 space-y-3">
                                <div className="mt-3 flex items-center justify-between gap-3 flex-wrap">
                                    <div className="flex items-center space-x-3 flex-wrap gap-y-2">
                                        {config.application_id && (
                                            <span className="text-xs text-slate-500">
                                                Application ID: <code className="px-1.5 py-0.5 bg-slate-900/60 border border-slate-600 text-slate-100 rounded">{config.application_id}</code>
                                            </span>
                                        )}
                                    </div>
                                    <div className="flex items-center space-x-3">
                                        <Button size="sm" variant="outline" className="!px-2 !py-1 border-blue-500/60 text-blue-300 hover:border-blue-400 hover:bg-blue-500/10 hover:text-blue-200" onClick={() => {
                                            setEditMode(true);
                                            setAppId(config.application_id || '');
                                            setBotToken('');
                                        }}>
                                            Edit
                                        </Button>
                                        <Button size="sm" variant="outline" className="!px-2 !py-1 border-red-500/60 text-red-300 hover:border-red-400 hover:bg-red-500/10 hover:text-red-200" onClick={handleDisconnect}>
                                            Disconnect
                                        </Button>
                                    </div>
                                </div>
                                {config.application_id && (
                                    <div className="space-y-2">
                                        <a
                                            href={DISCORD_INVITE_URL(config.application_id)}
                                            target="_blank"
                                            rel="noopener noreferrer"
                                            className="inline-flex items-center px-4 py-2 text-sm font-medium text-white bg-indigo-600 hover:bg-indigo-700 rounded-lg transition-colors"
                                        >
                                            Invite bot to your server
                                        </a>
                                    </div>
                                )}
                            </div>
                        ) : (
                            <div className="mt-3 space-y-3">
                                <div className="text-xs text-slate-400 space-y-2">
                                    <p className="font-medium text-slate-300">Step-by-step setup:</p>
                                    <ol className="list-decimal list-inside space-y-1.5">
                                        <li>
                                            Go to the{' '}
                                            <a href="https://discord.com/developers/applications" target="_blank" rel="noopener noreferrer" className="text-blue-400 hover:text-blue-300 underline">
                                                Discord Developer Portal
                                            </a>
                                            {' '}and click <strong className="text-slate-200">New Application</strong>, Name it <strong className="text-slate-200">Livi</strong>, then click Create.
                                        </li>
                                    </ol>
                                    <div>
                                        <label className="block text-xs font-medium text-slate-400 mb-1">Application ID</label>
                                        <input
                                            type="text"
                                            value={appId}
                                            onChange={(e) => setAppId(e.target.value)}
                                            placeholder="e.g. 123456789012345678"
                                            className="w-full px-3 py-2 text-sm bg-slate-700 border border-slate-600 rounded-lg text-white placeholder-slate-500 focus:outline-none focus:ring-2 focus:ring-blue-500 focus:border-transparent"
                                        />
                                        <p className="text-xs text-slate-500 mt-1">
                                            Found on the app's <strong className="text-slate-300">General Information</strong> tab in the Discord Developer Portal.
                                        </p>
                                    </div>
                                    <ol className="list-decimal list-inside space-y-1.5" start={2}>
                                        <li>
                                            Click <strong className="text-slate-200">Bot</strong> on the left sidebar.
                                        </li>
                                        <li>
                                            Download the Livi icon below and upload it as the bot's avatar on this <strong className="text-slate-200">Bot</strong> page.
                                        </li>
                                    </ol>
                                    <div>
                                        <a
                                            href="/assets/lrbot/lrbot-original.png"
                                            download="livi-icon.png"
                                            className="inline-flex items-center gap-1.5 px-3 py-1.5 text-xs font-medium border border-slate-600 text-slate-200 hover:border-slate-500 hover:bg-slate-700/50 rounded-lg transition-colors"
                                        >
                                            <Icons.Download /> Download Livi icon
                                        </a>
                                    </div>
                                    <ol className="list-decimal list-inside space-y-1.5" start={4}>
                                        <li>
                                            Under the <strong className="text-slate-200">Privileged Gateway Intents</strong> section, enable the below and press save changes:
                                            <ul className="list-disc list-inside ml-4 mt-1 space-y-0.5 text-slate-500">
                                                <li><code className="px-1.5 py-0.5 bg-slate-900/60 border border-slate-600 text-slate-100 rounded">MESSAGE CONTENT INTENT</code> — required to read message content</li>
                                                <li><code className="px-1.5 py-0.5 bg-slate-900/60 border border-slate-600 text-slate-100 rounded">SERVER MEMBERS INTENT</code> — required to see guild members</li>
                                            </ul>
                                        </li>
                                        <li>
                                            Click <strong className="text-slate-200">Reset Token</strong>, then paste the bot token below and click <strong className="text-slate-200">Save</strong>.
                                        </li>
                                    </ol>
                                    <div>
                                        <label className="block text-xs font-medium text-slate-400 mb-1">Bot Token</label>
                                        <input
                                            type="password"
                                            value={botToken}
                                            onChange={(e) => setBotToken(e.target.value)}
                                            placeholder="Enter your Discord bot token"
                                            className="w-full px-3 py-2 text-sm bg-slate-700 border border-slate-600 rounded-lg text-white placeholder-slate-500 focus:outline-none focus:ring-2 focus:ring-blue-500 focus:border-transparent"
                                        />
                                    </div>
                                    <ol className="list-decimal list-inside space-y-1.5" start={6}>
                                        <li>
                                            After saving, click <strong className="text-slate-200">Invite bot to your server</strong>, choose your server, and authorize.
                                        </li>
                                        <li>
                                            DM the bot or mention it with <code className="px-1.5 py-0.5 bg-slate-900/60 border border-slate-600 text-slate-100 rounded">@YourBotName your question</code> in a channel to start.
                                        </li>
                                    </ol>
                                </div>
                                <div className="flex items-center space-x-3">
                                    <Button
                                        size="sm"
                                        variant="primary"
                                        onClick={handleSave}
                                        disabled={saving || !botToken}
                                        isLoading={saving}
                                    >
                                        Save
                                    </Button>
                                    {editMode && (
                                        <Button
                                            size="sm"
                                            variant="ghost"
                                            onClick={() => {
                                                setEditMode(false);
                                                setBotToken('');
                                                setAppId('');
                                            }}
                                        >
                                            Cancel
                                        </Button>
                                    )}
                                </div>
                            </div>
                        )}
                    </div>
                </div>
            </div>
            {showDisconnectModal && createPortal(
                <div className="fixed inset-0 z-[9999] flex items-center justify-center p-4">
                    <div className="absolute inset-0 bg-black/70 backdrop-blur-sm" onClick={() => setShowDisconnectModal(false)} />
                    <div className="relative bg-slate-800 rounded-lg border border-slate-600 shadow-2xl max-w-sm w-full">
                        <div className="flex items-center justify-between p-5 border-b border-slate-700">
                            <div className="flex items-center space-x-3">
                                <div className="w-10 h-10 rounded-full bg-red-500/20 flex items-center justify-center">
                                    <svg className="w-5 h-5 text-red-400" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                                        <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M12 9v2m0 4h.01m-6.938 4h13.856c1.54 0 2.502-1.667 1.732-3L13.732 4c-.77-1.333-2.694-1.333-3.464 0L3.34 16c-.77 1.333.192 3 1.732 3z" />
                                    </svg>
                                </div>
                                <h2 className="text-lg font-semibold text-white">Disconnect Discord</h2>
                            </div>
                        </div>
                        <div className="p-5">
                            <p className="text-slate-300">Are you sure you want to disconnect the Discord bot from this server?</p>
                        </div>
                        <div className="flex items-center justify-end space-x-3 p-5 bg-slate-900/50 border-t border-slate-700 rounded-b-lg">
                            <button
                                type="button"
                                onClick={confirmDisconnect}
                                disabled={disconnecting}
                                className="px-4 py-2 text-sm font-medium text-red-300 bg-red-500/10 border border-red-500/40 hover:bg-red-500/20 rounded-lg transition-colors disabled:opacity-50 disabled:cursor-not-allowed flex items-center space-x-2"
                            >
                                {disconnecting ? (
                                    <>
                                        <div className="w-4 h-4 border-2 border-red-300 border-t-transparent rounded-full animate-spin"></div>
                                        <span>Disconnecting...</span>
                                    </>
                                ) : (
                                    <>
                                        <svg className="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                                            <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M6 18L18 6M6 6l12 12" />
                                        </svg>
                                        <span>Disconnect</span>
                                    </>
                                )}
                            </button>
                            <button
                                type="button"
                                onClick={() => setShowDisconnectModal(false)}
                                disabled={disconnecting}
                                autoFocus
                                className="px-4 py-2 text-sm font-medium text-white bg-blue-600 hover:bg-blue-700 rounded-lg transition-colors disabled:opacity-50 disabled:cursor-not-allowed"
                            >
                                Cancel
                            </button>
                        </div>
                    </div>
                </div>,
                document.body
            )}
        </div>
    );
};

const SentryIntegration: React.FC<{ currentOrg: any }> = ({ currentOrg }) => {
    const [config, setConfig] = useState<SentryOrgConfig | null>(null);
    const [loading, setLoading] = useState(true);
    const [saving, setSaving] = useState(false);
    const [disconnecting, setDisconnecting] = useState(false);
    const [showDisconnectModal, setShowDisconnectModal] = useState(false);
    const [purgeOnDisconnect, setPurgeOnDisconnect] = useState(false);
    const [error, setError] = useState<string | null>(null);
    const [success, setSuccess] = useState<string | null>(null);
    const [editMode, setEditMode] = useState(false);
    const [apiToken, setApiToken] = useState('');
    const [orgSlug, setOrgSlug] = useState('');

    useEscapeKey(() => setShowDisconnectModal(false));

    // "Test Connection" idiom copied from SMTPSettingsTab.tsx: separate isTesting/testResult
    // state, inline ResultBanner, plus a toast either way.
    const [isTesting, setIsTesting] = useState(false);
    const [testResult, setTestResult] = useState<{ type: 'success' | 'error'; message: string } | null>(null);

    // Bulk repo<->Sentry project mapping table, shown once connected - this is the primary flow
    // (not RepoSentrySection.tsx, which is single-repo detail/signals view only; doing hundreds
    // of repos one at a time there doesn't scale, so this card is the unified bulk place both to
    // map and to correct mappings later). The full repo list is fetched once and then
    // sorted/searched/paginated entirely client-side (ClientTable) - repo counts here are small
    // enough that this is simpler and flicker-free compared to round-tripping the server on every
    // page click or column sort (which was the previous, visibly janky, implementation).
    const [allRepos, setAllRepos] = useState<Repository[]>([]);
    const [reposLoading, setReposLoading] = useState(false);
    const [reposError, setReposError] = useState<string | null>(null);
    const [rowBusy, setRowBusy] = useState<Record<number, boolean>>({});
    const [bulkMapping, setBulkMapping] = useState(false);
    const [detailRepo, setDetailRepo] = useState<Repository | null>(null);
    // Default sort: mapped repos first (requirement: "whatever is matched should show up"),
    // implemented as a real, user-toggleable column sort rather than a one-off special case -
    // the accessor returns '' for unmapped repos, which naturally sorts before any real project
    // name, so descending puts every mapped repo ahead of every unmapped one.
    const [sorting, setSorting] = useState<SortingState>([{ id: 'sentry_project', desc: true }]);
    const [rowSelection, setRowSelection] = useState<RowSelectionState>({});
    const [pagination, setPagination] = useState({ pageIndex: 0, pageSize: 20 });
    const REPOS_PAGE_SIZE = 200;

    const loadAllRepos = useCallback(async () => {
        if (!currentOrg) return;
        setReposLoading(true);
        setReposError(null);
        try {
            let page = 1;
            let acc: Repository[] = [];
            for (;;) {
                const r = await getRepositories({ page, perPage: REPOS_PAGE_SIZE });
                acc = acc.concat(r.repositories);
                if (acc.length >= r.total || r.repositories.length === 0 || page > 25) break;
                page += 1;
            }
            setAllRepos(acc);
        } catch (e: any) {
            setReposError(e?.message || 'Failed to load repositories');
        } finally {
            setReposLoading(false);
        }
    }, [currentOrg?.id]);

    const loadConfig = useCallback(async () => {
        if (!currentOrg) return;
        setLoading(true);
        setError(null);
        try {
            const response = await getSentryConfig(currentOrg.id);
            setConfig(response);
            if (response.configured) {
                setOrgSlug(response.sentry_org_slug || '');
            }
        } catch {
            setConfig({ configured: false });
        } finally {
            setLoading(false);
        }
    }, [currentOrg?.id]);

    useEffect(() => {
        loadConfig();
    }, [loadConfig]);

    useEffect(() => {
        if (config?.configured) loadAllRepos();
    }, [config?.configured, loadAllRepos]);

    const linkFor = useCallback(
        (repoId: number) => config?.sentry_project_links?.find((l) => l.repository_id === repoId),
        [config?.sentry_project_links],
    );

    const projectNameFor = useCallback(
        (slug: string) => config?.sentry_projects?.find((p) => p.slug === slug)?.name || slug,
        [config?.sentry_projects],
    );

    // Which repo (if any) currently holds each Sentry project, so the dropdown can
    // flag a slug as a reassignment instead of silently double-mapping it.
    const repoForProjectSlug = useCallback(
        (slug: string, excludeRepoId: number) => {
            const link = config?.sentry_project_links?.find((l) => l.sentry_project_slug === slug && l.repository_id !== excludeRepoId);
            if (!link) return undefined;
            return allRepos.find((r) => r.id === link.repository_id);
        },
        [config?.sentry_project_links, allRepos],
    );

    const projectOptionsFor = useCallback(
        (repoId: number) => [
            { value: '', label: 'Unmapped' },
            ...(config?.sentry_projects || []).map((p) => {
                const takenBy = repoForProjectSlug(p.slug, repoId);
                return {
                    value: p.slug,
                    label: takenBy ? `${p.name || p.slug} (reassign from ${takenBy.full_name})` : p.name || p.slug,
                };
            }),
        ],
        [config?.sentry_projects, repoForProjectSlug],
    );

    const sentryProjectUrl = useCallback(
        (slug: string) => (config?.sentry_org_slug ? `https://${config.sentry_org_slug}.sentry.io/projects/${slug}/` : undefined),
        [config?.sentry_org_slug],
    );

    const setRowBusyState = (repoId: number, busy: boolean) =>
        setRowBusy((prev) => ({ ...prev, [repoId]: busy }));

    const handleProjectChange = async (repo: Repository, slug: string) => {
        if (!currentOrg) return;
        setRowBusyState(repo.id, true);
        try {
            if (slug) {
                const takenBy = repoForProjectSlug(slug, repo.id);
                await putSentryProjectLink(currentOrg.id, repo.id, { sentry_project_slug: slug });
                if (takenBy) {
                    await deleteSentryProjectLink(currentOrg.id, takenBy.id);
                    notify.success(`Reassigned ${projectNameFor(slug)} from ${takenBy.full_name} to ${repo.full_name}`);
                }
            } else {
                await deleteSentryProjectLink(currentOrg.id, repo.id);
            }
            await loadConfig();
        } catch (e: any) {
            notify.error(e?.message || `Failed to update the Sentry mapping for ${repo.full_name}`);
        } finally {
            setRowBusyState(repo.id, false);
        }
    };

    const handleToggleEnabled = async (repo: Repository, enabled: boolean) => {
        if (!currentOrg) return;
        const link = linkFor(repo.id);
        setRowBusyState(repo.id, true);
        try {
            await putSentryProjectLink(currentOrg.id, repo.id, { sentry_project_slug: link?.sentry_project_slug ?? null, enabled });
            await loadConfig();
        } catch (e: any) {
            notify.error(e?.message || `Failed to update Sentry status for ${repo.full_name}`);
        } finally {
            setRowBusyState(repo.id, false);
        }
    };

    const handleImportHistory = async (repo: Repository) => {
        if (!currentOrg) return;
        setRowBusyState(repo.id, true);
        try {
            await triggerSentryBackfill(currentOrg.id, repo.id);
            await loadConfig();
            notify.success(`Started importing Sentry history for ${repo.full_name}.`);
        } catch (e: any) {
            notify.error(e?.message || `Failed to start the Sentry import for ${repo.full_name}`);
        } finally {
            setRowBusyState(repo.id, false);
        }
    };

    const selectedRepoIds = useMemo(
        () => Object.keys(rowSelection).filter((id) => rowSelection[id]).map(Number),
        [rowSelection],
    );

    // Fuzzy-match unmapped repos against the Sentry project list and save every suggestion above
    // the threshold in one go. Gmail-style default: with nothing selected, this acts on every
    // unmapped repo across the whole org (not just the current page/selection) - the "auto-map
    // effort" that should just happen by default. Selecting rows (one, several, or "select all
    // N") narrows it to just that selection, mirroring Gmail's own select-then-bulk-act pattern.
    const handleAutoMap = async () => {
        if (!currentOrg || !config?.sentry_projects?.length) return;
        setBulkMapping(true);
        try {
            const pool = selectedRepoIds.length > 0
                ? allRepos.filter((r) => selectedRepoIds.includes(r.id))
                : allRepos;
            const candidates = pool.filter((r) => !linkFor(r.id)?.sentry_project_slug);
            const matches = candidates
                .map((r) => ({
                    repo: r,
                    match: bestMatch(r.name, config.sentry_projects!, (p) => p.slug) || bestMatch(r.name, config.sentry_projects!, (p) => p.name),
                }))
                .filter((m): m is { repo: Repository; match: NonNullable<typeof m.match> } => !!m.match);
            if (matches.length === 0) {
                notify.info('No confident automatic matches found.');
                return;
            }
            await Promise.all(matches.map((m) => putSentryProjectLink(currentOrg.id, m.repo.id, { sentry_project_slug: m.match.slug })));
            await loadConfig();
            setRowSelection({});
            notify.success(`Auto-mapped ${matches.length} repositor${matches.length === 1 ? 'y' : 'ies'} to a matching Sentry project.`);
        } catch (e: any) {
            notify.error(e?.message || 'Failed to auto-map some repositories');
        } finally {
            setBulkMapping(false);
        }
    };

    const handleTestConnection = async () => {
        if (!currentOrg) return;
        if (!apiToken || !orgSlug) {
            setTestResult({ type: 'error', message: 'Both the API token and organization slug are required.' });
            return;
        }
        setIsTesting(true);
        setTestResult(null);
        try {
            const result = await testSentryConfig(currentOrg.id, { api_token: apiToken, sentry_org_slug: orgSlug });
            if (result.success) {
                setTestResult({ type: 'success', message: result.message || 'Connected successfully.' });
                notify.success('Sentry connection test succeeded.');
            } else {
                setTestResult({ type: 'error', message: result.message || 'Could not connect to Sentry with these credentials.' });
                notify.error('Sentry connection test failed.');
            }
        } catch (err: any) {
            const message = err.message || 'Failed to test Sentry connection';
            setTestResult({ type: 'error', message });
            notify.error(message);
        } finally {
            setIsTesting(false);
        }
    };

    const handleSave = async () => {
        if (!currentOrg) return;
        if (!apiToken) {
            setError('API token is required');
            return;
        }
        if (!orgSlug) {
            setError('Organization slug is required');
            return;
        }
        setSaving(true);
        setError(null);
        setSuccess(null);
        try {
            const response = await putSentryConfig(currentOrg.id, { api_token: apiToken, sentry_org_slug: orgSlug });
            setConfig(response);
            setEditMode(false);
            setApiToken('');
            setTestResult(null);
            setSuccess('Sentry connected successfully.');
        } catch (err: any) {
            setError(err.message || 'Failed to save Sentry configuration');
        } finally {
            setSaving(false);
        }
    };

    const handleDisconnect = () => {
        if (!currentOrg || !config?.configured) return;
        setPurgeOnDisconnect(false);
        setShowDisconnectModal(true);
    };

    const confirmDisconnect = async () => {
        if (!currentOrg || !config?.configured) return;
        setDisconnecting(true);
        setError(null);
        setSuccess(null);
        try {
            await deleteSentryConfig(currentOrg.id, purgeOnDisconnect);
            setSuccess('Sentry disconnected successfully.');
            setConfig({ configured: false });
            setEditMode(false);
            setShowDisconnectModal(false);
        } catch (err: any) {
            setError(err.message || 'Failed to disconnect Sentry');
        } finally {
            setDisconnecting(false);
        }
    };

    const repoColumns = useMemo<ColumnDef<Repository>[]>(() => [
        {
            id: 'select',
            size: 32,
            enableSorting: false,
            header: ({ table }) => (
                <input
                    type="checkbox"
                    checked={table.getIsAllPageRowsSelected()}
                    ref={(el) => {
                        if (el) el.indeterminate = table.getIsSomePageRowsSelected() && !table.getIsAllPageRowsSelected();
                    }}
                    onChange={table.getToggleAllPageRowsSelectedHandler()}
                    aria-label="Select all repositories on this page"
                    className="h-4 w-4 rounded border-slate-500 bg-slate-700 text-blue-500 focus:ring-blue-500"
                />
            ),
            cell: ({ row }) => (
                <input
                    type="checkbox"
                    checked={row.getIsSelected()}
                    onChange={row.getToggleSelectedHandler()}
                    aria-label={`Select ${row.original.full_name}`}
                    className="h-4 w-4 rounded border-slate-500 bg-slate-700 text-blue-500 focus:ring-blue-500"
                />
            ),
        },
        {
            id: 'repository',
            size: 260,
            accessorKey: 'full_name',
            filterFn: 'includesString',
            header: ({ column }) => (
                <div className="flex items-center justify-between gap-2">
                    <SortableHeaderLabel label="Repository" onToggle={column.getToggleSortingHandler()} />
                    <div className="flex items-center gap-2">
                        <SortIcon sorted={column.getIsSorted()} onToggle={column.getToggleSortingHandler()} />
                        <HeaderFilterPopover icon={LuSearch} label="Search repositories">
                            <Input
                                placeholder="Search repositories..."
                                value={(column.getFilterValue() as string) ?? ''}
                                onChange={(e) => column.setFilterValue(e.target.value || undefined)}
                                aria-label="Search repositories"
                                className="text-sm"
                            />
                        </HeaderFilterPopover>
                    </div>
                </div>
            ),
            cell: ({ row }) => (
                row.original.web_url ? (
                    <a
                        href={row.original.web_url}
                        target="_blank"
                        rel="noreferrer"
                        className="text-slate-200 hover:text-blue-300 underline truncate block max-w-[18rem]"
                        title={row.original.full_name}
                    >
                        {row.original.full_name}
                    </a>
                ) : (
                    <span className="text-slate-200 truncate block max-w-[18rem]" title={row.original.full_name}>
                        {row.original.full_name}
                    </span>
                )
            ),
        },
        {
            id: 'sentry_project',
            size: 240,
            // '' for unmapped repos sorts before any real project name, so the default
            // descending sort (set as the initial `sorting` state) puts mapped repos first.
            accessorFn: (repo) => {
                const slug = linkFor(repo.id)?.sentry_project_slug;
                return slug ? projectNameFor(slug) : '';
            },
            header: ({ column }) => (
                <div className="flex items-center justify-between gap-2">
                    <SortableHeaderLabel label="Sentry project" onToggle={column.getToggleSortingHandler()} />
                    <SortIcon sorted={column.getIsSorted()} onToggle={column.getToggleSortingHandler()} />
                </div>
            ),
            cell: ({ row }) => {
                const repo = row.original;
                const link = linkFor(repo.id);
                const busy = !!rowBusy[repo.id];
                const suggestion = !link?.sentry_project_slug && config?.sentry_projects?.length
                    ? bestMatch(repo.name, config.sentry_projects, (p) => p.slug) || bestMatch(repo.name, config.sentry_projects, (p) => p.name)
                    : null;
                const projectUrl = link?.sentry_project_slug ? sentryProjectUrl(link.sentry_project_slug) : undefined;
                return (
                    <div>
                        <div className="flex items-center gap-2">
                            <Select
                                value={link?.sentry_project_slug || ''}
                                onChange={(e) => handleProjectChange(repo, e.target.value)}
                                disabled={busy}
                                options={projectOptionsFor(repo.id)}
                                className="!py-1 text-xs min-w-[10rem]"
                            />
                            {projectUrl && (
                                <a
                                    href={projectUrl}
                                    target="_blank"
                                    rel="noreferrer"
                                    className="text-slate-400 hover:text-blue-300"
                                    title="Open in Sentry"
                                >
                                    <LuExternalLink size={13} />
                                </a>
                            )}
                            {busy && <Spinner size="sm" />}
                        </div>
                        {suggestion && (
                            <button
                                type="button"
                                className="mt-1 text-[11px] text-blue-400 hover:text-blue-300 underline"
                                onClick={() => handleProjectChange(repo, suggestion.slug)}
                            >
                                Suggested: {suggestion.name || suggestion.slug}
                            </button>
                        )}
                    </div>
                );
            },
        },
        {
            id: 'enabled',
            size: 90,
            accessorFn: (repo) => !!linkFor(repo.id)?.enabled,
            header: ({ column }) => (
                <div className="flex items-center justify-between gap-2">
                    <SortableHeaderLabel label="Enabled" onToggle={column.getToggleSortingHandler()} />
                    <SortIcon sorted={column.getIsSorted()} onToggle={column.getToggleSortingHandler()} />
                </div>
            ),
            cell: ({ row }) => {
                const repo = row.original;
                const link = linkFor(repo.id);
                const busy = !!rowBusy[repo.id];
                return (
                    <Toggle
                        checked={!!link?.enabled}
                        onChange={(enabled) => handleToggleEnabled(repo, enabled)}
                        disabled={busy || !link?.sentry_project_slug}
                        aria-label={`Enable Sentry signals for ${repo.full_name}`}
                    />
                );
            },
        },
        {
            id: 'import',
            size: 220,
            accessorFn: (repo) => {
                const status = linkFor(repo.id)?.backfill_status;
                return status === 'done' ? 3 : status === 'running' ? 2 : status === 'error' ? 1 : 0;
            },
            header: ({ column }) => (
                <div className="flex items-center justify-between gap-2">
                    <SortableHeaderLabel label="Import" onToggle={column.getToggleSortingHandler()} />
                    <SortIcon sorted={column.getIsSorted()} onToggle={column.getToggleSortingHandler()} />
                </div>
            ),
            cell: ({ row }) => {
                const repo = row.original;
                const link = linkFor(repo.id);
                const busy = !!rowBusy[repo.id];
                const status = link?.backfill_status;
                if (!link?.sentry_project_slug) {
                    return <span className="text-xs text-slate-600">-</span>;
                }
                if (status === 'running') {
                    return (
                        <span className="inline-flex items-center gap-1.5 text-xs text-blue-300">
                            <Spinner size="sm" /> Importing…
                        </span>
                    );
                }
                if (status === 'done') {
                    return (
                        <span className="text-xs text-green-300">
                            Done ({link.events_imported} {link.events_imported === 1 ? 'issue' : 'issues'})
                            <button type="button" className="ml-2 text-blue-400 hover:text-blue-300 underline" onClick={() => handleImportHistory(repo)}>Re-import</button>
                            <button type="button" className="ml-2 text-blue-400 hover:text-blue-300 underline" onClick={() => setDetailRepo(repo)}>Details</button>
                        </span>
                    );
                }
                if (status === 'error') {
                    return (
                        <span className="text-xs text-red-300" title={link.backfill_error}>
                            Failed
                            <button type="button" className="ml-2 text-blue-400 hover:text-blue-300 underline" onClick={() => handleImportHistory(repo)}>Retry</button>
                        </span>
                    );
                }
                return (
                    <button type="button" disabled={busy} className="text-xs font-medium text-blue-400 hover:text-blue-300 underline disabled:opacity-50" onClick={() => handleImportHistory(repo)}>
                        Import history
                    </button>
                );
            },
        },
        // eslint-disable-next-line react-hooks/exhaustive-deps
    ], [config, rowBusy, linkFor, projectNameFor, projectOptionsFor, sentryProjectUrl]);

    const repoTable = useReactTable({
        data: allRepos,
        columns: repoColumns,
        getRowId: (repo) => String(repo.id),
        getCoreRowModel: getCoreRowModel(),
        getSortedRowModel: getSortedRowModel(),
        getFilteredRowModel: getFilteredRowModel(),
        getPaginationRowModel: getPaginationRowModel(),
        enableRowSelection: true,
        state: { sorting, rowSelection, pagination },
        onSortingChange: setSorting,
        onRowSelectionChange: setRowSelection,
        onPaginationChange: setPagination,
    });

    return (
        <div className="bg-slate-800 rounded-lg border border-slate-700 overflow-hidden">
            <div className="p-5">
                <div className="flex items-start space-x-4">
                    <div className="flex-shrink-0 mt-1">
                        <div className="w-10 h-10 rounded-lg bg-slate-900 flex items-center justify-center">
                            <SiSentry className="w-6 h-6 text-[#362D59]" />
                        </div>
                    </div>
                    <div className="flex-1 min-w-0">
                        <div className="flex items-center justify-between">
                            <div>
                                <h4 className="text-white font-medium">Sentry</h4>
                                <p className="text-sm text-slate-400">
                                    Import production error outcomes from Sentry to improve the risk model's predictions
                                </p>
                            </div>
                            {!loading && (
                                <div className="flex-shrink-0 ml-4">
                                    {config?.configured ? (
                                        <span className="inline-flex items-center px-2.5 py-0.5 rounded-full text-xs font-medium bg-green-900 text-green-200">
                                            Connected
                                        </span>
                                    ) : (
                                        <span className="inline-flex items-center px-2.5 py-0.5 rounded-full text-xs font-medium bg-slate-700 text-slate-300">
                                            Not connected
                                        </span>
                                    )}
                                </div>
                            )}
                        </div>

                        {error && (
                            <div className="mt-3">
                                <Alert variant="error" onClose={() => setError(null)}>
                                    {error}
                                </Alert>
                            </div>
                        )}

                        {success && (
                            <div className="mt-3">
                                <Alert variant="success" onClose={() => setSuccess(null)}>
                                    {success}
                                </Alert>
                            </div>
                        )}

                        {loading ? (
                            <div className="mt-3">
                                <div className="w-5 h-5 border-2 border-blue-500 border-t-transparent rounded-full animate-spin"></div>
                            </div>
                        ) : config?.configured && !editMode ? (
                            <>
                                <div className="mt-3 flex items-center justify-between gap-3 flex-wrap">
                                    <div className="flex items-center space-x-3 flex-wrap gap-y-2">
                                        {config.sentry_org_slug && (
                                            <span className="text-xs text-slate-500">
                                                Sentry org: <code className="px-1.5 py-0.5 bg-slate-900/60 border border-slate-600 text-slate-100 rounded">{config.sentry_org_slug}</code>
                                            </span>
                                        )}
                                    </div>
                                    <div className="flex items-center space-x-3">
                                        <Button size="sm" variant="outline" className="!px-2 !py-1 border-blue-500/60 text-blue-300 hover:border-blue-400 hover:bg-blue-500/10 hover:text-blue-200" onClick={() => setEditMode(true)}>
                                            Edit
                                        </Button>
                                        <Button size="sm" variant="outline" className="!px-2 !py-1 border-red-500/60 text-red-300 hover:border-red-400 hover:bg-red-500/10 hover:text-red-200" onClick={handleDisconnect}>
                                            Disconnect
                                        </Button>
                                    </div>
                                </div>

                                <div className="mt-5 pt-4 border-t border-slate-700/60">
                                    <div className="flex items-start justify-between gap-3 flex-wrap mb-3">
                                        <div>
                                            <h5 className="text-sm font-semibold text-slate-200">Repository mapping</h5>
                                            <p className="mt-1 text-xs text-slate-400 leading-relaxed max-w-xl">
                                                Map each repository to a Sentry project to feed its production error outcomes into the risk model.
                                            </p>
                                        </div>
                                        <Button
                                            size="sm"
                                            variant="outline"
                                            className="!px-2 !py-1 border-blue-500/60 text-blue-300 hover:border-blue-400 hover:bg-blue-500/10 hover:text-blue-200 flex-shrink-0"
                                            onClick={handleAutoMap}
                                            isLoading={bulkMapping}
                                            disabled={!config.sentry_projects?.length || reposLoading}
                                        >
                                            {selectedRepoIds.length > 0 ? `Auto-map selected (${selectedRepoIds.length})` : 'Auto-map all unmapped'}
                                        </Button>
                                    </div>

                                    {selectedRepoIds.length > 0 && (
                                        <div className="mb-3 flex items-center justify-between gap-3 rounded-md bg-blue-500/10 border border-blue-500/30 px-3 py-2 text-sm text-blue-200">
                                            <span>{selectedRepoIds.length} selected</span>
                                            <button type="button" className="underline hover:text-blue-100" onClick={() => setRowSelection({})}>Clear selection</button>
                                        </div>
                                    )}

                                    {/* Gmail-style "select all N" escalation: ticking every row on the current page offers to
                                        extend the selection to every repository the search/filter currently matches. */}
                                    {repoTable.getIsAllPageRowsSelected() && repoTable.getFilteredRowModel().rows.length > repoTable.getRowModel().rows.length && (
                                        <div className="mb-3 text-xs text-slate-400">
                                            All {repoTable.getRowModel().rows.length} repositories on this page are selected.{' '}
                                            <button
                                                type="button"
                                                className="text-blue-400 hover:text-blue-300 underline"
                                                onClick={() => {
                                                    const all: RowSelectionState = {};
                                                    repoTable.getFilteredRowModel().rows.forEach((r) => { all[r.id] = true; });
                                                    setRowSelection(all);
                                                }}
                                            >
                                                Select all {repoTable.getFilteredRowModel().rows.length} repositories
                                            </button>
                                        </div>
                                    )}

                                    <ClientTable
                                        table={repoTable}
                                        columnWidths={['3rem', '26%', '28%', '12%', '26%']}
                                        loading={reposLoading}
                                        loadingLabel="Loading repositories..."
                                        error={reposError}
                                        onRetry={loadAllRepos}
                                        isEmpty={allRepos.length === 0}
                                        empty={{
                                            title: 'No repositories yet',
                                            description: 'Connect a Git provider under Git Providers first.',
                                            action: (
                                                <Link to="/git" className="text-blue-400 hover:text-blue-300 underline text-sm">Git Providers</Link>
                                            ),
                                        }}
                                        pageSizeOptions={[10, 20, 50]}
                                    />
                                </div>

                                {detailRepo && currentOrg && (
                                    <ImportDetailModal repo={detailRepo} orgId={currentOrg.id} onClose={() => setDetailRepo(null)} />
                                )}
                            </>
                        ) : (
                            <div className="mt-4 space-y-5">
                                <div>
                                    <label className="block text-sm font-semibold text-slate-200 mb-1">Organization Slug</label>
                                    <p className="text-xs text-slate-400 leading-relaxed mb-2">
                                        Open{' '}
                                        <a href="https://sentry.io/organizations/" target="_blank" rel="noopener noreferrer" className="text-blue-400 hover:text-blue-300 underline font-medium">
                                            sentry.io/organizations
                                        </a>
                                        {' '}— your org's slug is shown in a read-only text field right under its name there. Copy that value exactly.
                                    </p>
                                    <input
                                        type="text"
                                        autoComplete="off"
                                        value={orgSlug}
                                        onChange={(e) => { setOrgSlug(e.target.value); setTestResult(null); }}
                                        placeholder="e.g. my-company"
                                        className="w-full px-3 py-2 text-sm bg-slate-700 border border-slate-600 rounded-lg text-white placeholder-slate-500 focus:outline-none focus:ring-2 focus:ring-blue-500 focus:border-transparent"
                                    />
                                </div>
                                <div>
                                    <label className="block text-sm font-semibold text-slate-200 mb-1">API Token</label>
                                    <p className="text-xs text-slate-400 leading-relaxed mb-2">
                                        Create one at{' '}
                                        <a href="https://sentry.io/settings/account/api/auth-tokens/new-token/" target="_blank" rel="noopener noreferrer" className="text-blue-400 hover:text-blue-300 underline font-medium">
                                            sentry.io/settings/account/api/auth-tokens/new-token
                                        </a>
                                        {' '}with the <strong className="text-slate-200">org:read</strong>, <strong className="text-slate-200">project:read</strong>, and <strong className="text-slate-200">event:read</strong> scopes checked. Paste the generated token below.
                                    </p>
                                    <input
                                        type="text"
                                        autoComplete="one-time-code"
                                        data-lpignore="true"
                                        data-1p-ignore="true"
                                        name="sentry-token-not-a-password"
                                        value={apiToken}
                                        onChange={(e) => { setApiToken(e.target.value); setTestResult(null); }}
                                        placeholder="sntryu_xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"
                                        style={{ WebkitTextSecurity: 'disc' } as React.CSSProperties & { WebkitTextSecurity: string }}
                                        className="w-full px-3 py-2 text-sm bg-slate-700 border border-slate-600 rounded-lg text-white placeholder-slate-500 focus:outline-none focus:ring-2 focus:ring-blue-500 focus:border-transparent"
                                    />
                                </div>

                                {testResult && (
                                    <Alert variant={testResult.type === 'success' ? 'success' : 'error'}>
                                        {testResult.message}
                                    </Alert>
                                )}
                            </div>
                        )}

                        {(!config?.configured || editMode) && (
                            <div className="mt-4 flex items-center space-x-3">
                                    <Button
                                        size="sm"
                                        variant="outline"
                                        onClick={handleTestConnection}
                                        disabled={isTesting || saving || !apiToken || !orgSlug}
                                        isLoading={isTesting}
                                    >
                                        Test Connection
                                    </Button>
                                    <Button
                                        size="sm"
                                        variant="primary"
                                        onClick={handleSave}
                                        disabled={saving || isTesting || !apiToken || !orgSlug}
                                        isLoading={saving}
                                    >
                                        Save
                                    </Button>
                                    {editMode && (
                                        <Button
                                            size="sm"
                                            variant="ghost"
                                            onClick={() => {
                                                setEditMode(false);
                                                setApiToken('');
                                                setTestResult(null);
                                                setOrgSlug(config?.sentry_org_slug || '');
                                            }}
                                        >
                                            Cancel
                                        </Button>
                                    )}
                                </div>
                        )}
                    </div>
                </div>
            </div>
            {showDisconnectModal && createPortal(
                <div className="fixed inset-0 z-[9999] flex items-center justify-center p-4">
                    <div className="absolute inset-0 bg-black/70 backdrop-blur-sm" onClick={() => setShowDisconnectModal(false)} />
                    <div className="relative bg-slate-800 rounded-lg border border-slate-600 shadow-2xl max-w-sm w-full">
                        <div className="flex items-center justify-between p-5 border-b border-slate-700">
                            <div className="flex items-center space-x-3">
                                <div className="w-10 h-10 rounded-full bg-red-500/20 flex items-center justify-center">
                                    <svg className="w-5 h-5 text-red-400" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                                        <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M12 9v2m0 4h.01m-6.938 4h13.856c1.54 0 2.502-1.667 1.732-3L13.732 4c-.77-1.333-2.694-1.333-3.464 0L3.34 16c-.77 1.333.192 3 1.732 3z" />
                                    </svg>
                                </div>
                                <h2 className="text-lg font-semibold text-white">Disconnect Sentry</h2>
                            </div>
                        </div>
                        <div className="p-5 space-y-3">
                            <p className="text-slate-300">Are you sure you want to disconnect Sentry from this organization?</p>
                            <label className="flex items-start gap-2 text-sm text-slate-300">
                                <input
                                    type="checkbox"
                                    checked={purgeOnDisconnect}
                                    onChange={(e) => setPurgeOnDisconnect(e.target.checked)}
                                    className="mt-0.5"
                                />
                                <span>
                                    Also delete all imported Sentry signals and outcomes for this organization.
                                    Leave unchecked to keep what's already been learned from them.
                                </span>
                            </label>
                        </div>
                        <div className="flex items-center justify-end space-x-3 p-5 bg-slate-900/50 border-t border-slate-700 rounded-b-lg">
                            <button
                                type="button"
                                onClick={confirmDisconnect}
                                disabled={disconnecting}
                                className="px-4 py-2 text-sm font-medium text-red-300 bg-red-500/10 border border-red-500/40 hover:bg-red-500/20 rounded-lg transition-colors disabled:opacity-50 disabled:cursor-not-allowed flex items-center space-x-2"
                            >
                                {disconnecting ? (
                                    <>
                                        <div className="w-4 h-4 border-2 border-red-300 border-t-transparent rounded-full animate-spin"></div>
                                        <span>Disconnecting...</span>
                                    </>
                                ) : (
                                    <>
                                        <svg className="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                                            <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M6 18L18 6M6 6l12 12" />
                                        </svg>
                                        <span>Disconnect</span>
                                    </>
                                )}
                            </button>
                            <button
                                type="button"
                                onClick={() => setShowDisconnectModal(false)}
                                disabled={disconnecting}
                                autoFocus
                                className="px-4 py-2 text-sm font-medium text-white bg-blue-600 hover:bg-blue-700 rounded-lg transition-colors disabled:opacity-50 disabled:cursor-not-allowed"
                            >
                                Cancel
                            </button>
                        </div>
                    </div>
                </div>,
                document.body
            )}
        </div>
    );
};

// New Relic's entity<->repo mapping is mostly automatic (the discovery sweep's tag-match and
// deploy-marker-commit-match tiers, run server-side on every sync - see
// internal/newrelicintegration/sync.go's runDiscoverySweep), so unlike Sentry there is no bulk
// mapping table here: just the org-level connection form, with the manual per-entity fallback
// living in RepoNewRelicSection.tsx instead (one repo's detail view, where "100s of services"
// isn't a scaling problem since most will have already auto-linked by the time an admin looks).
const NewRelicIntegration: React.FC<{ currentOrg: any }> = ({ currentOrg }) => {
    const [config, setConfig] = useState<NewRelicOrgConfig | null>(null);
    const [loading, setLoading] = useState(true);
    const [saving, setSaving] = useState(false);
    const [disconnecting, setDisconnecting] = useState(false);
    const [showDisconnectModal, setShowDisconnectModal] = useState(false);
    const [purgeOnDisconnect, setPurgeOnDisconnect] = useState(false);
    const [error, setError] = useState<string | null>(null);
    const [success, setSuccess] = useState<string | null>(null);
    const [editMode, setEditMode] = useState(false);
    const [apiKey, setApiKey] = useState('');
    const [accountId, setAccountId] = useState('');
    const [region, setRegion] = useState<'US' | 'EU'>('US');

    useEscapeKey(() => setShowDisconnectModal(false));

    const [isTesting, setIsTesting] = useState(false);
    const [testResult, setTestResult] = useState<{ type: 'success' | 'error'; message: string } | null>(null);

    // Org-wide entity<->repository mapping - same bulk repo-row table as SentryIntegration's
    // below, not a separate entity-centric view - the only real difference from Sentry is
    // cardinality: a New Relic entity (e.g. one APM service) can legitimately back MULTIPLE
    // repositories (a split monorepo, a library + its consumer, etc.), so unlike Sentry's
    // dropdown this one never "steals" an entity from another repo when assigning it elsewhere,
    // and there's a dedicated bulk-assign action for "link this one entity to N repos at once".
    const [entityLinks, setEntityLinks] = useState<NewRelicEntityLink[]>([]);
    const [linksLoading, setLinksLoading] = useState(false);
    const [linksError, setLinksError] = useState<string | null>(null);
    const [rowBusy, setRowBusy] = useState<Record<number, boolean>>({});
    const [syncing, setSyncing] = useState(false);

    const [allRepos, setAllRepos] = useState<Repository[]>([]);
    const [reposLoading, setReposLoading] = useState(false);
    const [reposError, setReposError] = useState<string | null>(null);
    const [bulkMapping, setBulkMapping] = useState(false);
    const [bulkAssignGuid, setBulkAssignGuid] = useState('');
    const [bulkAssigning, setBulkAssigning] = useState(false);
    const [sorting, setSorting] = useState<SortingState>([{ id: 'newrelic_entity', desc: true }]);
    const [rowSelection, setRowSelection] = useState<RowSelectionState>({});
    const [pagination, setPagination] = useState({ pageIndex: 0, pageSize: 20 });
    const [detailRepo, setDetailRepo] = useState<Repository | null>(null);
    const REPOS_PAGE_SIZE = 200;

    const loadAllRepos = useCallback(async () => {
        if (!currentOrg) return;
        setReposLoading(true);
        setReposError(null);
        try {
            let page = 1;
            let acc: Repository[] = [];
            for (;;) {
                const r = await getRepositories({ page, perPage: REPOS_PAGE_SIZE });
                acc = acc.concat(r.repositories);
                if (acc.length >= r.total || r.repositories.length === 0 || page > 25) break;
                page += 1;
            }
            setAllRepos(acc);
        } catch (e: any) {
            setReposError(e?.message || 'Failed to load repositories');
        } finally {
            setReposLoading(false);
        }
    }, [currentOrg?.id]);

    const loadConfig = useCallback(async () => {
        if (!currentOrg) return;
        setLoading(true);
        setError(null);
        try {
            const response = await getNewRelicConfig(currentOrg.id);
            setConfig(response);
            if (response.configured) {
                setAccountId(response.account_id || '');
                setRegion(response.region || 'US');
            }
        } catch {
            setConfig({ configured: false });
        } finally {
            setLoading(false);
        }
    }, [currentOrg?.id]);

    const loadEntityLinks = useCallback(async () => {
        if (!currentOrg) return;
        setLinksLoading(true);
        setLinksError(null);
        try {
            const response = await listAllNewRelicEntityLinks(currentOrg.id);
            setEntityLinks(response.entity_links || []);
        } catch (e: any) {
            setLinksError(e?.message || 'Failed to load New Relic entity mappings');
        } finally {
            setLinksLoading(false);
        }
    }, [currentOrg?.id]);

    useEffect(() => {
        loadConfig();
    }, [loadConfig]);

    useEffect(() => {
        if (config?.configured) {
            loadEntityLinks();
            loadAllRepos();
        }
    }, [config?.configured, loadEntityLinks, loadAllRepos]);

    // Poll while any link's backfill is running, same convention as RepoSentrySection.tsx.
    useEffect(() => {
        if (!entityLinks.some((l) => l.backfill_status === 'running')) return;
        const t = setTimeout(loadEntityLinks, 5000);
        return () => clearTimeout(t);
    }, [entityLinks, loadEntityLinks]);

    // The repo this entity is primarily linked to for table display/editing - a repo could in
    // principle hold more than one link (APM + Kubernetes, say), but the mapping table's single
    // dropdown column edits/shows the first one, same one-field-per-row shape as Sentry's table.
    const linkFor = useCallback(
        (repoId: number) => entityLinks.find((l) => l.repository_id === repoId),
        [entityLinks],
    );

    const entityOptionsFor = useCallback(
        () => [
            { value: '', label: 'Unmapped' },
            ...(config?.newrelic_entities || []).map((e) => ({ value: e.guid, label: `${e.name} (${e.type})` })),
        ],
        [config?.newrelic_entities],
    );

    const setRowBusyState = (repoId: number, busy: boolean) => setRowBusy((prev) => ({ ...prev, [repoId]: busy }));

    // Unlike SentryIntegration's handleProjectChange, this never deletes the link from
    // whichever other repo currently holds this entity - one entity legitimately backing
    // several repositories is the whole point of this integration's cardinality.
    const handleEntityChange = async (repo: Repository, guid: string) => {
        if (!currentOrg) return;
        setRowBusyState(repo.id, true);
        try {
            if (guid) {
                const entity = config?.newrelic_entities?.find((e) => e.guid === guid);
                await putNewRelicEntityLink(currentOrg.id, repo.id, {
                    entity_guid: guid,
                    entity_name: entity?.name || guid,
                    entity_type: (entity?.type || 'APM') as NewRelicEntityLink['entity_type'],
                });
            } else {
                const current = linkFor(repo.id);
                if (current) await deleteNewRelicEntityLink(currentOrg.id, repo.id, current.entity_guid);
            }
            await loadEntityLinks();
        } catch (e: any) {
            notify.error(e?.message || `Failed to update the New Relic mapping for ${repo.full_name}`);
        } finally {
            setRowBusyState(repo.id, false);
        }
    };

    const handleToggleEnabled = async (repo: Repository, enabled: boolean) => {
        if (!currentOrg) return;
        const link = linkFor(repo.id);
        if (!link) return;
        setRowBusyState(repo.id, true);
        try {
            await putNewRelicEntityLink(currentOrg.id, repo.id, {
                entity_guid: link.entity_guid,
                entity_name: link.entity_name,
                entity_type: link.entity_type,
                enabled,
            });
            await loadEntityLinks();
        } catch (e: any) {
            notify.error(e?.message || `Failed to update New Relic status for ${repo.full_name}`);
        } finally {
            setRowBusyState(repo.id, false);
        }
    };

    const handleImportHistory = async (repo: Repository) => {
        if (!currentOrg) return;
        const link = linkFor(repo.id);
        if (!link) return;
        setRowBusyState(repo.id, true);
        try {
            await triggerNewRelicBackfill(currentOrg.id, repo.id, link.entity_guid);
            await loadEntityLinks();
            notify.success(`Started importing New Relic history for ${repo.full_name}.`);
        } catch (e: any) {
            notify.error(e?.message || `Failed to start the New Relic import for ${repo.full_name}`);
        } finally {
            setRowBusyState(repo.id, false);
        }
    };

    const selectedRepoIds = useMemo(
        () => Object.keys(rowSelection).filter((id) => rowSelection[id]).map(Number),
        [rowSelection],
    );

    // Links the chosen entity to every selected repo in one action - the "bulk assign 1 New
    // Relic entity to many repos" flow Sentry's table has no equivalent of, since Sentry's own
    // cardinality doesn't need it.
    const handleBulkAssign = async () => {
        if (!currentOrg || !bulkAssignGuid || selectedRepoIds.length === 0) return;
        const entity = config?.newrelic_entities?.find((e) => e.guid === bulkAssignGuid);
        if (!entity) return;
        setBulkAssigning(true);
        try {
            await Promise.all(selectedRepoIds.map((repoId) => putNewRelicEntityLink(currentOrg.id, repoId, {
                entity_guid: entity.guid,
                entity_name: entity.name,
                entity_type: entity.type as NewRelicEntityLink['entity_type'],
            })));
            await loadEntityLinks();
            setRowSelection({});
            setBulkAssignGuid('');
            notify.success(`Linked ${entity.name} to ${selectedRepoIds.length} repositor${selectedRepoIds.length === 1 ? 'y' : 'ies'}.`);
        } catch (e: any) {
            notify.error(e?.message || 'Failed to bulk-assign the entity');
        } finally {
            setBulkAssigning(false);
        }
    };

    // Fuzzy-matches unmapped repos against the entity list and links every confident suggestion
    // in one go - same Gmail-style default as SentryIntegration's handleAutoMap: with nothing
    // selected, acts on every unmapped repo org-wide; a selection narrows it to just that.
    const handleAutoMap = async () => {
        if (!currentOrg || !config?.newrelic_entities?.length) return;
        setBulkMapping(true);
        try {
            const pool = selectedRepoIds.length > 0 ? allRepos.filter((r) => selectedRepoIds.includes(r.id)) : allRepos;
            const candidates = pool.filter((r) => !linkFor(r.id));
            const matches = candidates
                .map((r) => ({ repo: r, match: bestMatch(r.name, config.newrelic_entities!, (e) => e.name) }))
                .filter((m): m is { repo: Repository; match: NonNullable<typeof m.match> } => !!m.match);
            if (matches.length === 0) {
                notify.info('No confident automatic matches found.');
                return;
            }
            await Promise.all(matches.map((m) => putNewRelicEntityLink(currentOrg.id, m.repo.id, {
                entity_guid: m.match.guid,
                entity_name: m.match.name,
                entity_type: m.match.type as NewRelicEntityLink['entity_type'],
            })));
            await loadEntityLinks();
            setRowSelection({});
            notify.success(`Auto-mapped ${matches.length} repositor${matches.length === 1 ? 'y' : 'ies'} to a matching entity.`);
        } catch (e: any) {
            notify.error(e?.message || 'Failed to auto-map some repositories');
        } finally {
            setBulkMapping(false);
        }
    };

    // Runs the discovery sweep synchronously and reloads - the "Sync now" button's real action
    // (not just re-reading cached rows), so re-running auto-discovery doesn't require waiting
    // for the periodic dispatch job.
    const handleSyncNow = async () => {
        if (!currentOrg) return;
        setSyncing(true);
        try {
            const response = await syncNewRelicNow(currentOrg.id);
            // The response already carries the post-sync entity list + entity links -
            // render it directly instead of making a second request to see the result.
            setConfig(response);
            setEntityLinks(response.entity_links || []);
            const { sync_result: result } = response;
            if (result.errors?.length) {
                notify.error(`Sync finished with ${result.errors.length} error(s). See logs for details.`);
            } else {
                notify.success(`Synced ${result.entities_synced} entity link(s), ${result.events_imported} signal(s) imported.`);
            }
        } catch (e: any) {
            notify.error(e?.message || 'Failed to sync New Relic');
        } finally {
            setSyncing(false);
        }
    };

    const handleTestConnection = async () => {
        if (!currentOrg) return;
        if (!apiKey || !accountId) {
            setTestResult({ type: 'error', message: 'Both the User API Key and account ID are required.' });
            return;
        }
        setIsTesting(true);
        setTestResult(null);
        try {
            const result = await testNewRelicConfig(currentOrg.id, { api_key: apiKey, account_id: accountId, region });
            if (result.success) {
                setTestResult({ type: 'success', message: result.message || 'Connected successfully.' });
                notify.success('New Relic connection test succeeded.');
            } else {
                setTestResult({ type: 'error', message: result.message || 'Could not connect to New Relic with these credentials.' });
                notify.error('New Relic connection test failed.');
            }
        } catch (err: any) {
            const message = err.message || 'Failed to test New Relic connection';
            setTestResult({ type: 'error', message });
            notify.error(message);
        } finally {
            setIsTesting(false);
        }
    };

    const handleSave = async () => {
        if (!currentOrg) return;
        if (!apiKey) {
            setError('User API Key is required');
            return;
        }
        if (!accountId) {
            setError('Account ID is required');
            return;
        }
        setSaving(true);
        setError(null);
        setSuccess(null);
        try {
            const response = await putNewRelicConfig(currentOrg.id, { api_key: apiKey, account_id: accountId, region });
            // The save itself already ran the discovery sweep synchronously and the response
            // carries its result (entity list + entity links) directly - render it immediately,
            // no second click or page refresh needed to see what connecting just found.
            setConfig(response);
            setEntityLinks(response.entity_links || []);
            setEditMode(false);
            setApiKey('');
            setTestResult(null);
            setSuccess('New Relic connected successfully.');
            loadAllRepos();
        } catch (err: any) {
            setError(err.message || 'Failed to save New Relic configuration');
        } finally {
            setSaving(false);
        }
    };

    const handleDisconnect = () => {
        if (!currentOrg || !config?.configured) return;
        setPurgeOnDisconnect(false);
        setShowDisconnectModal(true);
    };

    const confirmDisconnect = async () => {
        if (!currentOrg || !config?.configured) return;
        setDisconnecting(true);
        setError(null);
        setSuccess(null);
        try {
            await deleteNewRelicConfig(currentOrg.id, purgeOnDisconnect);
            setSuccess('New Relic disconnected successfully.');
            setConfig({ configured: false });
            setEditMode(false);
            setShowDisconnectModal(false);
        } catch (err: any) {
            setError(err.message || 'Failed to disconnect New Relic');
        } finally {
            setDisconnecting(false);
        }
    };

    const repoColumns = useMemo<ColumnDef<Repository>[]>(() => [
        {
            id: 'select',
            size: 32,
            enableSorting: false,
            header: ({ table }) => (
                <input
                    type="checkbox"
                    checked={table.getIsAllPageRowsSelected()}
                    ref={(el) => {
                        if (el) el.indeterminate = table.getIsSomePageRowsSelected() && !table.getIsAllPageRowsSelected();
                    }}
                    onChange={table.getToggleAllPageRowsSelectedHandler()}
                    aria-label="Select all repositories on this page"
                    className="h-4 w-4 rounded border-slate-500 bg-slate-700 text-blue-500 focus:ring-blue-500"
                />
            ),
            cell: ({ row }) => (
                <input
                    type="checkbox"
                    checked={row.getIsSelected()}
                    onChange={row.getToggleSelectedHandler()}
                    aria-label={`Select ${row.original.full_name}`}
                    className="h-4 w-4 rounded border-slate-500 bg-slate-700 text-blue-500 focus:ring-blue-500"
                />
            ),
        },
        {
            id: 'repository',
            size: 260,
            accessorKey: 'full_name',
            filterFn: 'includesString',
            header: ({ column }) => (
                <div className="flex items-center justify-between gap-2">
                    <SortableHeaderLabel label="Repository" onToggle={column.getToggleSortingHandler()} />
                    <div className="flex items-center gap-2">
                        <SortIcon sorted={column.getIsSorted()} onToggle={column.getToggleSortingHandler()} />
                        <HeaderFilterPopover icon={LuSearch} label="Search repositories">
                            <Input
                                placeholder="Search repositories..."
                                value={(column.getFilterValue() as string) ?? ''}
                                onChange={(e) => column.setFilterValue(e.target.value || undefined)}
                                aria-label="Search repositories"
                                className="text-sm"
                            />
                        </HeaderFilterPopover>
                    </div>
                </div>
            ),
            cell: ({ row }) => (
                row.original.web_url ? (
                    <a
                        href={row.original.web_url}
                        target="_blank"
                        rel="noreferrer"
                        className="text-slate-200 hover:text-blue-300 underline truncate block max-w-[18rem]"
                        title={row.original.full_name}
                    >
                        {row.original.full_name}
                    </a>
                ) : (
                    <span className="text-slate-200 truncate block max-w-[18rem]" title={row.original.full_name}>
                        {row.original.full_name}
                    </span>
                )
            ),
        },
        {
            id: 'newrelic_entity',
            size: 260,
            // '' for unmapped repos sorts before any real entity name, so the default descending
            // sort (set as the initial `sorting` state) puts mapped repos first.
            accessorFn: (repo) => linkFor(repo.id)?.entity_name || '',
            header: ({ column }) => (
                <div className="flex items-center justify-between gap-2">
                    <SortableHeaderLabel label="New Relic entity" onToggle={column.getToggleSortingHandler()} />
                    <SortIcon sorted={column.getIsSorted()} onToggle={column.getToggleSortingHandler()} />
                </div>
            ),
            cell: ({ row }) => {
                const repo = row.original;
                const link = linkFor(repo.id);
                const busy = !!rowBusy[repo.id];
                const suggestion = !link && config?.newrelic_entities?.length
                    ? bestMatch(repo.name, config.newrelic_entities, (e) => e.name) || bestMatch(repo.full_name, config.newrelic_entities, (e) => e.name)
                    : null;
                // Only the two tiers the discovery sweep creates on its own (tag/deploy-marker
                // match) are worth calling out here - "Manual" was the default/expected case for
                // every link a person confirms, including ones created via the Auto-map/bulk-
                // assign helpers (those still go through the same manual-link endpoint), so
                // labelling it "Manual" next to something the user just auto-mapped read as
                // contradictory. A single inline icon with a tooltip replaces the old full-width
                // badge-on-its-own-line for the two cases that do matter.
                const autoMatchLabel = link?.match_method === 'tag_match'
                    ? 'Automatically matched via New Relic tag'
                    : link?.match_method === 'deploy_match'
                        ? 'Automatically matched via a deploy-marker commit'
                        : null;
                return (
                    <div>
                        <div className="flex items-center gap-2">
                            <Select
                                value={link?.entity_guid || ''}
                                onChange={(e) => handleEntityChange(repo, e.target.value)}
                                disabled={busy}
                                options={entityOptionsFor()}
                                className="!py-1 text-xs min-w-[12rem]"
                            />
                            {busy && <Spinner size="sm" />}
                            {autoMatchLabel && (
                                <span title={autoMatchLabel} className="inline-flex items-center justify-center w-4 h-4 rounded-full bg-blue-900/50 text-blue-300 flex-shrink-0">
                                    <svg className="w-2.5 h-2.5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                                        <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2.5} d="M13 16h-1v-4h-1m1-4h.01M21 12a9 9 0 11-18 0 9 9 0 0118 0z" />
                                    </svg>
                                </span>
                            )}
                        </div>
                        {!link && suggestion && (
                            <button
                                type="button"
                                className="mt-1 text-[11px] text-blue-400 hover:text-blue-300 underline block"
                                onClick={() => handleEntityChange(repo, suggestion.guid)}
                            >
                                Suggested: {suggestion.name}
                            </button>
                        )}
                    </div>
                );
            },
        },
        {
            id: 'enabled',
            size: 90,
            accessorFn: (repo) => !!linkFor(repo.id)?.enabled,
            header: ({ column }) => (
                <div className="flex items-center justify-between gap-2">
                    <SortableHeaderLabel label="Enabled" onToggle={column.getToggleSortingHandler()} />
                    <SortIcon sorted={column.getIsSorted()} onToggle={column.getToggleSortingHandler()} />
                </div>
            ),
            cell: ({ row }) => {
                const repo = row.original;
                const link = linkFor(repo.id);
                const busy = !!rowBusy[repo.id];
                return (
                    <Toggle
                        checked={!!link?.enabled}
                        onChange={(enabled) => handleToggleEnabled(repo, enabled)}
                        disabled={busy || !link}
                        aria-label={`Enable New Relic signals for ${repo.full_name}`}
                    />
                );
            },
        },
        {
            id: 'import',
            size: 220,
            accessorFn: (repo) => {
                const status = linkFor(repo.id)?.backfill_status;
                return status === 'done' ? 3 : status === 'running' ? 2 : status === 'error' ? 1 : 0;
            },
            header: ({ column }) => (
                <div className="flex items-center justify-between gap-2">
                    <SortableHeaderLabel label="Import" onToggle={column.getToggleSortingHandler()} />
                    <SortIcon sorted={column.getIsSorted()} onToggle={column.getToggleSortingHandler()} />
                </div>
            ),
            cell: ({ row }) => {
                const repo = row.original;
                const link = linkFor(repo.id);
                const busy = !!rowBusy[repo.id];
                const status = link?.backfill_status;
                if (!link) {
                    return <span className="text-xs text-slate-600">-</span>;
                }
                if (status === 'running') {
                    return (
                        <span className="inline-flex items-center gap-1.5 text-xs text-blue-300">
                            <Spinner size="sm" /> Importing…
                        </span>
                    );
                }
                if (status === 'done') {
                    return (
                        <span className="text-xs text-green-300">
                            Done ({link.events_imported} {link.events_imported === 1 ? 'signal' : 'signals'})
                            <button type="button" className="ml-2 text-blue-400 hover:text-blue-300 underline" onClick={() => handleImportHistory(repo)}>Re-import</button>
                            <button type="button" className="ml-2 text-blue-400 hover:text-blue-300 underline" onClick={() => setDetailRepo(repo)}>Details</button>
                        </span>
                    );
                }
                if (status === 'error') {
                    return (
                        <span className="text-xs text-red-300" title={link.backfill_error}>
                            Failed
                            <button type="button" className="ml-2 text-blue-400 hover:text-blue-300 underline" onClick={() => handleImportHistory(repo)}>Retry</button>
                        </span>
                    );
                }
                return (
                    <button type="button" disabled={busy} className="text-xs font-medium text-blue-400 hover:text-blue-300 underline disabled:opacity-50" onClick={() => handleImportHistory(repo)}>
                        Import history
                    </button>
                );
            },
        },
        // eslint-disable-next-line react-hooks/exhaustive-deps
    ], [config, rowBusy, linkFor, entityOptionsFor]);

    const repoTable = useReactTable({
        data: allRepos,
        columns: repoColumns,
        getRowId: (repo) => String(repo.id),
        getCoreRowModel: getCoreRowModel(),
        getSortedRowModel: getSortedRowModel(),
        getFilteredRowModel: getFilteredRowModel(),
        getPaginationRowModel: getPaginationRowModel(),
        enableRowSelection: true,
        state: { sorting, rowSelection, pagination },
        onSortingChange: setSorting,
        onRowSelectionChange: setRowSelection,
        onPaginationChange: setPagination,
    });

    return (
        <div className="bg-slate-800 rounded-lg border border-slate-700 overflow-hidden">
            <div className="p-5">
                <div className="flex items-start space-x-4">
                    <div className="flex-shrink-0 mt-1">
                        <div className="w-10 h-10 rounded-lg bg-slate-900 flex items-center justify-center">
                            <SiNewrelic className="w-6 h-6 text-[#1CE783]" />
                        </div>
                    </div>
                    <div className="flex-1 min-w-0">
                        <div className="flex items-center justify-between">
                            <div>
                                <h4 className="text-white font-medium">New Relic</h4>
                                <p className="text-sm text-slate-400">
                                    Import APM, infrastructure, Kubernetes, browser, mobile, and synthetic production signals from New Relic to improve the risk model's predictions
                                </p>
                            </div>
                            {!loading && (
                                <div className="flex-shrink-0 ml-4">
                                    {config?.configured ? (
                                        <span className="inline-flex items-center px-2.5 py-0.5 rounded-full text-xs font-medium bg-green-900 text-green-200">
                                            Connected
                                        </span>
                                    ) : (
                                        <span className="inline-flex items-center px-2.5 py-0.5 rounded-full text-xs font-medium bg-slate-700 text-slate-300">
                                            Not connected
                                        </span>
                                    )}
                                </div>
                            )}
                        </div>

                        {error && (
                            <div className="mt-3">
                                <Alert variant="error" onClose={() => setError(null)}>
                                    {error}
                                </Alert>
                            </div>
                        )}

                        {success && (
                            <div className="mt-3">
                                <Alert variant="success" onClose={() => setSuccess(null)}>
                                    {success}
                                </Alert>
                            </div>
                        )}

                        {loading ? (
                            <div className="mt-3">
                                <div className="w-5 h-5 border-2 border-blue-500 border-t-transparent rounded-full animate-spin"></div>
                            </div>
                        ) : config?.configured && !editMode ? (
                            <div className="mt-3 flex items-center justify-between gap-3 flex-wrap">
                                <div className="flex items-center space-x-3 flex-wrap gap-y-2">
                                    {config.account_id && (
                                        <span className="text-xs text-slate-500">
                                            Account: <code className="px-1.5 py-0.5 bg-slate-900/60 border border-slate-600 text-slate-100 rounded">{config.account_id}</code>
                                        </span>
                                    )}
                                    <span className="text-xs text-slate-500">
                                        Region: <code className="px-1.5 py-0.5 bg-slate-900/60 border border-slate-600 text-slate-100 rounded">{config.region || 'US'}</code>
                                    </span>
                                </div>
                                <div className="flex items-center space-x-3">
                                    <Button size="sm" variant="outline" className="!px-2 !py-1 border-blue-500/60 text-blue-300 hover:border-blue-400 hover:bg-blue-500/10 hover:text-blue-200" onClick={() => setEditMode(true)}>
                                        Edit
                                    </Button>
                                    <Button size="sm" variant="outline" className="!px-2 !py-1 border-red-500/60 text-red-300 hover:border-red-400 hover:bg-red-500/10 hover:text-red-200" onClick={handleDisconnect}>
                                        Disconnect
                                    </Button>
                                </div>
                            </div>
                        ) : (
                            <div className="mt-4 space-y-5">
                                <div>
                                    <label className="block text-sm font-semibold text-slate-200 mb-1">Region</label>
                                    <p className="text-xs text-slate-400 leading-relaxed mb-2">
                                        Where your New Relic account lives - this changes which API endpoint is used, not whether the integration works.
                                    </p>
                                    <div className="flex items-center gap-4">
                                        <label className="flex items-center gap-2 text-sm text-slate-200">
                                            <input type="radio" name="newrelic-region" checked={region === 'US'} onChange={() => setRegion('US')} />
                                            US (api.newrelic.com)
                                        </label>
                                        <label className="flex items-center gap-2 text-sm text-slate-200">
                                            <input type="radio" name="newrelic-region" checked={region === 'EU'} onChange={() => setRegion('EU')} />
                                            EU (api.eu.newrelic.com)
                                        </label>
                                    </div>
                                </div>
                                <div>
                                    <label className="block text-sm font-semibold text-slate-200 mb-1">User API Key</label>
                                    <p className="text-xs text-slate-400 leading-relaxed mb-2">
                                        Open{' '}
                                        <a
                                            href={region === 'EU' ? 'https://one.eu.newrelic.com/api-keys' : 'https://one.newrelic.com/api-keys'}
                                            target="_blank"
                                            rel="noopener noreferrer"
                                            className="text-blue-400 hover:text-blue-300 underline font-medium"
                                        >
                                            one.{region === 'EU' ? 'eu.' : ''}newrelic.com/api-keys
                                        </a>
                                        {' '}and click <strong className="text-slate-200">Create a key</strong> in the top-right. Set{' '}
                                        <strong className="text-slate-200">Key type</strong> to <strong className="text-slate-200">User</strong> (not "Ingest - License"),
                                        give it a name, and save. The full key is shown once at creation - copy it immediately and paste it below.
                                    </p>
                                    <input
                                        type="text"
                                        autoComplete="one-time-code"
                                        data-lpignore="true"
                                        data-1p-ignore="true"
                                        name="newrelic-key-not-a-password"
                                        value={apiKey}
                                        onChange={(e) => { setApiKey(e.target.value); setTestResult(null); }}
                                        placeholder="NRAK-xxxxxxxxxxxxxxxxxxxxxxxxxxx"
                                        style={{ WebkitTextSecurity: 'disc' } as React.CSSProperties & { WebkitTextSecurity: string }}
                                        className="w-full px-3 py-2 text-sm bg-slate-700 border border-slate-600 rounded-lg text-white placeholder-slate-500 focus:outline-none focus:ring-2 focus:ring-blue-500 focus:border-transparent"
                                    />
                                </div>
                                <div>
                                    <label className="block text-sm font-semibold text-slate-200 mb-1">Account ID</label>
                                    <p className="text-xs text-slate-400 leading-relaxed mb-2">
                                        On the same{' '}
                                        <a
                                            href={region === 'EU' ? 'https://one.eu.newrelic.com/api-keys' : 'https://one.newrelic.com/api-keys'}
                                            target="_blank"
                                            rel="noopener noreferrer"
                                            className="text-blue-400 hover:text-blue-300 underline font-medium"
                                        >
                                            API keys page
                                        </a>
                                        , the key you just created has an <strong className="text-slate-200">Account</strong> column - the number in
                                        parentheses next to the account name is this ID. It's also visible in the URL of any entity page
                                        (e.g. <code className="px-1 py-0.5 bg-slate-900/60 border border-slate-600 text-slate-300 rounded text-[11px]">/accounts/8802835/...</code>).
                                    </p>
                                    <input
                                        type="text"
                                        autoComplete="off"
                                        value={accountId}
                                        onChange={(e) => { setAccountId(e.target.value); setTestResult(null); }}
                                        placeholder="e.g. 8802835"
                                        className="w-full px-3 py-2 text-sm bg-slate-700 border border-slate-600 rounded-lg text-white placeholder-slate-500 focus:outline-none focus:ring-2 focus:ring-blue-500 focus:border-transparent"
                                    />
                                </div>

                                {testResult && (
                                    <Alert variant={testResult.type === 'success' ? 'success' : 'error'}>
                                        {testResult.message}
                                    </Alert>
                                )}
                            </div>
                        )}

                        {(!config?.configured || editMode) && (
                            <div className="mt-4 flex items-center space-x-3">
                                <Button
                                    size="sm"
                                    variant="outline"
                                    onClick={handleTestConnection}
                                    disabled={isTesting || saving || !apiKey || !accountId}
                                    isLoading={isTesting}
                                >
                                    Test Connection
                                </Button>
                                <Button
                                    size="sm"
                                    variant="primary"
                                    onClick={handleSave}
                                    disabled={saving || isTesting || !apiKey || !accountId}
                                    isLoading={saving}
                                >
                                    Save
                                </Button>
                                {editMode && (
                                    <Button
                                        size="sm"
                                        variant="ghost"
                                        onClick={() => {
                                            setEditMode(false);
                                            setApiKey('');
                                            setTestResult(null);
                                            setAccountId(config?.account_id || '');
                                            setRegion(config?.region || 'US');
                                        }}
                                    >
                                        Cancel
                                    </Button>
                                )}
                            </div>
                        )}

                        {saving && (
                            <p className="mt-2 text-xs text-slate-400 flex items-center gap-1.5">
                                <Spinner size="sm" /> Saving credentials and running the first discovery sync (tag match, deploy-marker match) - this can take a few seconds...
                            </p>
                        )}

                        {config?.configured && !editMode && (
                            <div className="mt-5 pt-4 border-t border-slate-700/60">
                                <div className="flex items-start justify-between gap-3 flex-wrap mb-3">
                                    <div>
                                        <h5 className="text-sm font-semibold text-slate-200">Repository mapping</h5>
                                        <p className="mt-1 text-xs text-slate-400 leading-relaxed max-w-xl">
                                            Map each repository to a New Relic entity to feed its production signals into the risk model. Rows map themselves
                                            automatically where possible (tag match, then deploy-marker commit match) - one entity can back several
                                            repositories, so assigning the same entity to more than one row here is expected, not a conflict.
                                        </p>
                                        <p className="mt-1.5 text-xs text-amber-300/90 leading-relaxed max-w-xl">
                                            Auto-matched and auto-mapped rows are a best-effort aid, not a final statement - please verify them,
                                            especially on an account with only a few entities where a name-similarity match is weaker evidence.
                                        </p>
                                    </div>
                                    <div className="flex items-center gap-2 flex-shrink-0">
                                        <Button size="sm" variant="outline" className="!px-2 !py-1" onClick={handleSyncNow} isLoading={syncing}>
                                            Sync now
                                        </Button>
                                        <Button
                                            size="sm"
                                            variant="outline"
                                            className="!px-2 !py-1 border-blue-500/60 text-blue-300 hover:border-blue-400 hover:bg-blue-500/10 hover:text-blue-200"
                                            onClick={handleAutoMap}
                                            isLoading={bulkMapping}
                                            disabled={!config.newrelic_entities?.length || reposLoading}
                                        >
                                            {selectedRepoIds.length > 0 ? `Auto-map selected (${selectedRepoIds.length})` : 'Auto-map all unmapped'}
                                        </Button>
                                    </div>
                                </div>

                                {linksError && <Alert variant="error">{linksError}</Alert>}

                                {selectedRepoIds.length > 0 && (
                                    <div className="mb-3 flex items-center justify-between gap-3 flex-wrap rounded-md bg-blue-500/10 border border-blue-500/30 px-3 py-2 text-sm text-blue-200">
                                        <span>{selectedRepoIds.length} selected</span>
                                        <div className="flex items-center gap-2 flex-wrap">
                                            <Select
                                                value={bulkAssignGuid}
                                                onChange={(e) => setBulkAssignGuid(e.target.value)}
                                                options={[
                                                    { value: '', label: 'Assign to entity...' },
                                                    ...(config.newrelic_entities || []).map((e) => ({ value: e.guid, label: `${e.name} (${e.type})` })),
                                                ]}
                                                className="!py-1 text-xs"
                                            />
                                            <Button size="sm" variant="outline" className="!px-2 !py-1" disabled={!bulkAssignGuid || bulkAssigning} isLoading={bulkAssigning} onClick={handleBulkAssign}>
                                                Assign to {selectedRepoIds.length} repo{selectedRepoIds.length === 1 ? '' : 's'}
                                            </Button>
                                            <button type="button" className="underline hover:text-blue-100" onClick={() => setRowSelection({})}>Clear selection</button>
                                        </div>
                                    </div>
                                )}

                                {/* Gmail-style "select all N" escalation: ticking every row on the current page offers to
                                    extend the selection to every repository the search/filter currently matches. */}
                                {repoTable.getIsAllPageRowsSelected() && repoTable.getFilteredRowModel().rows.length > repoTable.getRowModel().rows.length && (
                                    <div className="mb-3 text-xs text-slate-400">
                                        All {repoTable.getRowModel().rows.length} repositories on this page are selected.{' '}
                                        <button
                                            type="button"
                                            className="text-blue-400 hover:text-blue-300 underline"
                                            onClick={() => {
                                                const all: RowSelectionState = {};
                                                repoTable.getFilteredRowModel().rows.forEach((r) => { all[r.id] = true; });
                                                setRowSelection(all);
                                            }}
                                        >
                                            Select all {repoTable.getFilteredRowModel().rows.length} repositories
                                        </button>
                                    </div>
                                )}

                                <ClientTable
                                    table={repoTable}
                                    columnWidths={['3rem', '26%', '28%', '12%', '26%']}
                                    loading={reposLoading || (linksLoading && entityLinks.length === 0)}
                                    loadingLabel="Loading repositories..."
                                    error={reposError}
                                    onRetry={loadAllRepos}
                                    isEmpty={allRepos.length === 0}
                                    empty={{
                                        title: 'No repositories yet',
                                        description: 'Connect a Git provider under Git Providers first.',
                                        action: (
                                            <Link to="/git" className="text-blue-400 hover:text-blue-300 underline text-sm">Git Providers</Link>
                                        ),
                                    }}
                                    pageSizeOptions={[10, 20, 50]}
                                />

                                {detailRepo && currentOrg && (
                                    <NewRelicImportDetailModal repo={detailRepo} orgId={currentOrg.id} onClose={() => setDetailRepo(null)} />
                                )}
                            </div>
                        )}
                    </div>
                </div>
            </div>
            {showDisconnectModal && createPortal(
                <div className="fixed inset-0 z-[9999] flex items-center justify-center p-4">
                    <div className="absolute inset-0 bg-black/70 backdrop-blur-sm" onClick={() => setShowDisconnectModal(false)} />
                    <div className="relative bg-slate-800 rounded-lg border border-slate-600 shadow-2xl max-w-sm w-full">
                        <div className="flex items-center justify-between p-5 border-b border-slate-700">
                            <div className="flex items-center space-x-3">
                                <div className="w-10 h-10 rounded-full bg-red-500/20 flex items-center justify-center">
                                    <svg className="w-5 h-5 text-red-400" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                                        <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M12 9v2m0 4h.01m-6.938 4h13.856c1.54 0 2.502-1.667 1.732-3L13.732 4c-.77-1.333-2.694-1.333-3.464 0L3.34 16c-.77 1.333.192 3 1.732 3z" />
                                    </svg>
                                </div>
                                <h2 className="text-lg font-semibold text-white">Disconnect New Relic</h2>
                            </div>
                        </div>
                        <div className="p-5 space-y-3">
                            <p className="text-slate-300">Are you sure you want to disconnect New Relic from this organization?</p>
                            <label className="flex items-start gap-2 text-sm text-slate-300">
                                <input
                                    type="checkbox"
                                    checked={purgeOnDisconnect}
                                    onChange={(e) => setPurgeOnDisconnect(e.target.checked)}
                                    className="mt-0.5"
                                />
                                <span>
                                    Also delete every imported New Relic signal and outcome, and retrain the risk model without them.
                                </span>
                            </label>
                        </div>
                        <div className="flex items-center justify-end gap-3 p-5 border-t border-slate-700">
                            <button
                                type="button"
                                onClick={() => setShowDisconnectModal(false)}
                                disabled={disconnecting}
                                className="px-4 py-2 text-sm font-medium text-slate-300 hover:text-white transition-colors disabled:opacity-50"
                            >
                                Cancel
                            </button>
                            <button
                                type="button"
                                onClick={confirmDisconnect}
                                disabled={disconnecting}
                                autoFocus
                                className="px-4 py-2 text-sm font-medium text-white bg-red-600 hover:bg-red-700 rounded-lg transition-colors disabled:opacity-50 disabled:cursor-not-allowed"
                            >
                                {disconnecting ? 'Disconnecting...' : 'Disconnect'}
                            </button>
                        </div>
                    </div>
                </div>,
                document.body
            )}
        </div>
    );
};

// "What was imported, and what has been learned" drill-in for one repo's Sentry import - without
// this, the mapping table's "Done (N issues)" text is just a number with nothing to back it up,
// which isn't enough to convince anyone the integration actually did something real.
const ImportDetailModal: React.FC<{ repo: Repository; orgId: number; onClose: () => void }> = ({ repo, orgId, onClose }) => {
    const [data, setData] = useState<SentrySignalsPage | null>(null);
    const [loading, setLoading] = useState(true);
    const [error, setError] = useState<string | null>(null);

    useEscapeKey(onClose);

    useEffect(() => {
        let cancelled = false;
        (async () => {
            setLoading(true);
            setError(null);
            try {
                const res = await getSentryRepoSignals(orgId, repo.id, 1, 20);
                if (!cancelled) setData(res);
            } catch (e: any) {
                if (!cancelled) setError(e?.message || 'Failed to load imported signals');
            } finally {
                if (!cancelled) setLoading(false);
            }
        })();
        return () => { cancelled = true; };
    }, [orgId, repo.id]);

    const hasFixability = (data?.rows || []).some((r) => r.seer_fixability != null);

    return createPortal(
        <div className="fixed inset-0 z-[9999] flex items-center justify-center p-4">
            <div className="absolute inset-0 bg-black/70 backdrop-blur-sm" onClick={onClose} />
            <div className="relative bg-slate-800 rounded-lg border border-slate-600 shadow-2xl max-w-3xl w-full max-h-[85vh] overflow-y-auto">
                <div className="flex items-center justify-between p-5 border-b border-slate-700">
                    <div>
                        <h2 className="text-lg font-semibold text-white">Sentry import: {repo.full_name}</h2>
                        <p className="text-xs text-slate-400 mt-0.5">What was imported, and how it's being used.</p>
                    </div>
                    <button type="button" onClick={onClose} aria-label="Close" className="text-slate-400 hover:text-slate-200">
                        <Icons.Close />
                    </button>
                </div>
                <div className="p-5 space-y-6">
                    {loading ? (
                        <div className="flex justify-center py-10"><Spinner /></div>
                    ) : error ? (
                        <Alert variant="error">{error}</Alert>
                    ) : (
                        <>
                            <div>
                                <h3 className="text-sm font-semibold text-white mb-2">Imported signals ({data?.total ?? 0})</h3>
                                {!data?.rows.length ? (
                                    <p className="text-sm text-slate-400">No signals imported yet.</p>
                                ) : (
                                    <div className="overflow-x-auto">
                                        <table className="w-full text-sm">
                                            <thead>
                                                <tr className="text-left text-xs text-slate-400 border-b border-slate-700">
                                                    <th className="py-2 pr-3">File</th>
                                                    <th className="py-2 pr-3">Function</th>
                                                    <th className="py-2 pr-3">Errors</th>
                                                    <th className="py-2 pr-3">Blast radius</th>
                                                    {hasFixability && <th className="py-2 pr-3">Seer fixability</th>}
                                                    <th className="py-2 pr-3">Issue</th>
                                                </tr>
                                            </thead>
                                            <tbody>
                                                {data.rows.map((row, i) => (
                                                    <tr key={`${row.file_path}-${i}`} className="border-b border-slate-800 last:border-0">
                                                        <td className="py-2 pr-3 font-mono text-slate-300 truncate max-w-xs" title={row.file_path}>{row.file_path}</td>
                                                        <td className="py-2 pr-3 text-slate-400">{row.function_name || '-'}</td>
                                                        <td className="py-2 pr-3 text-white">{row.error_count}</td>
                                                        <td className="py-2 pr-3 text-white">{row.blast_radius}</td>
                                                        {hasFixability && (
                                                            <td className="py-2 pr-3 text-slate-300">
                                                                {row.seer_fixability != null ? `${Math.round(row.seer_fixability * 100)}%` : '-'}
                                                            </td>
                                                        )}
                                                        <td className="py-2 pr-3">
                                                            {row.sentry_issue_url ? (
                                                                <a href={row.sentry_issue_url} target="_blank" rel="noopener noreferrer" className="text-blue-400 hover:text-blue-300 underline">View</a>
                                                            ) : '-'}
                                                        </td>
                                                    </tr>
                                                ))}
                                            </tbody>
                                        </table>
                                    </div>
                                )}
                            </div>

                            <div>
                                <h3 className="text-sm font-semibold text-white mb-2">Confirmed incidents ({data?.outcomes.length ?? 0})</h3>
                                {!data?.outcomes.length ? (
                                    <p className="text-sm text-slate-400">
                                        None yet for this repo - that needs a PR here that shipped and was then tied to a real Sentry incident.
                                        The signals above are already factored into every new PR's score either way.
                                    </p>
                                ) : (
                                    <div className="overflow-x-auto">
                                        <table className="w-full text-sm">
                                            <thead>
                                                <tr className="text-left text-xs text-slate-400 border-b border-slate-700">
                                                    <th className="py-2 pr-3">PR</th>
                                                    <th className="py-2 pr-3">What happened</th>
                                                    <th className="py-2 pr-3">Issue</th>
                                                    <th className="py-2 pr-3">When</th>
                                                </tr>
                                            </thead>
                                            <tbody>
                                                {data.outcomes.map((o, i) => (
                                                    <tr key={`${o.review_id}-${i}`} className="border-b border-slate-800 last:border-0">
                                                        <td className="py-2 pr-3">
                                                            <Link to={`/reviews/${o.review_id}`} className="text-blue-400 hover:text-blue-300 underline" onClick={onClose}>#{o.review_id}</Link>
                                                        </td>
                                                        <td className="py-2 pr-3 text-slate-300">{o.outcome_type === 'incident' ? 'Caused an incident' : o.outcome_type}</td>
                                                        <td className="py-2 pr-3">
                                                            {o.sentry_issue_url ? (
                                                                <a href={o.sentry_issue_url} target="_blank" rel="noopener noreferrer" className="text-blue-400 hover:text-blue-300 underline">View</a>
                                                            ) : '-'}
                                                        </td>
                                                        <td className="py-2 pr-3 text-slate-400">{new Date(o.created_at).toLocaleString()}</td>
                                                    </tr>
                                                ))}
                                            </tbody>
                                        </table>
                                    </div>
                                )}
                            </div>
                        </>
                    )}
                </div>
            </div>
        </div>,
        document.body,
    );
};

// Mirrors ImportDetailModal's shape exactly (what was imported, what the risk model actually
// learned from it) for New Relic's own signal/outcome shape - signal_type stands in for Sentry's
// single "error count" column since New Relic's taxonomy spans several signal types per entity,
// and detail_url replaces sentry_issue_url as New Relic's own deep link.
const NewRelicImportDetailModal: React.FC<{ repo: Repository; orgId: number; onClose: () => void }> = ({ repo, orgId, onClose }) => {
    const [data, setData] = useState<NewRelicSignalsPage | null>(null);
    const [loading, setLoading] = useState(true);
    const [error, setError] = useState<string | null>(null);

    useEscapeKey(onClose);

    useEffect(() => {
        let cancelled = false;
        (async () => {
            setLoading(true);
            setError(null);
            try {
                const res = await getNewRelicRepoSignals(orgId, repo.id, 1, 20);
                if (!cancelled) setData(res);
            } catch (e: any) {
                if (!cancelled) setError(e?.message || 'Failed to load imported signals');
            } finally {
                if (!cancelled) setLoading(false);
            }
        })();
        return () => { cancelled = true; };
    }, [orgId, repo.id]);

    return createPortal(
        <div className="fixed inset-0 z-[9999] flex items-center justify-center p-4">
            <div className="absolute inset-0 bg-black/70 backdrop-blur-sm" onClick={onClose} />
            <div className="relative bg-slate-800 rounded-lg border border-slate-600 shadow-2xl max-w-3xl w-full max-h-[85vh] overflow-y-auto">
                <div className="flex items-center justify-between p-5 border-b border-slate-700">
                    <div>
                        <h2 className="text-lg font-semibold text-white">New Relic import: {repo.full_name}</h2>
                        <p className="text-xs text-slate-400 mt-0.5">What was imported, and how it's being used.</p>
                    </div>
                    <button type="button" onClick={onClose} aria-label="Close" className="text-slate-400 hover:text-slate-200">
                        <Icons.Close />
                    </button>
                </div>
                <div className="p-5 space-y-6">
                    {loading ? (
                        <div className="flex justify-center py-10"><Spinner /></div>
                    ) : error ? (
                        <Alert variant="error">{error}</Alert>
                    ) : (
                        <>
                            <div>
                                <h3 className="text-sm font-semibold text-white mb-2">Imported signals ({data?.total ?? 0})</h3>
                                {!data?.rows.length ? (
                                    <p className="text-sm text-slate-400">No signals imported yet.</p>
                                ) : (
                                    <div className="overflow-x-auto">
                                        <table className="w-full text-sm">
                                            <thead>
                                                <tr className="text-left text-xs text-slate-400 border-b border-slate-700">
                                                    <th className="py-2 pr-3">Signal</th>
                                                    <th className="py-2 pr-3">File</th>
                                                    <th className="py-2 pr-3">Function</th>
                                                    <th className="py-2 pr-3">Value</th>
                                                    <th className="py-2 pr-3">Events</th>
                                                    <th className="py-2 pr-3">Detail</th>
                                                </tr>
                                            </thead>
                                            <tbody>
                                                {data.rows.map((row, i) => (
                                                    <tr key={`${row.entity_guid}-${row.signal_type}-${i}`} className="border-b border-slate-800 last:border-0">
                                                        <td className="py-2 pr-3 text-slate-300">{row.signal_type.replace(/_/g, ' ')}</td>
                                                        <td className="py-2 pr-3 font-mono text-slate-300 truncate max-w-xs" title={row.file_path}>{row.file_path || '-'}</td>
                                                        <td className="py-2 pr-3 text-slate-400">{row.function_name || '-'}</td>
                                                        <td className="py-2 pr-3 text-white">{row.value.toLocaleString(undefined, { maximumFractionDigits: 2 })}</td>
                                                        <td className="py-2 pr-3 text-white">{row.event_count}</td>
                                                        <td className="py-2 pr-3">
                                                            {row.detail_url ? (
                                                                <a href={row.detail_url} target="_blank" rel="noopener noreferrer" className="text-blue-400 hover:text-blue-300 underline">View</a>
                                                            ) : '-'}
                                                        </td>
                                                    </tr>
                                                ))}
                                            </tbody>
                                        </table>
                                    </div>
                                )}
                            </div>

                            <div>
                                <h3 className="text-sm font-semibold text-white mb-2">Confirmed incidents ({data?.outcomes.length ?? 0})</h3>
                                {!data?.outcomes.length ? (
                                    <p className="text-sm text-slate-400">
                                        None yet for this repo - that needs a PR here that shipped and was then tied to a real New Relic regression.
                                        The signals above are already factored into every new PR's score either way.
                                    </p>
                                ) : (
                                    <div className="overflow-x-auto">
                                        <table className="w-full text-sm">
                                            <thead>
                                                <tr className="text-left text-xs text-slate-400 border-b border-slate-700">
                                                    <th className="py-2 pr-3">PR</th>
                                                    <th className="py-2 pr-3">What happened</th>
                                                    <th className="py-2 pr-3">When</th>
                                                </tr>
                                            </thead>
                                            <tbody>
                                                {data.outcomes.map((o, i) => (
                                                    <tr key={`${o.review_id}-${i}`} className="border-b border-slate-800 last:border-0">
                                                        <td className="py-2 pr-3">
                                                            <Link to={`/reviews/${o.review_id}`} className="text-blue-400 hover:text-blue-300 underline" onClick={onClose}>#{o.review_id}</Link>
                                                        </td>
                                                        <td className="py-2 pr-3 text-slate-300">{o.reason || o.outcome_type}</td>
                                                        <td className="py-2 pr-3 text-slate-400">{new Date(o.created_at).toLocaleString()}</td>
                                                    </tr>
                                                ))}
                                            </tbody>
                                        </table>
                                    </div>
                                )}
                            </div>
                        </>
                    )}
                </div>
            </div>
        </div>,
        document.body,
    );
};

export default IntegrationsTab;
