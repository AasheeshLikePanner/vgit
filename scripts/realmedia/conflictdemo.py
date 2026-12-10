#!/usr/bin/env python3
"""conflictdemo.py tears_of_steel_720p.mov OUTDIR   (VGIT=path/to/vgit)

Builds the prepared conflict demo with the real vgit binary: an editor (main)
and an agent (agent/tighten-dialogue) edit the same cut of Tears of Steel
(Blender Foundation, CC BY 3.0) and disagree four ways: a trim, a title, the
music and the grade. Every combination of choices is resolved by vgit and
rendered by vgit, then frame-counted. The grade is the one thing vgit cannot
draw: a stand-in for the editing app grades vgit's render and it is attached
with `vgit attach`, which is how a real app's render arrives.

Writes OUTDIR/demo.json (what vgit stored, positions on every track, every
combination's file) and OUTDIR/media/*.mp4 (web copies of vgit's renders).
"""
import array, itertools, json, math, os, shutil, subprocess, sys
from fractions import Fraction

from PIL import Image, ImageDraw, ImageFont

movie, out = os.path.abspath(sys.argv[1]), os.path.abspath(sys.argv[2])
VGIT = os.environ.get("VGIT", "vgit")
RATE = 24
os.makedirs(out, exist_ok=False)
work = os.path.join(out, "repo")
media_dir = os.path.join(out, "media")
os.makedirs(work)
os.makedirs(media_dir)
AGENT = "agent/tighten-dialogue"
GRADES = {  # what the stand-in app does for each look (vgit cannot draw these)
    "warm": "colorbalance=rm=.10:gm=.02:bm=-.10:rh=.06:bh=-.06",  # mid and bright tones only: black stays black
    "teal-orange": "colorbalance=rm=-.10:bm=.12:rh=.12:bh=-.12",
}


def run(*args, env=None, capture=False):
    e = dict(os.environ, **(env or {}))
    r = subprocess.run(args, cwd=work, env=e, text=True, capture_output=True)
    if r.returncode:
        sys.exit(f"{' '.join(args)} failed:\n{r.stdout}{r.stderr}")
    return r.stdout


def vgit(*args, author="editor"):
    return run(VGIT, *args, env={"VGIT_AUTHOR": author})


def title(name, text):
    """A lower third as the graphics department delivers it: a transparent still."""
    img = Image.new("RGBA", (1280, 720), (0, 0, 0, 0))
    d = ImageDraw.Draw(img)
    font = ImageFont.truetype("/System/Library/Fonts/Supplemental/Arial Bold.ttf", 34)
    w = d.textlength(text, font=font)
    d.rectangle([64, 588, 64 + w + 44, 648], fill=(16, 17, 14, 215))
    d.rectangle([64, 588, 70, 648], fill=(224, 238, 155, 255))
    d.text((92, 598), text, font=font, fill=(245, 243, 233, 255))
    p = os.path.join(work, name)
    img.save(p)
    return p


def rt(seconds):
    return {"OTIO_SCHEMA": "RationalTime.1", "rate": RATE, "value": round(seconds * RATE)}


def rng(start, dur):
    return {"OTIO_SCHEMA": "TimeRange.1", "start_time": rt(start), "duration": rt(dur)}


def clip(name, url, start, dur, effects=()):
    return {"OTIO_SCHEMA": "Clip.2", "name": name, "source_range": rng(start, dur), "effects": list(effects),
            "media_references": {"DEFAULT_MEDIA": {"OTIO_SCHEMA": "ExternalReference.1", "target_url": url}},
            "active_media_reference_key": "DEFAULT_MEDIA", "metadata": {}}


def gap(dur):
    return {"OTIO_SCHEMA": "Gap.1", "source_range": rng(0, dur)}


def volume(db):
    return {"OTIO_SCHEMA": "Effect.1", "name": "Volume", "effect_name": "Volume", "metadata": {"Resolve_OTIO": {
        "Effect Name": "Fairlight Clip Volume and Fades", "Enabled": True, "Parameters": [
            {"Parameter ID": "volume", "Parameter Value": db, "Key Frames": {}, "Variant Type": "Double"}]}}}


def grade(look):
    return {"OTIO_SCHEMA": "Effect.1", "name": "Color Corrector", "effect_name": "Color Corrector", "metadata": {"look": look}}


