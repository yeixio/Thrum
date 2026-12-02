import { SoundscapeEngine, type EngineOptions } from './engine';
import type { Profile, ProfileName } from './profiles';
import { clamp } from './types';

/**
 * A sound identity: what makes one cluster recognizable among several.
 * The root pitch sets where its tonal layer sits, the profile sets the
 * character of its noise.
 */
export interface Identity {
  rootHz: number;
  profile: ProfileName | Profile;
}

// Roots form a major chord over G2 (root, fifth, third, octave, and so
// on), so that several healthy clusters sound consonant together and a
// troubled one stands out against the others.
const ROOT_RATIOS = [1, 3 / 2, 5 / 4, 2, 3, 5 / 2];
const BASE_ROOT_HZ = 98;
const IDENTITY_PROFILES: ProfileName[] = ['brown', 'pink', 'ocean', 'wind', 'white', 'rain'];

/** The default identity for the nth cluster. */
export function identityFor(index: number): Identity {
  const i = ((index % ROOT_RATIOS.length) + ROOT_RATIOS.length) % ROOT_RATIOS.length;
  return { rootHz: BASE_ROOT_HZ * ROOT_RATIOS[i]!, profile: IDENTITY_PROFILES[i]! };
}

interface Channel {
  engine: SoundscapeEngine;
  level: number;
  muted: boolean;
}

/**
 * Plays several soundscapes at once on one audio context: one engine per
 * cluster, each with its own identity, level and mute, plus a solo to
 * listen to one of them alone.
 */
export class SoundscapeMixer {
  readonly context: AudioContext;
  private readonly channels = new Map<string, Channel>();
  private masterVolume: number;
  private solo: string | null = null;
  private running = false;
  private suspendTimer: ReturnType<typeof setTimeout> | null = null;

  constructor(opts: { context?: AudioContext; volume?: number } = {}) {
    this.context = opts.context ?? new AudioContext({ latencyHint: 'playback' });
    this.masterVolume = clamp(opts.volume ?? 0.5, 0, 1);
  }

  /** Adds a soundscape. It starts playing at once if the mixer is running. */
  async add(id: string, opts: Omit<EngineOptions, 'context' | 'volume'> = {}): Promise<SoundscapeEngine> {
    if (this.channels.has(id)) throw new Error(`a soundscape named "${id}" already exists`);
    const engine = await SoundscapeEngine.create({ ...opts, context: this.context, volume: 0 });
    this.channels.set(id, { engine, level: 1, muted: false });
    this.applyVolumes();
    if (this.running) await engine.start();
    return engine;
  }

  async remove(id: string): Promise<void> {
    const ch = this.channels.get(id);
    if (!ch) return;
    this.channels.delete(id);
    if (this.solo === id) this.solo = null;
    ch.engine.stop();
    // Let the fade finish before tearing the nodes down.
    await new Promise((r) => setTimeout(r, 900));
    await ch.engine.dispose();
    this.applyVolumes();
  }

  get(id: string): SoundscapeEngine | undefined {
    return this.channels.get(id)?.engine;
  }

  get ids(): string[] {
    return [...this.channels.keys()];
  }

  get isRunning(): boolean {
    return this.running;
  }

  /** Starts every soundscape. Call from a user gesture. */
  async start(): Promise<void> {
    if (this.suspendTimer) clearTimeout(this.suspendTimer);
    this.suspendTimer = null;
    if (this.context.state !== 'running') await this.context.resume();
    this.running = true;
    await Promise.all([...this.channels.values()].map((ch) => ch.engine.start()));
  }

  /** Fades everything out, then suspends the audio context to save power. */
  stop(): void {
    this.running = false;
    for (const ch of this.channels.values()) ch.engine.stop();
    this.suspendTimer = setTimeout(() => {
      this.suspendTimer = null;
      if (!this.running) void this.context.suspend();
    }, 1200);
  }

  setVolume(v: number): void {
    this.masterVolume = clamp(v, 0, 1);
    this.applyVolumes();
  }

  setLevel(id: string, level: number): void {
    const ch = this.channels.get(id);
    if (ch) ch.level = clamp(level, 0, 1);
    this.applyVolumes();
  }

  setMuted(id: string, muted: boolean): void {
    const ch = this.channels.get(id);
    if (ch) ch.muted = muted;
    this.applyVolumes();
  }

  isMuted(id: string): boolean {
    return this.channels.get(id)?.muted ?? false;
  }

  /** Listen to one soundscape alone. Pass null to hear them all again. */
  setSolo(id: string | null): void {
    this.solo = id !== null && this.channels.has(id) ? id : null;
    this.applyVolumes();
  }

  get soloId(): string | null {
    return this.solo;
  }

  /** Whether a soundscape is currently audible, given mute and solo. */
  isAudible(id: string): boolean {
    const ch = this.channels.get(id);
    if (!ch) return false;
    return this.solo ? this.solo === id : !ch.muted;
  }

  /**
   * The level a soundscape plays at. Several at once are each turned down
   * a little so that adding clusters does not make the room louder.
   */
  effectiveVolume(id: string): number {
    const ch = this.channels.get(id);
    if (!ch || !this.isAudible(id)) return 0;
    const audible = this.ids.filter((other) => this.isAudible(other)).length;
    return this.masterVolume * ch.level / Math.sqrt(Math.max(1, audible));
  }

  private applyVolumes(): void {
    for (const [id, ch] of this.channels) ch.engine.setVolume(this.effectiveVolume(id));
  }

  async dispose(): Promise<void> {
    if (this.suspendTimer) clearTimeout(this.suspendTimer);
    this.running = false;
    await Promise.all([...this.channels.values()].map((ch) => ch.engine.dispose()));
    this.channels.clear();
    if (this.context.state !== 'closed') await this.context.close();
  }
}
