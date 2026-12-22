import {
  CONDITION_KEYS,
  LOAD_KEYS,
  PROFILES,
  PROFILE_NAMES,
  SoundscapeEngine,
  SoundscapeMixer,
  healthyState,
  identityFor,
  PROFILE_LIMITS,
  type ClusterState,
  type EventType,
  type Profile,
} from '@thrum/engine';
import {
  customId,
  customKey,
  exportSound,
  importSound,
  loadChoices,
  loadSounds,
  newSound,
  resolve,
  saveChoice,
  saveSounds,
  type CustomSound,
} from './custom';
import { deriveHealth } from './demo-health';
import { isDesktop, listContexts, onTrayToggleSound, setTray, startCollector, stopCollector } from './desktop';
import { connectLive, fetchHistory, type LiveUpdate } from './live';
import { currentRows, pastRows, type HistoryLog, type Row } from './problems';
import { SCENARIOS, type Scenario } from './scenarios';

const $ = <T extends HTMLElement>(id: string) => document.getElementById(id) as T;

// ---- sources ---------------------------------------------------------
//
// A source is one thing being listened to: the built-in simulator, or a
// live cluster. Each has its own engine, and so its own sound identity.

interface Source {
  id: string;
  name: string;
  kind: 'simulator' | 'live';
  /** The state this source wants heard. Sliders edit the simulator's. */
  state: ClusterState;
  rootHz: number;
  /** A built-in profile name, or "custom:<id>" for one of your own. */
  profileKey: string;
  level: number;
  muted: boolean;
  engine: SoundscapeEngine | null;
  /** Live only. */
  note: string;
  /** The last update, for the list of what is wrong. */
  update?: LiveUpdate;
  history?: HistoryLog;
  historyError?: string;
  /** When the history was last asked for, so that it is not asked too often. */
  historyAsked?: number;
  loadHistory?: () => Promise<HistoryLog>;
  offline?: boolean;
  close?: () => void;
  context?: string;
  row?: { root: HTMLElement; health: HTMLElement; note: HTMLElement; mute: HTMLButtonElement; solo: HTMLButtonElement };
}

const SIM_ID = 'simulator';
const sounds: CustomSound[] = loadSounds();
const choices = loadChoices();
const settings = { volume: 0.5, sensitivity: 1, response: 1, eventGap: 1.5 };

const simulator: Source = {
  id: SIM_ID,
  name: 'Simulator',
  kind: 'simulator',
  state: healthyState(),
  rootHz: 110,
  profileKey: choices[SIM_ID] ?? 'pink',
  level: 1,
  muted: false,
  engine: null,
  note: 'A pretend cluster you control with the sliders below.',
};
const sources: Source[] = [simulator];
let focusedId = SIM_ID;
let mixer: SoundscapeMixer | null = null;
let autoHealth = true;
let stormTimer: ReturnType<typeof setInterval> | null = null;

const focused = () => sources.find((s) => s.id === focusedId) ?? simulator;
const liveSources = () => sources.filter((s) => s.kind === 'live');

// Exposed for automated checks and for poking at the engine from the console.
declare global {
  interface Window {
    thrum: {
      readonly mixer: SoundscapeMixer | null;
      readonly engine: SoundscapeEngine | null;
      readonly state: ClusterState;
      readonly sources: Source[];
    };
  }
}
window.thrum = {
  get mixer() {
    return mixer;
  },
  get engine() {
    return focused().engine;
  },
  get state() {
    return focused().state;
  },
  sources,
};

function engineOptions(src: Source) {
  const sound = resolve(src.profileKey, sounds);
  return {
    profile: sound.profile,
    signatures: sound.events ?? undefined,
    rootHz: src.rootHz,
    initialState: src.state,
    mapping: { sensitivity: settings.sensitivity },
    events: { minInterval: settings.eventGap, minIntervalPerType: Math.max(settings.eventGap, 4) },
  };
}

/** Gives a source its engine. Only possible once sound has been started. */
async function attach(src: Source): Promise<void> {
  if (!mixer || src.engine) return;
  src.engine = await mixer.add(src.id, engineOptions(src));
  src.engine.setResponseScale(settings.response);
  mixer.setLevel(src.id, src.level);
  mixer.setMuted(src.id, src.muted);
}

/** Makes a source's engine play the profile the source has chosen. */
function applyProfile(src: Source): void {
  const sound = resolve(src.profileKey, sounds);
  src.engine?.setProfile(sound.profile);
  src.engine?.setEventSignatures(sound.events);
}

