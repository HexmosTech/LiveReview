import React, { useEffect, useMemo, useRef, useState } from 'react';
import { Link, useNavigate } from 'react-router-dom';
import classNames from 'classnames';
import Fuse, { IFuseOptions } from 'fuse.js';
import { Icons } from '../UIPrimitives';
import { flattenMegaMenuSections, MegaMenuGroupNode, MegaMenuLinkNode, MegaMenuNode, MegaMenuSearchEntry, MegaMenuSection } from './megaMenuData';
import { shortcutKeyLabel } from '../../utils/platform';
import { isCloudMode } from '../../utils/deploymentMode';
import { prefetchRoute } from '../../utils/routePrefetch';
import { triggerNavigationProgress } from '../NavigationProgressBar';


// Must match the literal `grid-cols-2` class on the search results <ul> below - arrow-key
// navigation treats the result list as a 2D grid in row-major order, so it needs to know the
// column count to turn Up/Down/Left/Right into the right index step.
const SEARCH_RESULT_COLS = 2;

// Real fuzzy matching (Bitap/approximate string search) instead of hand-rolled substring +
// in-order-subsequence scoring - the old scheme couldn't tolerate a transposed or swapped
// letter (e.g. "sentyr" for "sentry"), since a subsequence check requires the query's
// characters to still appear in the same relative order. Name match weighted well above
// breadcrumb match so "sentry" ranks the Sentry entries over some unrelated item that merely
// has "Sentry" in its breadcrumb path.
const FUSE_OPTIONS: IFuseOptions<MegaMenuSearchEntry> = {
    keys: [
        { name: 'name', weight: 0.7 },
        { name: 'breadcrumb', weight: 0.3 },
    ],
    threshold: 0.4,
    ignoreLocation: true,
    minMatchCharLength: 1,
};

type NavMegaMenuProps = {
    isOpen: boolean;
    onClose: () => void;
    sections: MegaMenuSection[];
    highlightKey?: string | null;
    searchFocusToken?: number;
};

// Any non-plain-left click (ctrl/cmd-click, middle-click, etc.) must keep the
// browser's own behavior — it opens a real <a href>, so right-click → "Open in
// new tab" and ctrl-click both work. Only a plain left click closes the menu
// and starts the in-app navigation progress bar.
const isModifiedNavigation = (event: React.MouseEvent): boolean =>
    event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey;

// Every row in the menu must be a real link, including group headers that are
// primarily hover-to-expand. When a group has no landing page of its own, its
// first navigable descendant is the sensible target for "Open in new tab" and
// for a plain click, instead of leaving the row as a non-link <div>.
const firstNavigablePath = (node: MegaMenuNode): string | undefined => {
    if (node.kind === 'link') return node.path;
    if (node.path) return node.path;
    for (const child of node.children) {
        const path = firstNavigablePath(child);
        if (path) return path;
    }
    return undefined;
};

const EnterpriseBadge: React.FC = () => (
    <span className="shrink-0 rounded border border-amber-700/50 bg-amber-900/30 px-1 py-0.5 text-[9px] font-semibold uppercase tracking-wide text-amber-400">
        Enterprise
    </span>
);

const LinkRow: React.FC<{ node: MegaMenuLinkNode; onLinkClick: (event: React.MouseEvent) => void }> = ({ node, onLinkClick }) => (
    <li>
        <Link
            to={node.path}
            onClick={onLinkClick}
            onMouseEnter={() => prefetchRoute(node.path)}
            onFocus={() => prefetchRoute(node.path)}
            className="flex w-full items-center gap-2 whitespace-nowrap rounded-lg px-2 py-1.5 text-left text-xs text-slate-300 transition-colors hover:bg-slate-700/60 hover:text-white"
        >
            <span className="shrink-0 text-slate-400">{node.icon}</span>
            <span className="truncate">{node.name}</span>
            {node.isEnterprise && isCloudMode() && <EnterpriseBadge />}
        </Link>
    </li>
);

// Renders one group row, expanding only its own children on hover. `id` is the group's full
// path from the column root (e.g. "AI Providers>Leader Model>Connect AI") so groups sharing a
// name at different depths never collide in the shared `openGroups` set. Recurses for group
// children, so nesting depth is unlimited and every level is hover-to-expand — never open by
// default — matching the behavior of the top-level groups.
type GroupRowProps = {
    node: MegaMenuGroupNode;
    onLinkClick: (event: React.MouseEvent) => void;
    id: string;
    openGroups: Set<string>;
    openGroup: (id: string) => void;
    forceExpandAll?: boolean;
};

