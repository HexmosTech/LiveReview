import React, { useEffect, useMemo, useRef, useState } from 'react';
import { useLocation, useNavigate } from 'react-router-dom';
import { useQueryClient } from '@tanstack/react-query';
import { Button, Icons, Spinner } from '../../components/UIPrimitives';
import { useAppDispatch, useAppSelector } from '../../store/configureStore';
import { loadUserOrganizations, switchOrganization } from '../../store/Organizations/reducer';
import { githubAppSignInUrl } from '../../api/githubApp';
import { ContinueWithGitHubButton, OtherSignInMethods, SIGN_IN_POINTS, SignInHeadline, SignInPoints, SignInShell } from '../../components/Auth/SignInCard';
import { hexmosSigninUrl } from '../../utils/hexmosSignin';
import {
    APPSUMO_TOKEN_STORAGE_KEY,
    AppSumoClaimResult,
    AppSumoRedemptionInfo,
    appSumoErrorMessage,
    claimAppSumoLicense,
    formatLOC,
    lookupAppSumoRedemption,
} from '../../api/appsumo';

// AppSumo redemption (Cloud only). AppSumo sends buyers to /api/v1/appsumo/oauth/callback, which redirects
// here with ?token=... (or ?error=... / ?status=already_linked). Logged-out visitors see AppSumoWelcome
// (App.tsx renders it before the router); signed-in users pick an organization and claim.
// Reached only through that redirect, so it has no mega-menu entry.

const readParams = (search: string) => {
    const p = new URLSearchParams(search);
    return { token: p.get('token') || '', error: p.get('error') || '', status: p.get('status') || '', org: Number(p.get('org') || 0) };
};

const storeToken = (token: string) => {
    try {
        if (token) sessionStorage.setItem(APPSUMO_TOKEN_STORAGE_KEY, token);
    } catch {
        // sessionStorage unavailable: the redirect-after-login capture still carries the token in the URL.
    }
};

const takeStoredToken = (): string => {
    try {
        return sessionStorage.getItem(APPSUMO_TOKEN_STORAGE_KEY) || '';
    } catch {
        return '';
    }
};

const clearStoredToken = () => {
    try {
        sessionStorage.removeItem(APPSUMO_TOKEN_STORAGE_KEY);
        const redirect = sessionStorage.getItem('redirectAfterLogin') || '';
        if (redirect.startsWith('#/appsumo/redeem')) sessionStorage.removeItem('redirectAfterLogin');
    } catch {
        // ignore
    }
};

const ErrorCard: React.FC<{ message: string }> = ({ message }) => (
    <div className="rounded-lg border border-red-500/40 bg-red-900/20 p-4 text-sm text-red-200">{message}</div>
);

// AppSumo's logo; until /assets/appsumo-logo.svg exists, the name is shown as text instead.
const AppSumoLogo: React.FC = () => {
    const [failed, setFailed] = useState(false);
    if (failed) return <span className="font-semibold text-gray-400">AppSumo</span>;
    return <img src="/assets/appsumo-logo.svg" alt="AppSumo" className="h-4 w-auto opacity-70" onError={() => setFailed(true)} />;
};

// Same page as /gh-login (same shared components and text); the only addition is the AppSumo line under the card.
const Shell: React.FC<{ children: React.ReactNode }> = ({ children }) => (
    <SignInShell
        footer={
            <span data-testid="appsumo-powered-by" className="inline-flex items-center gap-1.5">
                Lifetime deal powered by <AppSumoLogo />
            </span>
        }
    >
        {children}
    </SignInShell>
);

// Logged-out landing: sign in with GitHub (preferred) or any Hexmos sign-in, then come back here to claim.
export const AppSumoWelcome: React.FC = () => {
    const location = useLocation();
    const params = useMemo(() => readParams(location.search), [location.search]);

    useEffect(() => {
        storeToken(params.token);
    }, [params.token]);

    return (
        <Shell>
            <SignInHeadline />
            {params.error ? (
                <div className="mt-6">
                    <ErrorCard message={appSumoErrorMessage(params.error)} />
                </div>
            ) : (
                <SignInPoints points={SIGN_IN_POINTS} />
            )}
            <div className="mt-8">
                <ContinueWithGitHubButton
                    onClick={() => {
                        storeToken(params.token);
                        window.location.href = githubAppSignInUrl('appsumo');
                    }}
                />
            </div>
            <OtherSignInMethods
                onSelect={() => {
                    storeToken(params.token);
                    window.location.href = hexmosSigninUrl(`${window.location.origin}/`);
                }}
            />
        </Shell>
    );
};

