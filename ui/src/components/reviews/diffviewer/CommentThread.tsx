// Ported from git-lrc:internal/staticserve/static/components/Comment.js (header/
// meta-line/body structure + per-comment vote buttons + hide/show + copy) as of the
// git-lrc HEAD current when this port was written. Styles mirror git-lrc's actual
// .comment-container, .badge-info/.badge-warning/.badge-critical, .comment-tool-badge,
// .comment-meta-line, and .comment-body CSS rules (Comment.js/styles.css) 1:1.
import React, { createContext, useCallback, useContext, useEffect, useState } from 'react';
import { DiffReviewComment } from '../../../types/reviews';
import { BlastRadiusHunkReport } from '../../../types/reviews';
import { commentDomId, severityBadgeStyle } from './diffUtils';
import { getCommentRenderLabel } from './reviewPerformance';
import { renderInline } from '../../../lib/markdown';
import VoteButtons from './VoteButtons';
import RiskBadge from './RiskBadge';
import TriageDialog from '../TriageDialog';
import { useSecurityTriage } from '../SecurityTriageContext';

export interface HiddenCommentsContextValue {
  hiddenIds: Set<string>;
  setHidden: (domId: string, hidden: boolean) => void;
}

export const HiddenCommentsContext = createContext<HiddenCommentsContextValue | null>(null);

interface CommentThreadProps {
  reviewId: number;
  filePath: string;
  comments: { comment: DiffReviewComment; idx: number }[];
  hunkBlastDetail?: BlastRadiusHunkReport;
  // The hunk header badge's score (structural blended with findings), as git-lrc's DiffTable.js passes.
  hunkRiskScore?: number;
  codeExcerpt?: string;
  // Opens the same BlastRadiusPanel the hunk header's own RiskBadge opens —
  // git-lrc repeats the hunk's risk pill on every comment's action row "so
  // score and comment are always assessed together" (RiskBadge.js), and both
  // copies drive the one shared panel, not independent ones.
  onOpenBreakdown?: () => void;
  // Time-to-first-comment tracking (ported from git-lrc - see reviewPerformance.ts /
  // DiffViewerPanel.tsx). baselineMs is the review's start time; onCommentRendered fires
  // once per comment id the first time it mounts, recording when it actually appeared.
  baselineMs?: number;
  commentRenderTimes?: Record<string, number>;
  onCommentRendered?: (commentKey: string) => void;
}

/** Distinct standard controls a finding's CWE maps to (deduped by control id). */
function distinctRefs(comment: DiffReviewComment) {
  const seen = new Set<number>();
  return (comment.security_refs || []).filter((r) => (seen.has(r.control_id) ? false : (seen.add(r.control_id), true)));
}

/**
 * Collapsed by default: a single muted "Standards" toggle in the header. The
 * detail (one neutral chip per control + CWE link) only shows on click, so a
 * finding doesn't open with a wall of red tags.
 */
const StandardsToggle: React.FC<{ comment: DiffReviewComment; filePath: string; open: boolean; onToggle: () => void }> = ({ comment, filePath, open, onToggle }) => {
  const triage = useSecurityTriage();
  const count = distinctRefs(comment).length;
  const cwes = comment.cwe || [];
  if (count === 0 && cwes.length === 0) return null;
  const dismissed = cwes.length > 0 && cwes.every((n) => triage?.falsePositives.some((f) => f.file_path === filePath && f.line === comment.line && f.cwe === n));
  const label = dismissed ? 'False positive' : count > 0 ? `${count} security rule${count === 1 ? '' : 's'}` : `Weakness CWE-${cwes[0]}`;
  return (
    <button
      type="button"
      onClick={onToggle}
      aria-expanded={open}
      title="Security rules this finding violates"
      className="inline-flex items-center gap-1 rounded-full border border-slate-700 px-2 py-[2px] text-[11px] font-medium text-slate-400 hover:border-slate-600 hover:text-slate-200"
    >
      <svg width={12} height={12} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth={1.8} strokeLinecap="round" strokeLinejoin="round" aria-hidden="true">
        <path d="M12 3l8 3v6c0 4.5-3.2 8.4-8 9-4.8-.6-8-4.5-8-9V6l8-3z" />
      </svg>
      {label}
      <svg width={10} height={10} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth={2.2} strokeLinecap="round" strokeLinejoin="round" aria-hidden="true" className={open ? 'rotate-180' : ''}>
        <path d="M6 9l6 6 6-6" />
      </svg>
    </button>
  );
};

