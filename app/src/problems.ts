/** What the collector says is wrong, and what was, put into words. */
import type { EventType } from '@thrum/engine';

export interface Problem {
  type: string;
  namespace?: string;
  name?: string;
  detail?: string;
  /** Missing when nobody knows when it began. */
  since?: string;
}

export interface PastProblem extends Problem {
  firstSeen: string;
  /** Missing while it is still happening. */
  end?: string;
  lowestHealth: number;
}

export interface PastEvent {
  type: EventType;
  namespace?: string;
  name: string;
  /** When it last happened. */
  time: string;
  firstTime: string;
  count: number;
}

/** The answer of the collector's /v1/history endpoint. */
export interface HistoryLog {
  start: string;
  problems: PastProblem[];
  events: PastEvent[];
}

/** One line of the list: what it is, which one, why, and when. */
export interface Row {
  what: string;
  which: string;
  detail: string;
  when: string;
}

const TYPES: Record<string, string> = {
  apiUnreachable: 'API server unreachable',
  apiSlow: 'API server slow',
  nodeNotReady: 'Node not ready',
  nodePressure: 'Node under pressure',
  deploymentUnavailable: 'Deployment unavailable',
  podCrashLooping: 'Pod crash looping',
  podFailing: 'Pod failing',
  podPending: 'Pod stuck pending',
};

const fullName = (o: { namespace?: string; name?: string }) => [o.namespace, o.name].filter(Boolean).join('/');

export function duration(ms: number): string {
  const min = Math.floor(ms / 60_000);
  if (min < 1) return 'under a minute';
  if (min < 60) return `${min} min`;
  const h = Math.floor(min / 60);
  if (h < 24) return min % 60 ? `${h} h ${min % 60} min` : `${h} h`;
  const d = Math.floor(h / 24);
  return d === 1 ? '1 day' : `${d} days`;
}

/** A time of day, with the date in front if it was not today. */
export function clock(iso: string, now: Date): string {
  const t = new Date(iso);
  const time = t.toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' });
  if (t.toDateString() === now.toDateString()) return time;
  return `${t.toLocaleDateString([], { month: 'short', day: 'numeric' })}, ${time}`;
}

export function currentRows(problems: Problem[], now: Date): Row[] {
  return problems.map((p) => ({
    what: TYPES[p.type] ?? p.type,
    which: fullName(p),
    detail: p.detail ?? '',
    when: p.since
      ? `for ${duration(now.getTime() - Date.parse(p.since))}`
      : 'since before Thrum connected',
  }));
}

/** Problems that ended and events that happened, the latest first. */
export function pastRows(log: HistoryLog, eventLabels: Record<EventType, string>, now: Date): Row[] {
  const rows: { at: number; row: Row }[] = [];
  for (const p of log.problems) {
    if (!p.end) continue; // still listed as a current problem
    const from = p.since ? clock(p.since, now) : `before ${clock(p.firstSeen, now)}`;
    const to = clock(p.end, now);
    rows.push({
      at: Date.parse(p.end),
      row: {
        what: TYPES[p.type] ?? p.type,
        which: fullName(p),
        detail: [p.detail, `Cluster health fell to ${Math.round(p.lowestHealth)}.`].filter(Boolean).join(' '),
        when: from === to ? to : `${from} to ${to}`,
      },
    });
  }
  for (const e of log.events) {
    rows.push({
      at: Date.parse(e.time),
      row: {
        what: eventLabels[e.type] ?? e.type,
        which: fullName(e),
        detail: e.count > 1 ? `${e.count} times since ${clock(e.firstTime, now)}.` : '',
        when: clock(e.time, now),
      },
    });
  }
  return rows.sort((a, b) => b.at - a.at).map((r) => r.row);
}