function eachEngine(fn: (e: SoundscapeEngine) => void): void {
  for (const s of sources) if (s.engine) fn(s.engine);
}

// ---- sliders ---------------------------------------------------------

interface Slider {
  set(v: number): void;
}

function slider(
  parent: HTMLElement,
  label: string,
  opts: { min: number; max: number; step: number; value: number; format?: (v: number) => string },
  onInput: (v: number) => void,
): Slider {
  const row = document.createElement('label');
  row.className = 'row';
  const name = document.createElement('span');
  name.textContent = label;
  const input = document.createElement('input');
  input.type = 'range';
  input.min = String(opts.min);
  input.max = String(opts.max);
  input.step = String(opts.step);
  const out = document.createElement('output');
  const fmt = opts.format ?? ((v: number) => `${Math.round(v * 100)}%`);
  const show = (v: number) => {
    input.value = String(v);
    out.textContent = fmt(v);
  };
  show(opts.value);
  input.addEventListener('input', () => {
    const v = Number(input.value);
    out.textContent = fmt(v);
    onInput(v);
  });
  row.append(name, input, out);
  parent.append(row);
  return { set: show };
}

const LABELS: Record<string, string> = {
  cpu: 'CPU',
  memory: 'Memory',
  network: 'Network',
  disk: 'Disk I/O',
  pendingPods: 'Pending pods',
  crashLoop: 'CrashLoopBackOff',
  nodeNotReady: 'Node NotReady',
  apiLatency: 'API latency',
  failedWorkloads: 'Failed workloads',
};

const unit = { min: 0, max: 1, step: 0.01 };
const sliders: Record<string, Slider> = {};
const sim = simulator.state;

for (const k of LOAD_KEYS) {
  sliders[k] = slider($('load'), LABELS[k]!, { ...unit, value: sim.load[k] }, (v) => {
    sim.load[k] = v;
    simChanged();
  });
}
for (const k of CONDITION_KEYS) {
  sliders[k] = slider($('conditions'), LABELS[k]!, { ...unit, value: sim.conditions[k] }, (v) => {
    sim.conditions[k] = v;
    simChanged();
  });
}
const healthSlider = slider(
  $('health-row'),
  'Health',
  { min: 0, max: 100, step: 1, value: 100, format: (v) => String(Math.round(v)) },
  (v) => {
    if (autoHealth) {
      autoHealth = false;
      $<HTMLInputElement>('auto-health').checked = false;
    }
    sim.health = v;
    simulator.engine?.setState(sim);
  },
);
const anomalySlider = slider($('anomaly-row'), 'Unusual activity', { ...unit, value: 0 }, (v) => {
  sim.anomaly = v;
  simulator.engine?.setState(sim);
});

$<HTMLInputElement>('auto-health').addEventListener('change', (e) => {
  autoHealth = (e.target as HTMLInputElement).checked;
  simChanged();
});

/** Called after the simulator's sliders change. */
function simChanged(): void {
  if (autoHealth) {
    sim.health = deriveHealth(sim);
    if (focusedId === SIM_ID) healthSlider.set(sim.health);
  }
  simulator.engine?.setState(sim);
}

/** Points the sliders at a source's state. They only edit the simulator. */
function showState(state: ClusterState): void {
  for (const k of LOAD_KEYS) sliders[k]!.set(state.load[k]);
  for (const k of CONDITION_KEYS) sliders[k]!.set(state.conditions[k]);
  healthSlider.set(state.health);
  anomalySlider.set(state.anomaly ?? 0);
}

// ---- the cluster list -------------------------------------------------

const sourcesEl = $('sources');
const hueFor = (health: number) => Math.round((health / 100) * 165); // red at 0, teal at 100

function button(text: string, onClick: () => void): HTMLButtonElement {
  const b = document.createElement('button');
  b.textContent = text;
  b.addEventListener('click', (e) => {
    e.stopPropagation();
    onClick();
  });
  return b;
}

