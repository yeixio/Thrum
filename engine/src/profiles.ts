/**
 * A profile is the listener's choice of baseline sound. It is independent
 * of cluster health: health changes how the profile behaves, never which
 * profile is playing.
 */
export interface NoiseMix {
  white: number;
  pink: number;
  brown: number;
  blue: number;
}

export interface Profile {
  label: string;
  mix: NoiseMix;
  /** Resting low-pass cutoff in Hz. */
  cutoff: number;
  /** Resting filter resonance. */
  q: number;
  /** Slow volume swell: 0 is steady, 1 swells to silence. */
  swellDepth: number;
  swellRate: number;
  /** How far the filter drifts by itself, in cents. */
  wanderCents: number;
  /** Baseline crackle, 0..1. Disk activity adds to this. */
  grain: number;
  /** Level of the consonant tonal bed, 0..1. */
  bed: number;
}

export const PROFILES = {
  white: {
    label: 'White (crisp, airy)',
    mix: { white: 1, pink: 0, brown: 0, blue: 0 },
    cutoff: 9000, q: 0.5, swellDepth: 0, swellRate: 0.05, wanderCents: 0, grain: 0, bed: 0.15,
  },
  pink: {
    label: 'Pink (soft, balanced)',
    mix: { white: 0, pink: 1, brown: 0, blue: 0 },
    cutoff: 7000, q: 0.5, swellDepth: 0, swellRate: 0.05, wanderCents: 0, grain: 0, bed: 0.15,
  },
  brown: {
    label: 'Brown (deep, warm)',
    mix: { white: 0, pink: 0.15, brown: 1, blue: 0 },
    cutoff: 3500, q: 0.5, swellDepth: 0, swellRate: 0.05, wanderCents: 0, grain: 0, bed: 0.2,
  },
  blue: {
    label: 'Blue (bright, energetic)',
    mix: { white: 0.3, pink: 0, brown: 0, blue: 1 },
    cutoff: 12000, q: 0.5, swellDepth: 0, swellRate: 0.05, wanderCents: 0, grain: 0, bed: 0.15,
  },
  ocean: {
    label: 'Ocean',
    mix: { white: 0.1, pink: 0.45, brown: 0.8, blue: 0 },
    cutoff: 1400, q: 0.6, swellDepth: 0.6, swellRate: 0.085, wanderCents: 900, grain: 0, bed: 0.1,
  },
  wind: {
    label: 'Wind',
    mix: { white: 0, pink: 1, brown: 0.3, blue: 0 },
    cutoff: 800, q: 2.2, swellDepth: 0.35, swellRate: 0.06, wanderCents: 1400, grain: 0, bed: 0.1,
  },
  rain: {
    label: 'Rain',
    mix: { white: 0.45, pink: 0.5, brown: 0, blue: 0.1 },
    cutoff: 8000, q: 0.5, swellDepth: 0.12, swellRate: 0.04, wanderCents: 300, grain: 0.45, bed: 0.08,
  },
  drone: {
    label: 'Atmospheric drone',
    mix: { white: 0, pink: 0.2, brown: 0.7, blue: 0 },
    cutoff: 700, q: 0.7, swellDepth: 0.2, swellRate: 0.03, wanderCents: 500, grain: 0, bed: 0.75,
  },
} as const satisfies Record<string, Profile>;

export type ProfileName = keyof typeof PROFILES;
export const PROFILE_NAMES = Object.keys(PROFILES) as ProfileName[];

/** The safe range of every profile setting. */
export const PROFILE_LIMITS = {
  mix: { min: 0, max: 1 },
  cutoff: { min: 120, max: 16000 },
  q: { min: 0.3, max: 6 },
  swellDepth: { min: 0, max: 0.9 },
  swellRate: { min: 0.01, max: 0.5 },
  wanderCents: { min: 0, max: 2400 },
  grain: { min: 0, max: 1 },
  bed: { min: 0, max: 1 },
} as const;

/**
 * Turns anything (a file someone shared, an old saved setting) into a
 * valid profile. Missing or bad values fall back to `base`, numbers are
 * held to their safe range, and a mix that would be silent becomes pink.
 */
export function sanitizeProfile(input: unknown, base: Profile = PROFILES.pink): Profile {
  const src = (typeof input === 'object' && input !== null ? input : {}) as Record<string, unknown>;
  const num = (v: unknown, fallback: number, lim: { min: number; max: number }) =>
    typeof v === 'number' && Number.isFinite(v) ? Math.min(lim.max, Math.max(lim.min, v)) : fallback;
  const m = (typeof src.mix === 'object' && src.mix !== null ? src.mix : {}) as Record<string, unknown>;
  const L = PROFILE_LIMITS;
  let mix: NoiseMix = {
    white: num(m.white, base.mix.white, L.mix),
    pink: num(m.pink, base.mix.pink, L.mix),
    brown: num(m.brown, base.mix.brown, L.mix),
    blue: num(m.blue, base.mix.blue, L.mix),
  };
  if (mix.white + mix.pink + mix.brown + mix.blue < 0.05) mix = { white: 0, pink: 1, brown: 0, blue: 0 };
  const label = typeof src.label === 'string' && src.label.trim() ? src.label.trim().slice(0, 60) : 'Custom';
  return {
    label,
    mix,
    cutoff: num(src.cutoff, base.cutoff, L.cutoff),
    q: num(src.q, base.q, L.q),
    swellDepth: num(src.swellDepth, base.swellDepth, L.swellDepth),
    swellRate: num(src.swellRate, base.swellRate, L.swellRate),
    wanderCents: num(src.wanderCents, base.wanderCents, L.wanderCents),
    grain: num(src.grain, base.grain, L.grain),
    bed: num(src.bed, base.bed, L.bed),
  };
}