const GroupRow: React.FC<GroupRowProps> = ({ node, onLinkClick, id, openGroups, openGroup, forceExpandAll }) => {
    const isOpen = forceExpandAll || openGroups.has(id);
    const targetPath = node.path || firstNavigablePath(node);
    const rowClass = classNames(
        'flex items-center gap-1 whitespace-nowrap rounded-lg px-2 py-1.5 text-left text-xs font-medium transition-colors',
        targetPath ? 'cursor-pointer' : 'cursor-default',
        isOpen ? 'bg-slate-700/60 text-white' : 'text-slate-300 hover:bg-slate-700/60 hover:text-white'
    );
    const content = (
        <>
            <span className="flex min-w-0 items-center gap-2">
                {node.icon && <span className="shrink-0 text-slate-400">{node.icon}</span>}
                <span className="truncate">{node.name}</span>
            </span>
            <span className={classNames('shrink-0 transition-transform', isOpen && 'rotate-90')}>
                <Icons.ChevronRight />
            </span>
        </>
    );
    return (
        <li>
            {targetPath ? (
                <Link
                    to={targetPath}
                    onMouseEnter={() => openGroup(id)}
                    onClick={onLinkClick}
                    className={rowClass}
                >
                    {content}
                </Link>
            ) : (
                <div onMouseEnter={() => openGroup(id)} className={rowClass}>
                    {content}
                </div>
            )}
            {isOpen && (
                <ul className="ml-2 mt-0.5 space-y-0.5 border-l border-slate-700/60 pl-2">
                    {node.children.map((child) => (
                        child.kind === 'link'
                            ? <LinkRow key={`${child.path}:${child.name}`} node={child} onLinkClick={onLinkClick} />
                            : (
                                <GroupRow
                                    key={child.name}
                                    node={child}
                                    onLinkClick={onLinkClick}
                                    id={`${id}>${child.name}`}
                                    openGroups={openGroups}
                                    openGroup={openGroup}
                                    forceExpandAll={forceExpandAll}
                                />
                            )
                    ))}
                </ul>
            )}
        </li>
    );
};

// Renders one top-level nav category. Which of its groups (at any depth) is expanded is tracked
// here, at the column level, and only collapses when the mouse leaves the WHOLE column (not a
// single row) — otherwise moving from an open group down to a sibling link collapses the group
// mid-transit and the target jumps out from under the cursor.
const SectionColumn: React.FC<{ section: MegaMenuSection; onLinkClick: (event: React.MouseEvent) => void; isHighlighted?: boolean; forceExpandAll?: boolean }> = ({ section, onLinkClick, isHighlighted, forceExpandAll }) => {
    // Groups a user has hovered stay expanded — switching to a sibling group must never collapse
    // another one, since collapsing shifts content under the cursor and closes everything.
    const [openGroups, setOpenGroups] = useState<Set<string>>(new Set());
    const closeTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
    const openTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);

    const cancelClose = () => {
        if (closeTimerRef.current) {
            clearTimeout(closeTimerRef.current);
            closeTimerRef.current = null;
        }
    };

    const cancelPendingOpen = () => {
        if (openTimerRef.current) {
            clearTimeout(openTimerRef.current);
            openTimerRef.current = null;
        }
    };

    const scheduleClose = () => {
        cancelClose();
        cancelPendingOpen();
        closeTimerRef.current = setTimeout(() => setOpenGroups(new Set()), 300);
    };

    // Expanding only commits after the cursor has rested on a group for a beat — passing over
    // groups 1-4 on the way to group 5 shouldn't pop each one open along the way.
    const openGroup = (id: string) => {
        cancelClose();
        cancelPendingOpen();
        openTimerRef.current = setTimeout(() => {
            openTimerRef.current = null;
            setOpenGroups((prev) => (prev.has(id) ? prev : new Set(prev).add(id)));
        }, 500);
    };

    return (
        <div
            className={classNames(
                'min-w-[150px] flex-1 rounded-lg p-2 -m-2 transition-colors',
                isHighlighted && 'bg-slate-800/60'
            )}
            onMouseEnter={cancelClose}
            onMouseLeave={scheduleClose}
        >
            {section.items && section.items.length > 0 && (
                <>
                    <Link
                        to={section.path}
                        onClick={onLinkClick}
                        onMouseEnter={() => prefetchRoute(section.path)}
                        className="flex w-full items-center gap-2 px-2 pb-1 text-sm font-semibold text-white hover:text-blue-400 transition-colors"
                    >
                        <span className="text-blue-400">{section.icon}</span>
                        {section.name}
                    </Link>
                    <ul className="space-y-0.5">
                        {section.items.map((node: MegaMenuNode) => (
                            node.kind === 'link'
                                ? <LinkRow key={`${node.path}:${node.name}`} node={node} onLinkClick={onLinkClick} />
                                : (
                                    <GroupRow
                                        key={node.name}
                                        node={node}
                                        onLinkClick={onLinkClick}
                                        id={node.name}
                                        openGroups={openGroups}
                                        openGroup={openGroup}
                                        forceExpandAll={forceExpandAll}
                                    />
                                )
                        ))}
                    </ul>
                </>
            )}
        </div>
    );
};

