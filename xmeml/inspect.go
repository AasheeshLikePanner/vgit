package xmeml

import (
	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

// Inspection describes the one sequence in an XML export. Compatible means
// VGit can import this interchange representation. It is not a claim about
// content Premiere omitted from the export or the availability of its media.
type Inspection struct {
	Sequence       string    `json:"sequence"`
	FrameRate      string    `json:"frame_rate"`
	DeclaredFrames int64     `json:"declared_frames"`
	VideoTracks    int       `json:"video_tracks"`
	AudioTracks    int       `json:"audio_tracks"`
	Clips          int       `json:"clips"`
	DisabledClips  int       `json:"disabled_clips"`
	Compatible     bool      `json:"compatible"`
	Blockers       []Issue   `json:"blockers"`
	Features       []Feature `json:"features"`
	Scope          string    `json:"scope"`
}

type Issue struct {
	Location string `json:"location"`
	Feature  string `json:"feature"`
	Detail   string `json:"detail,omitempty"`
}

func (e Issue) String() string {
	s := e.Location + ": " + e.Feature
	if e.Detail != "" {
		s += " (" + e.Detail + ")"
	}
	return s
}

// Inspect validates an interchange document without touching a VGit repository
// or opening any of the media paths embedded in it.
func Inspect(data []byte) (result *Inspection, err error) {
	err = tl.Safe(func() error {
		seq, files, err := parseXML(data)
		if err != nil {
			return err
		}
		audit := auditFeatures(seq, files, true)
		result = &Inspection{Sequence: seq.Name, DeclaredFrames: seq.Duration,
			Blockers: audit.blockers, Features: audit.features,
			Scope: "XML cuts only. Native Premiere fidelity, omitted features, and media availability are not checked."}
		if seq.Media.Video != nil && len(seq.Media.Video.Tracks) == 1 && seq.Media.Video.Tracks[0].Dissolve {
			result.Scope = "Bounded XML review: centered 25-frame video Cross Dissolve at the reported frame rate. Native Adobe fidelity and media availability are not checked."
		}
		if seq.Media.Video != nil && len(seq.Media.Video.Tracks) == 1 && seq.Media.Video.Tracks[0].EndBlack {
			result.Scope = "Bounded XML review: 19-frame video fade to black into a gap at 30 fps. Native Adobe fidelity and media availability are not checked."
		}
		if rate, err := seq.Rate.value(); err == nil {
			result.FrameRate = rate.String()
		}
		for _, group := range []struct {
			tracks *tracks
			count  *int
		}{
			{seq.Media.Video, &result.VideoTracks}, {seq.Media.Audio, &result.AudioTracks},
		} {
			if group.tracks == nil {
				continue
			}
			*group.count = len(group.tracks.Tracks)
			for _, tr := range group.tracks.Tracks {
				result.Clips += len(tr.Clips)
				for _, c := range tr.Clips {
					if !enabled(c.Enabled) {
						result.DisabledClips++
					}
				}
			}
		}
		if len(result.Blockers) == 0 {
			if _, err := importSequence(seq, files, nil, nil); err != nil {
				result.Blockers = append(result.Blockers, Issue{"sequence", "invalid timeline", err.Error()})
			}
		}
		result.Compatible = len(result.Blockers) == 0
		return nil
	})
	return result, err
}