def cut(shot2_in, title_png, music_db, look):
    """The whole cut as an editor would export it: picture, title, music."""
    v1 = [clip("Shot 1", movie, 118, 3), clip("Shot 2 · dialogue", movie, shot2_in, 139.5 - shot2_in),
          clip("Shot 3", movie, 145, 4, [grade(look)] if look else [])]
    v2 = [gap(0.25), clip("Lower third", title_png, 0, 2.5)]
    a2 = [clip("Music", movie, 660, 9.5, [volume(music_db)])] if music_db is not None else []
    tl = {"OTIO_SCHEMA": "Timeline.1", "name": "Tears of Steel", "metadata": {}, "tracks": {
        "OTIO_SCHEMA": "Stack.1", "metadata": {}, "children": [
            {"OTIO_SCHEMA": "Track.1", "name": "V1", "kind": "Video", "children": v1, "metadata": {}},
            {"OTIO_SCHEMA": "Track.1", "name": "V2", "kind": "Video", "children": v2, "metadata": {}},
            {"OTIO_SCHEMA": "Track.1", "name": "A2", "kind": "Audio", "children": a2, "metadata": {}}]}}
    with open(os.path.join(work, "cut.otio"), "w") as f:
        json.dump(tl, f)


base_title = title("title-base.png", "Tears of Steel")
ed_title = title("title-editor.png", "Directed by Ian Hubert")
ag_title = title("title-agent.png", "Dir. Ian Hubert")

cut(133.5, base_title, -4, None)
vgit("init", "cut.otio")
vgit("save", "-m", "Shared cut")
head = lambda rev: vgit("log", rev, "-n", "1").split()[0]
base = head("main")
vgit("try", AGENT)
cut(3287 / 24, ag_title, None, "teal-orange")  # through the first word; no music; teal-orange
vgit("save", "-m", "Tighten the dialogue, credit the director, drop the music, teal-orange grade", author="trim-agent")
vgit("switch", "main")
cut(3260 / 24, ed_title, -10, "warm")
vgit("save", "-m", "Tighten the pause, credit the director, music down 6 dB, warm grade")
editor, agent = head("main"), head(AGENT)
vgit("bring", AGENT)
merge = head("main")
conflicts = json.loads(vgit("conflicts", "-json"))
print(f"{len(conflicts)} conflicts:", [(c["kind"], c.get("field")) for c in conflicts])


def layout(rev):
    """Each track's clips at their timeline positions, from vgit's own export."""
    p = os.path.join(out, f"layout-{rev}.otio")
    vgit("checkout", rev, p, "-force")
    show = json.loads(vgit("show", "-json", rev))
    by_name = {}
    for iid, it in show["timeline"]["items"].items():
        by_name.setdefault(it.get("name"), []).append(iid)
    tracks = []
    for tr in json.load(open(p))["tracks"]["children"]:
        t, clips = Fraction(0), []
        for ch in tr["children"]:
            r = ch["source_range"]["duration"]
            d = Fraction(round(r["value"])) / Fraction(r["rate"]).limit_denominator(1001)
            if ch["OTIO_SCHEMA"].startswith("Clip"):
                ids = by_name.get(ch["name"], [])
                clips.append({"name": ch["name"], "item": ids[0] if len(ids) == 1 else None,
                              "start": round(float(t), 3), "dur": round(float(d), 3)})
            t += d
        tracks.append({"track": tr["name"], "clips": clips})
    os.remove(p)
    c = show["commit"]
    return {"version": rev, "author": c["author"], "agent": bool(c.get("agent")), "message": c["message"], "tracks": tracks}


def frames(p):
    return int(run("ffprobe", "-v", "error", "-count_frames", "-select_streams", "v:0", "-show_entries",
                   "stream=nb_read_frames", "-of", "csv=p=0", p).strip())


def render(rev, name, look=None, shot3=None):
    """vgit's render; where the version has a grade, the stand-in app grades
    shot 3 and vgit plays the app's frames from then on."""
    raw = os.path.join(work, f"{name}.raw.mp4")
    vgit("render", rev, "-o", raw)
    final = raw
    if look:
        app = os.path.join(work, f"{name}.app.mov")
        a, b = shot3
        run("ffmpeg", "-v", "error", "-y", "-i", raw, "-vf", f"{GRADES[look]}:enable='between(t,{a},{b})'",
            "-c:v", "prores_ks", "-profile:v", "1", "-c:a", "pcm_s16le", app)
        vgit("attach", rev, app, "-from", "0", "-app", "stand-in grade")
        left = json.loads(vgit("changed", rev, "-json"))["to_render"]
        assert not left, f"{name}: still needs the app for {left}"
        final = os.path.join(work, f"{name}.mp4")
        vgit("render", rev, "-o", final)
    n = frames(final)
    want = round(sum(c["dur"] for c in layout(rev)["tracks"][0]["clips"]) * RATE)
    assert n == want, f"{name}: {n} frames, want {want}"
    web = os.path.join(media_dir, f"{name}.mp4")
    run("ffmpeg", "-v", "error", "-y", "-i", final, "-vf", "scale=960:-2", "-c:v", "libx264", "-crf", "26",
        "-preset", "slow", "-c:a", "aac", "-b:a", "128k", "-movflags", "+faststart", web)
    # a filmstrip for the timeline: one 112x63 frame per second, side by side
    run("ffmpeg", "-v", "error", "-y", "-i", final, "-vf", f"fps=1,scale=112:63,tile={math.ceil(n / RATE)}x1",
        "-frames:v", "1", "-q:v", "5", os.path.join(media_dir, f"{name}.jpg"))
    return n


