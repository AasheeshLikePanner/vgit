# vgit review UI: design

The review UI ships inside the `vgit` binary (`server/ui`: one HTML file, one CSS file, one JS module, no build step). This document says what it should look and feel like and how to build it. Read it before touching anything in `server/ui`.

## Use Emil Kowalski's skills, always

Every frontend change goes through Emil Kowalski's design-engineering skills ([github.com/emilkowalski/skills](https://github.com/emilkowalski/skills)). Install them once in Claude Code:

```
/plugin marketplace add emilkowalski/skills
/plugin install emil@emilkowalski
```

or with `npx skills@latest add emilkowalski/skills`.

| When | Skill |
| --- | --- |
| Building or restyling any component (buttons, lists, dialogs, the timeline) | `/emil:emil-design-eng` |
| Adding any motion | `/emil:animate` |
| Before committing UI work | `/emil:review-animations`, then `/emil:break-ui` on the history, diff and conflict panels |
| Anything jumps while pieces, frames or data load | `/emil:fix-layout-shift` |
| Scrubbing, dragging, trimming gestures | `/emil:gestures`, `/emil:apple-design` |

The rules below are this project's reading of those skills. Where they disagree, the skill wins.

## The feel

**A calm, dark editing room.** The footage is the brightest thing on screen, and everything else steps back. People will judge it against professional editors and against Cardboard's editor (cardboard.ai), which is the reference for craft: pure black around a slightly lifted app surface, a big viewer, a full-width timeline with real thumbnails, quiet chrome, and one white primary action.

vgit borrows that level of polish, not Cardboard's identity. No logo, name, fonts or artwork of theirs.

What makes UI look like slop, which we never do:

- Borders on everything. Use surface steps and `0 0 0 .5px` translucent rings instead of `1px solid #333`.
- Rainbow colour. Colour only means something: track type, *changed*, *conflict*.
- Default system easing, `transition: all`, and animating things people do 100 times a day.
- Emoji as icons, centred everything, generic cards in grids.
- Text that tells you what the UI already shows.

## Layout (mirrors how editors work)

```
┌────────┬─────────────────────────────────────┬──────────────────┐
│ rail   │ title (serif) · version · [Merge]   │ History          │
│        ├─────────────────────────────────────┤  versions list   │
│branches│                                     │                  │
│labels  │            VIEWER (16:9)            │ This version     │
│        │       BEFORE / AFTER tag            │  what changed    │
│        │                                     │  ▶ play change   │
│        ├─────────────────────────────────────┤  decisions       │
│        │ 0:02 / 1:04   ⟲ ⟳   ⏮ ▶ ⏭   zoom   │                  │
├────────┴─────────────────────────────────────┴──────────────────┤
│ TIMELINE: ruler · track headers · filmstrip clips · waveforms · │
│ playhead with handle · changed clips outlined amber             │
└─────────────────────────────────────────────────────────────────┘
```

- **Viewer** is the hero. Black, 16px radius, the deep layered shadow below, no border.
- **Timeline sits under the viewer** (the version panel keeps the full right column), like every NLE:
  - a time ruler with second ticks;
  - track headers on the left (`V2`, `V1`, `A1`, name, kind icon);
  - video clips show **filmstrip thumbnails** from `/api/frame` (cached, lazy, one request in flight);
  - audio clips are green-tinted;
  - titles and captions are violet blocks on their own lane;
  - a white playhead line with a small rounded handle on the ruler;
  - zoom with the slider or pinch.
- **Right panel** is the version story: history at the top, then the selected version's changes and decisions. It plays the role Cardboard's agent chat plays: the running account of what happened.
- **Left rail** is narrow: branches, labels, + New branch.
- Below 900px, the right panel moves under the viewer and the timeline stays full width.

## Tokens

