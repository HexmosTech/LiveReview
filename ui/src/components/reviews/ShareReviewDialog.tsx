import React, { useCallback, useEffect, useState } from 'react';
import { LuGlobe, LuLink, LuLock, LuTriangleAlert, LuX } from 'react-icons/lu';
import useEscapeKey from '../../hooks/useEscapeKey';
import { useOrgContext } from '../../hooks/useOrgContext';
import { createShareLink, listReviewShareLinks, orgReviewUrl, revokeShareLink, ShareLink, ShareSettings } from '../../api/shareLinks';
import { Button, Spinner } from '../UIPrimitives';
import { CopyField, ShareLinkCard } from './ShareLinkControls';

type Access = 'signin' | 'public';

const EXPIRY_OPTIONS = [
  { value: 'default', label: 'Organization default' },
  { value: '0', label: 'Never' },
  { value: '1', label: 'In 1 day' },
  { value: '7', label: 'In 7 days' },
  { value: '30', label: 'In 30 days' },
  { value: '90', label: 'In 90 days' },
];

const message = (e: unknown, fallback: string) => (e instanceof Error ? e.message : fallback);

const AccessOption: React.FC<{
  value: Access;
  selected: Access;
  onSelect: (value: Access) => void;
  icon: React.ReactNode;
  title: string;
  description: string;
}> = ({ value, selected, onSelect, icon, title, description }) => (
  <label
    className={`flex cursor-pointer items-start gap-3 rounded-lg border p-3 transition-colors ${
      selected === value ? 'border-blue-500 bg-blue-500/10' : 'border-slate-600 hover:border-slate-500 hover:bg-slate-700/40'
    }`}
  >
    <input type="radio" name="share-access" value={value} checked={selected === value} onChange={() => onSelect(value)} className="peer sr-only" />
    <span
      className={`flex h-9 w-9 shrink-0 items-center justify-center rounded-full peer-focus-visible:ring-2 peer-focus-visible:ring-blue-400 ${
        selected === value ? 'bg-blue-600 text-white' : 'bg-slate-700 text-slate-300'
      }`}
    >
      {icon}
    </span>
    <span>
      <span className="block text-sm font-medium text-white">{title}</span>
      <span className="mt-0.5 block text-xs text-slate-400">{description}</span>
    </span>
  </label>
);