def shot3(lay):
    c = lay["tracks"][0]["clips"][2]
    return c["start"], round(c["start"] + c["dur"], 3)


versions = {"base": layout(base), "editor": layout(editor), "agent": layout(agent)}
versions["base"]["branch"], versions["editor"]["branch"], versions["agent"]["branch"] = "main", "main", AGENT
looks = {"editor": "warm", "agent": "teal-orange"}
for k, lay in versions.items():
    lay["frames"] = render(lay["version"], k, looks.get(k), shot3(lay))
    print(k, lay["frames"], "frames")

# What each conflict is about, from the item and field vgit reported.
names = {iid: it.get("name") for iid, it in json.loads(vgit("show", "-json", editor))["timeline"]["items"].items()}
kinds = {"Shot 2 · dialogue": "Trim", "Lower third": "Title", "Music": "Music", "Shot 3": "Grade"}
for c in conflicts:
    c["what"] = kinds.get(names.get(c["item"]), c.get("field", c["kind"]))
conflicts.sort(key=lambda c: ["Trim", "Title", "Music", "Grade"].index(c["what"]))

# Where the spoken line in shot 2 starts: the first 0.1 s window of voice-band
# sound 12 dB over the room tone, measured from the master.
pcm = subprocess.run(["ffmpeg", "-v", "error", "-ss", "133.5", "-t", "6", "-i", movie, "-vn", "-af",
                      "highpass=f=300,lowpass=f=3400", "-ac", "1", "-ar", "8000", "-f", "s16le", "-"],
                     capture_output=True, check=True).stdout
import array, math
smp = array.array("h", pcm)
line = next(133.5 + i / 8000 for i in range(0, len(smp), 800)
            if 20 * math.log10(max(1, math.sqrt(sum(x * x for x in smp[i:i + 800]) / 800)) / 32768) > -32)
ed_in, ag_in = float(Fraction(conflicts[0]["ours"])), float(Fraction(conflicts[0]["theirs"]))
said = lambda t: f"starts {t - line:.2f} s into the spoken line" if t > line else f"keeps the whole line ({line - t:.2f} s before it)"
sides = {  # each side in plain words, from the cut each side saved (see cut() above)
    "Trim": {"base": "Shot 2 started at 133.50 s", "main": f"Shot 2 at {ed_in:.2f} s: {said(ed_in)}", "agent": f"Shot 2 at {ag_in:.2f} s: {said(ag_in)}"},
    "Title": {"base": "“Tears of Steel”", "main": "“Directed by Ian Hubert”", "agent": "“Dir. Ian Hubert”"},
    "Music": {"base": "Music at -4 dB", "main": "Music down to -10 dB", "agent": "Music removed"},
    "Grade": {"base": "No grade", "main": "Warm grade", "agent": "Teal-orange grade"},
}
for c in conflicts:
    c["sides"] = sides[c["what"]]

combos = {}
for picks in itertools.product(("ours", "theirs"), repeat=len(conflicts)):
    key = "".join("m" if p == "ours" else "a" for p in picks)
    branch = f"choose-{key}"
    vgit("branch", branch, merge)
    vgit("switch", branch)
    for c, p in zip(conflicts, picks):
        vgit("resolve", c["id"], p)
    rev = head(branch)
    lay = layout(rev)
    look = looks["editor" if picks[[c["what"] for c in conflicts].index("Grade")] == "ours" else "agent"]
    lay["frames"] = render(rev, f"choose-{key}", look, shot3(lay))
    combos[key] = lay
    print(branch, lay["frames"], "frames")
vgit("switch", "main")
run(VGIT, "fsck")

# The music's waveform for the timeline: peak level every 1/20 s of the source,
# before the clip's own volume (the page scales it by each version's gain).
pcm = subprocess.run(["ffmpeg", "-v", "error", "-ss", "660", "-t", "9.5", "-i", movie, "-vn", "-ac", "1", "-ar", "8000",
                      "-f", "s16le", "-"], capture_output=True, check=True).stdout
m = array.array("h", pcm)
peaks = [round(max(abs(x) for x in m[i:i + 400]) / 32768, 3) for i in range(0, len(m) - 399, 400)]

json.dump({"rate": RATE, "line_starts": round(line, 2), "merge": merge, "music_peaks": peaks,
           "music_gain": {"base": -4, "editor": -10, "agent": None}, "agent_branch": AGENT, "versions": versions, "conflicts": conflicts, "combos": combos,
           "grade_by": "stand-in for the editing app (ffmpeg colorbalance), attached with vgit attach"},
          open(os.path.join(out, "demo.json"), "w"), indent=1)
print("ok")
