import { describe, expect, it } from 'vitest';
import { clock, currentRows, duration, pastRows, type HistoryLog } from '../src/problems';

const now = new Date(2026, 0, 2, 15, 0);
const at = (h: number, m: number, day = 2) => new Date(2026, 0, day, h, m).toISOString();
const labels = {
  podRestart: 'Pod restart',
  deployment: 'Deployment',
  scaleUp: 'Scale up',
  scaleDown: 'Scale down',
  nodeFailure: 'Node failure',
  deploymentFailed: 'Deployment failed',
};

describe('duration', () => {
  it('reads naturally at any length', () => {
    const min = 60_000;
    expect([0, 12 * min, 60 * min, 125 * min, 24 * 60 * min, 72 * 60 * min].map(duration)).toEqual([
      'under a minute',
      '12 min',
      '1 h',
      '2 h 5 min',
      '1 day',
      '3 days',
    ]);
  });
});

describe('currentRows', () => {
  it('names the problem and says how long it has lasted', () => {
    const rows = currentRows(
      [
        { type: 'nodeNotReady', name: 'node-c', since: at(14, 48) },
        { type: 'podCrashLooping', namespace: 'shop', name: 'api-0', detail: 'Why.' },
        { type: 'somethingNew', name: 'x' },
      ],
      now,
    );
    expect(rows[0]).toEqual({ what: 'Node not ready', which: 'node-c', detail: '', when: 'for 12 min' });
    expect(rows[1]).toMatchObject({ which: 'shop/api-0', detail: 'Why.', when: 'since before Thrum connected' });
    expect(rows[2]!.what).toBe('somethingNew');
  });
});

describe('pastRows', () => {
  const base = { type: 'podPending', namespace: 'shop', firstSeen: at(13, 0), lowestHealth: 81.6 };
  const log: HistoryLog = {
    start: at(12, 0),
    problems: [
      { ...base, name: 'ongoing', since: at(13, 0) },
      { ...base, name: 'ended', since: at(13, 0), end: at(13, 20), detail: 'No room.' },
      { ...base, name: 'unknown', end: at(13, 30) },
    ],
    events: [
      { type: 'podRestart', namespace: 'shop', name: 'api-0', time: at(13, 25), firstTime: at(13, 5), count: 4 },
      { type: 'scaleUp', namespace: 'shop', name: 'web', time: at(23, 0, 1), firstTime: at(23, 0, 1), count: 1 },
    ],
  };

  it('merges ended problems and events, the latest first', () => {
    const rows = pastRows(log, labels, now);
    expect(rows.map((r) => r.which)).toEqual(['shop/unknown', 'shop/api-0', 'shop/ended', 'shop/web']);
    expect(rows[0]!.when).toBe(`before ${clock(at(13, 0), now)} to ${clock(at(13, 30), now)}`);
    expect(rows[1]!.detail).toBe(`4 times since ${clock(at(13, 5), now)}.`);
    expect(rows[2]!.detail).toBe('No room. Cluster health fell to 82.');
    expect(rows[3]!.when).toContain('Jan');
  });
});
