# Experimental Premiere Overlay picture preview

This is a narrow local preview, separate from editable XML import and Adobe
export. It does not write a Premiere project, a VGit commit, or an audio mix.

Use a Premiere FCP7 XML export containing one enabled static Overlay clip
over a fully covered lower picture track. The selected half-open frame range
must equal the complete upper clip. For example, frames 48 through 119:

```sh
vgit premiere preview-overlay cut.xml -media-dir ./media \
  -start-frame 48 -end-frame 120 -o overlay-picture.mp4
```

The file must not already exist. Provide every used source by its exported
MP4 basename inside the specified directory. Original XML paths are not
opened. Sources are copied to bounded private staging. This preview requires
matching 1280×720, 24fps, untagged, progressive, square-pixel,
SDR video inputs. Embedded source audio is ignored; a timeline with an
authored audio edit is still unsupported and the output never contains audio. Only a static even-pixel vertical translation with
unit scale, no crop or rotation, and 100% opacity is accepted. A grade,
animation, additional active layer, transition, unsupported stream, missing
media, or unexpected field stops the preview rather than approximating it.

Premiere's full XML remains subject to the normal import checks. For exact
native rendering, editable effects, or the original audio mix, use the
licensed Adobe host. A local MP4 preview is not a native render receipt.
