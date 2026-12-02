import React, { useState } from 'react';
import classNames from 'classnames';
import { useQuery } from '@tanstack/react-query';
import { Button, Icons, Spinner } from '../UIPrimitives';
import { getAIConnectors } from '../../api/connectors';
import { isAppSumoPlanCode, useAppSumoOrgLicenseQuery } from '../../api/appsumo';
import { useOrgContext } from '../../hooks/useOrgContext';
import { SafetyBanner } from '../SafetyBanner/SafetyBanner';
import ProductionUrlWarning from '../ProductionUrlWarning';

export interface OnboardingStepsProps {
  hasCLI: boolean;
  hasAIProvider: boolean;
  hasRunReview?: boolean;
  installCommand?: string;
  installCommandWindows?: string;
  onConfigureAI: () => void;
}

const Step: React.FC<{
  title: string;
  description: string | React.ReactNode;
  done?: boolean;
  action?: React.ReactNode;
  isLast?: boolean;
}> = ({ title, description, done = false, action, isLast = false }) => {
  return (
    <div className="flex items-start">
      <div
        className={classNames(
          'flex items-center justify-center w-7 h-7 rounded-full mt-0.5 flex-shrink-0',
          done ? 'bg-green-600 text-white' : 'bg-slate-700 text-slate-200'
        )}
        aria-label={done ? 'Step completed' : 'Step pending'}
      >
        {done ? <Icons.Success /> : <span className="text-xs font-semibold">{/* bullet */}</span>}
      </div>
      <div className="ml-3 flex-1">
        <div className="flex items-center justify-between">
          <h4 className={classNames('text-sm font-semibold', done ? 'text-white' : 'text-slate-200')}>{title}</h4>
          {action && <div className="ml-3">{action}</div>}
        </div>
        <div className="text-sm text-slate-300 mt-0.5">{description}</div>
        {!isLast && <div className="h-5 border-l border-slate-700 ml-3 my-3" />}
      </div>
    </div>
  );
};

const CodeBlock: React.FC<{ code: string; onCopy?: () => void }> = ({ code, onCopy }) => {
  const [copied, setCopied] = useState(false);

  const handleCopy = () => {
    navigator.clipboard.writeText(code);
    setCopied(true);
    if (onCopy) onCopy();
    setTimeout(() => setCopied(false), 2000);
  };

  return (
    <div className="relative mt-2 bg-slate-900/80 rounded border border-slate-700 p-3 pr-12 font-mono text-xs text-slate-200 overflow-x-auto max-w-full">
      <code className="block whitespace-pre-wrap break-all">{code}</code>
      <button
        onClick={handleCopy}
        className="absolute top-2 right-2 p-1.5 rounded bg-slate-700 hover:bg-slate-600 transition-colors flex-shrink-0"
        title="Copy to clipboard"
      >
        {copied ? <Icons.Success /> : <Icons.Copy />}
      </button>
    </div>
  );
};

