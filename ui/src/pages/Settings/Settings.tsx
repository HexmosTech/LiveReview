import React, { useState, useEffect, useCallback } from 'react';
import { useLocation, useNavigate } from 'react-router-dom';
import { PageHeader, Card, Button, Icons, Input, Alert, Badge } from '../../components/UIPrimitives';
import PromptsPage from '../Prompts';
import LicenseTab from './LicenseTab';
import SSOSettingsTab from './SSOSettingsTab';
import SubscriptionTab from './SubscriptionTab';
import LearningsTab from './LearningsTab';
import APIKeysTab from './APIKeysTab';
import MCPIntegrationTab from './MCPIntegrationTab';
import IntegrationsTab from './IntegrationsTab';
import SMTPSettingsTab from './SMTPSettingsTab';
import StorageSettingsTab from './StorageSettingsTab';
import ManagedAITab from './ManagedAITab';
import CompactionSettingsTab from './CompactionSettingsTab';
import AutoApprovePolicyTab from './AutoApprovePolicyTab';
import SecurityStandardsTab from './SecurityStandardsTab';
import SharingTab from './SharingTab';
import PRCommentsTab from './PRCommentsTab';
import ReviewPerformanceTab from './ReviewPerformanceTab';
import AccountTab from './AccountTab';
import NotificationsTab from './NotificationsTab';
import ThirdPartyToolsTab from './ThirdPartyToolsTab';
import { UserManagement } from '../../components/UserManagement';
import LicenseManagement from '../Licenses/LicenseManagement';
import { useOrgContext } from '../../hooks/useOrgContext';
import { useAppDispatch, useAppSelector } from '../../store/configureStore';
import { updateDomain } from '../../store/Settings/reducer';
import apiClient from '../../api/apiClient';
import { isCloudMode } from '../../utils/deploymentMode';

// Custom styled alerts for dark mode
interface AlertProps {
    children: React.ReactNode;
    onClose?: () => void;
}

const SuccessAlert: React.FC<AlertProps> = ({ children, onClose }) => (
    <div className="bg-green-900 bg-opacity-50 text-green-100 border border-green-600 rounded-lg p-4 mb-4" style={{ backgroundColor: 'rgba(21, 128, 61, 0.9)' }}>
        <div className="flex items-center">
            <div className="mr-3 text-green-300">
                <Icons.Success />
            </div>
            <div className="flex-grow">
                {children}
            </div>
            {onClose && (
                <button
                    type="button"
                    onClick={onClose}
                    className="bg-green-800 text-green-100 rounded-md p-1.5 hover:bg-green-700 focus:outline-none focus:ring-2 focus:ring-green-500"
                >
                    <span className="sr-only">Dismiss</span>
                    <svg className="h-4 w-4" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 20 20" fill="currentColor">
                        <path fillRule="evenodd" d="M4.293 4.293a1 1 0 011.414 0L10 8.586l4.293-4.293a1 1 0 111.414 1.414L11.414 10l4.293 4.293a1 1 0 01-1.414 1.414L10 11.414l-4.293 4.293a1 1 0 01-1.414-1.414L8.586 10 4.293 5.707a1 1 0 010-1.414z" clipRule="evenodd" />
                    </svg>
                </button>
            )}
        </div>
    </div>
);

const ErrorAlert: React.FC<AlertProps> = ({ children, onClose }) => (
    <div className="bg-red-900 bg-opacity-50 text-red-100 border border-red-600 rounded-lg p-4 mb-4" style={{ backgroundColor: 'rgba(153, 27, 27, 0.9)' }}>
        <div className="flex items-center">
            <div className="mr-3 text-red-300">
                <Icons.Error />
            </div>
            <div className="flex-grow">
                {children}
            </div>
            {onClose && (
                <button
                    type="button"
                    onClick={onClose}
                    className="bg-red-800 text-red-100 rounded-md p-1.5 hover:bg-red-700 focus:outline-none focus:ring-2 focus:ring-red-500"
                >
                    <span className="sr-only">Dismiss</span>
                    <svg className="h-4 w-4" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 20 20" fill="currentColor">
                        <path fillRule="evenodd" d="M4.293 4.293a1 1 0 011.414 0L10 8.586l4.293-4.293a1 1 0 111.414 1.414L11.414 10l4.293 4.293a1 1 0 01-1.414 1.414L10 11.414l-4.293 4.293a1 1 0 01-1.414-1.414L8.586 10 4.293 5.707a1 1 0 010-1.414z" clipRule="evenodd" />
                    </svg>
                </button>
            )}
        </div>
    </div>
);

// Deployment Settings Component
interface DeploymentSettingsProps {
    systemInfo: any;
    isLoading: boolean;
    onRefresh: () => void;
}

