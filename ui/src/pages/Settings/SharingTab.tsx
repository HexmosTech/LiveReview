import React, { useCallback, useEffect, useState } from 'react';
import { Link } from 'react-router-dom';
import { getShareSettings, listOrgShareLinks, putShareSettings, revokeShareLink, ShareLink, ShareSettings } from '../../api/shareLinks';
import { useOrgContext } from '../../hooks/useOrgContext';
import { LuLink2Off } from 'react-icons/lu';
import { Alert, Button, Toggle } from '../../components/UIPrimitives';
import { ShareLinkCard } from '../../components/reviews/ShareLinkControls';

const message = (e: unknown) => (e instanceof Error ? e.message : 'Request failed');

/** Owner controls for read-only review share links. */
const SharingTab: React.FC = () => {
  const { currentOrg } = useOrgContext();
  const orgId = currentOrg?.id;
  const [settings, setSettings] = useState<ShareSettings | null>(null);
  const [days, setDays] = useState('');
  const [savedSnapshot, setSavedSnapshot] = useState<{ enabled: boolean; days: string } | null>(null);
  const [links, setLinks] = useState<ShareLink[]>([]);
  const [error, setError] = useState('');
  const [saving, setSaving] = useState(false);
  const [saved, setSaved] = useState(false);

  const load = useCallback(() => {
    if (!orgId) return;
    Promise.all([getShareSettings(orgId), listOrgShareLinks(orgId)])
      .then(([s, l]) => {
        const nextDays = s.settings.default_expiry_days ? String(s.settings.default_expiry_days) : '';
        setSettings(s.settings);
        setDays(nextDays);
        setSavedSnapshot({ enabled: s.settings.enabled, days: nextDays });
        setLinks(l.links);
      })
      .catch((e) => setError(message(e)));
  }, [orgId]);
  useEffect(load, [load]);

  if (!settings || !orgId) return error ? <Alert variant="error">{error}</Alert> : null;

  const hasUnsavedChanges =
    savedSnapshot !== null && (settings.enabled !== savedSnapshot.enabled || days !== savedSnapshot.days);

  const save = async () => {
    setError('');
    setSaved(false);
    setSaving(true);
    try {
      await putShareSettings(orgId, { enabled: settings.enabled, default_expiry_days: days ? Number(days) : null });
      setSavedSnapshot({ enabled: settings.enabled, days });
      setSaved(true);
    } catch (e) {
      setError(message(e));
    } finally {
      setSaving(false);
    }
  };

  const revoke = (link: ShareLink) =>
    revokeShareLink(link.review_id, link.id)
      .then(load)
      .catch((e) => setError(message(e)));

  return (
    <div className="space-y-6 text-sm text-slate-200">
      <div className="space-y-3">
        <div className="flex flex-wrap items-center justify-between gap-4 min-h-[2.625rem]">
          <h2 className="text-xl font-semibold text-white">Review sharing</h2>
          <div className="flex items-center gap-3 shrink-0">
            {saved && !hasUnsavedChanges && <span className="text-xs text-green-400">Saved</span>}
            <Button
              type="button"
              size="md"
              variant={hasUnsavedChanges || saving ? 'primary' : 'outline'}
              className={
                hasUnsavedChanges || saving
                  ? 'min-w-[5.75rem] border border-blue-600'
                  : 'min-w-[5.75rem]'
              }
              onClick={save}
              disabled={saving || !hasUnsavedChanges}
            >
              {saving ? 'Saving...' : 'Save'}
            </Button>
          </div>
        </div>
        <p className="text-slate-400">
          Members can create public, read-only links to a review. Anyone with one can see that review's code and findings without signing in.
        </p>
      </div>
      {error && <Alert variant="error">{error}</Alert>}
      <div className="space-y-4 rounded-lg border border-slate-700 p-4">
        <div className="flex items-center justify-between gap-4">
          <div>
            <p className="font-medium text-white">Public links</p>
            <p className="text-xs text-slate-400">Turning this off disables every existing link. Sign-in links are not affected.</p>
          </div>
          <Toggle
            checked={settings.enabled}
            onChange={(enabled) => setSettings({ ...settings, enabled })}
            aria-label="Allow public links"
          />
        </div>
        <label className="flex flex-wrap items-center gap-2 border-t border-slate-700 pt-4">
          New links expire after
          <input
            type="number"
            min={1}
            max={3650}
            value={days}
            placeholder="never"
            onChange={(e) => setDays(e.target.value)}
            className="h-9 w-24 rounded-lg border border-slate-600 bg-slate-900 px-3 focus:border-blue-500 focus:outline-none focus:ring-1 focus:ring-blue-500"
          />
          days <span className="text-slate-400">(leave empty for no expiry)</span>
        </label>
      </div>
      <div>
        <h4 className="font-semibold text-white">Active public links</h4>
        {links.length === 0 ? (
          <div className="mt-2 flex flex-col items-center gap-2 rounded-lg border border-dashed border-slate-700 py-8 text-slate-400">
            <LuLink2Off className="h-6 w-6" />
            No public links.
          </div>
        ) : (
          <ul className="mt-2 space-y-2">
            {links.map((l) => (
              <ShareLinkCard
                key={l.id}
                link={l}
                onRevoke={() => revoke(l)}
                title={
                  <Link to={`/reviews/${l.review_id}`} className="text-blue-400 hover:text-blue-300">
                    Review #{l.review_id}
                  </Link>
                }
              />
            ))}
          </ul>
        )}
      </div>
    </div>
  );
};

export default SharingTab;
