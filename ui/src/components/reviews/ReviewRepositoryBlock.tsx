import React from 'react';
import { Link } from 'react-router-dom';

interface Props {
  repository: string;
  /** LiveReview repository record (from the security report); links need it. */
  repositoryId?: number;
  branch?: string;
}

const subtle = 'text-slate-400 underline decoration-slate-600 underline-offset-2 hover:text-slate-200';

/** Which repository this review is for, with the places its configuration lives. */
export const ReviewRepositoryBlock: React.FC<Props> = ({ repository, repositoryId, branch }) => {
  if (!repository) return null;
  const settings = repositoryId ? `/explore/repositories/${repositoryId}/settings` : null;
  return (
    <div className="mb-5">
      <h3 className="text-xs font-semibold text-white uppercase tracking-wide mb-2">Repository</h3>
      <div className="text-xs">
        {settings ? (
          <Link to={settings} className="font-medium text-blue-400 hover:text-blue-300" title="Open this repository’s settings">
            {repository}
          </Link>
        ) : (
          <span className="font-medium text-slate-200">{repository}</span>
        )}
        {branch && <div className="mt-1 text-slate-400">Branch <span className="font-mono text-slate-300">{branch}</span></div>}
        <div className="mt-2 flex flex-wrap gap-x-3 gap-y-1">
          {settings && <Link to={settings} className={subtle}>Repository settings</Link>}
          {settings && <Link to={`${settings}#security-standards`} className={subtle}>Security standards</Link>}
          <Link to="/settings#security-standards" className={subtle}>Organization standards</Link>
        </div>
      </div>
    </div>
  );
};