```css
--bg:        #000;      /* page, behind the app */
--app:       #0e0e0f;   /* the app surface */
--panel:     #141415;   /* panels, timeline */
--raise:     #1c1c1e;   /* selected rows, inputs, secondary buttons */
--hover:     #232325;
--ring:      0 0 0 .5px #ffffff14;   /* instead of borders */
--text:      #e6e6e6;  --muted: #8a8a8e;  --faint: #56565a;
--video:     #3a4a6e;  --audio: #1f8a5b (waveform #3ddc97);  --title: #6b5bd6;
--change:    #f0a73a;  /* changed in this version */
--bad:       #ff5c5c;  /* conflict */
--good:      #3ddc97;
--r-sm: 8px; --r: 12px; --r-lg: 16px;
--ease-out:    cubic-bezier(0.23, 1, 0.32, 1);
--ease-in-out: cubic-bezier(0.77, 0, 0.175, 1);
--lift: 0 14px 31px #0000001a, 0 55px 55px #00000017, 0 125px 75px #0000000d;
```

**Type:**

- UI text is a geometric sans: `Geist, Inter, system-ui`, 13px, weights 400 and 500 only.
- Titles use a light serif: `"Instrument Serif", "New York", ui-serif, Georgia`, weight 400, sizes 22–28px, tracking −0.01em. Use it for the timeline name, empty states and dialog titles, never for controls.
- Timecode and hashes use `Geist Mono, ui-monospace` with `font-variant-numeric: tabular-nums`, so numbers never shift as they change.

**Buttons:**

- Primary: white fill, black text, 10px radius, 32px tall. One per view (Merge, Create, Keep).
- Secondary: `--raise` fill, no border.
- Ghost: text only until hover.
- Chips (change kind, refs, counts) are pills with a tinted fill (`color-mix(in srgb, var(--change) 16%, transparent)`) and coloured text, never outlines.

## Motion (from emil-design-eng)

| Thing | Rule |
| --- | --- |
| Buttons, rows | `:active { transform: scale(.97) }`, 160ms `--ease-out` |
| Hover | Colour only, 150ms `ease`, inside `@media (hover: hover)` |
| Dialogs | Enter from `scale(.96)` + opacity 0 with `@starting-style`, 200ms `--ease-out`, centered origin |
| Popovers or menus | Scale from the trigger (`transform-origin` at the trigger), 150–200ms |
| BEFORE → AFTER tag | Crossfade with `filter: blur(2px)` mid-swap, 200ms |
| New version arriving in history | Slide in 8px + fade, 250ms, once |
| Keyboard actions (space, arrows, J/K/L) | **No animation.** Frame stepping is instant. |
| Playhead, scrub preview | Never eased: they follow the pointer or the clock exactly |
| Durations | UI under 300ms. Nothing starts from `scale(0)`. No `ease-in`. Only `transform`/`opacity`/`filter` animate. |
| `prefers-reduced-motion` | Drop movement and keep fades |

## Interaction rules

- **Space** plays and pauses. **← / →** step one frame; with **Shift**, one second. **J/K/L** shuttle. **I/O** mark a range.
- Hovering the timeline shows that exact frame in the viewer at once. Click seeks; dragging scrubs.
- "▶ Play change" plays the same moment in the old version and then the new one, with BEFORE and AFTER tags. The change list highlights the clip on the timeline (amber outline) on hover.
- Conflicts sit at the top of the version panel with a red count. Each one shows *this branch / merged in / before both*, with **Keep this branch's** as the primary button.
- Nothing jumps when data arrives: fixed heights for rows and the timeline, skeleton thumbnails at clip size, tabular numbers.
- Every name from a file goes in as text (`textContent`), never as HTML.

## Status

Built and checked in a browser: the layout above, ruler, track heads, filmstrip clips, audio waveforms (`/api/waveform`), amber outline on changed clips, zoom, frame stepping, hover and drag frame preview, play-the-change (each side capped at 8 s, BEFORE→AFTER blur swap), J/K/L shuttle, I/O range marks (`\` plays the range, `X` clears), merge and conflict decisions.

Reviewed with Emil's `review-animations` and `break-ui` standards. `break-ui` ran against a real worst-case repo (1,500 clips; long, emoji, Arabic, CJK and one-letter names; a 90-character branch name) and the fixes are in. Not run: `fix-layout-shift` (needs its recorder), and Safari/Firefox.

## Done means

- [ ] Run `/emil:review-animations` and `/emil:break-ui` and fix what they find.
- [ ] No layout shift while pieces, thumbnails or history load.
- [ ] Keyboard-only use works, and focus is visible (`outline: 1.5px solid #fff`).
- [ ] Check at 1440, 1024 and 390 px wide, on Chrome and Safari.
