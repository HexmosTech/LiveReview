import React, { useEffect, useState } from 'react';
import { LuEye, LuLink2Off } from 'react-icons/lu';
import ReviewDetail from '../Reviews/ReviewDetail';
import { ReadOnlyContext } from '../../contexts/ReadOnlyContext';
import { getSharedLink } from '../../api/shareLinks';
import { Spinner } from '../../components/UIPrimitives';

/** The page behind #/share/<token>: one review, read-only, no sign-in. */
const SharedReviewPage: React.FC = () => {
  const [reviewId, setReviewId] = useState<number | null>(null);
  const [failed, setFailed] = useState(false);

  useEffect(() => {
    getSharedLink()
      .then((link) => setReviewId(link.review_id))
      .catch(() => setFailed(true));
  }, []);

  return (
    <ReadOnlyContext.Provider value={true}>
      <div className="min-h-screen bg-slate-900">
        <header className="flex items-center justify-between border-b border-slate-700 bg-slate-900 px-4 py-3">
          <span className="flex items-center gap-2">
            <img src="assets/logo.svg" alt="" className="h-7 w-7" />
            <span className="font-semibold text-white">LiveReview</span>
          </span>
          <span className="inline-flex items-center gap-1.5 rounded-full border border-slate-600 bg-slate-800 px-3 py-1 text-xs font-medium text-slate-300">
            <LuEye className="h-3.5 w-3.5" />
            View only
          </span>
        </header>
        {failed ? (
          <div className="container mx-auto px-4 py-16 text-center">
            <LuLink2Off className="mx-auto mb-4 h-8 w-8 text-slate-500" />
            <h1 className="text-xl font-semibold text-white">This link is not available</h1>
            <p className="mt-2 text-sm text-slate-400">
              It may have expired or been revoked. Ask the person who sent it for a new one.
            </p>
          </div>
        ) : reviewId === null ? (
          <div className="flex justify-center py-16">
            <Spinner />
          </div>
        ) : (
          <ReviewDetail sharedReviewId={String(reviewId)} />
        )}
      </div>
    </ReadOnlyContext.Provider>
  );
};

export default SharedReviewPage;
