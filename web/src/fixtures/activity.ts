import type { ActivityEvent, ActivityResponse } from '../types';

const HOUR_MS = 3_600_000;
const DAY_MS = 24 * HOUR_MS;

// Each event as days back from now's local midnight and the local hour and minute it happened at.
const EVENTS: (Omit<ActivityEvent, 'at'> & { daysAgo: number; hour: number; minute: number })[] = [
  { daysAgo: 0, hour: 0, minute: 40, kind: 'moved', workItem: 'w-13', factory: 'full', repo: 'acme/layout-studio', issueNumber: 142, title: 'Snap guides between frames', text: 'moved from triage to build' },
  { daysAgo: 0, hour: 0, minute: 10, kind: 'need', workItem: 'w-15', factory: 'full', repo: 'acme/billing', issueNumber: 66, title: 'Send invoices to a billing contact', text: 'asks you a question at build' },
  { daysAgo: 1, hour: 17, minute: 5, kind: 'fail', workItem: 'w-11', factory: 'full', repo: 'acme/billing', issueNumber: 57, title: 'Prorate seat changes mid-cycle', text: 'failed at build: claude exited 1' },
  { daysAgo: 1, hour: 11, minute: 30, kind: 'merged', workItem: 'w-12', factory: 'minimal', repo: 'acme/layout-studio', issueNumber: 138, title: 'Document the new grid settings', text: 'was merged (PR #212)' },
  { daysAgo: 3, hour: 15, minute: 20, kind: 'moved', workItem: 'w-12', factory: 'minimal', repo: 'acme/layout-studio', issueNumber: 138, title: 'Document the new grid settings', text: 'moved from answer to docs' },
  { daysAgo: 3, hour: 9, minute: 45, kind: 'moved', workItem: 'w-1', factory: 'full', repo: 'acme/layout-studio', issueNumber: 48, title: 'Warn before deleting a project', text: 'moved from review to build' },
  { daysAgo: 5, hour: 14, minute: 0, kind: 'fail', workItem: 'w-6', factory: 'minimal', repo: 'acme/billing', issueNumber: 61, title: 'Move invoice rendering to the new template engine', text: 'failed at answer: time limit reached' },
];

/** The sample events across both factories and several days, the newest just after now's local midnight. */
export function sampleActivity(now: number): ActivityResponse {
  const today = new Date(now);
  const midnight = new Date(today.getFullYear(), today.getMonth(), today.getDate()).getTime();
  const events = EVENTS.map(({ daysAgo, hour, minute, ...event }) => {
    const day = new Date(midnight - daysAgo * DAY_MS + 12 * HOUR_MS);
    const at = new Date(day.getFullYear(), day.getMonth(), day.getDate(), hour, minute).getTime();
    return { ...event, at: new Date(Math.min(at, now)).toISOString() };
  });
  return { events, more: false };
}