// Signed-in: choose an organization and claim.
const AppSumoRedeem: React.FC = () => {
    const location = useLocation();
    const navigate = useNavigate();
    const dispatch = useAppDispatch();
    const queryClient = useQueryClient();
    const userOrgs = useAppSelector((state) => state.Organizations.userOrganizations) as Array<{ id: number; name: string }>;
    const params = useMemo(() => readParams(location.search), [location.search]);

    // The token comes from the URL (cloud login keeps it there) or sessionStorage (GitHub sign-in).
    const [token] = useState(() => params.token || takeStoredToken());
    const [info, setInfo] = useState<AppSumoRedemptionInfo | null>(null);
    const [loading, setLoading] = useState(false);
    const [error, setError] = useState('');
    const [selectedOrg, setSelectedOrg] = useState<number | null>(null);
    const [claiming, setClaiming] = useState(false);
    const [result, setResult] = useState<AppSumoClaimResult | null>(null);
    // Set once the page has started activating on its own, so it never claims twice (StrictMode, re-renders).
    const autoClaimStarted = useRef(false);

    // Nothing to redeem (for example a returning user signing in again, or a stale redirect to this page):
    // go straight into the app instead of showing an empty redeem page.
    const nothingToRedeem = !token && !params.error && !params.status;
    // The license is already on an organization this user belongs to: open it.
    const isMemberOfLinkedOrg = params.status === 'already_linked' && userOrgs.some((o) => o.id === params.org);

    useEffect(() => {
        if (params.token) {
            storeToken(params.token);
            navigate('/appsumo/redeem', { replace: true }); // keep the token out of the address bar
        } else if (nothingToRedeem) {
            clearStoredToken();
            navigate('/dashboard', { replace: true });
        }
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, []);

    useEffect(() => {
        if (!isMemberOfLinkedOrg) return;
        clearStoredToken();
        Promise.resolve(dispatch(switchOrganization({ orgId: params.org }) as any)).finally(() => navigate('/dashboard', { replace: true }));
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [isMemberOfLinkedOrg]);

    useEffect(() => {
        if (!token) return;
        let cancelled = false;
        setLoading(true);
        lookupAppSumoRedemption(token)
            .then((data) => {
                if (cancelled) return;
                setInfo(data);
                const eligible = data.orgs.filter((o) => !o.has_appsumo_license);
                setSelectedOrg(eligible.length > 0 ? eligible[0].id : null);
                // Only one organization to choose from (every new buyer): activate it right away instead of asking.
                // With several, which one moves to AppSumo for life is the buyer's choice, so the picker stays.
                // It also stays when this browser didn't come from AppSumo itself, so a link can't activate anything.
                if (data.same_browser === true && data.orgs.length === 1 && eligible.length === 1 && !autoClaimStarted.current) {
                    autoClaimStarted.current = true;
                    claim(eligible[0].id);
                }
            })
            .catch((err: any) => {
                if (cancelled) return;
                const code = err?.data?.error || err?.response?.data?.error || '';
                setError(appSumoErrorMessage(code, err?.data?.message || err?.message));
                clearStoredToken();
            })
            .finally(() => !cancelled && setLoading(false));
        return () => {
            cancelled = true;
        };
    }, [token]);

    const claim = async (orgId: number | null = selectedOrg) => {
        if (!orgId || !token) return;
        setClaiming(true);
        setError('');
        try {
            await dispatch(switchOrganization({ orgId }) as any).unwrap();
            const res = await claimAppSumoLicense(token);
            clearStoredToken();
            setResult(res);
            dispatch(loadUserOrganizations() as any);
            queryClient.invalidateQueries();
        } catch (err: any) {
            const code = err?.data?.error || err?.response?.data?.error || '';
            // Server messages for Razorpay conflicts are specific and safe to show verbatim.
            setError(err?.data?.message || appSumoErrorMessage(code, err?.message));
        } finally {
            setClaiming(false);
        }
    };

    if (result) {
        return (
            <div className="container mx-auto px-4 py-8">
                <div className="max-w-2xl mx-auto bg-gray-800 p-8 rounded-lg border border-emerald-500/30 shadow-xl shadow-emerald-950/20">
                    <div className="flex items-center gap-3">
                        <span className="flex items-center justify-center w-10 h-10 bg-emerald-500/10 text-emerald-400 rounded-full">
                            <Icons.Success />
                        </span>
                        <h1 className="text-xl font-bold text-emerald-400">Your AppSumo license is active</h1>
                    </div>
                    <div className="mt-6 bg-gray-900/50 p-5 rounded-md border border-gray-700 text-sm text-slate-300 space-y-1">
                        <p>
                            <span className="text-white font-medium">AppSumo Tier {result.tier}</span> · {formatLOC(result.monthly_loc_limit)} reviewed LOC per month · lifetime · unlimited users
                        </p>
                        <p>Your first {formatLOC(result.managed_loc_allowance)} LOC of reviews run on our model, free. After that, add your own AI key to keep reviewing.</p>
                        {result.cancelled_unpaid_checkouts > 0 && (
                            <p className="text-slate-400">We cancelled an unpaid checkout this organization had started, so nothing will be charged.</p>
                        )}
                    </div>
                    <div className="flex justify-between gap-4 pt-4 mt-6 border-t border-gray-700">
                        <Button variant="ghost" icon={<Icons.AI />} onClick={() => navigate('/ai')}>
                            Add your AI key
                        </Button>
                        <Button variant="primary" icon={<Icons.GitHub />} onClick={() => navigate('/git/github-app')}>
                            Connect repositories
                        </Button>
                    </div>
                    <p className="mt-3 text-right text-sm text-slate-400">
                        Using GitLab, Bitbucket, Gitea or Azure DevOps?{' '}
                        <button type="button" className="text-blue-400 hover:text-blue-300 underline-offset-2 hover:underline" onClick={() => navigate('/git')}>
                            Connect it here
                        </button>
                    </p>
                </div>
            </div>
        );
    }

    // Activating on its own: show progress, not the picker. If it fails, the picker shows with the error.
    if (autoClaimStarted.current && claiming) {
        return (
            <div className="flex items-center justify-center py-24 text-sm text-slate-400 gap-2">
                <Spinner size="sm" /> Activating your AppSumo license…
            </div>
        );
    }

    // userOrgs is empty until the organization list loads; wait for it before telling anyone they aren't a member.
    if (nothingToRedeem || isMemberOfLinkedOrg || (params.status === 'already_linked' && userOrgs.length === 0)) {
        return (
            <div className="flex items-center justify-center py-24 text-sm text-slate-400 gap-2">
                <Spinner size="sm" /> Opening LiveReview…
            </div>
        );
    }

    return (
        <div className="container mx-auto px-4 py-8">
            <div className="max-w-2xl mx-auto bg-slate-800 border border-slate-700 rounded-lg p-8">
                <h1 className="text-xl font-bold text-white">Redeem your AppSumo license</h1>

                {params.error && <div className="mt-6"><ErrorCard message={appSumoErrorMessage(params.error)} /></div>}

                {params.status === 'already_linked' && (
                    <div className="mt-6 space-y-4 text-sm text-slate-300">
                        <p>This AppSumo license is already linked to an organization.</p>
                        <p className="text-slate-400">You are not a member of it. Ask that organization&apos;s owner to invite you, or contact support to move the license.</p>
                    </div>
                )}

                {loading && (
                    <div className="mt-6 flex items-center gap-2 text-sm text-slate-400">
                        <Spinner size="sm" /> Loading your license…
                    </div>
                )}

                {error && <div className="mt-6"><ErrorCard message={error} /></div>}

                {info && !result && (
                    <div className="mt-6 space-y-5">
                        <div className="bg-slate-900/40 border border-slate-700 rounded-md p-4 text-sm text-slate-300 space-y-1">
                            <p>
                                <span className="text-white font-medium">AppSumo Tier {info.tier}</span> · {formatLOC(info.monthly_loc_limit)} reviewed LOC per month · lifetime · unlimited users
                            </p>
                            <p>
                                Your first {formatLOC(info.managed_loc_allowance)} LOC of reviews run on our model, free. After that, reviews use your own AI key
                                (OpenAI, Gemini, Anthropic, DeepSeek, OpenRouter or Ollama).
                            </p>
                        </div>

                        {info.orgs.length === 0 ? (
                            <ErrorCard message="You are not an owner of any organization. Ask an owner to redeem, or create an organization first." />
                        ) : (
                            <div>
                                <label htmlFor="appsumo-org" className="block text-sm font-medium text-white">
                                    Attach to organization
                                </label>
                                <select
                                    id="appsumo-org"
                                    className="mt-2 w-full rounded-md bg-slate-700 border border-slate-600 px-3 py-2 text-sm text-white"
                                    value={selectedOrg ?? ''}
                                    onChange={(e) => setSelectedOrg(Number(e.target.value) || null)}
                                >
                                    {info.orgs.map((o) => (
                                        <option key={o.id} value={o.id} disabled={o.has_appsumo_license}>
                                            {o.name}
                                            {o.has_appsumo_license ? ' (already has an AppSumo license)' : ''}
                                        </option>
                                    ))}
                                </select>
                                <p className="mt-2 text-xs text-slate-400">
                                    The organization moves to your AppSumo tier for life. Organizations with an active Razorpay subscription can&apos;t take an AppSumo license.
                                </p>
                            </div>
                        )}

                        <div className="flex justify-end">
                            <Button variant="primary" onClick={() => claim()} disabled={!selectedOrg || claiming} isLoading={claiming}>
                                Activate license
                            </Button>
                        </div>
                    </div>
                )}
            </div>
        </div>
    );
};

export default AppSumoRedeem;
