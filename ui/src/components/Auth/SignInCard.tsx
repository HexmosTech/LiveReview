import React from 'react';
import { FcGoogle } from 'react-icons/fc';
import { FaCheck, FaEnvelope, FaLinkedinIn } from 'react-icons/fa6';
import { Icons } from '../UIPrimitives';

// Shared pieces of the logged-out sign-in landing pages (/gh-login and the AppSumo welcome), so they look
// the same: the centered logo + card shell, the check list, "Continue with GitHub" and the brand tiles for
// the other sign-in methods.

// Headline and points of the GitHub sign-in landing, shared so every sign-in landing says the same thing.
export const SIGN_IN_HEADLINE = 'Auto-approve up to 50% of your pull requests, safely';
export const SIGN_IN_POINTS = [
    'Risk scoring decides which PRs are safe to ship without a human',
    'Your team only spends review time on risky and critical changes',
    'Connect GitHub and see it on a real pull request in about 2 minutes',
];

export const SignInHeadline: React.FC = () => (
    <h1 className="text-2xl font-bold text-white leading-snug">{SIGN_IN_HEADLINE}</h1>
);

export const SignInShell: React.FC<{ children: React.ReactNode; footer?: React.ReactNode }> = ({ children, footer }) => (
    <div className="min-h-screen flex items-center justify-center bg-gray-900 px-4 py-10 text-gray-100">
        <div className="w-full max-w-xl">
            <div className="flex justify-start mb-8 px-10">
                <img src="/assets/logo-horizontal.svg" alt="LiveReview" className="-ml-2 h-16 w-auto" />
            </div>
            <div className="bg-gray-800 rounded-lg p-10 shadow-xl shadow-black/20">{children}</div>
            {footer ? <div className="mt-6 px-10 text-left text-xs text-gray-500">{footer}</div> : null}
        </div>
    </div>
);

export const SignInPoints: React.FC<{ points: string[]; className?: string }> = ({ points, className = 'mt-8' }) => (
    <ul className={`${className} space-y-2.5 text-sm text-gray-200 leading-relaxed`}>
        {points.map((point) => (
            <li key={point} className="flex items-start gap-2.5">
                <FaCheck className="mt-1 h-3.5 w-3.5 flex-shrink-0 text-green-400" aria-hidden="true" />
                <span>{point}</span>
            </li>
        ))}
    </ul>
);

export const ContinueWithGitHubButton: React.FC<{ onClick: () => void }> = ({ onClick }) => (
    <button
        type="button"
        onClick={onClick}
        className="w-full inline-flex items-center justify-center gap-2 rounded-lg bg-black px-5 py-3.5 text-base font-medium text-white transition-colors hover:bg-gray-950 focus:outline-none focus:ring-2 focus:ring-gray-400 focus:ring-offset-2 focus:ring-offset-gray-800"
    >
        <Icons.GitHub />
        Continue with GitHub
    </button>
);

// The other sign-in methods, as brand tiles. Each one goes to the Hexmos sign-in page, which offers all of them.
const OTHER_SIGN_INS = [
    { label: 'Google', icon: <FcGoogle className="h-3.5 w-3.5" />, className: 'bg-white hover:bg-gray-200' },
    { label: 'LinkedIn', icon: <FaLinkedinIn className="h-3.5 w-3.5 text-white" />, className: 'bg-[#0A66C2] hover:bg-[#004182]' },
    { label: 'Email', icon: <FaEnvelope className="h-3.5 w-3.5 text-white" />, className: 'bg-gray-600 hover:bg-gray-500' },
];

export const OtherSignInMethods: React.FC<{ onSelect: () => void }> = ({ onSelect }) => (
    <div className="mt-6">
        <p className="text-sm text-gray-400">Or sign in with</p>
        <div className="mt-2 flex items-center gap-2">
            {OTHER_SIGN_INS.map(({ label, icon, className }) => (
                <button
                    key={label}
                    type="button"
                    title={label}
                    aria-label={`Sign in with ${label}`}
                    onClick={onSelect}
                    className={`inline-flex h-8 w-8 items-center justify-center rounded transition focus:outline-none focus:ring-2 focus:ring-gray-400 focus:ring-offset-2 focus:ring-offset-gray-800 ${className}`}
                >
                    {icon}
                </button>
            ))}
        </div>
    </div>
);
