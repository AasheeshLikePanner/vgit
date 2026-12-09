# vgit: research notes and proposed architecture

> Status: research done, no code yet. Date: 2026-12-09.
> Goal: open-source answer to Cardboard Hard Problem #10 ("Version Control").

---

## 0. TL;DR

- **The problem, as Cardboard frames it:** git's primitives don't map onto video. Their open questions are *what a timeline diff looks like* and *how to show a conflict so an editor can resolve it without knowing git*. Storage, smart rendering and cloud sync are not the hard part.
- **The bar today is low.** Both existing open-source tools break on the most common case, ripple edits. Details in section 1.
- **Our angle:** an **intent-preserving, ripple-aware three-way merge** for timelines. Conflicts are stored as data, so a merge never blocks. Every agent works on its own branch, so humans and agents never wait on a lock. A diff is something you can **play**, not only read.
- **What proves it:** property-based tests and fuzzing (hundreds of thousands of random concurrent edits with zero sync violations), plus a round trip through DaVinci Resolve with real exports.

---

## 1. Who already did what (verified by reading code and papers)

| Prior art | What it does | Where it stops (our opening) |
|---|---|---|
| **vedit** (`explicit09/vedit`, Rust, 6★, last commit May 2026) | Snapshots OTIO timelines. Diffs by matching clips (strong and weak matches, with a longest-increasing-subsequence pass to find moves). Has bisect and an auto-commit watcher for Resolve. | **Merge conflicts at track granularity.** I read `merge.rs`: if both sides touch the same track at all, that's a conflict. Its alternative path conflicts whenever both sides change the same clip ID. Time is stored as `f64`. It has no ripple model, no anchors, and no sync checks. |
| **vit** (`LucasHJin/vit`, Python, 742★) | Splits a Resolve timeline into domain JSON files (cuts, color, audio, …) and merges with git. Gemini helps resolve conflicts and writes commit messages. | Items carry **absolute** `record_start_frame`/`record_end_frame`, so a trim on one branch becomes a line conflict with every clip after it, or silently desyncs. Merge correctness depends on an LLM. It doesn't accept outside PRs. |
| **Cassette-Editor** (arXiv 2610.37690, Oct 2026) | One timeline semantics shared by humans and agents. A gapless main storyline, connected clips anchored to frames, and an executor that derives dependent timing. A 110-rule validator checks every write. The full harness passed 92/93 tasks; basic tools passed 48/93. | **Concurrency is a write lease:** while an agent runs, human edits are refused. Branching exists only as "undo and then edit". There's no parallel work and no merge. **We fill exactly that gap.** |
| **EditDuet** (SIGGRAPH '25) | Editor and Critic LLM agents build a B-roll sequence from a small operation set (`add`, `remove`, `move`, `switch`). | Agents only. No versioning, no human in the loop, no conflicts. Useful as an example of an agent operation set. |
| **Premiere Pro OTIO** (Adobe beta, Oct 2024 onward) | Exports and imports cut list, source in/out, tracks, linear speed, and sequence and clip markers. | Still beta as of 2025–26. **Clip names don't survive a Premiere → OTIO → Premiere round trip.** No multicam. Effects and transitions aren't listed as supported. |
| **DaVinci Resolve OTIO** (≥ 18.5) | Native `.otio` and `.otioz` export and import. Free version included. | Tracks come back in reverse order in some importers. Retimes show up as `TimeEffect`. **Our best source of real test data.** |
| **Audio re-conform tools** (Conformalizer, EdiLoad, Titan, VirtualKaty, Matchbox) | Film and TV post already "diffs video": compare old and new picture EDLs, produce a *change list*, then trim, expand or move the audio session to match the new cut. | Picture → sound only, one direction, no branches, a proprietary tool for each DAW. **Proof that ripple-aware timeline diff is a real, paid-for need.** Their change list is the vocabulary editors already know. |
| **Figma branching** | Branch a file, review, merge everything at once (no picking individual changes), checkpoint before each merge. | Shows designers accept branches when the UI hides git. Merge is coarse. |
| **Ink & Switch Upwelling / Patchwork** | "Drafts" as light branches with an intent title. Other open drafts automatically rebase onto each merge. Deletions shown as a mark you hover, not strikethrough. Accept or reject per draft. | Built for text. Their finding: automatic merge is simplistic and semantic conflicts need a human. That shapes our UI. |

**Conclusion:** nobody has (a) a merge that handles ripple and anchors correctly, (b) humans and agents working in parallel without locks, or (c) diffs you can watch. Those three are the project.

---

## 2. Reading list: what to take from each

### Merge theory
1. **Khanna, Kunal, Pierce: "A Formal Investigation of Diff3"** (FSTTCS 2007) — https://www.cis.upenn.edu/~sanjeev/papers/fsttcs07_diff3.pdf
   *Take:* many natural intuitions about diff3 are false, for example "edits in separate regions never conflict." So we don't trust intuition: we state our merge properties and test them.
2. **Mimram & Di Giusto: "A Categorical Theory of Patches"** (2013) — https://arxiv.org/abs/1311.3903 (the theory behind Pijul)
   *Take:* model a merge as a pushout. When two patches conflict, extend the data model so the conflicted state is still a valid object. That's the theory for "conflicts as data."
3. **Jujutsu conflict docs** — https://docs.rs/crate/jj-cli/0.41.0/source/docs/technical/conflicts.md
   *Take:* store a conflict as an odd-length list of add and remove terms (`A + (C − B)`). Simplify algebraically. Conflicts never block an operation, and a resolution carries over through rebases. **This is our conflict representation**, applied per field of a clip instead of per file hunk.
4. **Dolt cell-level three-way merge** — https://www.dolthub.com/blog/2020-07-15-three-way-merge
   *Take:* merge row by row on the key, then field by field. Delete vs modify is a conflict; the same column set to two different values is a conflict; everything else merges. Conflicts live in a side table with all three versions. **This is our rule for merging clip properties.**
5. **Apel et al.: "Semistructured Merge"** (FSE 2011) — https://www.se.cs.uni-saarland.de/publications/docs/FSE2011.pdf; JDime — https://www.se.cs.uni-saarland.de/projects/jdime/
   *Take:* use structured merge where structure exists and fall back to simpler merges elsewhere. Ordered and unordered children need different rules: a storyline is ordered, effect parameters are unordered.
6. **Weidner & Kleppmann: "The Art of the Fugue"** (TPDS 2025) — https://arxiv.org/abs/2305.00583
   *Take:* when two people insert at the same point, a naive list merge interleaves their items. Both branches inserting a run of clips at the same cut is that exact case, so **keep each side's insert run together** (one run first, then the other, never alternating).
7. **GumTree** (Falleri et al., ASE 2014) — https://www.labri.fr/perso/xblanc/data/papers/ASE14.pdf
   *Take:* match top-down on structure, then bottom-up. A *move* is a first-class edit action. Use it for nested and compound clips.
8. **Plastic SemanticMerge** — https://docs.plasticscm.com/semanticmerge/intro-guide/semanticmerge-intro-guide
   *Take:* track entities by identity no matter where they sit. When two branches move the same item to different places, report a "divergent move" as its own conflict type.

### Creative-tool version control (UX)
9. **Ink & Switch, Upwelling** — https://www.inkandswitch.com/upwelling/ and Kleppmann's write-up https://martin.kleppmann.com/2023/03/09/upwelling-version-control-for-writers.html
10. **Ink & Switch, Universal Version Control / Patchwork** — https://www.inkandswitch.com/universal-version-control/
11. **Figma branching** — https://help.figma.com/hc/en-us/articles/360063144053
12. **Jujutsu** in general: snapshot automatically on save, no staging area. Editors never "commit."

### Timeline data models
13. **OTIO timeline structure and time ranges** — https://opentimelineio.readthedocs.io/en/v0.15/tutorials/otio-timeline-structure.html
    Stack → Track → Clip/Gap/Transition. A transition uses media from both neighbours without changing track length. Nested compositions act like clips.
14. **FCPXML spine and anchors** (Apple DTD archive) — https://developer.apple.com/library/archive/documentation/Miscellaneous/Conceptual/LegacyDTDsFinalCutPro/FCPXMLDTDv1.7/FCPXMLDTDv1.7.html and https://fcp.cafe/developers/fcpxml/
    **The best existing ripple-safe model:** a gapless primary storyline, and connected items with an `offset` into their parent and a non-zero lane. Ripple and delete in the storyline carry connected clips along automatically.
15. **Cassette-Editor** — https://arxiv.org/abs/2610.37690
    Placement is writable, frame ranges are derived. Agents read with a version and write patches against that version. A validator rulebook checks every write. **Read it end to end: it's the closest prior art.**

### Industry workflow (domain vocabulary)
16. **Sound On Sound: conforming and re-conforming in Pro Tools** — https://www.soundonsound.com/techniques/conforming-re-conforming-pro-tools
17. **Adobe Premiere OTIO thread** — https://community.adobe.com/announcements-732/now-released-otio-import-and-export-311699

### Agents
18. **EditDuet** — https://arxiv.org/html/2509.10761v1
19. **LAVE** (LLM agent video editing, 2024) — https://arxiv.org/html/2402.10294v1

---

## 3. North star (plain words)

> **A human and any number of AI agents edit the same video at the same time, each on their own branch. Anyone can see exactly what changed, watch the change, and merge it, without ever breaking sync.**

### "It works" = this acceptance test passes end to end
1. Export a real 10–20 minute interview edit from DaVinci Resolve as `.otio`, then run `vgit import`.
2. **Agent A** (over MCP) branches `tighten` and removes 12 silences on the storyline.
   **Agent B** branches `broll` and adds 6 B-roll cutaways anchored to spoken words.
   **The human** branches `music` and adds a music bed and 4 sound effects on cuts.
   All three happen in parallel with no locks.
3. `diff main tighten` lists editorial operations ("removed 0:42.10–0:43.05, everything after rippled −0.95s"). Each operation has a **before/after clip you can play**.
4. Merge all three. B-roll and sound effects stay on their words and cuts even though `tighten` removed time before them. Exactly the deliberately planted conflicts come up as cards (for example, `tighten` cut a span that `broll` anchored into). Nothing else conflicts.
5. Export the merged `.otio` and import it into Resolve. It plays, and the anchored items sit where the people who placed them intended.

---

## 4. Architecture

```
              ┌────────────── adapters ───────────────┐
 Resolve .otio│ OTIO JSON (native Go)  FCP7 XML/FCPXML │ (via Python otio, import only)
              └──────────────┬────────────────────────┘
                             ▼
                 Canonical timeline model (Go)
          storyline (ordered IDs) + anchored items + props
                             │
     ┌───────────┬───────────┼────────────┬──────────────┐
     ▼           ▼           ▼            ▼              ▼
  object store  diff →    3-way merge   sync/intent    preview
  (hash, DAG)   op script (seq+fields)  checker        renderer (ffmpeg, proxies,
     │                     conflicts                    only the changed spans)
     └──────────── as data ──────────────────────────────┘
                             │
          ┌──────────────────┼──────────────────┐
          ▼                  ▼                  ▼
        CLI            MCP / HTTP API      local web UI
     (devs, CI)        (agents)            (editors: drafts, diff, conflict cards)
```

### 4.1 Canonical model (the core decision)
- **Time:** integer frames at the timeline's rate for placement, and exact rationals (`int64 num/den`) for source time. **No floats anywhere.** vedit uses `f64`; we don't.
- **Storyline:** an *ordered list of item IDs*. Each item has a duration. **Positions are derived, never stored.** That's what makes ripple automatic: a trim changes one duration, and every later position follows.
- **Anchored items** (B-roll, audio, titles, sound effects): `anchor = (parentID, offsetInParentSourceTime, lane)`, modelled on FCPXML connected clips. When the parent moves or ripples, the child moves with it. If the parent is deleted, the child is orphaned, which becomes a conflict or warning.
- **Importing OTIO's free tracks:** OTIO has no anchors, so import applies these rules in order. Each rule is deterministic and uses no tuned duration threshold:
  1. **Storyline = the lowest video track (V1).** Gaps on V1 become explicit `gap` items in the storyline, as Final Cut does.
  2. **Linked sync sound:** an audio item with the same media and the same record range as a V1 clip is anchored to that clip at offset 0 and marked `linked`. This is the dialogue case, and it's the most common one.
  3. **Spans at most one storyline cut:** anchor it to the storyline item under its start frame, and mark it `anchor.inferred = true`. This covers B-roll, sound effects and titles.
  4. **Spans two or more storyline cuts** (music beds, room tone): mark it `floating` and position it against the timeline origin. **Floating items are where sync risk lives.** We flag them; we don't guess.
  Each rule gets a unit test built from a real Resolve export.
- **Identity:** each item gets a stable ID on first import, written into OTIO `metadata.vgit.id` on export. If an app drops the metadata on round trip (Premiere drops even clip names), fall back to a **matcher**: same media hash, overlapping source range, and order preserved via the longest-increasing-subsequence idea vedit uses. Each match carries a confidence score that the UI shows.
- **Unknown data** (effect params, color, app-specific metadata) is kept as opaque JSON fields. They merge field by field like Dolt, but we never *interpret* them.

### 4.2 Diff = operation script
Operations, in the vocabulary editors already use from change lists: `insert`, `delete`, `trim(in|out, Δ)`, `move`, `slip`, `retime`, `replace-media`, `set(path, old, new)`, `anchor/detach`, `transition±`. A diff comes from matching IDs, plus GumTree-style matching for nested items. Every operation records its **ripple delta**, so the UI can say "everything after rippled −0.95s."

### 4.3 Three-way merge
1. **Storyline order:** a three-way merge of ID lists that handles moves. When both sides insert at the same point, keep each side's run together (the Fugue lesson). Two branches moving the same item to different places is a **divergent move** conflict.
2. **Item fields:** Dolt-style, one cell per field. **The in-edge and out-edge of a trim are separate cells**, so one side trimming the head and the other trimming the tail merges cleanly, while both changing the same edge differently conflicts.
3. **Anchors:** children follow their parent automatically. Parent deleted on one side while a child was added or modified on the other is an `orphan` conflict. Anchor offset pointing into media that a trim removed is an `anchor-out-of-range` conflict.
4. **Conflicts are data** (jj-style add/remove terms per cell). The merge always produces a commit. Conflicted cells render as "pick A / pick B / both." Agents and humans can keep working on top, and a resolution carries over through later rebases.

### 4.4 Intent / sync checker (the novel piece)
After a merge, check this invariant: **every timing relation the authoring branch created still holds in the merged result.**
Examples: a sound effect aligned to frame F of clip X; a floating music hit aligned to a cut; two items that started together.
For each item a branch added or touched, record its *witnesses*: the storyline item and source frame under its start and end in that branch. After the merge, re-resolve the witnesses. A drift above 0 frames is a **sync warning** showing where it is and by how much. This is what neither vit nor vedit can do, and it's the thing re-conform tools are paid to fix.

### 4.5 Storage
- A content-addressed object per item and per storyline, plus a commit DAG. Canonical JSON hashed with BLAKE3. A commit is KB; branching is O(1).
- **Media is never copied.** It's referenced by content hash plus path hints. Report missing media and relink by hash. (The earlier "dedup GB benchmark" is the minimum any tool does, not a feature.)
- **Relink cost:** hashing every candidate file in full is slow on big folders. Pre-filter on `(size, hash of first and last 1 MiB)`, then confirm with a full BLAKE3 hash.
- **Where hash identity breaks:** proxies, re-wrapped files (same essence, new container) and transcodes get a new hash. Fall back to matching by `(duration, start timecode, reel/tape name)`, the way editing apps relink, and show the user the match for confirmation.
- **Media missing at import:** OTIO only holds a `target_url`. If the file isn't there, we can't hash it yet, so its identity is `path:<url>` until it's found, then upgraded to the hash.

### 4.6 Agent interface (MCP and HTTP)
- `read_timeline(ref) → {version, items, derived_positions}`
- `branch(name, intent)`, then `apply(ops, base_version)`. Optimistic concurrency like Cassette, **but per branch, so no lease.**
- `diff(a, b)`, `merge(from, into) → {commit, conflicts[], sync_warnings[]}`, `resolve(conflict_id, choice)`
- **Validator rules** (Cassette-style) run on every write: no overlaps in the storyline, anchors in range, durations > 0, media resolvable.

### 4.7 Human interface
- A local web UI served by the same Go binary. Branches appear as **"drafts" with an intent title** (Upwelling). Other drafts get "update available" after any merge.
- A timeline diff view: two lanes, operations coloured by type, ripple shown as a shaded shift.
- **Playable diff:** for each operation, render ±3 s before/after from cached proxies, keyed by `(mediaHash, range, opsHash)`.
- Conflict cards show both outcomes as short previews, and the user picks one.

---

## 5. Hard limits and edge cases (be honest)

| # | Case | Handling |
|---|---|---|
| 1 | IDs lost on round trip (Premiere drops clip names; Resolve's ID behaviour is untested) | Matcher with confidence. **Test this on day 1–2 with real exports.** |
| 2 | Floating items (music beds) have no true anchor | Flag as sync-risk. Never auto-guess silently. |
| 3 | Transitions need both neighbours plus handle media beyond the trim | A transition is an item in the storyline between two IDs. A trim that eats its handles is a conflict. |
| 4 | Speed changes / retime: timeline duration ≠ source duration | Store the speed as a rational. Derive duration. Retime plus trim on the same clip is a conflict. |
| 5 | Nested / compound clips, multicam | v1: treat a nest as one opaque item with its own sub-timeline. Multicam is out of scope (Premiere's OTIO doesn't support it either). |
| 6 | Mixed frame rates (23.976 vs 25) | Rationals throughout. Conform to the timeline rate only at derive time. Round with an explicit rule and test it. |
| 7 | Editing app open during checkout | The app would overwrite our file on save. Detect a lock or recent write and refuse. Import/export is explicit in v1. |
| 8 | Absolute media paths differ across machines | Hash-addressed media plus relink. |
| 9 | Opaque effects and colour | Field-level merge, never interpreted. A conflict shows raw params. |
| 10 | Track reordering vs track adds | Tracks become lanes on anchors. Lane collisions after merge get auto-bumped with a warning. |
| 11 | Same change made on both sides | Treat as resolved (Git and jj semantics). Know that it's lossy in edge cases (jj issue #6369). |
| 12 | Diff3-style surprises | Don't reason about them; test with property tests. |
| 13 | Scale (2-hour docs, 5k+ items) | Diff/merge must be ~O(n log n). Benchmark merges on 10k-item timelines in under 100 ms. |

**Out of scope for v1:** smart render / GOP stream-copy, S3 sync, `.prproj`/`.aep` parsing, real-time co-editing (CRDT), After Effects.

---

## 6. How we prove it isn't slop
1. **Property tests** (Go `testing/quick` or `rapid`): random base timeline, random concurrent edit scripts on 2–3 branches, then merge and check:
   - The merge is deterministic.
   - Where there's no conflict, it's commutative up to the documented tie-break.
   - No edit is lost on a clean merge.
   - Anchored items keep their offsets.
   - The storyline stays gapless.
   - Every sync warning is real, and every real drift is warned.
   Target: **100k+ random merges per CI run, zero violations.**
2. **Round-trip corpus:** real Resolve and Premiere OTIO exports, with `import → export → import` producing identical results.
3. **Benchmark table** against vit and vedit on the same scenarios: number of false conflicts, number of silent desyncs, and merge time.
4. **Essay:** "Why `git merge` breaks video timelines," with GIFs of ripple desync in naive merges and our fix.

---

## 7. 14-day plan (2:30–6:30 PM blocks)

**Milestone gate:** days 1–10 are **Milestone 1**: the engine, the fuzzer, and the benchmark against vit and vedit. No HTML, CSS or ffmpeg work until the fuzzer passes 100k random merges with zero violations. If the engine runs late, the UI shrinks; the engine's correctness doesn't. The engine plus the benchmark table is a strong release even without a UI.

Concurrent inserts at the same cut: for v1 use one deterministic rule, "target branch's run first, then the incoming run," and document it. That gives the Fugue property (runs never interleave) without implementing a list CRDT.

| Days | Deliverable |
|---|---|
| 1–2 | Export 3–4 real timelines from Resolve. Test whether IDs and metadata survive a round trip. Go OTIO reader/writer with rational time. |
| 3–4 | Canonical model, anchor inference, derived positions, validator rules. |
| 5–6 | Diff to operation script (matcher plus moves), with CLI `diff`. |
| 7–9 | Three-way merge (sequence, fields, anchors), conflicts as data, sync checker. **Property tests and fuzzer.** |
| 10 | Object store, commit DAG, branches, CLI. MCP server wrapping the same core. |
| 11–12 | Local web UI: drafts, diff lanes, conflict cards. Proxy plus span previews via ffmpeg. |
| 13 | Run the acceptance test (section 3) end to end. Benchmark against vit and vedit. |
| 14 | README, demo GIF, essay. |

---

## 8. Open questions to settle on day 1
- Does Resolve's OTIO export keep custom `metadata` on clips across a round trip? (This decides how much the matcher has to carry.)
- Anchor inference on import: anchor to the clip under the start frame, or to the nearest cut? Test on real edits.
- How to tie-break concurrent inserts at the same cut: by branch name, author, or timestamp? It must be deterministic and documented.

---

## 9. Code layout (Milestone 1)

Keep it to four packages. Add `mcp/` and `ui/` only after the gate in section 7 is passed.

```
vgit/
  go.mod
  cmd/vgit/main.go        # CLI: import, export, diff, merge, log, branch
  otio/                   # OTIO JSON <-> timeline.Timeline, lossless for unknown fields
  timeline/               # model, derive positions, validate, diff, merge, sync check
    rat.go  model.go  derive.go  validate.go  diff.go  merge.go  sync.go
    merge_prop_test.go    # the fuzzer: the most important file in the repo
  store/                  # content-addressed objects, commits, refs (files under .vgit/)
  testdata/resolve/       # real exports, plus their round-trip goldens
```

Core types (a starting point, not frozen):

```go
// Rat is an exact rational. Always normalized: Den > 0, gcd(Num, Den) == 1.
// ponytail: int64 overflows past ~10^9 frames at 1/1001 rates; switch to big.Rat if a test ever hits it.
type Rat struct{ Num, Den int64 }

type ItemID string  // UUID, written to OTIO metadata.vgit.id on export
type MediaID string // "b3:<hex>" (BLAKE3) or "path:<url>" until hashed

type Timeline struct {
	Rate      Rat               // frames per second, e.g. {24000, 1001}
	Storyline []ItemID          // ordered; positions are DERIVED, never stored
	Items     map[ItemID]*Item  // storyline items + anchored items
	Media     map[MediaID]Media // path hints, duration, start timecode, reel
	Extra     map[string]json.RawMessage // unknown OTIO fields, round-tripped
}

type Kind uint8 // Clip, Gap, Transition, Generator(title)

type Item struct {
	ID     ItemID
	Kind   Kind
	Media  MediaID // empty for Gap/Generator
	In     Rat     // source in, seconds   } trim edges are separate
	Out    Rat     // source out, seconds  } merge cells
	Speed  Rat     // 1/1 = normal; timeline duration = (Out-In)/Speed
	Anchor *Anchor // nil => lives in Storyline
	Props  map[string]json.RawMessage // effects, color, volume: opaque, merged per key
}

type Anchor struct {
	Parent ItemID
	Offset Rat // into the parent's source time, so it survives ripple
	Lane   int // +video above, -audio below (FCPXML convention)
	How    AnchorHow // Explicit, Linked, Inferred, Floating
}

type Op struct { // one editorial operation in a diff
	Kind   OpKind // Insert, Delete, TrimIn, TrimOut, Move, Retime, Set, Anchor, Detach
	Item   ItemID
	Field  string // for Set: props key
	Old    any
	New    any
	Ripple Rat // how much everything after this op shifted on the timeline
}

type Conflict struct { // stored in the commit; a merge never blocks
	Kind   ConflictKind // SameCell, DeleteVsModify, DivergentMove, Orphan, AnchorOutOfRange
	Item   ItemID
	Field  string
	Base, Ours, Theirs json.RawMessage
}

type SyncWarning struct {
	Item   ItemID
	Branch string // which branch's intent drifted
	Drift  Rat    // seconds; any non-zero value is reported
	At     Rat    // timeline time in the merged result
}

func Derive(t *Timeline) map[ItemID]Range                       // timeline placement for every item
func Diff(a, b *Timeline) []Op
func Merge(base, ours, theirs *Timeline) (*Timeline, []Conflict, []SyncWarning)
```

Fuzzer invariants (`merge_prop_test.go`, using `pgregory.net/rapid`). Each is one property:
1. `Merge(b, x, b) == x` and `Merge(b, b, x) == x`
2. `Merge(b, x, x) == x`
3. Storyline after merge is gapless, has no duplicate IDs, and every anchor parent exists or is reported as an `Orphan` conflict.
4. With no conflicts, every op from both sides' `Diff` against base is present in `Diff(base, merged)`.
5. Every anchored item keeps its `Offset` unless a conflict names it.
6. `SyncWarning` set == the set of items whose witnesses actually moved (computed independently by brute force).
7. Determinism: same inputs give byte-identical output.
