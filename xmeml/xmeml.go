// Package xmeml exchanges cuts with Premiere's Final Cut Pro 7 XML format.
package xmeml

import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"strconv"
	"strings"

	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

type rate struct {
	Timebase int64  `xml:"timebase"`
	NTSC     string `xml:"ntsc"`
}

func (r rate) value() (tl.Rat, error) {
	if r.Timebase <= 0 || r.Timebase > 100000 {
		return tl.Rat{}, fmt.Errorf("invalid XML timebase %d", r.Timebase)
	}
	switch strings.ToUpper(strings.TrimSpace(r.NTSC)) {
	case "TRUE":
		return tl.R(r.Timebase*1000, 1001), nil
	case "", "FALSE":
		return tl.I(r.Timebase), nil
	default:
		return tl.Rat{}, fmt.Errorf("invalid XML NTSC flag %q", r.NTSC)
	}
}

func xmlRate(r tl.Rat) (rate, error) {
	if r.N > 0 {
		if r.D == 1 {
			return rate{r.N, "FALSE"}, nil
		}
		base := r.Mul(tl.R(1001, 1000))
		if base.D == 1 {
			return rate{base.N, "TRUE"}, nil
		}
	}
	return rate{}, fmt.Errorf("frame rate %s is not representable in Premiere XML", r)
}

type opaque struct {
	XMLName xml.Name
	Attrs   []xml.Attr `xml:",any,attr" json:",omitempty"`
	Inner   string     `xml:",innerxml" json:",omitempty"`
}

type sourceFile struct {
	sourceProcessing []sourceFeature // runtime-only, never encoded into the cut
	ID               string          `xml:"id,attr,omitempty" json:",omitempty"`
	Name             string          `xml:"name,omitempty" json:",omitempty"`
	Path             string          `xml:"pathurl,omitempty" json:",omitempty"`
	Rate             *rate           `xml:"rate,omitempty" json:",omitempty"`
	Duration         int64           `xml:"duration,omitempty" json:",omitempty"`
	Timecode         *opaque         `xml:"timecode,omitempty" json:",omitempty"`
	Media            *opaque         `xml:"media,omitempty" json:",omitempty"`
	Extra            []opaque        `xml:",any" json:",omitempty"`
}

type audioSource struct {
	Kind  string `xml:"mediatype"`
	Index int    `xml:"trackindex,omitempty"`
}

type link struct {
	Ref   string `xml:"linkclipref"`
	Kind  string `xml:"mediatype"`
	Track int    `xml:"trackindex"`
	Clip  int    `xml:"clipindex"`
	Group int    `xml:"groupindex,omitempty"`
}

type clip struct {
	ID       string       `xml:"id,attr,omitempty"`
	Attrs    []xml.Attr   `xml:",any,attr"`
	Name     string       `xml:"name"`
	Enabled  string       `xml:"enabled,omitempty"`
	Duration int64        `xml:"duration,omitempty"`
	Rate     *rate        `xml:"rate,omitempty"`
	Start    *int64       `xml:"start"`
	End      *int64       `xml:"end"`
	In       *int64       `xml:"in"`
	Out      *int64       `xml:"out"`
	File     *sourceFile  `xml:"file"`
	Audio    *audioSource `xml:"sourcetrack,omitempty"`
	Links    []link       `xml:"link"`
	Extra    []opaque     `xml:",any"`
}

type track struct {
	EndBlack bool       `xml:"-"`
	Dissolve bool       `xml:"-"`
	Attrs    []xml.Attr `xml:",any,attr"`
	Enabled  string     `xml:"enabled,omitempty"`
	Locked   string     `xml:"locked,omitempty"`
	Output   int        `xml:"outputchannelindex,omitempty"`
	Clips    []clip     `xml:"clipitem"`
	Extra    []opaque   `xml:",any"`
}

type tracks struct {
	Tracks []track  `xml:"track"`
	Extra  []opaque `xml:",any"`
}

type sequence struct {
	masterProcessing map[string][]sourceFeature // only referenced bins can affect the active cut
	XMLName          xml.Name                   `xml:"sequence"`
	ID               string                     `xml:"id,attr,omitempty"`
	Attrs            []xml.Attr                 `xml:",any,attr"`
	Name             string                     `xml:"name"`
	Duration         int64                      `xml:"duration"`
	Rate             rate                       `xml:"rate"`
	Media            struct {
		Video *tracks  `xml:"video,omitempty"`
		Audio *tracks  `xml:"audio,omitempty"`
		Extra []opaque `xml:",any"`
	} `xml:"media"`
	Extra []opaque `xml:",any"`
}

type sequenceMeta struct {
	Attrs []xml.Attr `json:",omitempty"`
	Extra []opaque   `json:",omitempty"`
	Video []opaque   `json:",omitempty"`
	Audio []opaque   `json:",omitempty"`
}

type trackMeta struct {
	Attrs  []xml.Attr `json:",omitempty"`
	Locked string     `json:",omitempty"`
	Output int        `json:",omitempty"`
	Extra  []opaque   `json:",omitempty"`
}

type clipMeta struct {
	Attrs      []xml.Attr   `json:",omitempty"`
	File       *sourceFile  `json:",omitempty"`
	Audio      *audioSource `json:",omitempty"`
	Extra      []opaque     `json:",omitempty"`
	RoundedOut *roundedOut  `json:",omitempty"`
}

// roundedOut records the source-frame boundary Premiere chose for a mixed-rate
// edit. The engine uses exact sequence duration; only reuse this boundary if
// the item has not been trimmed or conformed to a different rate.
type roundedOut struct {
	In, Out        int64
	Duration, Rate tl.Rat
}

func meta(v any) map[string]any { return map[string]any{"xmeml": v} }

func readMeta(raw json.RawMessage, dst any) error {
	if len(raw) == 0 {
		return nil
	}
	var v struct {
		XML json.RawMessage `json:"xmeml"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return err
	}
	if len(v.XML) != 0 {
		return json.Unmarshal(v.XML, dst)
	}
	return nil
}

func enabled(s string) bool { return !strings.EqualFold(strings.TrimSpace(s), "false") }

func boolXML(b bool) string {
	if b {
		return "TRUE"
	}
	return "FALSE"
}

func intAttr(attrs []xml.Attr, name string) int {
	for _, a := range attrs {
		if a.Name.Local == name {
			n, _ := strconv.Atoi(a.Value)
			return n
		}
	}
	return 0
}

func attr(attrs []xml.Attr, name string) string {
	for _, a := range attrs {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}
