package xmeml

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"strings"
	"testing"
)

func featureBy(t *testing.T, r *Inspection, want func(Feature) bool) Feature {
	t.Helper()
	for _, f := range r.Features {
		if want(f) {
			return f
		}
	}
	t.Fatalf("no matching feature in inventory: %s", fmt.Sprint(r.Features))
	return Feature{}
}

func TestPremiereFidelityFixtureGallery(t *testing.T) {
	t.Run("plain cuts retain timecode, stereo source routing and flags", func(t *testing.T) {
		original := fixture(t, "premiere_enable_property.xml")
		r, err := Inspect(original)
		if err != nil || !r.Compatible {
			t.Fatalf("ordinary XML cuts unexpectedly blocked: %+v, %v", r, err)
		}
		f := featureBy(t, r, func(f Feature) bool { return f.Location == "sequence" && f.Element == "timecode" })
		if f.Handling != xmlOnly || f.Detail != "00:00:00:00, frame 0, NDF, 25 fps" {
			t.Fatalf("sequence timecode misreported: %+v", f)
		}
		for _, condition := range []func(Feature) bool{
			func(f Feature) bool {
				return strings.HasPrefix(f.Location, "source file ") && f.Element == "timecode" && f.Handling == xmlOnly
			},
			func(f Feature) bool {
				return f.Element == "sourcetrack" && f.Detail == "source channel 2 → output 2" && f.Handling == cutModel
			},
			func(f Feature) bool { return f.Location == "audio settings" && strings.Contains(f.Detail, "48000 Hz") },
			func(f Feature) bool { return f.Element == "pproTicksOut" && f.Handling == notCarried },
			func(f Feature) bool { return f.Element == "colorinfo" && f.Handling == xmlOnly },
		} {
			featureBy(t, r, condition)
		}
	})
	t.Run("complex nested sequence and transitions", func(t *testing.T) {
		original := fixture(t, "premiere_example.xml")
		r, err := Inspect(original)
		if err != nil || r.Compatible {
			t.Fatalf("complex cut incorrectly supported: %+v, %v", r, err)
		}
		featureBy(t, r, func(f Feature) bool {
			return f.Category == "nested sequence" && strings.HasSuffix(f.Detail, "(definition)")
		})
		featureBy(t, r, func(f Feature) bool { return strings.Contains(f.Location, " > nest ") && f.Element == "timecode" })
		featureBy(t, r, func(f Feature) bool {
			return f.Category == "transition" && f.Effect != nil && f.Effect.ID == "Cross Dissolve" && f.Handling == blocked
		})
	})
	t.Run("generator and native graphics from Adobe export", func(t *testing.T) {
		original := fixture(t, "premiere_generators.xml")
		r, err := Inspect(original)
		if err != nil || r.Compatible {
			t.Fatalf("graphics and generators incorrectly supported: %+v, %v", r, err)
		}
		featureBy(t, r, func(f Feature) bool {
			return f.Category == "title/graphics" && f.Effect != nil && f.Effect.ID == "GraphicAndType" && f.Effect.Parameters > 0
		})
		featureBy(t, r, func(f Feature) bool { return f.Category == "generator" && f.Effect != nil && f.Effect.ID == "Color" })
	})
	t.Run("native Time Remap filter from Adobe export", func(t *testing.T) {
		filter := fixture(t, "premiere_example_filter.xml")
		filter = filter[bytes.Index(filter, []byte("<filter>")):]
		r, err := Inspect(timelineFromEdit(string(filter), "", "", "", ""))
		if err != nil || r.Compatible {
			t.Fatalf("Time Remap reported as supported: %+v, %v", r, err)
		}
		f := featureBy(t, r, func(f Feature) bool { return f.Category == "time remap" && f.Effect != nil })
		if f.Effect.ID != "timeremap" || f.Effect.Parameters != 5 || f.Effect.Keyframes != 4 || f.Handling != blocked {
			t.Fatalf("unexpected Time Remap inventory: %+v", f.Effect)
		}
	})
}

func timelineFromEdit(clipXML, trackAttrs, trackXML, audioSettings, sequenceXML string) []byte {
	return []byte(fmt.Sprintf(`<xmeml version="4"><sequence><name>Fixture</name><duration>25</duration>
<rate><timebase>25</timebase></rate>%s
<media><video><track><clipitem id="v"><name>Picture</name><start>0</start><end>25</end>
<in>0</in><out>25</out><file id="f"><pathurl>file:///source.mov</pathurl><duration>25</duration></file>
%s</clipitem></track></video><audio>%s<track %s>%s</track></audio></media></sequence></xmeml>`,
		sequenceXML, clipXML, audioSettings, trackAttrs, trackXML))
}