const DeploymentSettings: React.FC<DeploymentSettingsProps> = ({ systemInfo, isLoading, onRefresh }) => {
    // Don't auto-fetch on mount to avoid infinite loops
    // Users can manually refresh using the refresh button
    
    if (isLoading && !systemInfo) {
        return (
            <div className="flex items-center justify-center py-8">
                <div className="text-center">
                    <div className="w-8 h-8 border-2 border-blue-500 border-t-transparent rounded-full animate-spin mx-auto mb-2"></div>
                    <p className="text-slate-400">Loading deployment information...</p>
                </div>
            </div>
        );
    }

    if (!systemInfo) {
        return (
            <div className="text-center py-8">
                <div className="text-red-400 mb-2">
                    <Icons.Error />
                </div>
                <p className="text-slate-400 mb-4">Failed to load deployment information</p>
                <Button onClick={onRefresh} variant="outline" size="sm">
                    <Icons.Refresh />
                    Retry
                </Button>
            </div>
        );
    }

    const { deployment_mode, capabilities, version, api_url } = systemInfo;
    const isDemoMode = deployment_mode === 'demo';

    return (
        <div className="space-y-6">
            {/* Deployment Mode Status */}
            <div>
                <h4 className="text-sm font-medium text-slate-300 mb-3">Deployment Mode</h4>
                <div className="flex items-center space-x-3">
                    <Badge 
                        variant={isDemoMode ? 'warning' : 'success'}
                        className="text-sm"
                    >
                        {isDemoMode ? '🚧 Demo Mode' : '🚀 Production Mode'}
                    </Badge>
                    <span className="text-slate-400 text-sm">
                        {isDemoMode ? 'Demo Environment' : 'Production Environment'}
                    </span>
                </div>
            </div>

            {/* API Configuration */}
            <div>
                <h4 className="text-sm font-medium text-slate-300 mb-3">API Configuration</h4>
                <div className="bg-slate-800 rounded-lg p-4 space-y-2">
                    <div className="flex justify-between">
                        <span className="text-slate-400">API Endpoint:</span>
                        <span className="text-white font-mono text-sm">{api_url}</span>
                    </div>
                    <div className="flex justify-between">
                        <span className="text-slate-400">Reverse Proxy:</span>
                        <span className={capabilities.proxy_mode ? 'text-green-400' : 'text-slate-400'}>
                            {capabilities.proxy_mode ? 'Enabled' : 'Disabled'}
                        </span>
                    </div>
                </div>
            </div>

            {/* Capabilities */}
            <div>
                <h4 className="text-sm font-medium text-slate-300 mb-3">System Capabilities</h4>
                <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
                    <div className="flex items-center justify-between p-3 bg-slate-800 rounded-lg">
                        <span className="text-slate-300">Webhooks</span>
                        <div className="flex items-center space-x-2">
                            {capabilities.webhooks_enabled ? (
                                <>
                                    <div className="w-2 h-2 bg-green-400 rounded-full"></div>
                                    <span className="text-green-400 text-sm">Enabled</span>
                                </>
                            ) : (
                                <>
                                    <div className="w-2 h-2 bg-red-400 rounded-full"></div>
                                    <span className="text-red-400 text-sm">Disabled</span>
                                </>
                            )}
                        </div>
                    </div>
                    <div className="flex items-center justify-between p-3 bg-slate-800 rounded-lg">
                        <span className="text-slate-300">External Access</span>
                        <div className="flex items-center space-x-2">
                            {capabilities.external_access ? (
                                <>
                                    <div className="w-2 h-2 bg-green-400 rounded-full"></div>
                                    <span className="text-green-400 text-sm">Available</span>
                                </>
                            ) : (
                                <>
                                    <div className="w-2 h-2 bg-amber-400 rounded-full"></div>
                                    <span className="text-amber-400 text-sm">Localhost Only</span>
                                </>
                            )}
                        </div>
                    </div>
                </div>
            </div>

            {/* Demo Mode Upgrade Instructions */}
            {isDemoMode && (
                <div className="bg-amber-900 bg-opacity-50 border border-amber-600 rounded-lg p-4">
                    <div className="flex items-start space-x-3">
                        <div className="text-amber-400 flex-shrink-0 mt-1">
                            <Icons.Warning />
                        </div>
                        <div>
                            <h5 className="text-amber-200 font-medium mb-2">Upgrade to Production Mode</h5>
                            <p className="text-amber-100 text-sm mb-3">
                                To enable webhooks and external access, upgrade to production mode by setting up a reverse proxy.
                            </p>
                            <div className="text-sm text-amber-100">
                                <p className="mb-2">Steps to upgrade:</p>
                                <ol className="list-decimal list-inside space-y-1 text-xs">
                                    <li>Set up nginx, caddy, or apache as reverse proxy (run <code className="bg-amber-800 px-1 rounded">./lrops.sh help</code> for guidance)</li>
                                    <li>Add <code className="bg-amber-800 px-1 rounded">LIVEREVIEW_REVERSE_PROXY=true</code> to .env</li>
                                    <li>Restart LiveReview services</li>
                                    <li>Configure your domain to point to the proxy</li>
                                </ol>
                            </div>
                        </div>
                    </div>
                </div>
            )}

            {/* Version Information */}
            {version && (
                <div>
                    <h4 className="text-sm font-medium text-slate-300 mb-3">Version Information</h4>
                    <div className="bg-slate-800 rounded-lg p-4 space-y-2">
                        <div className="flex justify-between">
                            <span className="text-slate-400">Version:</span>
                            <span className="text-white font-mono text-sm">{version.version || 'Unknown'}</span>
                        </div>
                        {version.gitCommit && (
                            <div className="flex justify-between">
                                <span className="text-slate-400">Git Commit:</span>
                                <span className="text-white font-mono text-sm">{version.gitCommit.substring(0, 8)}</span>
                            </div>
                        )}
                        {version.buildTime && (
                            <div className="flex justify-between">
                                <span className="text-slate-400">Build Time:</span>
                                <span className="text-white text-sm">{new Date(version.buildTime).toLocaleString()}</span>
                            </div>
                        )}
                    </div>
                </div>
            )}

            {/* Refresh Button */}
            <div className="flex justify-end">
                <Button 
                    onClick={onRefresh} 
                    variant="outline" 
                    size="sm"
                    isLoading={isLoading}
                >
                    <Icons.Refresh />
                    Refresh
                </Button>
            </div>
        </div>
    );
};

interface ProductionURLResponse {
    url: string;
    success: boolean;
    message: string;
}

