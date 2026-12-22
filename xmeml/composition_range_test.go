package xmeml

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/AasheeshLikePanner/vgit/otio"
)

func TestExportRefusesTrimmedOTIOCompositions(t *testing.T) {
	// Ten frames selected from a 30-frame video. Replacing a trimmed track
	// (or its enclosing stack) with the complete cut would expose 20 frames.
	rt := func(v int) map[string]any {
		return map[string]any{"OTIO_SCHEMA": "RationalTime.1", "value": v, "rate": 30}
	}
	rng := func(start, dur int) map[string]any {
		return map[string]any{"OTIO_SCHEMA": "TimeRange.1", "start_time": rt(start), "duration": rt(dur)}
	}
	for _, tc := range []struct {
		label        string
		stack, track bool
		start, dur   int
		errContains  string
	}{
		{"null controls", false, false, 0, 30, ""},
		{"explicit whole track", false, true, 0, 30, ""},
		{"explicit whole stack", true, false, 0, 30, ""},
		{"explicit whole stack and track", true, true, 0, 30, ""},
		{"stack head and tail", true, false, 8, 10, "stack source range"},
		{"track head and tail", false, true, 8, 10, "track source range"},
		{"trim track tail only", false, true, 0, 10, "track source range"},
		{"nested trims", true, true, 0, 5, "stack source range"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			clip := map[string]any{"OTIO_SCHEMA": "Clip.2", "name": "Picture", "source_range": rng(0, 30), "active_media_reference_key": "DEFAULT_MEDIA", "media_references": map[string]any{"DEFAULT_MEDIA": map[string]any{"OTIO_SCHEMA": "ExternalReference.1", "target_url": "file:///production/camera.mov"}}}
			track := map[string]any{"OTIO_SCHEMA": "Track.1", "name": "V1", "kind": "Video", "source_range": nil, "children": []any{clip}}
			stack := map[string]any{"OTIO_SCHEMA": "Stack.1", "name": "tracks", "source_range": nil, "children": []any{track}}
			if tc.stack {
				stack["source_range"] = rng(tc.start, tc.dur)
			}
			if tc.track {
				track["source_range"] = rng(tc.start, tc.dur)
			}
			doc, err := json.Marshal(map[string]any{"OTIO_SCHEMA": "Timeline.1", "name": "Private tail", "tracks": stack})
			if err != nil {
				t.Fatal(err)
			}
			timeline, err := otio.Import(doc, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			xml, err := Export(timeline, nil)
			if tc.errContains != "" {
				if err == nil || !strings.Contains(err.Error(), tc.errContains) || len(xml) != 0 {
					t.Fatalf("expected refusal for %s; err=%v; emitted full duration=%t (%d XML bytes)", tc.errContains, err, bytes.Contains(xml, []byte("<duration>30</duration>")), len(xml))
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			restored, err := Import(xml, nil, nil)
			if err != nil || restored.Duration().Frame(timeline.Rate) != 30 {
				t.Fatalf("untrimmed round trip changed duration: %v", err)
			}
		})
	}
}
