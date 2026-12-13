import React, { useEffect, useRef } from 'react';
import { useSearchParams } from 'react-router-dom';
import { LuLock } from 'react-icons/lu';
import ReviewDetail from './ReviewDetail';
import { useOrgContext } from '../../hooks/useOrgContext';
import { Button, Spinner } from '../../components/UIPrimitives';

/**
 * A "sign-in required" share link carries ?org=<id>. Switch to that
 * organization before loading the review, for people who belong to several.
 */
const OrgReviewRoute: React.FC = () => {
  const [params, setParams] = useSearchParams();
  const wanted = Number(params.get('org')) || 0;
  const { currentOrgId, userOrganizations, switchToOrg } = useOrgContext();
  const switched = useRef(false);
  const member = userOrganizations.some((o) => o.id === wanted);

  useEffect(() => {
    if (!wanted || !member) return;
    if (currentOrgId === wanted) {
      // Drop the parameter so a later organization switch is not undone.
      setParams(
        (prev) => {
          prev.delete('org');
          return prev;
        },
        { replace: true },
      );
    } else if (!switched.current) {
      switched.current = true;
      switchToOrg(wanted);
    }
  }, [wanted, member, currentOrgId, setParams, switchToOrg]);

  if (!wanted || currentOrgId === wanted) return <ReviewDetail />;
  if (userOrganizations.length && !member) {
    return (
      <div className="container mx-auto max-w-md px-4 py-20 text-center">
        <LuLock className="mx-auto h-8 w-8 text-slate-500" />
        <h1 className="mt-4 text-xl font-semibold text-white">You don't have access to this review</h1>
        <p className="mt-2 text-sm text-slate-400">
          It belongs to an organization you are not a member of. Ask the person who sent it for an invitation, or for a public link.
        </p>
        <Button as="a" href="#/reviews" variant="secondary" className="mt-6">
          Go to your reviews
        </Button>
      </div>
    );
  }
  return (
    <div className="flex justify-center py-16">
      <Spinner />
    </div>
  );
};

export default OrgReviewRoute;
