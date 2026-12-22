package timeline

import "encoding/json"

// Premiere XML stores edit positions independently of the picture source in.
// An inferred anchor uses picture-source coordinates instead. A picture slip
// therefore changes its imported offset even when the editor left audio alone.
func xmlMetadata(props map[string]json.RawMessage) bool {
	var md struct {
		XML json.RawMessage `json:"xmeml"`
	}
	return json.Unmarshal(props["otio.metadata"], &md) == nil && len(md.XML) > 0 && md.XML[0] == '{'
}

func rebaseXMLAudio(m *merger, b, o, t, out *Timeline, so, st map[ItemID]Span) {
	if !xmlMetadata(b.Extra) || !xmlMetadata(o.Extra) || !xmlMetadata(t.Extra) || !b.Rate.Eq(o.Rate) || !b.Rate.Eq(t.Rate) {
		return
	}
	trees := [4]*Timeline{b, o, t, out}
	spans := [4]map[ItemID]Span{b.Derive(), so, st, out.Derive()}
	resolved := map[ItemID]bool{}
	existing := map[ItemID]int{}
	for i, c := range m.res {
		if c.Kind == "same_cell" && c.Field == "anchor" {
			existing[c.Item] = i
		}
	}
	for _, id := range out.SortedIDs() {
		sources := [4]*Item{}
		audio := b.Items[id]
		if audio == nil || audio.Kind != KClip || audio.Media == "" || audio.Anchor == nil || audio.Anchor.How != "inferred" || audio.Anchor.Parent == "" {
			continue
		}
		parent := audio.Anchor.Parent
		ref := b.Items[parent]
		if ref == nil || ref.Kind != KClip || ref.Media == "" || ref.Media == audio.Media {
			continue
		}
		po, pt := o.Items[parent], t.Items[parent]
		if po == nil || pt == nil || po.In.Eq(ref.In) == pt.In.Eq(ref.In) {
			continue
		}
		lane := audio.Anchor.Lane
		sourceSpan, ok := spans[0][parent]
		if !ok {
			continue
		}
		eligible := true
		for i, tree := range trees {
			a, p := tree.Items[id], tree.Items[parent]
			s, exists := spans[i][parent]
			if a == nil || p == nil || !exists || !s.Start.Eq(sourceSpan.Start) || !s.End.Eq(sourceSpan.End) ||
				a.Kind != KClip || a.Media != audio.Media || !a.In.Eq(audio.In) || !a.Out.Eq(audio.Out) || !a.Rate.Eq(audio.Rate) ||
				a.Anchor == nil || a.Anchor.Parent != parent || a.Anchor.Lane != lane || a.Anchor.How != "inferred" ||
				tree.Lanes[lane].Kind != "Audio" || tree.Lanes[0].Kind != "Video" ||
				p.Kind != KClip || p.Anchor != nil || p.Media != ref.Media || !p.Rate.Eq(ref.Rate) ||
				!xmlMetadata(a.Props) || !xmlMetadata(p.Props) {
				eligible = false
				break
			}
			for _, k := range []string{"xmeml.link", "xmeml.group", "xmeml.audio_input", "xmeml.audio_output"} {
				if _, present := a.Props[k]; present {
					eligible = false
					break
				}
			}
			if !eligible {
				break
			}
			sources[i] = p
		}
		if !eligible {
			continue
		}
		slipO, slipT := !sources[1].In.Eq(ref.In), !sources[2].In.Eq(ref.In)
		if slipO == slipT {
			continue
		}
		slipped, moved := 1, 2
		if slipT {
			slipped, moved = 2, 1
		}
		if !sources[3].In.Eq(sources[slipped].In) || !sources[3].Out.Eq(sources[slipped].Out) {
			continue
		}
		baseStart := spans[0][id].Start
		if !spans[slipped][id].Start.Eq(baseStart) {
			// Two disagreeing absolute moves remain a conflict, even if their
			// encoded source offsets happen to agree after the picture slip.
			if !spans[moved][id].Start.Eq(baseStart) && !spans[slipped][id].Start.Eq(spans[moved][id].Start) {
				// All choices must use the merged picture's source coordinates:
				// applying a raw branch offset would pick the wrong position.
				var alternatives [3]Anchor
				for i := range alternatives {
					alternatives[i] = *audio.Anchor
					alternatives[i].Offset = sources[3].In.Add(spans[i][id].Start.Sub(sourceSpan.Start))
				}
				bv, ov, tv := Canon(alternatives[0]), Canon(alternatives[1]), Canon(alternatives[2])
				if idx, found := existing[id]; found {
					m.res[idx].Base, m.res[idx].Ours, m.res[idx].Theirs = bv, ov, tv
				} else {
					m.add("same_cell", id, "anchor", bv, ov, tv)
				}
				a := alternatives[1]
				out.Items[id].Anchor = &a
			}
			continue
		}
		target := spans[moved][id]
		if target.Start.Eq(baseStart) || target.Start.Less(sourceSpan.Start) || sourceSpan.End.Less(target.End) {
			continue
		}
		out.Items[id].Anchor.Offset = sources[3].In.Add(target.Start.Sub(sourceSpan.Start))
		resolved[id] = true
	}
	if len(resolved) == 0 {
		return
	}
	keep := m.res[:0]
	for _, c := range m.res {
		if c.Kind != "same_cell" || c.Field != "anchor" || !resolved[c.Item] {
			keep = append(keep, c)
		}
	}
	m.res = keep
}