function renderSources(): void {
  sourcesEl.replaceChildren();
  for (const src of sources) {
    const root = document.createElement('div');
    root.className = 'src';
    root.addEventListener('click', () => focus(src.id));

    const dot = document.createElement('span');
    dot.className = 'src-dot';

    const name = document.createElement('div');
    name.className = 'src-name';
    const title = document.createElement('strong');
    title.textContent = src.name;
    const note = document.createElement('small');
    name.append(title, note);

    const health = document.createElement('span');
    health.className = 'src-health';

    const profile = document.createElement('select');
    profile.setAttribute('aria-label', `Sound profile for ${src.name}`);
    for (const p of PROFILE_NAMES) profile.append(new Option(PROFILES[p].label, p));
    if (sounds.length) {
      const group = document.createElement('optgroup');
      group.label = 'Your profiles';
      for (const snd of sounds) group.append(new Option(snd.profile.label, customKey(snd.id)));
      profile.append(group);
    }
    if (!customId(src.profileKey) || sounds.some((snd) => customKey(snd.id) === src.profileKey)) {
      profile.value = src.profileKey;
    } else {
      src.profileKey = 'pink'; // the custom profile it used was deleted
      profile.value = 'pink';
    }
    profile.addEventListener('click', (e) => e.stopPropagation());
    profile.addEventListener('change', () => {
      src.profileKey = profile.value;
      saveChoice(src.id, src.profileKey);
      applyProfile(src);
    });

    const level = document.createElement('input');
    level.type = 'range';
    level.min = '0';
    level.max = '1';
    level.step = '0.01';
    level.value = String(src.level);
    level.setAttribute('aria-label', `Level for ${src.name}`);
    level.addEventListener('click', (e) => e.stopPropagation());
    level.addEventListener('input', () => {
      src.level = Number(level.value);
      mixer?.setLevel(src.id, src.level);
    });

    const actions = document.createElement('div');
    actions.className = 'src-actions';
    const mute = button('Mute', () => {
      src.muted = !src.muted;
      mixer?.setMuted(src.id, src.muted);
      refreshRows();
    });
    const solo = button('Solo', () => {
      soloId = soloId === src.id ? null : src.id;
      mixer?.setSolo(soloId);
      refreshRows();
    });
    actions.append(mute, solo);
    if (src.kind === 'live') actions.append(button('Disconnect', () => void disconnect(src)));

    root.append(dot, name, health, profile, level, actions);
    sourcesEl.append(root);
    src.row = { root, health, note, mute, solo };
  }
  refreshRows();
}

let soloId: string | null = null;

/** Updates the parts of each row that change without rebuilding the list. */
function refreshRows(): void {
  for (const src of sources) {
    if (!src.row) continue;
    const silent = soloId ? soloId !== src.id : src.muted;
    src.row.root.classList.toggle('focused', src.id === focusedId);
    src.row.root.classList.toggle('silent', silent);
    src.row.mute.classList.toggle('active', src.muted);
    src.row.mute.setAttribute('aria-pressed', String(src.muted));
    src.row.solo.classList.toggle('active', soloId === src.id);
    src.row.solo.setAttribute('aria-pressed', String(soloId === src.id));
    src.row.note.textContent = src.note;
  }
}

function focus(id: string): void {
  focusedId = id;
  const src = focused();
  // Sliders edit the simulator only. For a live cluster they just display.
  document.body.classList.toggle('live', src.kind === 'live');
  showState(src.state);
  $('focus-name').textContent = src.kind === 'live' ? src.name : 'health heard';
  bins = null;
  refreshRows();
  showAllPast = false;
  void refreshHistory(src);
  renderProblems();
}

// ---- what is wrong -----------------------------------------------------

const HISTORY_EVERY_MS = 10_000;
const PAST_SHOWN = 8;
let showAllPast = false;

/** Rebuilds a list only if its text changed, so that it can be read and selected. */
function renderRows(list: HTMLElement, rows: Row[]): void {
  const key = JSON.stringify(rows);
  if (list.dataset.key === key) return;
  list.dataset.key = key;
  list.replaceChildren(
    ...rows.map((r) => {
      const li = document.createElement('li');
      const what = document.createElement('span');
      const which = document.createElement('strong');
      which.textContent = r.which;
      what.append(r.which ? `${r.what}: ` : r.what, which);
      const when = document.createElement('span');
      when.className = 'when';
      when.textContent = r.when;
      li.append(what, when);
      if (r.detail) {
        const detail = document.createElement('small');
        detail.textContent = r.detail;
        li.append(detail);
      }
      return li;
    }),
  );
}

