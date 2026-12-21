#!/usr/bin/env python3
"""Generate two original color clips and three small xmeml cuts."""
import argparse
from pathlib import Path
import subprocess
from xml.etree import ElementTree as ET


def write_cut(folder, name, opening_in, ending_out):
    root = ET.Element("xmeml", version="4")
    sequence = ET.SubElement(root, "sequence")
    offset = 25 - opening_in
    ET.SubElement(sequence, "name").text = "Two cuts"
    ET.SubElement(sequence, "duration").text = str(offset + ending_out)
    rate = ET.SubElement(sequence, "rate")
    ET.SubElement(rate, "timebase").text = "25"
    ET.SubElement(rate, "ntsc").text = "FALSE"
    media = ET.SubElement(sequence, "media")
    track = ET.SubElement(ET.SubElement(media, "video"), "track")

    for color, title, start, end, source_in, source_out in [
        ("red", "Opening", 0, offset, opening_in, 25),
        ("blue", "Ending", offset, offset + ending_out, 0, ending_out),
    ]:
        clip = ET.SubElement(track, "clipitem", id=f"clip-{color}")
        for tag, value in zip(
            ("name", "start", "end", "in", "out"),
            (title, start, end, source_in, source_out),
        ):
            ET.SubElement(clip, tag).text = str(value)
        source = ET.SubElement(clip, "file", id=color)
        path = folder / f"{color}.mp4"
        ET.SubElement(source, "name").text = path.name
        ET.SubElement(source, "duration").text = "50"
        ET.SubElement(source, "pathurl").text = path.as_uri()

    ET.indent(root, space="  ")
    ET.ElementTree(root).write(
        folder / f"{name}.xml", encoding="utf-8", xml_declaration=True
    )


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("folder", type=Path, help="a new folder for the demo")
    folder = parser.parse_args().folder.resolve()
    try:
        folder.mkdir()
    except FileExistsError:
        parser.error(f"choose a new folder; {folder} already exists")

    for color in ("red", "blue"):
        subprocess.run(
            [
                "ffmpeg", "-nostdin", "-hide_banner", "-loglevel", "error",
                "-f", "lavfi", "-i", f"color=c={color}:s=96x54:r=25:d=2",
                "-c:v", "libx264", "-pix_fmt", "yuv420p", str(folder / f"{color}.mp4"),
            ],
            check=True,
        )
    write_cut(folder, "base", 0, 25)
    write_cut(folder, "opening", 3, 25)
    write_cut(folder, "ending", 0, 21)
    print(folder)


if __name__ == "__main__":
    main()
