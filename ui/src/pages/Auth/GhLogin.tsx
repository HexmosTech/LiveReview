import React, { useEffect, useMemo, useState } from 'react';
import { useLocation, useNavigate } from 'react-router-dom';
import { ContinueWithGitHubButton, OtherSignInMethods, SIGN_IN_POINTS, SignInHeadline, SignInPoints, SignInShell } from '../../components/Auth/SignInCard';
import { FullScreenLoader } from '../../components/FullScreenLoader';
import { getPublicUIConfig, githubAppSignInUrl } from '../../api/githubApp';
import { isCloudMode } from '../../utils/deploymentMode';
import { hexmosSigninUrl } from '../../utils/hexmosSignin';

// "Continue with GitHub": one GitHub screen installs the LiveReview GitHub App and signs the user in. This page
// only starts that flow; the server (see /api/v1/auth/github-app/*) does the rest and ends in the normal Cloud
// login. It is shown to logged-out visitors at /gh-login (see App.tsx); logged-in visitors are sent on to
// /get-started/github instead.

const SRC_PATTERN = /^[a-z0-9_-]{1,32}$/;

const GhLogin: React.FC = () => {
    const location = useLocation();
    const navigate = useNavigate();
    // null = still asking the server whether the GitHub App is configured.
    const [enabled, setEnabled] = useState<boolean | null>(null);

    const src = useMemo(() => {
        const params = new URLSearchParams(location.search);
        const rawSrc = (params.get('src') || '').toLowerCase();
        return SRC_PATTERN.test(rawSrc) ? rawSrc : 'direct';
    }, [location.search]);

    useEffect(() => {
        let cancelled = false;
        getPublicUIConfig()
            .then((config) => {
                if (cancelled) return;
                setEnabled(Boolean(config.githubAppEnabled) && isCloudMode());
            })
            .catch(() => {
                if (!cancelled) setEnabled(false);
            });
        return () => {
            cancelled = true;
        };
    }, []);

    // Feature off (or not Cloud): behave as if /gh-login did not exist and show the normal login.
    useEffect(() => {
        if (enabled === false) navigate('/', { replace: true });
    }, [enabled, navigate]);

    // Always starts with GitHub sign-in: returning users are recognised from their installations, and the server
    // sends users with no installation on to the install page (see GitHubAppCallback), so no separate
    // "already installed" path is needed here.
    // Nothing is stored before leaving: the callback says where to land (get-started) only when sign-in succeeds,
    // so a failed attempt followed by another sign-in method doesn't end up on get-started.
    const start = () => {
        window.location.href = githubAppSignInUrl(src);
    };

    if (enabled === null || enabled === false) {
        return <FullScreenLoader text="Loading LiveReview…" />;
    }

    return (
        <SignInShell>
            <SignInHeadline />
            <SignInPoints points={SIGN_IN_POINTS} />
            <div className="mt-8">
                <ContinueWithGitHubButton onClick={start} />
            </div>
            <OtherSignInMethods
                onSelect={() => {
                    window.location.href = hexmosSigninUrl(`${window.location.origin}/`);
                }}
            />
        </SignInShell>
    );
};

export default GhLogin;