/** Shows what is and was wrong with the focused cluster. */
function renderProblems(): void {
  const src = focused();
  $('problems').hidden = src.kind !== 'live';
  if (src.kind !== 'live') return;
  const now = new Date();
  const u = src.update;
  const problems = u?.problems ?? [];
  $('problems-hint').textContent = src.offline ? `on ${src.name} when it was last reached` : `on ${src.name}`;
  renderRows($('problems-now'), currentRows(problems, now));
  const more = (u?.problemsTotal ?? 0) - problems.length;
  const stale = u && !u.detail.apiReachable ? 'The rest of the list may be out of date. ' : '';
  $('problems-note').textContent = !u
    ? 'Waiting for the collector.'
    : !u.problems
      ? 'This collector is too old to name problems. Update it to see them here.'
      : more > 0
        ? `${stale}And ${more} more.`
        : problems.length
          ? stale
          : 'Nothing is wrong.';

  const past = src.history ? pastRows(src.history, EVENT_LABELS, now) : [];
  renderRows($('problems-past'), showAllPast ? past : past.slice(0, PAST_SHOWN));
  $('past-note').textContent = src.historyError && u?.problems
    ? `Could not load the history: ${src.historyError}.`
    : src.history && past.length === 0
      ? 'Nothing yet. The collector remembers from when it started.'
      : '';
  const toggle = $('past-more');
  toggle.hidden = past.length <= PAST_SHOWN;
  toggle.textContent = showAllPast ? 'Show fewer' : `Show all ${past.length}`;
}

async function refreshHistory(src: Source): Promise<void> {
  if (!src.loadHistory || Date.now() - (src.historyAsked ?? 0) < HISTORY_EVERY_MS) return;
  src.historyAsked = Date.now();
  try {
    src.history = await src.loadHistory();
    src.historyError = undefined;
  } catch (err) {
    src.historyError = err instanceof Error ? err.message : String(err);
  }
  if (focusedId === src.id) renderProblems();
}

$('past-more').addEventListener('click', () => {
  showAllPast = !showAllPast;
  renderProblems();
});

// ---- live clusters ----------------------------------------------------

const liveButton = $<HTMLButtonElement>('live-connect');
const liveStatus = $('live-status');
const contextSelect = $<HTMLSelectElement>('live-context');
let trayShown = '';

const ANOMALY_LABELS: Record<string, string> = {
  cpu: 'CPU',
  memory: 'memory',
  network: 'network activity',
  disk: 'disk activity',
  restarts: 'restart rate',
  apiLatency: 'API latency',
};

function describe(u: LiveUpdate): string {
  const d = u.detail;
  const parts = [
    `${d.nodesTotal - d.nodesNotReady}/${d.nodesTotal} nodes ready`,
    `${d.podsTotal} pods`,
    `${d.deploymentsTotal} deployments`,
  ];
  if (d.podsCrashLooping) parts.push(`${d.podsCrashLooping} crash looping`);
  if (d.podsPending) parts.push(`${d.podsPending} pending`);
  if (d.podsFailing) parts.push(`${d.podsFailing} failing`);
  if (d.deploymentsUnavailable)
    parts.push(`${d.deploymentsUnavailable} ${d.deploymentsUnavailable === 1 ? 'deployment' : 'deployments'} unavailable`);
  if (!d.metricsAvailable && !d.prometheusAvailable) parts.push('no metrics-server, so CPU and memory are not heard');
  if (!d.prometheusAvailable) parts.push('no Prometheus, so network and disk are not heard');
  if (!d.apiReachable) parts.push('API server unreachable');
  const unusual = Object.keys(u.anomaly?.signals ?? {});
  if (unusual.length) parts.push(`unusual ${unusual.map((n) => ANOMALY_LABELS[n] ?? n).join(' and ')}`);
  else if (u.anomaly?.learning) parts.push('still learning what is normal');
  return `${parts.join(', ')}.`;
}

/** Shows the worst live cluster beside the tray icon. */
function updateTray(): void {
  if (!isDesktop) return;
  const live = liveSources();
  if (live.length === 0) {
    if (trayShown !== '') void setTray(null, null);
    trayShown = '';
    return;
  }
  const worst = live.reduce((a, b) => (b.state.health < a.state.health ? b : a));
  const key = `${worst.name}:${Math.round(worst.state.health)}`;
  if (key !== trayShown) {
    trayShown = key;
    void setTray(Math.round(worst.state.health), worst.name);
  }
}

/** Where to connect: the bundled collector on desktop, a typed address in a browser. */
async function liveTarget(): Promise<{ id: string; base: string; token: string; context?: string }> {
  if (isDesktop) {
    const context = contextSelect.value;
    if (sources.some((s) => s.id === context)) throw new Error(`${context} is already connected.`);
    liveStatus.textContent = `Connecting to ${context}…`;
    const conn = await startCollector(context);
    return { id: context, base: conn.url, token: conn.token, context };
  }
  let base: string;
  try {
    base = new URL($<HTMLInputElement>('live-url').value).toString();
  } catch {
    throw new Error('That address is not a valid URL.');
  }
  if (sources.some((s) => s.id === base)) throw new Error('That collector is already connected.');
  return { id: base, base, token: $<HTMLInputElement>('live-token').value };
}

