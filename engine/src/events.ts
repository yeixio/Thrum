import { EVENT_TYPES, type EventType } from './types';

export interface EventNote {
  /** Frequency as a ratio of the root. */
  ratio: number;
  /** Optional ratio to glide to over the note's length. */
  glideTo?: number;
  /** Start offset in seconds. */
  at: number;
  dur: number;
  peak: number;
  wave?: OscillatorType;
}

/**
 * Event signatures, written as ratios of the soundscape's root pitch so
 * they always sit in tune with the bed. Benign events use consonant
 * intervals. Failures use a minor second or a tritone.
 */
export const EVENT_SIGNATURES: Record<EventType, EventNote[]> = {
  podRestart: [{ ratio: 4, glideTo: 3, at: 0, dur: 0.28, peak: 0.1 }],
  deployment: [
    { ratio: 3, at: 0, dur: 0.5, peak: 0.09 },
    { ratio: 4, at: 0.14, dur: 0.7, peak: 0.09 },
  ],
  scaleUp: [
    { ratio: 2, at: 0, dur: 0.3, peak: 0.07 },
    { ratio: 2.5, at: 0.09, dur: 0.3, peak: 0.07 },
    { ratio: 3, at: 0.18, dur: 0.5, peak: 0.07 },
  ],
  scaleDown: [
    { ratio: 3, at: 0, dur: 0.3, peak: 0.07 },
    { ratio: 2.5, at: 0.09, dur: 0.3, peak: 0.07 },
    { ratio: 2, at: 0.18, dur: 0.5, peak: 0.07 },
  ],
  nodeFailure: [
    { ratio: 0.5, glideTo: 0.375, at: 0, dur: 1.6, peak: 0.3 },
    { ratio: 2, at: 0.05, dur: 1.2, peak: 0.05 },
    { ratio: (2 * 16) / 15, at: 0.05, dur: 1.2, peak: 0.05 },
  ],
  deploymentFailed: [
    { ratio: 3, at: 0, dur: 0.45, peak: 0.09 },
    { ratio: (3 * 32) / 45, at: 0.2, dur: 0.9, peak: 0.09, wave: 'triangle' },
  ],
};

export type EventSignatures = Partial<Record<EventType, EventNote[]>>;

const WAVES: OscillatorType[] = ['sine', 'triangle', 'square', 'sawtooth'];
const MAX_NOTES = 8;

/**
 * Turns anything into valid event signatures. Unknown events and bad
 * notes are dropped. Notes are held to ranges that keep a signature a
 * short, quiet gesture: at most 8 notes, 4 seconds long, and no louder
 * than the loudest built-in signature.
 */
export function sanitizeSignatures(input: unknown): EventSignatures {
  const out: EventSignatures = {};
  if (typeof input !== 'object' || input === null) return out;
  const fin = (v: unknown): v is number => typeof v === 'number' && Number.isFinite(v);
  const hold = (v: number, lo: number, hi: number) => Math.min(hi, Math.max(lo, v));
  for (const type of EVENT_TYPES) {
    const raw = (input as Record<string, unknown>)[type];
    if (!Array.isArray(raw)) continue;
    const notes: EventNote[] = [];
    for (const r of raw.slice(0, MAX_NOTES)) {
      if (typeof r !== 'object' || r === null) continue;
      const n = r as Record<string, unknown>;
      if (!fin(n.ratio) || n.ratio <= 0) continue;
      const note: EventNote = {
        ratio: hold(n.ratio, 0.25, 16),
        at: fin(n.at) ? hold(n.at, 0, 2) : 0,
        dur: fin(n.dur) ? hold(n.dur, 0.05, 2) : 0.4,
        peak: fin(n.peak) ? hold(n.peak, 0, 0.3) : 0.08,
      };
      if (fin(n.glideTo) && n.glideTo > 0) note.glideTo = hold(n.glideTo, 0.25, 16);
      if (typeof n.wave === 'string' && WAVES.includes(n.wave as OscillatorType)) note.wave = n.wave as OscillatorType;
      notes.push(note);
    }
    if (notes.length) out[type] = notes;
  }
  return out;
}

/** Schedules one event signature. Every note has a soft attack and a tail. */
export function playEvent(
  ctx: BaseAudioContext,
  dest: AudioNode,
  type: EventType,
  rootHz: number,
  when = ctx.currentTime,
  signatures: EventSignatures = EVENT_SIGNATURES,
): void {
  for (const n of signatures[type] ?? EVENT_SIGNATURES[type]) {
    const t0 = when + n.at;
    const osc = ctx.createOscillator();
    osc.type = n.wave ?? 'sine';
    osc.frequency.setValueAtTime(rootHz * n.ratio, t0);
    if (n.glideTo) osc.frequency.exponentialRampToValueAtTime(rootHz * n.glideTo, t0 + n.dur);
    const g = ctx.createGain();
    g.gain.setValueAtTime(0, t0);
    g.gain.linearRampToValueAtTime(n.peak, t0 + 0.02);
    g.gain.exponentialRampToValueAtTime(0.0001, t0 + n.dur);
    osc.connect(g).connect(dest);
    osc.start(t0);
    osc.stop(t0 + n.dur + 0.05);
  }
}
