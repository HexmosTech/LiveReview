import React, { useState, useEffect, useRef } from 'react';
import { Card, Badge, Icons } from '../UIPrimitives';
import ReviewProgressView from './ReviewProgressView';
import ReviewTimeline from './ReviewTimeline';
import { getReviewEvents } from '../../api/reviews';
import { ReviewEvent } from './types';

interface ReviewEventsPageProps {
  reviewId: number;
  initialEvents: ReviewEvent[];
  initialEventCount?: number;
  isLive?: boolean;
  pollingInterval?: number;
  className?: string;
  // The review's real top-level status - passed through to ReviewProgressView
  // so it can resolve stages stuck pending/in-progress once the review is
  // actually done. See ReviewProgressView's reviewStatus prop comment.
  reviewStatus?: string;
  // Bumped by the Findings tab's "Click here to view detail.": show the progress view and highlight the failure.
  focusFailureToken?: number;
  // What to call the review's model when its AI provider was overloaded.
  modelLabel?: string;
  // Opens the AI providers page, to switch to another model.
  onConfigureAI?: () => void;
}

type ViewMode = 'progress' | 'raw';

export default function ReviewEventsPage({ 
  reviewId, 
  initialEvents, 
  initialEventCount,
  isLive = false,
  pollingInterval = 5000,
  className,
  reviewStatus,
  focusFailureToken = 0,
  modelLabel,
  onConfigureAI,
}: ReviewEventsPageProps) {
  const [currentView, setCurrentView] = useState<ViewMode>('progress');
  // The failure is highlighted in the progress view, so switch to it when asked to show the failure.
  useEffect(() => {
    if (focusFailureToken > 0) setCurrentView('progress');
  }, [focusFailureToken]);
  const [events, setEvents] = useState<ReviewEvent[]>(initialEvents);
  // displayCount tracks original historical count from meta.count (restored from compaction marker)
  const [displayCount, setDisplayCount] = useState<number>(initialEventCount ?? initialEvents.length);
  const [lastEventCount, setLastEventCount] = useState(initialEvents.length);

  // Sync events when ReviewDetail loads or updates initialEvents asynchronously after mount.
  useEffect(() => {
    if (initialEvents.length === 0) return;
    setEvents((prev) => (initialEvents.length > prev.length ? initialEvents : prev));
    setLastEventCount((prev) => (initialEvents.length > prev ? initialEvents.length : prev));
    setDisplayCount((prev) => {
      const nextCount = initialEventCount ?? initialEvents.length;
      return nextCount > prev ? nextCount : prev;
    });
  }, [initialEvents, initialEventCount]);

  const isTerminalStatus = reviewStatus === 'completed' || reviewStatus === 'failed';
  const [isPolling, setIsPolling] = useState(!isTerminalStatus);
  const isTerminalRef = useRef(isTerminalStatus);
  isTerminalRef.current = isTerminalStatus;

  useEffect(() => {
    if (isTerminalStatus) {
      setIsPolling(false);
      if (pollingTimeoutRef.current) {
        clearTimeout(pollingTimeoutRef.current);
        pollingTimeoutRef.current = null;
      }
    }
  }, [isTerminalStatus]);
  // "Tail Log" (ported UX from git-lrc's local review UI Toolbar.js): when on,
  // the raw log view becomes a fixed-height scrollable pane that auto-scrolls
  // to the bottom on every new event; when off, it reads like a normal page.
  const [isTailing, setIsTailing] = useState(false);
  const tailContainerRef = useRef<HTMLDivElement>(null);
  const scrollPositionRef = useRef<number>(0);
  const containerRef = useRef<HTMLDivElement>(null);
  const pollingTimeoutRef = useRef<NodeJS.Timeout | null>(null);

  useEffect(() => {
    if (isTailing && currentView === 'raw' && tailContainerRef.current) {
      tailContainerRef.current.scrollTop = tailContainerRef.current.scrollHeight;
    }
  }, [isTailing, currentView, events]);

  // Save scroll position before updates
  const saveScrollPosition = () => {
    if (containerRef.current) {
      scrollPositionRef.current = containerRef.current.scrollTop;
    }
  };

  // Restore scroll position after updates
  const restoreScrollPosition = () => {
    if (containerRef.current && currentView === 'raw') {
      // For raw view, maintain scroll position
      containerRef.current.scrollTop = scrollPositionRef.current;
    }
  };

  // Smooth append for new events (no position disruption)
  const appendNewEvents = (allEvents: ReviewEvent[]) => {
    if (allEvents.length > events.length) {
      const addedEvents = allEvents.slice(events.length);
      
      // Save position before update
      saveScrollPosition();
      
      // Update events
      setEvents(allEvents);
      setLastEventCount(allEvents.length);
      setDisplayCount(allEvents.length);
      
      // Restore position after React update
      setTimeout(restoreScrollPosition, 0);
      
      // Auto-scroll to bottom if user was already at bottom (raw view only)
      if (currentView === 'raw' && containerRef.current) {
        const { scrollTop, scrollHeight, clientHeight } = containerRef.current;
        const isAtBottom = scrollTop + clientHeight >= scrollHeight - 100;
        
        if (isAtBottom) {
          setTimeout(() => {
            if (containerRef.current) {
              containerRef.current.scrollTop = containerRef.current.scrollHeight;
            }
          }, 100);
        }
      }
    }
  };

  // Polling mechanism with smooth updates
  const pollForUpdates = async () => {
    if (!isPolling || isTerminalRef.current) {
      console.log(`[ReviewEventsPage] Polling stopped`);
      return;
    }

    console.log(`[ReviewEventsPage] Polling for events... (next poll in ${pollingInterval}ms)`);
    try {
      // Fetch events from the backend API using existing API function
      // Request up to 1000 events to ensure we get stage completion events
      const data = await getReviewEvents(reviewId, undefined, 1000);
      // Transform backend events to frontend format  
      const backendEvents = data.events || [];
      const allEvents: ReviewEvent[] = backendEvents.map((event: any) => {
        // Generate human-readable message for display (Raw Events tab)
        let message = '';
        const eventData = event.data || {};
        
        switch (event.type) {
          case 'log':
            message = eventData.message || '';
            break;
          case 'batch':
            // Generate message for batch events based on status
            // Note: fileCount is repurposed to carry commentCount when status='completed'
            if (eventData.status === 'processing') {
              const fileCount = eventData.fileCount || 0;
              message = `Batch ${event.batchId || 'unknown'} started: processing ${fileCount} file${fileCount !== 1 ? 's' : ''}`;
            } else if (eventData.status === 'completed') {
              const commentCount = eventData.commentCount ?? eventData.fileCount ?? 0;
              message = `Batch ${event.batchId || 'unknown'} completed: generated ${commentCount} comment${commentCount !== 1 ? 's' : ''}`;
            } else {
              message = `Batch ${event.batchId || 'unknown'}: ${eventData.status || 'unknown status'}`;
            }
            break;
          case 'status':
            message = `Status: ${eventData.status || 'unknown'}`;
            break;
          case 'artifact':
            message = eventData.url ? `Generated: ${eventData.kind || 'artifact'}` : `Artifact: ${eventData.kind || 'unknown'}`;
            break;
          case 'completion':
            const commentCount = eventData.commentCount || 0;
            message = eventData.resultSummary || `Process completed with ${commentCount} comment${commentCount !== 1 ? 's' : ''}`;
            break;
          default:
            message = JSON.stringify(eventData);
        }
        
        return {
          id: event.id.toString(),
          timestamp: event.time,
          eventType: event.type,
          message: message,
          severity: event.level || 'info',
          details: {
            ...eventData,
            batchId: event.batchId  // Top-level batchId from backend
          }
        };
      });
      
      console.log('[ReviewEventsPage] Received events:', {
        totalEvents: allEvents.length,
        sampleEvents: allEvents.slice(0, 10).map(e => ({ 
          message: e.message, 
          eventType: e.eventType,
          severity: e.severity,
          timestamp: e.timestamp 
        })),
        stageCompletionEvents: allEvents.filter(e => 
          e.message.toLowerCase().includes('stage completed successfully')
        ).map(e => e.message)
      });
      
      appendNewEvents(allEvents);
      const metaCount = (data as any)?.meta?.count;
      if (typeof metaCount === 'number') {
        setDisplayCount(metaCount);
      } else {
        setDisplayCount(allEvents.length);
      }
    } catch (error) {
      console.error('Failed to poll for updates:', error);
    }

    // Schedule next poll
    if (isPolling && !isTerminalRef.current) {
      console.log(`[ReviewEventsPage] Scheduling next poll in ${pollingInterval}ms`);
      pollingTimeoutRef.current = setTimeout(pollForUpdates, pollingInterval);
    } else {
      console.log(`[ReviewEventsPage] Not scheduling next poll - polling is disabled`);
    }
  };

  useEffect(() => {
    console.log(`[ReviewEventsPage] Polling effect triggered. isPolling: ${isPolling}, reviewId: ${reviewId}`);
    
    if (isPolling && !isTerminalRef.current) {
      console.log(`[ReviewEventsPage] Starting polling with ${pollingInterval}ms interval`);
      pollForUpdates();
    }

    return () => {
      console.log(`[ReviewEventsPage] Cleaning up polling timeout`);
      if (pollingTimeoutRef.current) {
        clearTimeout(pollingTimeoutRef.current);
        pollingTimeoutRef.current = null;
      }
    };
  }, [isPolling]); // Remove reviewId dependency to prevent restarts

  // Cleanup on unmount
  useEffect(() => {
    return () => {
      if (pollingTimeoutRef.current) {
        clearTimeout(pollingTimeoutRef.current);
      }
    };
  }, []);

  const togglePolling = () => {
    setIsPolling(!isPolling);
  };

  const newEventsCount = events.length - lastEventCount;

  // Copy all logs to clipboard
  const copyLogsToClipboard = async () => {
    try {
      const logsText = events.map((event, index) => {
        const timestamp = new Date(event.timestamp).toISOString();
        const header = `[${index + 1}] ${timestamp} - ${event.eventType.toUpperCase()} - ${event.severity.toUpperCase()}`;
        const message = event.message;
        
        let details = '';
        if (event.details) {
          const detailsObj = { ...event.details };
          if (Object.keys(detailsObj).length > 0) {
            details = '\n  Details: ' + JSON.stringify(detailsObj, null, 2).split('\n').join('\n  ');
          }
        }
        
        return `${header}\n  ${message}${details}`;
      }).join('\n\n');
      
      await navigator.clipboard.writeText(logsText);
      
      // Show a temporary success notification (optional)
      console.log('Logs copied to clipboard');
    } catch (error) {
      console.error('Failed to copy logs:', error);
    }
  };

  return (
    <div className={`space-y-6 ${className}`}>
      {/* Header with tabs and controls */}
      <div className="flex items-center justify-between mb-6">
        <div className="flex space-x-1">
          <button
            onClick={() => setCurrentView('progress')}
            className={`px-4 py-2 rounded-lg font-medium transition-colors ${
              currentView === 'progress'
                ? 'bg-blue-600 text-white'
                : 'bg-slate-700 text-slate-300 hover:bg-slate-600'
            }`}
          >
            <div className="w-4 h-4 inline-block mr-2">
              <Icons.Dashboard />
            </div>
            Progress
          </button>
          <button
            onClick={() => setCurrentView('raw')}
            className={`px-4 py-2 rounded-lg font-medium transition-colors ${
              currentView === 'raw'
                ? 'bg-blue-600 text-white'
                : 'bg-slate-700 text-slate-300 hover:bg-slate-600'
            }`}
          >
            <div className="w-4 h-4 inline-block mr-2">
              <Icons.List />
            </div>
            Raw Events ({displayCount})
          </button>
        </div>

        {/* Single consolidated control */}
        <div className="flex items-center space-x-4">
          {currentView === 'raw' && (
            <button
              onClick={() => setIsTailing((v) => !v)}
              className={`px-3 py-2 rounded-lg text-sm font-medium transition-colors flex items-center gap-2 ${
                isTailing
                  ? 'bg-blue-600 text-white hover:bg-blue-700'
                  : 'bg-slate-700 text-slate-300 hover:bg-slate-600'
              }`}
              title="Pin the log to the bottom and auto-scroll as new events arrive"
            >
              <div className="w-4 h-4 inline-block">
                <Icons.Dashboard />
              </div>
              {isTailing ? 'Tailing…' : 'Tail Log'}
            </button>
          )}
          {currentView === 'raw' && events.length > 0 && (
            <button
              onClick={copyLogsToClipboard}
              className="px-3 py-2 rounded-lg text-sm font-medium bg-slate-700 text-slate-300 hover:bg-slate-600 transition-colors flex items-center gap-2"
              title="Copy all logs to clipboard"
            >
              <svg className="w-4 h-4" fill="none" stroke="currentColor" viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg">
                <path strokeLinecap="round" strokeLinejoin="round" strokeWidth={2} d="M8 16H6a2 2 0 01-2-2V6a2 2 0 012-2h8a2 2 0 012 2v2m-6 12h8a2 2 0 002-2v-8a2 2 0 00-2-2h-8a2 2 0 00-2 2v8a2 2 0 002 2z" />
              </svg>
              Copy Logs
            </button>
          )}
          {newEventsCount > 0 && (
            <span className="text-sm text-blue-400">
              +{newEventsCount} new events
            </span>
          )}
          <span className="text-xs text-slate-400">
            Updates every 30s
          </span>
          <button
            onClick={togglePolling}
            className={`px-3 py-2 rounded-lg text-sm font-medium transition-colors ${
              isPolling
                ? 'bg-green-600 text-white hover:bg-green-700'
                : 'bg-slate-600 text-slate-300 hover:bg-slate-500'
            }`}
          >
            {isPolling ? 'Live Updates On' : 'Live Updates Off'}
          </button>
        </div>
      </div>

      {/* Content area: normally no inner scroll (uses page scroll), except
          the raw view while tailing, which gets a fixed-height scrollable
          pane pinned to the bottom. */}
      <div ref={containerRef}>
        {currentView === 'progress' ? (
          <ReviewProgressView
            reviewId={reviewId}
            events={events}
            isLive={isPolling}
            reviewStatus={reviewStatus}
            focusFailureToken={focusFailureToken}
            modelLabel={modelLabel}
            onConfigureAI={onConfigureAI}
          />
        ) : isTailing ? (
          <div ref={tailContainerRef} className="max-h-[32rem] overflow-y-auto rounded-lg border border-slate-700">
            <ReviewTimeline
              reviewId={reviewId}
              events={events}
              isLive={isPolling}
            />
          </div>
        ) : (
          <ReviewTimeline
            reviewId={reviewId}
            events={events}
            isLive={isPolling}
          />
        )}
      </div>

      {/* Status bar */}
      <div className="flex items-center justify-between text-xs text-slate-500 border-t border-slate-700 pt-3">
        <div className="flex items-center gap-4">
          <span>Review ID: {reviewId}</span>
          <span>View: {currentView === 'progress' ? 'Progress Stages' : 'Raw Event Log'}</span>
        </div>
        
        <div className="flex items-center gap-4">
          {isPolling && (
            <span className="text-green-400">● Auto-updating every {pollingInterval/1000}s</span>
          )}
          <span>Last updated: {new Date().toLocaleTimeString()}</span>
        </div>
      </div>
    </div>
  );
}