liveButton.addEventListener('click', async () => {
  let target: Awaited<ReturnType<typeof liveTarget>>;
  liveButton.disabled = true;
  try {
    target = await liveTarget();
  } catch (err) {
    liveStatus.textContent = err instanceof Error ? err.message : `Could not connect: ${String(err)}`;
    return;
  } finally {
    liveButton.disabled = false;
  }
  liveStatus.textContent = '';

  const first = liveSources().length === 0;
  const identity = identityFor(liveSources().length);
  const src: Source = {
    id: target.id,
    name: target.context ?? new URL(target.base).host,
    kind: 'live',
    state: healthyState(),
    // The simulator keeps its own identity, so live clusters count from 0.
    rootHz: identity.rootHz,
    profileKey: choices[target.id] ?? (identity.profile as string),
    level: 1,
    muted: false,
    engine: null,
    note: 'Connecting…',
    context: target.context,
    loadHistory: () => fetchHistory(target.base, target.token),
  };
  let named = false;
  src.close = connectLive(target.base, target.token, {
    onStatus(status) {
      if (status === 'reconnecting') src.note = 'Cannot reach the collector. Retrying…';
      src.offline = status === 'reconnecting';
      refreshRows();
      if (focusedId === src.id) renderProblems();
    },
    onUpdate(u) {
      if (!named && u.cluster && !target.context) {
        named = true;
        src.name = u.cluster;
        renderSources();
        if (focusedId === src.id) $('focus-name').textContent = src.name;
      }
      src.state = u.state;
      src.note = describe(u);
      src.update = u;
      src.engine?.setState(src.state);
      if (focusedId === src.id) {
        showState(src.state);
        void refreshHistory(src);
        renderProblems();
      }
      refreshRows();
      updateTray();
    },
    onEvent(type, name) {
      if (!mixer?.isRunning || !src.engine) return;
      const played = src.engine.trigger(type);
      $('event-note').textContent =
        `${played ? 'Played' : 'Held back'}: ${EVENT_LABELS[type]} on ${src.name}${name ? ` (${name})` : ''}.`;
    },
  });
  sources.push(src);
  await attach(src);

  if (first) {
    // Real clusters take over. The simulator stays, muted, for comparison.
    if (stormTimer) clearInterval(stormTimer);
    stormTimer = null;
    simulator.muted = true;
    mixer?.setMuted(SIM_ID, true);
  }
  renderSources();
  focus(src.id);
});

async function disconnect(src: Source): Promise<void> {
  src.close?.();
  sources.splice(sources.indexOf(src), 1);
  if (soloId === src.id) {
    soloId = null;
    mixer?.setSolo(null);
  }
  if (isDesktop && src.context !== undefined) void stopCollector(src.context);
  if (liveSources().length === 0) {
    simulator.muted = false;
    mixer?.setMuted(SIM_ID, false);
  }
  renderSources();
  if (focusedId === src.id) focus(liveSources()[0]?.id ?? SIM_ID);
  updateTray();
  if (src.engine) await mixer?.remove(src.id);
}

if (isDesktop) {
  // The desktop app runs its own collectors, so there is no address to type.
  $('live-url').hidden = true;
  $('live-token').hidden = true;
  contextSelect.hidden = false;
  listContexts()
    .then(({ current, contexts }) => {
      for (const name of contexts) {
        const o = document.createElement('option');
        o.value = name;
        o.textContent = name;
        contextSelect.append(o);
      }
      contextSelect.value = current;
      if (contexts.length === 0) {
        liveButton.disabled = true;
        liveStatus.textContent = 'No kubeconfig contexts found. The simulator still works.';
      }
    })
    .catch((err) => {
      liveButton.disabled = true;
      liveStatus.textContent = `Could not read your kubeconfig: ${String(err)}`;
    });
  void onTrayToggleSound(() => $<HTMLButtonElement>('power').click());
} else {
  liveStatus.textContent = 'Run thrum-collector and connect to hear a real cluster. You can connect several.';
}

// ---- listening settings ----------------------------------------------