const StandardsDetail: React.FC<{ comment: DiffReviewComment; filePath: string }> = ({ comment, filePath }) => {
  const triage = useSecurityTriage();
  const [dialog, setDialog] = useState<{ cwe: number; status: 'false_positive' | 'open' } | null>(null);
  const refs = distinctRefs(comment);
  const cwes = comment.cwe || [];
  const link = 'text-slate-200 underline decoration-slate-600 underline-offset-2 hover:text-white hover:decoration-slate-400';
  return (
    <div className="mb-3 overflow-hidden rounded-md border border-slate-700/70 text-[12px]">
      <table className="w-full border-collapse">
        <thead>
          <tr className="bg-slate-800/60 text-left text-[11px] uppercase tracking-[0.04em] text-slate-500">
            <th className="px-3 py-1.5 font-semibold">Standard</th>
            <th className="px-3 py-1.5 font-semibold">Security rule</th>
            <th className="px-3 py-1.5 font-semibold">Mapping</th>
          </tr>
        </thead>
        <tbody className="divide-y divide-slate-800">
          {refs.map((r) => (
            <tr key={r.control_id} className="align-top text-slate-300">
              <td className="whitespace-nowrap px-3 py-1.5">{r.standard_name} <span className="text-slate-500">{r.version}</span></td>
              <td className="px-3 py-1.5">
                <a href={r.source_url} target="_blank" rel="noopener noreferrer" className={link}>
                  <span className="font-medium">{r.control_ref}</span> — {r.title}
                </a>
              </td>
              <td className="whitespace-nowrap px-3 py-1.5 text-slate-400"
                title={r.basis === 'derived' ? 'LiveReview-derived mapping; the publisher provides no CWE crosswalk' : 'Published by the standard’s owner'}>
                {r.basis === 'derived' ? 'Derived' : 'Official'}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
      {cwes.length > 0 && (
        <div className="border-t border-slate-800 bg-slate-800/30 px-3 py-1.5 text-slate-400">
          Weakness:{' '}
          {cwes.map((n, i) => (
            <React.Fragment key={n}>
              {i > 0 && ', '}
              <a href={`https://cwe.mitre.org/data/definitions/${n}.html`} target="_blank" rel="noopener noreferrer" className={link}>CWE-{n}</a>
            </React.Fragment>
          ))}
        </div>
      )}
      {triage && cwes.length > 0 && (
        <div className="space-y-1.5 border-t border-slate-800 px-3 py-2 text-slate-400">
          {cwes.map((n) => {
            const fp = triage.falsePositives.find((f) => f.file_path === filePath && f.line === comment.line && f.cwe === n);
            return fp ? (
              <div key={n}>
                <div className="flex items-start justify-between gap-3">
                  <span className="font-medium text-slate-200">Marked as false positive (CWE-{n})</span>
                  {triage.canTriage && (
                    <button type="button" className={`${link} shrink-0`} onClick={() => setDialog({ cwe: n, status: 'open' })}>
                      Reopen
                    </button>
                  )}
                </div>
                <div>“{fp.reason}”</div>
                <div className="text-[11px] text-slate-500">
                  {fp.marked_by.name ? `${fp.marked_by.name} (${fp.marked_by.email})` : fp.marked_by.email} · {new Date(fp.marked_at).toLocaleString()}
                </div>
              </div>
            ) : (
              <div key={n}>
                <button
                  type="button"
                  disabled={!triage.canTriage}
                  title={triage.canTriage ? undefined : 'Only organization owners can mark a finding as a false positive'}
                  className={`${link} disabled:opacity-50 disabled:cursor-not-allowed`}
                  onClick={() => setDialog({ cwe: n, status: 'false_positive' })}
                >
                  Mark CWE-{n} as false positive
                </button>
                {!triage.canTriage && <span className="ml-2 text-[11px] text-slate-500">Owners only</span>}
              </div>
            );
          })}
        </div>
      )}
      {dialog && triage && (
        <TriageDialog
          finding={{ file_path: filePath, line: comment.line || 0, cwe: dialog.cwe }}
          status={dialog.status}
          onCancel={() => setDialog(null)}
          onSubmit={async (reason) => {
            await triage.onTriage({ file_path: filePath, line: comment.line || 0, cwe: dialog.cwe }, dialog.status, reason);
            setDialog(null);
          }}
        />
      )}
    </div>
  );
};

function buildMetaItems(comment: DiffReviewComment): { label: string; value: string }[] {
  const items: { label: string; value: string }[] = [];
  if (comment.tool_name) {
    items.push({ label: 'Tool', value: comment.tool_name });
    items.push({ label: 'Tool Category', value: comment.tool_category || comment.category || 'SAST Tools' });
  }
  if (comment.confidence) items.push({ label: 'Confidence', value: comment.confidence });
  if (comment.type) items.push({ label: 'Type', value: comment.type });
  if (comment.category || comment.subcategory) {
    items.push({
      label: 'Classification',
      value: `${comment.category || 'Uncategorized'}${comment.subcategory ? ` / ${comment.subcategory}` : ''}`,
    });
  }
  return items;
}

function buildCopyText(filePath: string, comment: DiffReviewComment, codeExcerpt?: string): string {
  let copyText = '';
  if (filePath) {
    copyText += filePath;
    if (comment.line) {
      copyText += ':' + comment.line;
    }
    copyText += '\n\n';
  }
  if (codeExcerpt) {
    copyText += 'Code excerpt:\n' + codeExcerpt + '\n\n';
  }
  copyText += 'Issue:\n' + comment.content;
  return copyText;
}

function severityIndicator(severity?: string): { label: string; dotClass: string; textClass: string } {
  switch ((severity || '').toLowerCase()) {
    case 'critical':
      return { label: 'Critical', dotClass: 'bg-red-400', textClass: 'text-red-300/85' };
    case 'warning':
      return { label: 'Warning', dotClass: 'bg-amber-400', textClass: 'text-amber-300/85' };
    case 'info':
    default:
      return { label: 'Info', dotClass: 'bg-sky-400', textClass: 'text-sky-300/85' };
  }
}

const CommentCard: React.FC<{
  id: string; reviewId: number; filePath: string; comment: DiffReviewComment;
  hunkBlastDetail?: BlastRadiusHunkReport;
  hunkRiskScore?: number;
  codeExcerpt?: string;
  onOpenBreakdown?: () => void;
  renderLabel?: string;
  onRendered?: () => void;
}> = ({ id, reviewId, filePath, comment, hunkBlastDetail, hunkRiskScore, codeExcerpt, onOpenBreakdown, renderLabel, onRendered }) => {
  const hiddenCtx = useContext(HiddenCommentsContext);
  const [localHidden, setLocalHidden] = useState(false);
  const hidden = hiddenCtx ? hiddenCtx.hiddenIds.has(id) : localHidden;
  const setHidden = useCallback(
    (next: boolean) => {
      if (hiddenCtx) hiddenCtx.setHidden(id, next);
      else setLocalHidden(next);
    },
    [hiddenCtx, id]
  );
  const [copyLabel, setCopyLabel] = useState<string | null>(null);
  const [standardsOpen, setStandardsOpen] = useState(false);

  // Mount-only: records the first moment this specific comment actually
  // rendered, for the "Appeared in Xs" meta item below (ported from
  // git-lrc's handleCommentRendered - app.js).
  // eslint-disable-next-line react-hooks/exhaustive-deps
  useEffect(() => { onRendered?.(); }, []);

  const metaItems = buildMetaItems(comment);

  const handleCopy = useCallback(() => {
    navigator.clipboard.writeText(buildCopyText(filePath, comment, codeExcerpt)).then(() => {
      setCopyLabel('Copied!');
      window.setTimeout(() => setCopyLabel(null), 2000);
    });
  }, [filePath, comment, codeExcerpt]);

  if (hidden) {
    return (
      <div className="relative my-2.5 rounded-[6px] border border-dashed border-[rgba(248,113,113,0.4)] bg-[rgba(82,27,27,0.35)] shadow-[inset_0_0_0_1px_rgba(248,113,113,0.08)] p-3.5 flex flex-col gap-1.5 font-sans">
        <div className="absolute right-3 top-3 flex items-center gap-2">
          <button
            type="button"
            onClick={() => setHidden(false)}
            title="Show this comment to the AI Agent"
            className="inline-flex items-center gap-1.5 rounded-[6px] border border-[rgba(110,118,129,0.3)] bg-[rgba(110,118,129,0.14)] px-2.5 py-1 text-[11px] font-semibold text-[#c9d1d9] hover:bg-[rgba(110,118,129,0.22)] hover:border-[rgba(110,118,129,0.44)] hover:text-white transition-colors"
          >
            <svg width={14} height={14} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth={1.8} strokeLinecap="round" strokeLinejoin="round">
              <path d="M1 12s4-7 11-7 11 7 11 7-4 7-11 7S1 12 1 12z" />
              <circle cx="12" cy="12" r="3" />
            </svg>
            Show
          </button>
        </div>
        <span className="font-semibold text-xs text-slate-200">Comment hidden</span>
        <span className="text-xs text-slate-400">{filePath}{comment.line ? `:${comment.line}` : ''}</span>
        <span className="text-[11px] text-slate-400">Hidden comments are excluded from Copy Visible Issues and the Claude Agent.</span>
      </div>
    );
  }

  const sev = severityIndicator(comment.severity);

  return (
    <div
      id={id}
      className="group scroll-mt-24 relative my-2.5 rounded-[10px] border border-slate-700/80 bg-slate-900 p-4 md:px-[18px] md:pt-4 md:pb-3.5 shadow-lg shadow-black/40 font-sans target:border-blue-500 transition-colors"
    >
      {/* Top-right action buttons — muted until card hover */}
      <div className="absolute right-3 top-3 flex items-center gap-1.5 opacity-75 group-hover:opacity-100 focus-within:opacity-100 transition-opacity">
        {hunkBlastDetail && typeof hunkRiskScore === 'number' && (
          <RiskBadge score={hunkRiskScore} detail={hunkBlastDetail} size="large" onOpen={onOpenBreakdown} />
        )}
        <VoteButtons
          reviewId={reviewId}
          sourceType="comment"
          commentContent={comment.content}
          codeExcerpt={codeExcerpt}
          filePath={filePath}
          severity={comment.severity}
        />
        <button
          type="button"
          onClick={() => setHidden(true)}
          title="Hide this comment"
          className="inline-flex h-[30px] w-[30px] items-center justify-center rounded-[6px] border border-[rgba(110,118,129,0.3)] bg-[rgba(110,118,129,0.14)] text-[#c9d1d9] hover:bg-[rgba(110,118,129,0.22)] hover:border-[rgba(110,118,129,0.44)] hover:text-white transition-colors"
        >
          <svg width={14} height={14} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth={1.8} strokeLinecap="round" strokeLinejoin="round">
            <path d="M10.58 10.58a2 2 0 0 0 2.84 2.84" />
            <path d="M9.36 5.37A10.94 10.94 0 0 1 12 5c7 0 10 7 10 7a13.03 13.03 0 0 1-3.08 4.25" />
            <path d="M6.61 6.61C3.61 8.13 2 12 2 12s3 7 10 7a9.76 9.76 0 0 0 4.39-1.02" />
            <line x1="2" y1="2" x2="22" y2="22" />
          </svg>
        </button>
        <button
          type="button"
          onClick={handleCopy}
          title="Copy issue details"
          className={copyLabel === 'Copied!'
            ? 'inline-flex h-[30px] w-[30px] items-center justify-center rounded-[6px] border border-[rgba(34,197,94,0.3)] bg-[rgba(34,197,94,0.15)] text-[#bbf7d0]'
            : 'inline-flex h-[30px] w-[30px] items-center justify-center rounded-[6px] border border-[rgba(56,139,253,0.28)] bg-[rgba(56,139,253,0.12)] text-[#9ecbff] hover:bg-[rgba(56,139,253,0.2)] hover:border-[rgba(56,139,253,0.42)] transition-colors'}
        >
          {copyLabel === 'Copied!' ? (
            <svg width={14} height={14} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth={2} strokeLinecap="round" strokeLinejoin="round">
              <path d="M5 13l4 4L19 7" />
            </svg>
          ) : (
            <svg width={14} height={14} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth={1.8} strokeLinecap="round" strokeLinejoin="round">
              <path d="M8 16H6a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2h8a2 2 0 0 1 2 2v2" />
              <path d="M10 10h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2h-8a2 2 0 0 1-2-2v-8a2 2 0 0 1 2-2z" />
            </svg>
          )}
        </button>
      </div>

      {/* Primary content first — pr-28 reserves space for top-right action buttons */}
      <div className="whitespace-pre-wrap pr-28 text-[15px] font-normal leading-[1.7] text-slate-100 font-sans">
        {renderInline(comment.content || '', `comment-text-${id}`)}
      </div>

      {/* Quiet single-row footer: severity dot, location, tool, and metadata */}
      <div className="mt-3 pt-2.5 border-t border-slate-800/80 flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-slate-400">
        <span className={`inline-flex items-center gap-1.5 font-medium ${sev.textClass}`}>
          <span className={`h-1.5 w-1.5 rounded-full ${sev.dotClass}`} aria-hidden="true" />
          {sev.label}
        </span>
        <span className="select-none text-slate-600" aria-hidden="true">·</span>
        <span className="tabular-nums text-slate-400">
          {filePath}:{comment.line}
        </span>
        {metaItems.map((item) => (
          <React.Fragment key={item.label}>
            <span className="select-none text-slate-600" aria-hidden="true">·</span>
            <span className="inline-flex items-center gap-1">
              <span className="text-slate-500">{item.label}</span>
              <span className="text-slate-300">{item.value}</span>
            </span>
          </React.Fragment>
        ))}
        {renderLabel && (
          <>
            <span className="select-none text-slate-600" aria-hidden="true">·</span>
            <span className="text-slate-500">{renderLabel}</span>
          </>
        )}
        <StandardsToggle comment={comment} filePath={filePath} open={standardsOpen} onToggle={() => setStandardsOpen((v) => !v)} />
      </div>

      {standardsOpen && (
        <div className="mt-3">
          <StandardsDetail comment={comment} filePath={filePath} />
        </div>
      )}
    </div>
  );
};

const CommentThread: React.FC<CommentThreadProps> = ({ reviewId, filePath, comments, hunkBlastDetail, hunkRiskScore, codeExcerpt, onOpenBreakdown, baselineMs, commentRenderTimes, onCommentRendered }) => {
  if (!comments.length) return null;
  return (
    <div className="space-y-3 px-3 py-3">
      {comments.map(({ comment, idx }) => {
        const domId = commentDomId(filePath, comment, idx);
        return (
          <CommentCard
            key={idx}
            id={domId}
            reviewId={reviewId}
            filePath={filePath}
            comment={comment}
            hunkBlastDetail={hunkBlastDetail}
            hunkRiskScore={hunkRiskScore}
            codeExcerpt={codeExcerpt}
            onOpenBreakdown={onOpenBreakdown}
            renderLabel={getCommentRenderLabel(baselineMs, commentRenderTimes?.[domId])}
            onRendered={onCommentRendered ? () => onCommentRendered(domId) : undefined}
          />
        );
      })}
    </div>
  );
};

export default CommentThread;