const SearchResultRow: React.FC<{
    entry: MegaMenuSearchEntry;
    isSelected: boolean;
    onLinkClick: (event: React.MouseEvent) => void;
    onMouseEnter: () => void;
}> = ({ entry, isSelected, onLinkClick, onMouseEnter }) => (
    <li>
        <Link
            to={entry.path}
            onClick={onLinkClick}
            onMouseEnter={() => { prefetchRoute(entry.path); onMouseEnter(); }}
            onFocus={() => prefetchRoute(entry.path)}
            className={classNames(
                'flex w-full items-center gap-3 whitespace-nowrap rounded-lg px-3 py-2 text-left transition-colors hover:bg-slate-700/60',
                isSelected && 'bg-slate-800/60 ring-1 ring-inset ring-blue-500/60'
            )}
        >
            <span className="shrink-0 text-slate-400">{entry.icon}</span>
            <span className="min-w-0">
                <span className="flex items-center gap-2">
                    <span className="block truncate text-sm text-white">{entry.name}</span>
                    {entry.isEnterprise && isCloudMode() && <EnterpriseBadge />}
                </span>
                <span className="block truncate text-[11px] text-slate-400">{entry.breadcrumb}</span>
            </span>
        </Link>
    </li>
);

export const NavMegaMenu: React.FC<NavMegaMenuProps> = ({ isOpen, onClose, sections, highlightKey, searchFocusToken }) => {
    const navigate = useNavigate();
    const [query, setQuery] = useState('');
    const [isAllExpanded, setIsAllExpanded] = useState(false);
    const [selectedIndex, setSelectedIndex] = useState(0);
    const inputRef = useRef<HTMLInputElement>(null);

    const searchEntries = useMemo(() => flattenMegaMenuSections(sections), [sections]);
    const fuse = useMemo(() => new Fuse(searchEntries, FUSE_OPTIONS), [searchEntries]);

    const results = useMemo(() => {
        const trimmed = query.trim();
        if (!trimmed) return [];
        return fuse.search(trimmed, { limit: 8 }).map((r) => r.item);
    }, [fuse, query]);

    // The result set changes on every keystroke - always land back on the top match rather than
    // keeping a stale index that might now point past the end (or at an unrelated row).
    useEffect(() => {
        setSelectedIndex(0);
    }, [results]);

    useEffect(() => {
        if (!isOpen) {
            setQuery('');
            setIsAllExpanded(false);
        }
    }, [isOpen]);

    useEffect(() => {
        if (searchFocusToken) inputRef.current?.focus();
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [searchFocusToken]);

    useEffect(() => {
        if (!isOpen) return;
        const handleKeyDown = (event: KeyboardEvent) => {
            if (event.key === 'Escape') onClose();
        };
        document.addEventListener('keydown', handleKeyDown);
        return () => document.removeEventListener('keydown', handleKeyDown);
    }, [isOpen, onClose]);

    if (!isOpen) return null;

    const goTo = (path: string) => {
        triggerNavigationProgress();
        navigate(path);
        onClose();
    };

    // Used by every real <a> in the menu. Plain left click: close + progress,
    // router performs the navigation. Modified/middle click: leave it to the
    // browser (new tab/window) and just dismiss the menu.
    const onLinkClick = (event: React.MouseEvent) => {
        if (isModifiedNavigation(event)) {
            // Don't unmount the anchor before the browser has acted on the
            // modified/middle click; dismiss the menu on the next tick.
            window.setTimeout(onClose, 0);
            return;
        }
        triggerNavigationProgress();
        onClose();
    };

    const handleSearchKeyDown = (event: React.KeyboardEvent<HTMLInputElement>) => {
        if (results.length === 0) return;
        switch (event.key) {
            case 'ArrowDown':
                // Results render in a 2-col grid (`grid-cols-2` below) in row-major order, so
                // moving down a row means stepping by SEARCH_RESULT_COLS, not by 1.
                event.preventDefault();
                setSelectedIndex((i) => (i + SEARCH_RESULT_COLS < results.length ? i + SEARCH_RESULT_COLS : i));
                break;
            case 'ArrowUp':
                event.preventDefault();
                setSelectedIndex((i) => (i - SEARCH_RESULT_COLS >= 0 ? i - SEARCH_RESULT_COLS : i));
                break;
            case 'ArrowRight':
                event.preventDefault();
                setSelectedIndex((i) => (i % SEARCH_RESULT_COLS < SEARCH_RESULT_COLS - 1 && i + 1 < results.length ? i + 1 : i));
                break;
            case 'ArrowLeft':
                event.preventDefault();
                setSelectedIndex((i) => (i % SEARCH_RESULT_COLS > 0 ? i - 1 : i));
                break;
            case 'Enter':
                goTo(results[selectedIndex]?.path ?? results[0].path);
                break;
        }
    };

    return (
        <div
            className="absolute left-0 right-0 top-full z-[100] max-h-[70vh] overflow-auto border-b border-slate-700/60 bg-slate-900 opacity-100 shadow-2xl"
            role="region"
            aria-label="All features"
        >
            <div className="container relative mx-auto flex justify-center px-4 pt-5 pb-8">
                <div className="relative mr-8 w-full max-w-xl">
                    <span className="pointer-events-none absolute left-3 top-1/2 -translate-y-1/2 text-slate-400">
                        <Icons.Search />
                    </span>
                    <input
                        ref={inputRef}
                        type="text"
                        value={query}
                        onChange={(event) => setQuery(event.target.value)}
                        onKeyDown={handleSearchKeyDown}
                        onMouseEnter={(event) => event.currentTarget.focus()}
                        placeholder="Search actions..."
                        className="w-full rounded-lg border border-slate-700/60 bg-slate-800/70 py-2 pl-10 pr-16 text-sm text-white placeholder-slate-400 focus:outline-none focus:ring-2 focus:ring-blue-500"
                    />
                    {query ? (
                        <button
                            type="button"
                            onClick={() => { setQuery(''); inputRef.current?.focus(); }}
                            aria-label="Clear search"
                            className="absolute right-3 top-1/2 -translate-y-1/2 flex items-center justify-center rounded-full p-0.5 text-slate-400 transition-colors hover:bg-slate-700/60 hover:text-white"
                        >
                            <Icons.Close />
                        </button>
                    ) : (
                        <span
                            className="pointer-events-none absolute right-3 top-1/2 -translate-y-1/2 font-mono text-[11px] text-slate-500"
                            style={{ letterSpacing: '0.02em' }}
                        >
                            {shortcutKeyLabel()}
                        </span>
                    )}
                </div>
                <button
                    type="button"
                    onClick={() => setIsAllExpanded((value) => !value)}
                    className="absolute right-4 top-1/2 flex -translate-y-1/2 items-center gap-1.5 rounded-lg px-2.5 py-1.5 text-xs font-medium text-slate-400 transition-colors hover:bg-slate-700/60 hover:text-white"
                >
                    <span className={classNames('shrink-0 transition-transform', isAllExpanded && 'rotate-180')}>
                        <Icons.ChevronDown />
                    </span>
                    {isAllExpanded ? 'Minimize' : 'Expand all'}
                </button>
            </div>

            {query.trim() ? (
                <div key="search-results" className="container mx-auto flex justify-center px-4 pb-4">
                    <div className="mr-8 w-full max-w-xl">
                        {results.length === 0 ? (
                            <p className="px-3 py-6 text-center text-sm text-slate-400">No matches for "{query}"</p>
                        ) : (
                            <ul className="grid grid-cols-2 gap-0.5">
                                {results.map((entry, index) => (
                                    <SearchResultRow
                                        key={`${entry.breadcrumb}:${entry.path}:${entry.name}`}
                                        entry={entry}
                                        isSelected={index === selectedIndex}
                                        onLinkClick={onLinkClick}
                                        onMouseEnter={() => setSelectedIndex(index)}
                                    />
                                ))}
                            </ul>
                        )}
                    </div>
                </div>
            ) : (
                <div key="section-columns" className="container mx-auto flex flex-nowrap gap-6 px-4 py-6">
                    {sections
                        .filter((section) => section.items && section.items.length > 0)
                        .map((section) => (
                            <SectionColumn
                                key={section.key}
                                section={section}
                                onLinkClick={onLinkClick}
                                isHighlighted={Boolean(highlightKey) && section.key === highlightKey}
                                forceExpandAll={isAllExpanded}
                            />
                        ))}
                </div>
            )}
        </div>
    );
};

export default NavMegaMenu;