slider($('listening'), 'Volume', { ...unit, value: settings.volume }, (v) => {
  settings.volume = v;
  mixer?.setVolume(v);
});
slider(
  $('listening'),
  'Sensitivity',
  { min: 0.5, max: 2, step: 0.05, value: 1, format: (v) => `${v.toFixed(2)}x` },
  (v) => {
    settings.sensitivity = v;
    eachEngine((e) => e.setSensitivity(v));
  },
);
slider(
  $('listening'),
  'Response time',
  { min: 0.1, max: 3, step: 0.05, value: 1, format: (v) => `${v.toFixed(2)}x` },
  (v) => {
    settings.response = v;
    eachEngine((e) => e.setResponseScale(v));
  },
);
slider(
  $('listening'),
  'Event spacing',
  { min: 0.5, max: 10, step: 0.5, value: 1.5, format: (v) => `${v.toFixed(1)}s` },
  (v) => {
    settings.eventGap = v;
    eachEngine((e) => e.setEventIntervals({ minInterval: v, minIntervalPerType: Math.max(v, 4) }));
  },
);

// ---- your profiles -----------------------------------------------------

const customPick = $<HTMLSelectElement>('custom-pick');
const customName = $<HTMLInputElement>('custom-name');
const customNote = $('custom-note');
let editingId: string | null = sounds[0]?.id ?? null;
const editing = () => sounds.find((snd) => snd.id === editingId) ?? null;
const customSliders: Slider[] = [];

/** After an edit: save, and let every cluster using the profile hear it. */
function soundChanged(snd: CustomSound): void {
  saveSounds(sounds);
  for (const src of sources) if (src.profileKey === customKey(snd.id)) applyProfile(src);
}

function editProfile(change: (p: Profile) => void): void {
  const snd = editing();
  if (!snd) return;
  change(snd.profile);
  soundChanged(snd);
}

const L = PROFILE_LIMITS;
const pct = { min: 0, max: 1, step: 0.01 };
for (const color of ['white', 'pink', 'brown', 'blue'] as const) {
  const label = `${color[0]!.toUpperCase()}${color.slice(1)} noise`;
  customSliders.push(slider($('custom-mix'), label, { ...pct, value: 0 }, (v) => editProfile((p) => (p.mix[color] = v))));
}
customSliders.push(
  slider($('custom-mix'), 'Crackle', { ...pct, value: 0 }, (v) => editProfile((p) => (p.grain = v))),
  slider($('custom-mix'), 'Tonal bed', { ...pct, value: 0 }, (v) => editProfile((p) => (p.bed = v))),
  // Brightness is the filter cutoff, on a log scale so it moves evenly by ear.
  slider(
    $('custom-shape'),
    'Brightness (Hz)',
    { ...pct, value: 0, format: (v) => `${(cutoffAt(v) / 1000).toFixed(1)}k` },
    (v) => editProfile((p) => (p.cutoff = cutoffAt(v))),
  ),
  slider(
    $('custom-shape'),
    'Resonance',
    { min: L.q.min, max: L.q.max, step: 0.1, value: 0.5, format: (v) => v.toFixed(1) },
    (v) => editProfile((p) => (p.q = v)),
  ),
  slider(
    $('custom-shape'),
    'Swell depth',
    { min: L.swellDepth.min, max: L.swellDepth.max, step: 0.01, value: 0 },
    (v) => editProfile((p) => (p.swellDepth = v)),
  ),
  slider(
    $('custom-shape'),
    'Swell length',
    { min: 2, max: 60, step: 1, value: 20, format: (v) => `${Math.round(v)}s` },
    (v) => editProfile((p) => (p.swellRate = 1 / v)),
  ),
  slider(
    $('custom-shape'),
    'Drift',
    { min: L.wanderCents.min, max: L.wanderCents.max, step: 50, value: 0, format: (v) => `${(v / 1200).toFixed(1)} oct` },
    (v) => editProfile((p) => (p.wanderCents = v)),
  ),
);

function cutoffAt(pos: number): number {
  return L.cutoff.min * Math.pow(L.cutoff.max / L.cutoff.min, pos);
}
function cutoffPos(hz: number): number {
  return Math.log(hz / L.cutoff.min) / Math.log(L.cutoff.max / L.cutoff.min);
}

function renderCustom(): void {
  customPick.replaceChildren();
  for (const snd of sounds) customPick.append(new Option(snd.profile.label, snd.id));
  const snd = editing();
  customPick.hidden = sounds.length === 0;
  $('custom-editor').hidden = !snd;
  $<HTMLButtonElement>('custom-export').disabled = !snd;
  $<HTMLButtonElement>('custom-delete').disabled = !snd;
  if (!snd) return;
  customPick.value = snd.id;
  customName.value = snd.profile.label;
  const p = snd.profile;
  const values = [
    p.mix.white, p.mix.pink, p.mix.brown, p.mix.blue, p.grain, p.bed,
    cutoffPos(p.cutoff), p.q, p.swellDepth, Math.min(60, Math.max(2, 1 / p.swellRate)), p.wanderCents,
  ];
  customSliders.forEach((sl, i) => sl.set(values[i]!));
  const own = Object.keys(snd.events) as EventType[];
  customNote.textContent = own.length
    ? `This profile has its own event sounds for: ${own.map((t) => EVENT_LABELS[t]).join(', ')}.`
    : '';
}

