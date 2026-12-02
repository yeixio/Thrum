import {
  PROFILES,
  sanitizeProfile,
  sanitizeSignatures,
  type EventSignatures,
  type Profile,
  type ProfileName,
} from '@thrum/engine';

/**
 * A custom sound: a profile of your own, and optionally your own event
 * signatures. Kept in this browser (or this desktop app) only.
 */
export interface CustomSound {
  id: string;
  profile: Profile;
  events: EventSignatures;
}

const STORE_KEY = 'thrum.customSounds';
const CHOICES_KEY = 'thrum.profileChoices';
const PREFIX = 'custom:';

function read<T>(key: string, fallback: T): T {
  try {
    const raw = localStorage.getItem(key);
    return raw ? (JSON.parse(raw) as T) : fallback;
  } catch {
    return fallback; // storage blocked or damaged: start clean
  }
}

function write(key: string, value: unknown): void {
  try {
    localStorage.setItem(key, JSON.stringify(value));
  } catch {
    // Storage can be blocked. The sound still works for this session.
  }
}

/** Reads one sound from anything: storage, or a file someone shared. */
export function parseSound(input: unknown, id: string): CustomSound {
  const src = (typeof input === 'object' && input !== null ? input : {}) as Record<string, unknown>;
  return { id, profile: sanitizeProfile(src.profile), events: sanitizeSignatures(src.events) };
}

const newId = () => Math.random().toString(36).slice(2, 10);

export function loadSounds(): CustomSound[] {
  const raw = read<unknown>(STORE_KEY, []);
  if (!Array.isArray(raw)) return [];
  return raw.slice(0, 50).map((r) => {
    const id = (r as { id?: unknown } | null)?.id;
    return parseSound(r, typeof id === 'string' && id ? id : newId());
  });
}

export function saveSounds(sounds: CustomSound[]): void {
  write(STORE_KEY, sounds);
}

export function newSound(from: Profile, label: string): CustomSound {
  return { id: newId(), profile: sanitizeProfile({ ...from, mix: { ...from.mix }, label }), events: {} };
}

/** The shareable file for a sound. */
export function exportSound(sound: CustomSound): string {
  return JSON.stringify({ thrum: 1, profile: sound.profile, events: sound.events }, null, 2);
}

/** Reads a shared file. Throws a readable message if it is not one. */
export function importSound(text: string): CustomSound {
  let data: unknown;
  try {
    data = JSON.parse(text);
  } catch {
    throw new Error('That file is not valid JSON.');
  }
  if (typeof data !== 'object' || data === null || typeof (data as { profile?: unknown }).profile !== 'object') {
    throw new Error('That file does not contain a Thrum profile.');
  }
  return parseSound(data, newId());
}

// A profile choice is a built-in name, or "custom:<id>".
export const customKey = (id: string) => PREFIX + id;
export const customId = (key: string) => (key.startsWith(PREFIX) ? key.slice(PREFIX.length) : null);

/** What a choice means now. Falls back to pink if the custom sound is gone. */
export function resolve(key: string, sounds: CustomSound[]): { profile: ProfileName | Profile; events: EventSignatures | null } {
  const id = customId(key);
  if (id !== null) {
    const sound = sounds.find((s) => s.id === id);
    return sound ? { profile: sound.profile, events: sound.events } : { profile: 'pink', events: null };
  }
  return { profile: Object.hasOwn(PROFILES, key) ? (key as ProfileName) : 'pink', events: null };
}

/** Remembers which profile each cluster was given. */
export function loadChoices(): Record<string, string> {
  const raw = read<unknown>(CHOICES_KEY, {});
  const out: Record<string, string> = {};
  if (typeof raw === 'object' && raw !== null) {
    for (const [k, v] of Object.entries(raw)) if (typeof v === 'string') out[k] = v;
  }
  return out;
}

export function saveChoice(sourceId: string, key: string): void {
  const all = loadChoices();
  all[sourceId] = key;
  write(CHOICES_KEY, all);
}
