package xmeml

import (
	"bytes"
	"encoding/json"
	"testing"

	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

func TestXMLGapCannotSilentlyDropGeneratorOrEffectMetadata(t *testing.T) {
	timeline := tl.New("trailing black", tl.I(24))
	g := &tl.Item{ID: "tail", Kind: tl.KGap, Rate: tl.I(24), Out: tl.I(1)}
	timeline.Storyline = []tl.ItemID{g.ID}
	timeline.Items[g.ID] = g
	timeline.Lanes[0] = tl.Lane{Kind: "Video"}
	for _, v := range []map[string]json.RawMessage{nil, {"otio.enabled": json.RawMessage("true"), "otio.effects": json.RawMessage("[]"), "otio.markers": json.RawMessage("[]"), "otio.metadata": json.RawMessage("{ }")}} {
		g.Props = v
		b, e := Export(timeline, nil)
		if e != nil || !bytes.Contains(b, []byte("<duration>24</duration>")) {
			t.Fatalf("ordinary black spacing: %s %v", b, e)
		}
	}
	for _, tc := range []struct{ key, value string }{
		{"otio.metadata", `{"xmeml":{"effectid":"Color","parameterid":"fillcolor","value":{"red":0,"green":0,"blue":0,"alpha":0}}}`},
		{"otio.effects", `[{"OTIO_SCHEMA":"Effect.1","name":"matte"}]`},
		{"otio.markers", `[{"name":"keep"}]`},
		{"xmeml.generator", `{"effectid":"Color"}`},
		{"otio.enabled", "false"},
	} {
		g.Props = map[string]json.RawMessage{tc.key: json.RawMessage(tc.value)}
		if b, e := Export(timeline, nil); e == nil || b != nil {
			t.Fatalf("silently dropped %s", tc.key)
		}
	}
}