func TestPremiereFidelityBlocksEveryKnownLoss(t *testing.T) {
	for _, tc := range []struct {
		name, element, category                  string
		clip, trackAttrs, track, audio, sequence string
	}{
		{name: "clip LUT", element: "colorinfo", category: "color metadata", clip: "<colorinfo><lut>custom-look.cube</lut></colorinfo>"},
		{name: "direct color payload", element: "colorinfo", category: "color metadata", clip: "<colorinfo>nonempty</colorinfo>"},
		{name: "complex audio output", element: "numOutputChannels", category: "audio routing", audio: "<numOutputChannels>6</numOutputChannels>"},
		{name: "complex output mapping", element: "outputs", category: "audio routing", audio: "<outputs><group><index>1</index><channel><index>3</index></channel></group></outputs>"},
		{name: "active balance", element: "panner", category: "audio effect", trackAttrs: `PannerCurrentValue="0.25"`},
		{name: "automated balance", element: "panner", category: "audio effect", trackAttrs: `PannerCurrentValue="0.5" PannerStartKeyframe="-91445760000000000,0.5,0,0,0,0,0,1"`},
		{name: "unknown track type", element: "premiereTrackType", category: "audio routing", trackAttrs: `premiereTrackType="5.1"`},
		{name: "track audio effect", element: "filter", category: "audio effect", track: `<filter><effect><effectid>hardlimiter</effectid><name>Hard Limiter</name></effect></filter>`},
		{name: "native color effect", element: "filter", category: "color effect", clip: `<filter><effect><effectid>AE.ADBE Lumetri</effectid></effect></filter>`},
		{name: "motion effect", element: "effect", category: "motion/compositing", clip: `<effect><effectid>Motion</effectid><parameter><keyframe/></parameter></effect>`},
		{name: "non-normal composite", element: "compositemode", category: "compositing", clip: "<compositemode>multiply</compositemode>"},
		{name: "multicam", element: "multicam", category: "multicam", clip: "<multicam/>"},
		{name: "caption track", element: "captiontrack", category: "captions", sequence: "<captiontrack/>"},
		{name: "unknown extension", element: "newPluginOverride", category: "unrecognized XML", clip: "<newPluginOverride/>"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := timelineFromEdit(tc.clip, tc.trackAttrs, tc.track, tc.audio, tc.sequence)
			r, err := Inspect(input)
			if err != nil || r.Compatible {
				t.Fatalf("unexpected success: %+v, %v", r, err)
			}
			featureBy(t, r, func(f Feature) bool {
				return f.Element == tc.element && f.Category == tc.category && f.Handling == blocked
			})
			if _, err := Import(input, nil, nil); err == nil || !strings.Contains(err.Error(), tc.element) {
				t.Fatalf("import did not apply the same fidelity gate: %v", err)
			}
		})
	}
}

func TestPremiereFidelityRetainsTimecodeAndMetadataWithoutClaimingPlayback(t *testing.T) {
	dropFrame := `<timecode><rate><timebase>30</timebase><ntsc>TRUE</ntsc></rate><string>01:00:00;00</string><frame>107892</frame><displayformat>DF</displayformat></timecode>`
	original := timelineFromEdit("<colorinfo><lut/></colorinfo><marker><name>beat</name><in>4</in><out>4</out></marker>", "", "", "", dropFrame)
	r, err := Inspect(original)
	if err != nil || !r.Compatible || !strings.Contains(r.Scope, "Native Premiere fidelity") {
		t.Fatalf("not a qualified XML-only result: %+v, %v", r, err)
	}
	f := featureBy(t, r, func(f Feature) bool { return f.Element == "timecode" })
	if f.Handling != xmlOnly || f.Detail != "01:00:00;00, frame 107892, DF, 30000/1001 fps" {
		t.Fatalf("drop-frame metadata lost: %+v", f)
	}
	before, err := Import(original, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	out, err := Export(before, nil)
	if err != nil {
		t.Fatal(err)
	}
	var parsed struct {
		Sequence struct {
			Timecode opaque `xml:"timecode"`
		} `xml:"sequence"`
	}
	if err := xml.Unmarshal(out, &parsed); err != nil || timecodeDetails(parsed.Sequence.Timecode) != f.Detail {
		t.Fatalf("re-export modified sequence timecode: %v\n%s", err, out)
	}
	after, err := Inspect(out)
	if err != nil || !after.Compatible {
		t.Fatalf("own export failed preflight: %+v, %v", after, err)
	}
	featureBy(t, after, func(f Feature) bool { return f.Element == "marker" && f.Handling == xmlOnly })
}
