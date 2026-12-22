package xmeml

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"

	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

// A non-null OTIO track/stack source_range trims its children. It is
// not the source range of any single clip. Writing the full list would
// silently reveal frames or audio outside the user's selected interval.
func checkCompositionRanges(t *tl.Timeline) error {
	var stack struct {
		SourceRange json.RawMessage `json:"source_range"`
	}
	if raw := t.Extra["otio.stack"]; len(raw) > 0 {
		if err := json.Unmarshal(raw, &stack); err != nil {
			return fmt.Errorf("invalid OTIO track stack: %w", err)
		}
	}
	// Only a single plain storyline has an unambiguous full extent. Other
	// tracks can contain spacing not represented as standalone timeline items.
	var full tl.Rat
	haveFull := false
	harmless := func(raw json.RawMessage) bool {
		raw = bytes.TrimSpace(raw)
		if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
			return true
		}
		if len(t.Lanes) != 1 || t.Lanes[0].Kind != "Video" || len(t.Storyline) != len(t.Items) {
			return false
		}
		if !haveFull {
			full = t.Duration()
			haveFull = true
		}
		type rt struct {
			Schema string `json:"OTIO_SCHEMA"`
			Value  *int64 `json:"value"`
			Rate   int64  `json:"rate"`
		}
		var r struct {
			Schema   string `json:"OTIO_SCHEMA"`
			Start    rt     `json:"start_time"`
			Duration rt     `json:"duration"`
		}
		// Only certify exact integral clocks and frame values; do not
		// approximate an unfamiliar clock or infer missing data.
		if json.Unmarshal(raw, &r) != nil || r.Schema != "TimeRange.1" {
			return false
		}
		valid := func(v rt) bool { return v.Schema == "RationalTime.1" && v.Value != nil && *v.Value >= 0 && v.Rate > 0 }
		return valid(r.Start) && valid(r.Duration) && *r.Start.Value == 0 && tl.R(*r.Duration.Value, r.Duration.Rate).Eq(full)
	}
	if !harmless(stack.SourceRange) {
		return errors.New("OTIO stack source range cannot be carried into Premiere XML; flatten the selected interval first")
	}
	for _, lane := range t.Lanes {
		if !harmless(lane.Extra["otio.source_range"]) {
			return fmt.Errorf("OTIO track source range on %q cannot be carried into Premiere XML; flatten the selected interval first", lane.Name)
		}
	}
	return nil
}
