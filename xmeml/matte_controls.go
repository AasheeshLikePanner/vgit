package xmeml

import "strconv"

// MatteControls are the literal fields of a static Premiere FCP7 Color
// generator. They do not assert alpha semantics or render equivalence.
type MatteControls struct {
	StartFrame int64 `json:"start_frame"`
	EndFrame   int64 `json:"end_frame_exclusive"`
	Red        uint8 `json:"red"`
	Green      uint8 `json:"green"`
	Blue       uint8 `json:"blue"`
	Alpha      uint8 `json:"alpha"`
}

func reportedMatteControls(e opaque) *MatteControls {
	if e.XMLName.Space != "" || e.XMLName.Local != "generatoritem" || len(e.Inner) > 16<<10 || len(e.Attrs) != 1 || e.Attrs[0].Name.Space != "" || e.Attrs[0].Name.Local != "id" || e.Attrs[0].Value == "" {
		return nil
	}
	r, err := readOverlayTree([]byte("<generatoritem>" + e.Inner + "</generatoritem>"))
	if err != nil || !r.shape("name enabled duration start end in out rate effect", "", "") || r.val("enabled") != "TRUE" {
		return nil
	}
	f := r.one("effect")
	if !f.shape("name effectid effectcategory effecttype mediatype parameter", "", "") || f.val("effectid") != "Color" || f.val("effectcategory") != "Matte" || f.val("effecttype") != "generator" || f.val("mediatype") != "video" {
		return nil
	}
	p := f.one("parameter")
	if !p.shape("parameterid name value", "", "authoringApp") || p.attr("authoringApp") != "PremierePro" || p.val("parameterid") != "fillcolor" {
		return nil
	}
	v := p.one("value")
	if !v.shape("red green blue alpha", "", "") {
		return nil
	}
	start, end, ok := ospan(r)
	if !ok {
		return nil
	}
	m := MatteControls{StartFrame: start, EndFrame: end}
	for _, kv := range []struct {
		k   string
		out *uint8
	}{{"red", &m.Red}, {"green", &m.Green}, {"blue", &m.Blue}, {"alpha", &m.Alpha}} {
		s := v.val(kv.k)
		if s == "" {
			return nil
		}
		for _, c := range s {
			if c < '0' || c > '9' {
				return nil
			}
		}
		n, err := strconv.ParseUint(s, 10, 8)
		if err != nil {
			return nil
		}
		*kv.out = uint8(n)
	}
	return &m
}
