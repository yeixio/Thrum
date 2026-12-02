# Custom profiles

A profile is the baseline sound of a cluster. Thrum ships eight, and you can make your own in the app under **Your profiles**.

Press **New from current sound** to copy the profile of the cluster you are looking at, then move the sliders. Changes are heard at once and saved in the app. Any cluster can use the profile: pick it in that cluster's profile menu.

| Setting | What it does |
|---|---|
| White, pink, brown, blue noise | How much of each noise color goes into the base layer |
| Crackle | Baseline grain. Disk activity adds to it |
| Tonal bed | Level of the quiet consonant tones under the noise |
| Brightness | Resting filter cutoff. Memory pressure lowers it |
| Resonance | How much the filter rings at its cutoff |
| Swell depth, swell length | A slow rise and fall in volume, like waves |
| Drift | How far the filter wanders by itself |

A profile changes the character of the sound only. Health is still heard the same way with every profile: the mapping from cluster state to tension is not part of a profile.

## Sharing a profile

**Export** saves a profile as a `.thrum.json` file (the desktop app copies it to the clipboard instead). **Import** loads one. Every value is checked and held to a safe range on import, so a shared file cannot make Thrum loud or break the sound.

```json
{
  "thrum": 1,
  "profile": {
    "label": "Deep cave",
    "mix": { "white": 0, "pink": 0.2, "brown": 1, "blue": 0 },
    "cutoff": 520,
    "q": 0.8,
    "swellDepth": 0.3,
    "swellRate": 0.05,
    "wanderCents": 400,
    "grain": 0.1,
    "bed": 0.3
  },
  "events": {}
}
```

## Custom event signatures

A profile file can also replace the short sounds played for events. There is no editor for these yet: write them in the `events` part of the file and import it. Events you leave out keep their built-in sound.

```json
"events": {
  "podRestart": [
    { "ratio": 4, "glideTo": 3, "at": 0, "dur": 0.28, "peak": 0.1 }
  ],
  "deployment": [
    { "ratio": 3, "at": 0, "dur": 0.5, "peak": 0.09 },
    { "ratio": 4, "at": 0.14, "dur": 0.7, "peak": 0.09, "wave": "triangle" }
  ]
}
```

Event names are `podRestart`, `deployment`, `scaleUp`, `scaleDown`, `nodeFailure` and `deploymentFailed`. A signature is a list of up to 8 notes:

| Field | Meaning | Range |
|---|---|---|
| `ratio` | Pitch, as a multiple of the cluster's home pitch, so it stays in tune | 0.25 to 16 |
| `glideTo` | Optional pitch to slide to | 0.25 to 16 |
| `at` | Start time in seconds | 0 to 2 |
| `dur` | Length in seconds | 0.05 to 2 |
| `peak` | Loudness | 0 to 0.3 |
| `wave` | `sine` (default), `triangle`, `square` or `sawtooth` | |

Simple ratios such as 2, 3 and 4 sound consonant. The built-in failure sounds use a minor second (16/15) or a tritone (45/32). Events are still rate limited whatever they sound like.

## From code

```ts
const engine = await SoundscapeEngine.create({ profile: myProfile, signatures: myEvents });
engine.setProfile(otherProfile);        // a built-in name or a Profile object
engine.setEventSignatures(otherEvents); // null restores the built-in ones
```