const ShareReviewDialog: React.FC<{ reviewId: number; onClose: () => void }> = ({ reviewId, onClose }) => {
  const { currentOrg } = useOrgContext();
  const [links, setLinks] = useState<ShareLink[]>([]);
  const [settings, setSettings] = useState<ShareSettings | null>(null);
  const [access, setAccess] = useState<Access>('public');
  const [expiry, setExpiry] = useState('default');
  const [diffMissing, setDiffMissing] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  useEscapeKey(onClose);

  const load = useCallback(
    () =>
      listReviewShareLinks(reviewId)
        .then((r) => {
          setLinks(r.links);
          setSettings(r.settings);
          // With public links turned off and none left, only sign-in works.
          if (!r.settings.enabled && !r.links.length) setAccess('signin');
        })
        .catch((e) => {
          setError(message(e, 'Could not load share links'));
        }),
    [reviewId],
  );
  useEffect(() => {
    load();
  }, [load]);

  const create = async () => {
    setBusy(true);
    setError('');
    try {
      const r = await createShareLink(reviewId, expiry === 'default' ? undefined : Number(expiry));
      setDiffMissing(!r.diff_available);
      await load();
    } catch (e) {
      setError(message(e, 'Could not create the link'));
    } finally {
      setBusy(false);
    }
  };

  const revoke = async (id: number) => {
    setError('');
    try {
      await revokeShareLink(reviewId, id);
      await load();
    } catch (e) {
      setError(message(e, 'Could not revoke the link'));
    }
  };

  const orgName = currentOrg?.name || 'your organization';
  const disabled = settings !== null && !settings.enabled;

  return (
    <div
      className="fixed inset-0 z-[100] flex items-center justify-center bg-slate-950/70 p-4 backdrop-blur-sm"
      role="dialog"
      aria-modal="true"
      aria-labelledby="share-review-title"
      onClick={onClose}
    >
      <div
        className="flex max-h-[90vh] w-full max-w-xl flex-col overflow-hidden rounded-xl border border-slate-700 bg-slate-800 text-slate-200 shadow-2xl"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="flex items-center justify-between border-b border-slate-700 px-5 py-4">
          <h2 id="share-review-title" className="text-lg font-semibold text-white">
            Share review #{reviewId}
          </h2>
          <button
            type="button"
            onClick={onClose}
            aria-label="Close"
            className="rounded-lg p-1.5 text-slate-400 hover:bg-slate-700 hover:text-white focus:outline-none focus:ring-2 focus:ring-blue-400"
          >
            <LuX className="h-5 w-5" />
          </button>
        </div>

        <div className="space-y-4 overflow-y-auto px-5 py-4">
          <fieldset>
            <legend className="mb-2 text-xs font-semibold uppercase tracking-wide text-slate-400">Who can view</legend>
            <div className="grid gap-2 sm:grid-cols-2">
              <AccessOption
                value="public"
                selected={access}
                onSelect={setAccess}
                icon={<LuGlobe className="h-4 w-4" />}
                title="Anyone with the link"
                description="No account needed. View only"
              />
              <AccessOption
                value="signin"
                selected={access}
                onSelect={setAccess}
                icon={<LuLock className="h-4 w-4" />}
                title="Sign-in required"
                description={`Only members of ${orgName}`}
              />
            </div>
          </fieldset>

          {access === 'signin' && currentOrg && (
            <>
              <CopyField url={orgReviewUrl(currentOrg.id, reviewId)} label="Sign-in required link" primary />
              <p className="text-xs text-slate-400">People are asked to sign in, and only members of {orgName} can open it.</p>
              {links.length > 0 && (
                <p className="flex items-start gap-2 rounded-lg border border-amber-500/30 bg-amber-500/10 p-3 text-xs text-amber-200">
                  <LuTriangleAlert className="mt-0.5 h-4 w-4 shrink-0" />
                  <span>
                    {links.length} public link{links.length === 1 ? '' : 's'} to this review still work{links.length === 1 ? 's' : ''}. To stop
                    that, choose “Anyone with the link” and revoke {links.length === 1 ? 'it' : 'them'}.
                  </span>
                </p>
              )}
            </>
          )}

          {access === 'public' && (
            <>
              <p className="flex items-start gap-2 rounded-lg border border-amber-500/30 bg-amber-500/10 p-3 text-xs text-amber-200">
                <LuTriangleAlert className="mt-0.5 h-4 w-4 shrink-0" />
                <span>Anyone who has a public link can see this code and review without signing in. They cannot change anything.</span>
              </p>

              {settings === null && !error && (
                <div className="flex justify-center py-3">
                  <Spinner />
                </div>
              )}
              {disabled && (
                <p className="text-sm text-slate-300">
                  Public links are turned off for this organization. An owner can turn them on in Settings → Sharing.
                </p>
              )}

              {links.length > 0 && (
                <ul className="space-y-2">
                  {links.map((l) => (
                    <ShareLinkCard key={l.id} link={l} onRevoke={() => revoke(l.id)} />
                  ))}
                </ul>
              )}
              {diffMissing && <p className="text-xs text-amber-200">The diff for this review is no longer available, so guests will not see the code.</p>}

              {settings?.enabled && (
                <div className="flex flex-wrap items-center justify-between gap-3">
                  <label className="flex items-center gap-2 text-sm text-slate-300">
                    Expires
                    <select
                      value={expiry}
                      onChange={(e) => setExpiry(e.target.value)}
                      className="h-9 rounded-lg border border-slate-600 bg-slate-900 px-2 text-sm text-slate-100 focus:border-blue-500 focus:outline-none focus:ring-1 focus:ring-blue-500"
                    >
                      {EXPIRY_OPTIONS.map((o) => (
                        <option key={o.value} value={o.value}>
                          {o.label}
                        </option>
                      ))}
                    </select>
                  </label>
                  <Button
                    type="button"
                    size="sm"
                    variant={links.length ? 'outline' : 'primary'}
                    icon={<LuLink className="h-4 w-4" />}
                    isLoading={busy}
                    onClick={create}
                    className="h-9"
                  >
                    {links.length ? 'Create another link' : 'Create public link'}
                  </Button>
                </div>
              )}
            </>
          )}

          {error && (
            <p role="alert" className="text-sm text-red-400">
              {error}
            </p>
          )}
        </div>

        <div className="flex justify-end border-t border-slate-700 px-5 py-3">
          <Button type="button" size="sm" variant="secondary" onClick={onClose}>
            Done
          </Button>
        </div>
      </div>
    </div>
  );
};

export default ShareReviewDialog;