/** Adds a sound, opens it in the editor and gives it to the focused cluster. */
function adopt(snd: CustomSound): void {
  sounds.push(snd);
  editingId = snd.id;
  saveSounds(sounds);
  const src = focused();
  src.profileKey = customKey(snd.id);
  saveChoice(src.id, src.profileKey);
  applyProfile(src);
  renderSources();
  renderCustom();
}

customPick.addEventListener('change', () => {
  editingId = customPick.value;
  renderCustom();
});

customName.addEventListener('input', () => {
  const snd = editing();
  if (!snd) return;
  snd.profile.label = customName.value.trim().slice(0, 60) || 'Custom';
  saveSounds(sounds);
  const option = [...customPick.options].find((o) => o.value === snd.id);
  if (option) option.textContent = snd.profile.label;
});
// Cluster rows show the name too. Rebuild them once typing has finished.
customName.addEventListener('change', renderSources);

$('custom-new').addEventListener('click', () => {
  const src = focused();
  const from = resolve(src.profileKey, sounds).profile;
  const base = typeof from === 'string' ? PROFILES[from] : from;
  const snd = newSound(base, `My ${base.label.replace(/ \(.*\)$/, '').toLowerCase()}`);
  snd.events = { ...(resolve(src.profileKey, sounds).events ?? {}) };
  adopt(snd);
  customNote.textContent = `Now playing on ${src.name}. Move the sliders to shape it.`;
});

$('custom-delete').addEventListener('click', () => {
  const snd = editing();
  if (!snd) return;
  sounds.splice(sounds.indexOf(snd), 1);
  saveSounds(sounds);
  for (const src of sources) {
    if (src.profileKey !== customKey(snd.id)) continue;
    src.profileKey = 'pink';
    saveChoice(src.id, 'pink');
    applyProfile(src);
  }
  editingId = sounds[0]?.id ?? null;
  renderSources();
  renderCustom();
  customNote.textContent = `Deleted "${snd.profile.label}".`;
});

$('custom-export').addEventListener('click', () => {
  const snd = editing();
  if (!snd) return;
  if (isDesktop) {
    // The desktop window cannot download a file, so the profile is copied.
    navigator.clipboard.writeText(exportSound(snd)).then(
      () => (customNote.textContent = 'Copied to the clipboard. Paste it into a .json file to share it.'),
      () => (customNote.textContent = 'Could not copy the profile to the clipboard.'),
    );
    return;
  }
  const url = URL.createObjectURL(new Blob([exportSound(snd)], { type: 'application/json' }));
  const a = document.createElement('a');
  a.href = url;
  a.download = `${snd.profile.label.replace(/[^\w-]+/g, '-').toLowerCase() || 'profile'}.thrum.json`;
  a.click();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
});

const customFile = $<HTMLInputElement>('custom-file');
$('custom-import').addEventListener('click', () => customFile.click());
customFile.addEventListener('change', async () => {
  const file = customFile.files?.[0];
  customFile.value = '';
  if (!file) return;
  try {
    if (file.size > 100_000) throw new Error('That file is too large to be a Thrum profile.');
    const snd = importSound(await file.text());
    adopt(snd);
    customNote.textContent = `Imported "${snd.profile.label}". Now playing on ${focused().name}.`;
  } catch (err) {
    customNote.textContent = err instanceof Error ? err.message : String(err);
  }
});

// ---- scenarios and events --------------------------------------------

function applyScenario(sc: Scenario, chosen: HTMLButtonElement): void {
  const base = healthyState();
  Object.assign(sim.load, base.load, sc.load);
  Object.assign(sim.conditions, base.conditions, sc.conditions);
  sim.anomaly = sc.anomaly ?? 0;
  autoHealth = true;
  $<HTMLInputElement>('auto-health').checked = true;
  simChanged();
  if (focusedId === SIM_ID) showState(sim);
  $('scenario-note').textContent = sc.note;
  for (const b of $('scenarios').querySelectorAll('button')) b.classList.toggle('active', b === chosen);

  if (stormTimer) clearInterval(stormTimer);
  stormTimer = null;
  if (sc.repeatEvent) {
    const ev = sc.repeatEvent;
    // Fired far more often than the engine will play it, to show rate limiting.
    stormTimer = setInterval(() => fire(ev, simulator), 400);
  }
}