const Settings = () => {
    const dispatch = useAppDispatch();
    const location = useLocation();
    const navigate = useNavigate();
    const { domain } = useAppSelector((state) => state.Settings);
    const { isSuperAdmin, canManageCurrentOrg, currentOrg, isFreePlan, isPaidPlan, userOrganizations } = useOrgContext();
    // The tab list below depends on currentOrg (org-scoped tabs like Integrations are only
    // added once it is known). On a hard refresh the org context loads asynchronously, so for
    // the first render(s) a perfectly valid deep link - e.g. /settings?section=datadog#integrations
    // - looks like a link to a removed tab and the redirect effects below bounce it to the
    // first tab (#account), losing ?section=datadog. Don't judge a tab as invalid until the
    // org context has actually resolved.
    const orgContextReady = isSuperAdmin || !!currentOrg || (userOrganizations?.length ?? 0) > 0;
    const canAccessPrompts = isSuperAdmin || (currentOrg && ['owner', 'member'].includes(currentOrg.role));
    // Instance-wide config (production URL, blob storage): self-hosted owners may manage it,
    // but in cloud it's shared across every tenant, so it stays super-admin-only there
    const canManageInstanceConfig = isSuperAdmin || (currentOrg?.role === 'owner' && !isCloudMode());
    const showToolsTab = isCloudMode() && Boolean(isPaidPlan) && (isSuperAdmin || currentOrg?.role === 'owner');
    
    // Check if we're on a subscription sub-route
    const isSubscriptionRoute = location.pathname.startsWith('/settings-subscriptions-');
    const rawHashTab = location.hash.substring(1);
    const activeTab = isSubscriptionRoute
        ? 'subscriptions'
        : rawHashTab === 'third-party-tools'
            ? 'sast-tools'
            : rawHashTab || 'general';
    
    const [productionUrl, setProductionUrl] = useState('');
    const [showSaved, setShowSaved] = useState(false);
    const [error, setError] = useState('');
    const [isLoading, setIsLoading] = useState(false);
    
    // Deployment tab state
    const [systemInfo, setSystemInfo] = useState<any>(null);
    const [deploymentLoading, setDeploymentLoading] = useState(false);

    // Tabs are defined below; we derive default tab after tabs array creation

    // Available tabs based on permissions. Each tab carries a `group` so the
    // sidebar can render related settings together instead of in permission-
    // check order, which was effectively random from a user's point of view.
    // `subTabs` mirrors a tab's own internal ?section= sub-navigation (e.g.
    // IntegrationsTab's Slack/Teams/Discord/Sentry tabs, StorageSettingsTab's
    // Blob/Compaction/Archival/Cache/AI-perf tabs) so those are visible and
    // directly linkable from the sidebar instead of hidden inside the page.
    // Most tabs with internal sub-navigation use ?section=, but
    // AutoApprovePolicyTab predates that convention and uses ?subtab=
    // instead - subTabParam lets the sidebar build the right deep link
    // for each without forcing a rename of its existing query param.
    type SettingsTab = { id: string; name: string; icon: React.ReactNode; group: string; subTabs?: { id: string; label: string }[]; subTabParam?: string };
    const tabs: SettingsTab[] = [
        // Self-service: every authenticated user can manage their own profile and password, regardless of org role
        { id: 'account', name: 'Account', icon: <Icons.User />, group: 'personal' },
        // Self-service: browser push notifications for the user's own reviews, regardless of org role
        { id: 'notifications', name: 'Notifications', icon: <Icons.Bell />, group: 'personal' },

        // Auto Approve: risk-based approval policy (owner-managed)
        ...(canManageCurrentOrg ? [{
            id: 'auto-approve',
            name: 'Auto Approve Policies',
            group: 'review',
            icon: (
                <svg className="w-5 h-5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                    <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M9 12l2 2 4-4m6 2a9 9 0 11-18 0 9 9 0 0118 0z" />
                </svg>
            ),
            // Mirrors AutoApprovePolicyTab.tsx's `subtabs`
            subTabParam: 'subtab',
            subTabs: [
                { id: 'general', label: 'General' },
                { id: 'risk-model', label: 'Risk Model' },
                { id: 'static-rules', label: 'Static Rules' },
                { id: 'eligibility', label: 'Eligibility' },
                { id: 'feedback', label: 'Production Feedback' },
            ],
        }] : []),
        // Learnings tab visible to all org members
        ...((isSuperAdmin || currentOrg) ? [{ id: 'learnings', name: 'Learnings', icon: <Icons.List />, group: 'review' }] : []),
        ...(canAccessPrompts ? [{ id: 'prompts', name: 'Prompts', icon: <Icons.AI />, group: 'review' }] : []),
        // Review sharing: read-only links for guests; owners only
        ...(canManageCurrentOrg ? [{ id: 'sharing', name: 'Sharing', icon: <Icons.Share />, group: 'review' }] : []),
        // Security standards: which standards (OWASP, PCI DSS, ...) reviews are checked against; owners only
        ...(canManageCurrentOrg ? [{
            id: 'security-standards',
            name: 'Security Standards',
            group: 'review',
            icon: (
                <svg className="w-5 h-5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                    <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M9 12l2 2 4-4m5.618-4.016A11.955 11.955 0 0112 2.944a11.955 11.955 0 01-8.618 3.04A12.02 12.02 0 003 9c0 5.591 3.824 10.29 9 11.622 5.176-1.332 9-6.03 9-11.622 0-1.042-.133-2.052-.382-3.016z" />
                </svg>
            )
        }] : []),
        // PR Comments: org-wide comment priority and inline cap (UI preview, owners only)
        ...(canManageCurrentOrg ? [{
            id: 'pr-comments',
            name: 'PR Comments',
            group: 'review',
            icon: <Icons.List />,
        }] : []),
        // The org's own concurrency/timeout preferences (clamped to the instance ceiling in Storage → AI Review Performance)
        ...((isSuperAdmin || currentOrg) ? [{ id: 'review-performance', name: 'Review Performance', icon: <Icons.Clock />, group: 'review' }] : []),
        // SAST Tools tab visible only in cloud mode for org owners on paid plans
        // (super admins may access every owner surface — mirrors RequireOrgOwner)
        ...(showToolsTab ? [{
            id: 'sast-tools',
            name: 'SAST Tools',
            group: 'review',
            icon: <Icons.Tools />
        }] : []),

        // Integrations tab: visible in both modes; cloud mode shows an Enterprise "not available" notice instead of the connect options
        ...((isSuperAdmin || currentOrg) ? [{
            id: 'integrations',
            name: 'Integrations',
            group: 'integrations',
            icon: (
                <svg className="w-5 h-5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                    <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M11 4a2 2 0 114 0v1a1 1 0 001 1h3a1 1 0 011 1v3a1 1 0 01-1 1h-1a2 2 0 100 4h1a1 1 0 011 1v3a1 1 0 01-1 1h-3a1 1 0 01-1-1v-1a2 2 0 10-4 0v1a1 1 0 01-1 1H7a1 1 0 01-1-1v-3a1 1 0 00-1-1H4a2 2 0 110-4h1a1 1 0 001-1V7a1 1 0 011-1h3a1 1 0 001-1V4z" />
                </svg>
            ),
            // Mirrors IntegrationsTab.tsx's INTEGRATION_TABS
            subTabs: [
                { id: 'slack', label: 'Slack' },
                { id: 'teams', label: 'Microsoft Teams' },
                { id: 'discord', label: 'Discord' },
                { id: 'sentry', label: 'Sentry' },
                { id: 'newrelic', label: 'New Relic' },
                { id: 'datadog', label: 'Datadog' },
            ],
        }] : []),
        // MCP integration tab visible to all org members
        ...((isSuperAdmin || currentOrg) ? [{
            id: 'mcp',
            name: 'MCP Integration',
            group: 'integrations',
            icon: (
                <svg className="w-5 h-5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                    <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M11 4a2 2 0 114 0v1a1 1 0 001 1h3a1 1 0 011 1v3a1 1 0 01-1 1h-1a2 2 0 100 4h1a1 1 0 011 1v3a1 1 0 01-1 1h-3a1 1 0 01-1-1v-1a2 2 0 10-4 0v1a1 1 0 01-1 1H7a1 1 0 01-1-1v-3a1 1 0 00-1-1H4a2 2 0 110-4h1a1 1 0 001-1V7a1 1 0 011-1h3a1 1 0 001-1V4z" />
                </svg>
            )
        }] : []),
        // API Keys tab visible to all org members
        ...((isSuperAdmin || currentOrg) ? [{
            id: 'api-keys',
            name: 'API Keys',
            group: 'integrations',
            icon: (
                <svg className="w-5 h-5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                    <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M15 7a2 2 0 012 2m4 0a6 6 0 01-7.743 5.743L11 17H9v2H7v2H4a1 1 0 01-1-1v-2.586a1 1 0 01.293-.707l5.964-5.964A6 6 0 1121 9z" />
                </svg>
            )
        }] : []),

        // User Management tab visible to all org members (read-only for non-owners)
        ...((isSuperAdmin || currentOrg) ? [{
            id: 'users',
            name: 'User Management',
            group: 'organization',
            icon: (
                <svg className="w-5 h-5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                    <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M12 4.354a4 4 0 110 5.292M15 21H3v-1a6 6 0 0112 0v1zm0 0h6v-1a6 6 0 00-9-5.197m13.5-9a2.5 2.5 0 11-5 0 2.5 2.5 0 015 0z" />
                </svg>
            )
        }] : []),
        // Plan and Usage tab visible only in cloud mode
        ...(isCloudMode() && (isSuperAdmin || currentOrg) ? [{
            id: 'subscriptions',
            name: 'Plan & Usage',
            group: 'organization',
            icon: (
                <svg className="w-5 h-5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                    <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M3 10h18M7 15h1m4 0h1m-7 4h12a3 3 0 003-3V8a3 3 0 00-3-3H6a3 3 0 00-3 3v8a3 3 0 003 3z" />
                </svg>
            )
        }] : []),
        // License tab: self-hosted only (super_admin or owner)
        ...(!isCloudMode() && (isSuperAdmin || currentOrg?.role === 'owner') ? [{ id: 'license', name: 'License', group: 'organization', icon: (
            <svg className="w-5 h-5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M15 7a4 4 0 10-4 4v1a1 1 0 001 1h1v1a1 1 0 001 1h1l3 3 3-3-3-3v-2a4 4 0 00-4-4z" />
            </svg>
        ) }] : []),
        // SSO tab: self-hosted enterprise only (super_admin or owner) - same gating as License
        ...(!isCloudMode() && (isSuperAdmin || currentOrg?.role === 'owner') ? [{ id: 'sso', name: 'SSO', group: 'organization', icon: (
            <svg className="w-5 h-5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M16 7a4 4 0 11-8 0 4 4 0 018 0zM12 14a7 7 0 00-7 7h14a7 7 0 00-7-7z" />
            </svg>
        ) }] : []),

        // Instance-wide config: self-hosted owners may manage it, but in cloud it's shared across every tenant, so it stays super-admin-only there
        ...(canManageInstanceConfig ? [{ id: 'instance', name: 'Instance', icon: <Icons.Settings />, group: 'instance' }] : []),
        ...(canManageCurrentOrg && !isCloudMode() ? [{
            id: 'smtp',
            name: 'SMTP',
            group: 'instance',
            icon: (
                <svg className="w-5 h-5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                    <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M3 8l7.89 5.26a2 2 0 002.22 0L21 8M5 19h14a2 2 0 002-2V7a2 2 0 00-2-2H5a2 2 0 00-2 2v10a2 2 0 002 2z" />
                </svg>
            )
        }] : []),
        // Instance-wide blob storage: self-hosted owners may manage it, but in cloud it's shared across every tenant, so it stays super-admin-only there
        ...(canManageInstanceConfig ? [{
            id: 'storage',
            name: 'Storage',
            group: 'instance',
            icon: (
                <svg className="w-5 h-5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                    <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M20 13V6a2 2 0 00-2-2H6a2 2 0 00-2 2v7m16 0v5a2 2 0 01-2 2H6a2 2 0 01-2-2v-5m16 0H4m8-9v9" />
                </svg>
            ),
            // Mirrors StorageSettingsTab.tsx's `sections` (Blob Storage is always
            // available; the rest are gated the same canManageInstanceConfig way
            // the parent "storage" tab already is, so no extra gating needed here)
            subTabs: [
                { id: 'blob', label: 'Blob Storage' },
                { id: 'log-compaction', label: 'Log Compaction' },
                { id: 'archival', label: 'Raw Diff Archival' },
                { id: 'repo-cache', label: 'Repo Cache' },
                { id: 'ai-review-performance', label: 'AI Review Performance' },
            ],
        }] : []),
        // The LiveReview-managed model (provider/model/key) is shared by every Cloud org, so super admins only
        ...(isSuperAdmin && isCloudMode() ? [{ id: 'managed-ai', name: 'Managed AI', icon: <Icons.AI />, group: 'instance' }] : []),
        ...(canManageCurrentOrg ? [{
            id: 'deployment',
            name: 'Deployment',
            group: 'instance',
            icon: (
                <svg className="w-5 h-5" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                    <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M9 3v2m6-2v2M9 19v2m6-2v2M5 9H3m2 6H3m18-6h-2m2 6h-2M7 19h10a2 2 0 002-2V7a2 2 0 00-2-2H7a2 2 0 00-2 2v10a2 2 0 002 2zM9 9h6v6H9V9z" />
                </svg>
            )
        }] : []),
    ];

    // Group metadata (order + label) for the collapsible sidebar sections.
    const GROUPS: { id: string; label: string }[] = [
        { id: 'personal', label: 'Personal' },
        { id: 'review', label: 'Review & AI' },
        { id: 'integrations', label: 'Integrations & API' },
        { id: 'organization', label: 'Organization' },
        { id: 'instance', label: 'Instance (Admin)' },
    ];

    const tabIds = tabs.map(t => t.id);
    const firstTab = tabIds[0];

    // Collapsed/expanded state per sidebar group, persisted so a user's
    // preference survives navigating away and coming back. A group is
    // auto-expanded the first time it contains the active tab even if the
    // user previously collapsed it, so navigating to a tab never hides it.
    const [collapsedGroups, setCollapsedGroups] = useState<Record<string, boolean>>(() => {
        try {
            const raw = localStorage.getItem('settingsSidebarCollapsedGroups');
            return raw ? JSON.parse(raw) : {};
        } catch {
            return {};
        }
    });

    const toggleGroup = (groupId: string) => {
        setCollapsedGroups((prev) => {
            const next = { ...prev, [groupId]: !prev[groupId] };
            try {
                localStorage.setItem('settingsSidebarCollapsedGroups', JSON.stringify(next));
            } catch {
                // best-effort persistence only
            }
            return next;
        });
    };

    // Collapsed/expanded state for a tab's own internal sub-tabs (see
    // `subTabs` above), independent of and nested one level deeper than the
    // group collapse state.
    const [collapsedSubTabs, setCollapsedSubTabs] = useState<Record<string, boolean>>(() => {
        try {
            const raw = localStorage.getItem('settingsSidebarCollapsedSubTabs');
            return raw ? JSON.parse(raw) : {};
        } catch {
            return {};
        }
    });

    const toggleSubTabs = (tabId: string) => {
        setCollapsedSubTabs((prev) => {
            // Defaults to collapsed (true) when absent, so toggling must invert
            // that effective state, not the raw (possibly-undefined) stored value.
            const currentlyCollapsed = prev[tabId] !== false;
            const next = { ...prev, [tabId]: !currentlyCollapsed };
            try {
                localStorage.setItem('settingsSidebarCollapsedSubTabs', JSON.stringify(next));
            } catch {
                // best-effort persistence only
            }
            return next;
        });
    };

    const searchParams = new URLSearchParams(location.search);

    // Switching tabs/sub-tabs swaps in an entirely different panel, but the
    // scroll position from the previous (possibly long) panel stays put -
    // which reads as "nothing happened" when the new panel is short and the
    // viewport is left showing blank space below it. Reset to the top of the
    // content on every tab/sub-tab change.
    useEffect(() => {
        window.scrollTo({ top: 0, behavior: 'smooth' });
    }, [activeTab, location.search]);

    // Ensure a valid default tab if hash missing or removed (but not for subscription sub-routes).
    // Wait for the org context: on a refresh the tab list is still incomplete, and reacting to
    // that would rewrite a good deep link before the org-scoped tabs exist.
    useEffect(() => {
        if (!orgContextReady) return;
        if (location.hash === '#compaction') {
            navigate('#storage', { replace: true });
            return;
        }
        if (location.hash === '#third-party-tools') {
            navigate('#sast-tools', { replace: true });
            return;
        }
        if (!isSubscriptionRoute && !location.hash && firstTab) {
            navigate(`#${firstTab}`, { replace: true });
        }
    }, [orgContextReady, location.hash, firstTab, navigate, isSubscriptionRoute]);

    // Redirect if current hash points to a hidden/removed tab (but not for subscription sub-routes)
    useEffect(() => {
        if (!orgContextReady) return;
        if (!isSubscriptionRoute && activeTab && !tabIds.includes(activeTab) && firstTab) {
            navigate(`#${firstTab}`, { replace: true });
        }
    }, [orgContextReady, activeTab, tabIds.join(':'), firstTab, navigate, isSubscriptionRoute]);

    // Redirect away from prompts tab if user loses permission or navigates manually
    useEffect(() => {
        if (activeTab === 'prompts' && !canAccessPrompts) {
            const fallback = isSuperAdmin ? 'instance' : 'ai';
            navigate(`#${fallback}`, { replace: true });
        }
    }, [activeTab, canAccessPrompts, isSuperAdmin, navigate]);

    // URL validation - must be http/https and not localhost
    const validateUrl = (url: string): boolean => {
        if (!url) return false;
        
        try {
            const urlObj = new URL(url);
            const isValidProtocol = urlObj.protocol === 'http:' || urlObj.protocol === 'https:';
            const isLocalhost = urlObj.hostname === 'localhost' || 
                               urlObj.hostname === '127.0.0.1' ||
                               urlObj.hostname.startsWith('192.168.') ||
                               urlObj.hostname.startsWith('10.') ||
                               urlObj.hostname.startsWith('172.16.'); 
            
            return isValidProtocol && !isLocalhost;
        } catch (e) {
            return false;
        }
    };

    const handleUrlChange = (e: React.ChangeEvent<HTMLInputElement>) => {
        // Allow users to type whatever they want, including trailing slashes
        const newValue = e.target.value;
        setProductionUrl(newValue);
        
        // Clear any previous error messages
        if (error) {
            setError('');
        }
    };

    // Fetch system info for deployment tab (memoized to prevent infinite loops)
    const fetchSystemInfo = useCallback(async () => {
        try {
            const info = await apiClient.get('/system/info');
            setSystemInfo(info);
        } catch (error) {
            console.error('Failed to fetch system info:', error);
            setSystemInfo(null);
        }
    }, []);

    // Memoized refresh function to prevent infinite re-renders
    const handleRefreshSystemInfo = useCallback(() => {
        setDeploymentLoading(true);
        fetchSystemInfo().finally(() => setDeploymentLoading(false));
    }, [fetchSystemInfo]);

    // Fetch system info when deployment tab is first accessed
    useEffect(() => {
        if (activeTab === 'deployment' && !systemInfo && !deploymentLoading) {
            handleRefreshSystemInfo();
        }
    }, [activeTab, systemInfo, deploymentLoading, handleRefreshSystemInfo]);

    // Auto-populate production URL from browser if empty
    const getCurrentBrowserUrl = () => {
        const protocol = window.location.protocol;
        const hostname = window.location.hostname;
        const port = window.location.port;
        
        // Don't include port for standard ports (80, 443) or localhost
        if (port && port !== '80' && port !== '443' && hostname !== 'localhost') {
            return `${protocol}//${hostname}:${port}`;
        }
        return `${protocol}//${hostname}`;
    };

    const shouldShowAutoPopulateWarning = () => {
        const currentUrl = getCurrentBrowserUrl();
        const isLocalhost = window.location.hostname === 'localhost' || window.location.hostname === '127.0.0.1';
        
        // Show warning if production URL is empty and we're not on localhost
        return !productionUrl && !isLocalhost && systemInfo?.deployment_mode === 'production';
    };

    const shouldShowDiscrepancyWarning = () => {
        const currentUrl = getCurrentBrowserUrl();
        const isLocalhost = window.location.hostname === 'localhost' || window.location.hostname === '127.0.0.1';
        
        // Show warning if production URL doesn't match current URL
        // This should show in both demo and production modes when there's a mismatch
        return productionUrl && 
               !isLocalhost && 
               !productionUrl.includes(window.location.hostname);
    };

    const handleAutoPopulate = () => {
        const currentUrl = getCurrentBrowserUrl();
        setProductionUrl(currentUrl);
    };

    // Get the production URL on component mount
    useEffect(() => {
        const fetchProductionUrl = async () => {
            setIsLoading(true);
            try {
                const response = await apiClient.get<ProductionURLResponse>('/api/v1/production-url');
                console.log('Production URL response:', response); // Debug log
                
                if (response && response.url) {
                    const trimmedUrl = response.url.replace(/\/+$/, '');
                    setProductionUrl(trimmedUrl);
                    dispatch(updateDomain(trimmedUrl)); // Update Redux state
                } else {
                    // Auto-populate if empty and not localhost
                    const isLocalhost = window.location.hostname === 'localhost' || window.location.hostname === '127.0.0.1';
                    if (!isLocalhost) {
                        const currentUrl = getCurrentBrowserUrl();
                        setProductionUrl(currentUrl);
                    }
                }
            } catch (error) {
                console.error('Failed to fetch production URL:', error);
                // Show a less intrusive message for initial load
                if ((error as any)?.status === 404) {
                    console.warn('API endpoint not found. The server may not be running or the endpoint may be incorrect.');
                }
                // Auto-populate if fetch failed and not localhost
                const isLocalhost = window.location.hostname === 'localhost' || window.location.hostname === '127.0.0.1';
                if (!isLocalhost) {
                    const currentUrl = getCurrentBrowserUrl();
                    setProductionUrl(currentUrl);
                }
            } finally {
                setIsLoading(false);
            }
        };
        
        fetchProductionUrl();
    }, [dispatch]);

    const handleSaveDomain = async () => {
        // Remove trailing slashes from the URL only when saving
        const trimmedUrl = productionUrl.replace(/\/+$/, '');
        
        // If the URL was changed, update the state
        if (trimmedUrl !== productionUrl) {
            setProductionUrl(trimmedUrl);
        }
        
        // Validate URL
        if (!validateUrl(trimmedUrl)) {
            setError('Please enter a valid URL (https://example.com). Local addresses are not allowed.');
            return;
        }
        
        setIsLoading(true);
        setError('');
        
        console.log('Sending request to update production URL:', trimmedUrl); // Debug log
        
        try {
            // Use the correct property name "url" as defined in the Go struct
            const response = await apiClient.put<ProductionURLResponse>('/api/v1/production-url', {
                url: trimmedUrl  // The server expects this exact field name
            });
            
            console.log('Production URL update response:', response); // Debug log
            
            if (response && response.success) {
                dispatch(updateDomain(trimmedUrl)); // Use trimmedUrl here to ensure consistency
                setShowSaved(true);
                setTimeout(() => setShowSaved(false), 3000);
            } else {
                setError((response && response.message) || 'Failed to update production URL');
            }
        } catch (error) {
            console.error('Failed to save production URL:', error);
            
            // Provide more detailed error information to help with debugging
            let errorMessage = 'Failed to save production URL.';
            
            if (error instanceof Error) {
                errorMessage = error.message;
            }
            
            // If it's a 404 error, it means the endpoint doesn't exist or is incorrect
            if ((error as any)?.status === 404) {
                errorMessage = 'The API endpoint could not be found. Please ensure the server is running and configured correctly.';
            }
            
            setError(errorMessage);
        } finally {
            setIsLoading(false);
        }
    };

    return (
        <div className="container mx-auto px-4 py-8">
            <PageHeader 
                title="Settings" 
                description="Configure application preferences and behaviors"
            />
            
            <div className="grid grid-cols-1 md:grid-cols-4 gap-6">
                <div className="md:col-span-1">
                    <Card>
                        <div className="space-y-4">
                            {GROUPS.map((group) => {
                                const groupTabs = tabs.filter((tab) => tab.group === group.id);
                                if (groupTabs.length === 0) return null;
                                const isCollapsed = !!collapsedGroups[group.id];
                                return (
                                    <div key={group.id}>
                                        <button
                                            type="button"
                                            onClick={() => toggleGroup(group.id)}
                                            className="flex w-full items-center justify-between px-2 py-1 text-xs font-semibold uppercase tracking-wide text-slate-400 hover:text-slate-200"
                                        >
                                            <span>{group.label}</span>
                                            {isCollapsed ? <Icons.ChevronRight /> : <Icons.ChevronDown />}
                                        </button>
                                        {!isCollapsed && (
                                            <div className="mt-1 space-y-1">
                                                {groupTabs.map((tab) => {
                                                    const hasSubTabs = !!tab.subTabs?.length;
                                                    const isActiveParent = activeTab === tab.id;
                                                    // Collapsed by default; only an explicit expand (false) or the
                                                    // tab itself being active keeps the sub-list open.
                                                    const subTabsCollapsed = hasSubTabs && !isActiveParent && collapsedSubTabs[tab.id] !== false;
                                                    const paramName = tab.subTabParam || 'section';
                                                    const effectiveSection = searchParams.get(paramName) || tab.subTabs?.[0]?.id;
                                                    return (
                                                        <div key={tab.id}>
                                                            <div className="flex items-center gap-1">
                                                                <div className="flex-1 min-w-0">
                                                                    <Button
                                                                        variant={isActiveParent ? "primary" : "ghost"}
                                                                        fullWidth
                                                                        className="!justify-start"
                                                                        icon={tab.icon}
                                                                        onClick={() => navigate(`/settings#${tab.id}`)}
                                                                    >
                                                                        {tab.name}
                                                                    </Button>
                                                                </div>
                                                                {hasSubTabs && (
                                                                    <button
                                                                        type="button"
                                                                        onClick={() => toggleSubTabs(tab.id)}
                                                                        className="shrink-0 p-1 text-slate-400 hover:text-slate-200"
                                                                        aria-label={subTabsCollapsed ? `Expand ${tab.name}` : `Collapse ${tab.name}`}
                                                                    >
                                                                        {subTabsCollapsed ? <Icons.ChevronRight /> : <Icons.ChevronDown />}
                                                                    </button>
                                                                )}
                                                            </div>
                                                            {hasSubTabs && !subTabsCollapsed && (
                                                                <div className="ml-6 mt-1 space-y-0.5 border-l border-slate-700 pl-2">
                                                                    {tab.subTabs!.map((sub) => (
                                                                        <button
                                                                            key={sub.id}
                                                                            type="button"
                                                                            onClick={() => navigate(`/settings?${paramName}=${sub.id}#${tab.id}`)}
                                                                            className={`block w-full truncate text-left px-2 py-1 rounded text-sm ${
                                                                                isActiveParent && effectiveSection === sub.id
                                                                                    ? 'text-blue-400 font-medium'
                                                                                    : 'text-slate-400 hover:text-slate-200'
                                                                            }`}
                                                                        >
                                                                            {sub.label}
                                                                        </button>
                                                                    ))}
                                                                </div>
                                                            )}
                                                        </div>
                                                    );
                                                })}
                                            </div>
                                        )}
                                    </div>
                                );
                            })}
                        </div>
                    </Card>
                </div>
                
                <div className="md:col-span-3">
                    {activeTab === 'account' && (
                        <Card>
                            <AccountTab />
                        </Card>
                    )}

                    {activeTab === 'notifications' && <NotificationsTab />}

                    {activeTab === 'prompts' && canAccessPrompts && (
                        <Card>
                            <PromptsPage />
                        </Card>
                    )}
                    {activeTab === 'prompts' && !canAccessPrompts && (
                        <Card>
                            <div className="p-4 text-sm text-red-300">You do not have access to Prompts. Only organization owners and super administrators can view this section.</div>
                        </Card>
                    )}
                    {activeTab === 'instance' && canManageInstanceConfig && (
                        <Card>
                            <div className="flex items-center mb-6">
                                <img src="assets/logo.svg" alt="LiveReview Logo" className="h-8 w-auto mr-3" />
                                <div>
                                    <h3 className="font-medium text-white">LiveReview v1.0.0</h3>
                                    <p className="text-sm text-slate-300">Automated code reviews powered by AI</p>
                                </div>
                            </div>

                            {showSaved && (
                                <SuccessAlert onClose={() => setShowSaved(false)}>
                                    Settings saved successfully!
                                </SuccessAlert>
                            )}
                            
                            <div className="space-y-6">
                                <div>
                                    <h3 className="text-lg font-medium text-white mb-2">LiveReview Production URL</h3>
                                    <p className="text-sm text-slate-300 mb-4">
                                        Configure your LiveReview production URL. This is required for setting up OAuth 
                                        connections with services like GitLab and GitHub.
                                    </p>
                                    <p className="text-xs text-slate-400 mb-4">
                                        API Endpoint: /api/v1/production-url
                                    </p>
                                    
                                    {shouldShowAutoPopulateWarning() && (
                                        <div className="mb-4 p-4 bg-yellow-900/50 border border-yellow-600 rounded-lg">
                                            <div className="flex items-start space-x-3">
                                                <div className="text-yellow-400 mt-0.5">
                                                    <svg className="w-5 h-5" fill="currentColor" viewBox="0 0 20 20">
                                                        <path fillRule="evenodd" d="M8.257 3.099c.765-1.36 2.722-1.36 3.486 0l5.58 9.92c.75 1.334-.213 2.98-1.742 2.98H4.42c-1.53 0-2.493-1.646-1.743-2.98l5.58-9.92zM11 13a1 1 0 11-2 0 1 1 0 012 0zm-1-8a1 1 0 00-1 1v3a1 1 0 002 0V6a1 1 0 00-1-1z" clipRule="evenodd" />
                                                    </svg>
                                                </div>
                                                <div className="flex-1">
                                                    <p className="text-yellow-400 font-medium text-sm">Production URL Required</p>
                                                    <p className="text-yellow-300 text-sm mt-1">
                                                        You're running in production mode but no production URL is configured. 
                                                        This is required for OAuth integrations to work properly.
                                                    </p>
                                                    <button
                                                        onClick={handleAutoPopulate}
                                                        className="mt-2 text-xs text-yellow-400 hover:text-yellow-300 underline"
                                                    >
                                                        Auto-fill with current URL ({getCurrentBrowserUrl()})
                                                    </button>
                                                </div>
                                            </div>
                                        </div>
                                    )}

                                    {shouldShowDiscrepancyWarning() && (
                                        <div className="mb-4 p-4 bg-orange-900/50 border border-orange-600 rounded-lg">
                                            <div className="flex items-start space-x-3">
                                                <div className="text-orange-400 mt-0.5">
                                                    <svg className="w-5 h-5" fill="currentColor" viewBox="0 0 20 20">
                                                        <path fillRule="evenodd" d="M18 10a8 8 0 11-16 0 8 8 0 0116 0zm-7-4a1 1 0 11-2 0 1 1 0 012 0zM9 9a1 1 0 000 2v3a1 1 0 001 1h1a1 1 0 100-2v-3a1 1 0 00-1-1H9z" clipRule="evenodd" />
                                                    </svg>
                                                </div>
                                                <div className="flex-1">
                                                    <p className="text-orange-400 font-medium text-sm">URL Mismatch Warning</p>
                                                    <p className="text-orange-300 text-sm mt-1">
                                                        Your production URL ({new URL(productionUrl).hostname}) doesn't match your current domain ({window.location.hostname}). 
                                                        {systemInfo?.deployment_mode === 'production' 
                                                            ? 'This may cause OAuth redirects to fail.' 
                                                            : 'You should update this when switching to production mode.'}
                                                    </p>
                                                    <button
                                                        onClick={handleAutoPopulate}
                                                        className="mt-2 text-xs text-orange-400 hover:text-orange-300 underline"
                                                    >
                                                        Update to current URL ({getCurrentBrowserUrl()})
                                                    </button>
                                                </div>
                                            </div>
                                        </div>
                                    )}
                                    
                                    {error && (
                                        <ErrorAlert onClose={() => setError('')}>
                                            {error}
                                        </ErrorAlert>
                                    )}
                                    
                                    <div className="space-y-4">
                                        <Input
                                            label="Production URL"
                                            placeholder="https://livereview.your-company.com"
                                            value={productionUrl}
                                            onChange={handleUrlChange}
                                            helperText="Enter the full URL where your LiveReview instance is hosted (must be https://). Trailing slashes will be removed when saved."
                                            disabled={isLoading}
                                        />
                                        <div className="flex justify-end">
                                            <Button 
                                                onClick={handleSaveDomain}
                                                variant="primary"
                                                isLoading={isLoading}
                                                disabled={isLoading}
                                            >
                                                Save
                                            </Button>
                                        </div>
                                    </div>
                                </div>
                            </div>
                        </Card>
                    )}

                    {activeTab === 'smtp' && canManageCurrentOrg && !isCloudMode() && (
                        <Card>
                            <SMTPSettingsTab />
                        </Card>
                    )}

                    {activeTab === 'storage' && canManageInstanceConfig && (
                        <Card>
                            <StorageSettingsTab />
                        </Card>
                    )}

                    {activeTab === 'managed-ai' && isSuperAdmin && isCloudMode() && (
                        <Card>
                            <ManagedAITab />
                        </Card>
                    )}

                    {activeTab === 'deployment' && canManageCurrentOrg && (
                        <Card>
                            <div className="flex items-center mb-6">
                                <div className="text-blue-400 mr-3">
                                    <svg className="w-8 h-8" fill="none" stroke="currentColor" viewBox="0 0 24 24">
                                        <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M9 3v2m6-2v2M9 19v2m6-2v2M5 9H3m2 6H3m18-6h-2m2 6h-2M7 19h10a2 2 0 002-2V7a2 2 0 00-2-2H7a2 2 0 00-2 2v10a2 2 0 002 2zM9 9h6v6H9V9z" />
                                    </svg>
                                </div>
                                <div>
                                    <h3 className="font-medium text-white">Deployment Information</h3>
                                    <p className="text-sm text-slate-300">Current deployment mode and configuration</p>
                                </div>
                            </div>

                            <DeploymentSettings 
                                systemInfo={systemInfo}
                                isLoading={deploymentLoading}
                                onRefresh={handleRefreshSystemInfo}
                            />
                        </Card>
                    )}

                    {activeTab === 'license' && !isCloudMode() && (isSuperAdmin || currentOrg?.role === 'owner') && (
                        <Card>
                            <LicenseTab />
                        </Card>
                    )}

                    {activeTab === 'sso' && !isCloudMode() && (isSuperAdmin || currentOrg?.role === 'owner') && (
                        <Card>
                            <SSOSettingsTab />
                        </Card>
                    )}

                    {activeTab === 'learnings' && (isSuperAdmin || currentOrg) && (
                        <Card>
                            <LearningsTab />
                        </Card>
                    )}

                    {activeTab === 'review-performance' && (isSuperAdmin || currentOrg) && (
                        <ReviewPerformanceTab />
                    )}

                    {activeTab === 'auto-approve' && canManageCurrentOrg && (
                        <AutoApprovePolicyTab />
                    )}

                    {activeTab === 'sharing' && canManageCurrentOrg && (
                        <Card>
                            <SharingTab />
                        </Card>
                    )}

                    {activeTab === 'security-standards' && canManageCurrentOrg && (
                        <SecurityStandardsTab />
                    )}

                    {activeTab === 'pr-comments' && canManageCurrentOrg && (
                        <Card>
                            <PRCommentsTab />
                        </Card>
                    )}

                    {/* AI Configuration, UI Preferences, Global Admin temporarily hidden */}

                    {activeTab === 'api-keys' && (isSuperAdmin || currentOrg) && (
                        <Card>
                            <APIKeysTab />
                        </Card>
                    )}

                    {activeTab === 'mcp' && (isSuperAdmin || currentOrg) && (
                        <Card>
                            <MCPIntegrationTab />
                        </Card>
                    )}

                    {activeTab === 'integrations' && (isSuperAdmin || currentOrg) && (
                        <Card>
                            <IntegrationsTab />
                        </Card>
                    )}

                    {activeTab === 'users' && (isSuperAdmin || currentOrg) && (
                        <Card>
                            <UserManagement isSuperAdminView={false} />
                        </Card>
                    )}

                    {activeTab === 'subscriptions' && (isSuperAdmin || currentOrg) && (
                        <Card>
                            {isCloudMode() ? <SubscriptionTab /> : <LicenseManagement />}
                        </Card>
                    )}

                    {activeTab === 'sast-tools' && isCloudMode() && showToolsTab && (
                        <Card>
                            <ThirdPartyToolsTab />
                        </Card>
                    )}
                    {activeTab === 'sast-tools' && isCloudMode() && !showToolsTab && (
                        <Card>
                            <div className="p-4 text-sm text-slate-400">
                                SAST Tools are only available to organization owners on paid plans.
                            </div>
                        </Card>
                    )}

                    {tabs.length === 0 && (
                        <Card>
                            <div className="text-slate-300 text-sm p-4">No settings available for your role right now.</div>
                        </Card>
                    )}
                </div>
            </div>
        </div>
    );
};

export default Settings;