// The step-by-step "get your first review" content — shared by the dashboard's floating
// onboarding banner and the standalone "Create a Review with CLI" page, so both stay in sync.
export const OnboardingSteps: React.FC<OnboardingStepsProps> = ({
  hasCLI,
  hasAIProvider,
  hasRunReview = false,
  installCommand,
  installCommandWindows,
  onConfigureAI,
}) => {
  // Orgs that run on the LiveReview AI Model (AppSumo, and plans that include it) have nothing to configure, so the
  // AI step is left out. It comes back for an AppSumo org whose one-time free LOC on our model is used up and that
  // has no AI key of its own, since reviews stop until one is added.
  const { data: aiConnectors = [], isLoading: connectorsLoading } = useQuery({ queryKey: ['ai-connectors'], queryFn: getAIConnectors, enabled: hasAIProvider });
  const { currentOrg, currentOrgId } = useOrgContext();
  const isAppSumo = isAppSumoPlanCode(currentOrg?.plan_type);
  const { data: appSumoLicense, isLoading: licenseLoading } = useAppSumoOrgLicenseQuery(isAppSumo && hasAIProvider, currentOrgId);
  const isManaged = (c: any) => c?.provider_name === 'livereview-default-ai';
  const usesLiveReviewModel = aiConnectors.some((c: any) => isManaged(c) && (c?.role || 'leader') === 'leader');
  const hasOwnKey = aiConnectors.some((c: any) => !isManaged(c));
  const appSumoAllowanceUsedUp =
    isAppSumo && Boolean(appSumoLicense?.managed_allowance_granted) && (appSumoLicense?.appsumo_managed_loc_remaining ?? 0) <= 0;
  const needsOwnKey = usesLiveReviewModel && appSumoAllowanceUsedUp && !hasOwnKey;
  const showAIStep = !usesLiveReviewModel || needsOwnKey;
  const aiReady = hasAIProvider && !needsOwnKey;
  const allSet = hasCLI && aiReady;

  const n = showAIStep ? 1 : 0; // shifts the later step numbers
  // Until those queries answer, whether the AI step shows (and so the step numbers) isn't known yet: wait rather
  // than show it and then renumber.
  const aiStepKnown = !hasAIProvider || (!connectorsLoading && !licenseLoading);

    return (
        <div className="space-y-2">
            <ProductionUrlWarning />
            <SafetyBanner variant="detailed" className="mb-4" />
      {!aiStepKnown ? (
        <div className="flex justify-center py-6">
          <Spinner size="sm" />
        </div>
      ) : (
      <>
      {showAIStep && (
        <Step
          title={needsOwnKey ? 'Step 1: Add your AI key' : 'Step 1: Configure AI'}
          description={
            needsOwnKey
              ? 'Your free LOC on our model is used up. Add your own AI key (e.g., OpenAI, Gemini, or Ollama) to keep reviewing.'
              : 'Add at least one AI provider (e.g., OpenAI, Gemini, or Ollama) to generate code review comments.'
          }
          done={aiReady}
          action={
            !aiReady && (
              <Button
                size="sm"
                variant="outline"
                icon={<Icons.AI />}
                onClick={onConfigureAI}
              >
                Configure
              </Button>
            )
          }
        />
      )}
      <Step
        title={`Step ${n + 1}: Install CLI`}
        description={
          <>
            <p>Run this command to install the lrc CLI with pre-configured credentials:</p>
            {installCommand ? (
              <>
                <p className="mt-2 text-xs text-slate-400">Linux/Mac:</p>
                <CodeBlock code={installCommand} />
                <p className="mt-3 text-xs text-slate-400">Windows PowerShell:</p>
                <CodeBlock code={installCommandWindows || ''} />
              </>
            ) : (
              <>
                <p className="mt-2 text-sm text-slate-300">Manual installation:</p>
                <CodeBlock code="curl -fsSL https://hexmos.com/lrc-install.sh | bash" />
                <p className="mt-2 text-xs text-slate-400">
                  Then configure with: echo &apos;api_key = &quot;your-api-key&quot;\napi_url = &quot;http://localhost:8888&quot;&apos; &gt; ~/.lrc.toml
                </p>
              </>
            )}
          </>
        }
        done={hasCLI}
      />
      <Step
        title={`Step ${n + 2}: Preview Review Comments`}
        description={
          <>
            <p>Navigate to any git repository with uncommitted changes and run:</p>
            <CodeBlock code="git add ." />
            <CodeBlock code="git lrc review" />
            {!allSet && (
              <p className="mt-2 text-sm text-amber-400">{showAIStep ? 'Complete steps 1 and 2 first' : 'Complete step 1 first'}</p>
            )}
          </>
        }
        done={hasRunReview}
        isLast
      />
      </>
      )}
    </div>
  );
};

export default OnboardingSteps;