for (const sc of SCENARIOS) {
  const b = document.createElement('button');
  b.textContent = sc.name;
  b.addEventListener('click', () => applyScenario(sc, b));
  $('scenarios').append(b);
}

const EVENT_LABELS: Record<EventType, string> = {
  podRestart: 'Pod restart',
  deployment: 'Deployment',
  scaleUp: 'Scale up',
  scaleDown: 'Scale down',
  nodeFailure: 'Node failure',
  deploymentFailed: 'Deployment failed',
};

function fire(type: EventType, src: Source): void {
  if (!mixer?.isRunning || !src.engine) {
    $('event-note').textContent = 'Start the sound first.';
    return;
  }
  const played = src.engine.trigger(type);
  $('event-note').textContent = played
    ? `Played: ${EVENT_LABELS[type]}.`
    : `Held back: ${EVENT_LABELS[type]} (too soon after the last one). ${src.engine.suppressedEvents} held back so far.`;
}

for (const type of Object.keys(EVENT_LABELS) as EventType[]) {
  const b = document.createElement('button');
  b.textContent = EVENT_LABELS[type];
  // Event buttons play in the voice of whichever cluster is being looked at.
  b.addEventListener('click', () => fire(type, focused()));
  $('events').append(b);
}

// ---- power ------------------------------------------------------------

const power = $<HTMLButtonElement>('power');
power.addEventListener('click', async () => {
  power.disabled = true;
  try {
    if (!mixer) {
      mixer = new SoundscapeMixer({ volume: settings.volume });
      for (const src of sources) await attach(src);
      mixer.setSolo(soloId);
    }
    if (mixer.isRunning) mixer.stop();
    else await mixer.start();
    power.textContent = mixer.isRunning ? 'Stop sound' : 'Start sound';
    power.setAttribute('aria-pressed', String(mixer.isRunning));
  } catch (err) {
    console.error(err);
    liveStatus.textContent = `Could not start audio: ${String(err)}`;
  } finally {
    power.disabled = false;
  }
});

// ---- visuals ----------------------------------------------------------

const canvas = $<HTMLCanvasElement>('spectrum');
const g = canvas.getContext('2d')!;
const orb = $('orb');
const healthValue = $('health-value');
let bins: Uint8Array<ArrayBuffer> | null = null;

function draw(): void {
  requestAnimationFrame(draw);

  // Every row shows what is being heard for that cluster, after smoothing.
  for (const src of sources) {
    if (!src.row) continue;
    const h = (src.engine?.heardState ?? src.state).health;
    src.row.health.textContent = String(Math.round(h));
    src.row.root.style.setProperty('--hue', String(hueFor(h)));
  }

  const src = focused();
  const heard = src.engine?.heardState ?? src.state;
  const hue = hueFor(heard.health);
  document.documentElement.style.setProperty('--health-hue', String(hue));
  healthValue.textContent = String(Math.round(heard.health));

  const w = canvas.width;
  const h = canvas.height;
  g.clearRect(0, 0, w, h);
  if (!mixer?.isRunning || !src.engine) {
    orb.style.setProperty('--pulse', '1');
    return;
  }
  const an = src.engine.analyser;
  bins ??= new Uint8Array(an.frequencyBinCount);
  an.getByteFrequencyData(bins);

  // Log-frequency spectrum, 30 Hz to 16 kHz.
  const nyquist = src.engine.context.sampleRate / 2;
  const lo = Math.log(30);
  const hi = Math.log(16000);
  g.beginPath();
  g.moveTo(0, h);
  let energy = 0;
  for (let x = 0; x <= w; x += 3) {
    const f = Math.exp(lo + (x / w) * (hi - lo));
    const i = Math.min(bins.length - 1, Math.round((f / nyquist) * bins.length));
    const v = bins[i]! / 255;
    energy += v;
    g.lineTo(x, h - v * h * 0.95);
  }
  g.lineTo(w, h);
  g.closePath();
  g.fillStyle = `hsl(${hue} 60% 50% / 0.35)`;
  g.strokeStyle = `hsl(${hue} 65% 62%)`;
  g.lineWidth = 2;
  g.fill();
  g.stroke();
  orb.style.setProperty('--pulse', (0.94 + 0.12 * Math.min(1, energy / (w / 3))).toFixed(3));
}

renderSources();
renderCustom();
focus(SIM_ID);
draw();
