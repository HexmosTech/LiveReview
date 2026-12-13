import React, { useState } from 'react';
import toast from 'react-hot-toast';
import { LuCalendar, LuCheck, LuClock, LuCopy, LuExternalLink, LuEye, LuTrash2, LuUser } from 'react-icons/lu';
import { ShareLink, shareUrl } from '../../api/shareLinks';
import { Button } from '../UIPrimitives';

const day = (iso: string) => new Date(iso).toLocaleDateString(undefined, { day: 'numeric', month: 'short', year: 'numeric' });

const iconButton =
  'inline-flex h-9 w-9 shrink-0 items-center justify-center rounded-lg border border-slate-600 text-slate-300 transition-colors hover:bg-slate-700 hover:text-white focus:outline-none focus:ring-2 focus:ring-blue-400';

/** A read-only URL with a Copy button. */
export const CopyField: React.FC<{ url: string; label: string; openable?: boolean; primary?: boolean }> = ({ url, label, openable, primary }) => {
  const [copied, setCopied] = useState(false);
  const copy = () =>
    navigator.clipboard
      .writeText(url)
      .then(() => {
        setCopied(true);
        setTimeout(() => setCopied(false), 2000);
      })
      .catch(() => toast.error('Could not copy. Select the link and copy it by hand.'));

  return (
    <div className="flex flex-wrap items-center gap-2 sm:flex-nowrap">
      <input
        readOnly
        value={url}
        aria-label={label}
        onFocus={(e) => e.target.select()}
        className="h-9 w-full min-w-0 rounded-lg sm:w-auto sm:flex-1 border border-slate-600 bg-slate-900 px-3 font-mono text-xs text-slate-200 focus:border-blue-500 focus:outline-none focus:ring-1 focus:ring-blue-500"
      />
      <Button
        type="button"
        size="sm"
        variant={primary ? 'primary' : 'secondary'}
        icon={copied ? <LuCheck className="h-4 w-4" /> : <LuCopy className="h-4 w-4" />}
        onClick={copy}
        className="h-9 w-28 shrink-0"
      >
        {copied ? 'Copied' : 'Copy link'}
      </Button>
      {openable && (
        <a href={url} target="_blank" rel="noopener noreferrer" className={iconButton} title="Open in a new tab" aria-label="Open in a new tab">
          <LuExternalLink className="h-4 w-4" />
        </a>
      )}
    </div>
  );
};

/** One public link: its URL, who made it, how long it lasts, and revoke. */
export const ShareLinkCard: React.FC<{ link: ShareLink; onRevoke: () => Promise<unknown>; title?: React.ReactNode }> = ({
  link,
  onRevoke,
  title,
}) => {
  const [confirming, setConfirming] = useState(false);
  const [busy, setBusy] = useState(false);
  const revoke = async () => {
    setBusy(true);
    try {
      await onRevoke();
    } finally {
      setBusy(false);
    }
  };

  return (
    <li className="rounded-lg border border-slate-700 bg-slate-900/40 p-3">
      {title && <div className="mb-2 text-sm font-medium text-white">{title}</div>}
      {link.token ? (
        <CopyField url={shareUrl(link.token)} label="Public link" openable />
      ) : (
        <p className="text-xs text-slate-400">This link still works, but its URL can no longer be shown.</p>
      )}
      <div className="mt-2 flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-slate-400">
          <span className="inline-flex items-center gap-1">
            <LuUser className="h-3.5 w-3.5" />
            {link.created_by_name}
          </span>
          <span className="inline-flex items-center gap-1">
            <LuCalendar className="h-3.5 w-3.5" />
            {day(link.created_at)}
          </span>
          <span className="inline-flex items-center gap-1">
            <LuClock className="h-3.5 w-3.5" />
            {link.expires_at ? `Expires ${day(link.expires_at)}` : 'Never expires'}
          </span>
          <span className="inline-flex items-center gap-1">
            <LuEye className="h-3.5 w-3.5" />
            {link.view_count} view{link.view_count === 1 ? '' : 's'}
          </span>
        </div>
        {link.can_revoke &&
          (confirming ? (
            <span className="flex items-center gap-2">
              <span className="text-xs text-slate-300">Stop this link working?</span>
              <Button type="button" size="sm" variant="danger" isLoading={busy} onClick={revoke} className="!py-1">
                Revoke
              </Button>
              <Button type="button" size="sm" variant="ghost" onClick={() => setConfirming(false)} className="!py-1">
                Keep
              </Button>
            </span>
          ) : (
            <Button
              type="button"
              size="sm"
              variant="ghost"
              icon={<LuTrash2 className="h-4 w-4" />}
              onClick={() => setConfirming(true)}
              className="!py-1 !text-red-400 hover:!text-red-300"
            >
              Revoke
            </Button>
          ))}
      </div>
    </li>
  );
};
