package xmeml

import (
	"encoding/xml"
	"math/big"
	"regexp"
	"strconv"
	"strings"
)

const opacityHead = `<effect><name>Opacity</name><effectid>opacity</effectid><effectcategory>motion</effectcategory><effecttype>motion</effecttype><mediatype>video</mediatype><pproBypass>false</pproBypass><parameter authoringApp="PremierePro"><parameterid>opacity</parameterid><name>opacity</name><valuemin>0</valuemin><valuemax>100</valuemax><value>`
const opacityTail = "</value></parameter></effect>"

func opacityXML(value float64) opaque {
	return opaque{XMLName: xml.Name{Local: "filter"}, Inner: opacityHead + strconv.FormatFloat(value, 'f', -1, 64) + opacityTail}
}

var percentDecimal = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?$`)

// Accept exactly one static normal clip filter; never admits track or source effects.
func staticOpacity(c clip, kind string) (idx int, value float64) {
	if kind != "video" || c.File == nil || c.Audio != nil {
		return -1, 0
	}
	for _, attr := range c.Attrs {
		if attr.Name.Space != "" || attr.Name.Local != "frameBlend" || (attr.Value != "FALSE" && attr.Value != "false" && attr.Value != "0") {
			return -1, 0
		}
	}
	idx = -1
	seen := map[string]bool{}
	for i, e := range c.Extra {
		k := e.XMLName.Local
		switch k {
		case "compositemode", "alphatype", "pixelaspectratio", "anamorphic":
			if seen[k] || e.XMLName.Space != "" || len(e.Attrs) != 0 || !strings.EqualFold(strings.TrimSpace(e.Inner), map[string]string{"compositemode": "normal", "alphatype": "none", "pixelaspectratio": "square", "anamorphic": "false"}[k]) {
				return -1, 0
			}
			seen[k] = true
		case "filter":
			if idx >= 0 || e.XMLName.Space != "" || len(e.Attrs) != 0 || len(e.Inner) > 8192 {
				return -1, 0
			}
			n, err := readOverlayTree([]byte("<filter>" + e.Inner + "</filter>"))
			if err != nil {
				return -1, 0
			}
			m, ok := ocheckedEffect(n, "opacity")
			if !ok || len(m) != 1 || n.one("effect").val("name") != "Opacity" {
				return -1, 0
			}
			p := m["opacity"]
			if p == nil || p.val("name") != "opacity" || p.val("valuemin") != "0" || p.val("valuemax") != "100" || !percentDecimal.MatchString(p.val("value")) {
				return -1, 0
			}
			v, ok := onumber(p, "value")
			if !ok || v < 0 || v > 100 {
				return -1, 0
			}
			before, ok := new(big.Rat).SetString(p.val("value"))
			after, _ := new(big.Rat).SetString(strconv.FormatFloat(v, 'f', -1, 64))
			if !ok || before.Cmp(after) != 0 {
				return -1, 0
			}
			idx, value = i, v
		case "colorinfo":
			active, err := populated(e)
			if err != nil || active {
				return -1, 0
			}
		case "masterclipid", "pproTicksIn", "pproTicksOut", "labels", "logginginfo", "description", "comments", "comment", "marker":
			// Ordinary non-picture metadata; the common audit still runs.
		default:
			return -1, 0
		}
	}
	return idx, value
}
