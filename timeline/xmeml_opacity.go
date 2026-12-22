package timeline

import (
	"encoding/json"
	"fmt"
)

const XMLOpacityProp = "xmeml.opacity"

// XMLOpacity distinguishes an absent effect from explicitly authored 100%.
func XMLOpacity(it *Item) (*float64, error) {
	raw, ok := it.Props[XMLOpacityProp]
	if !ok {
		return nil, nil
	}
	var p *float64
	if json.Unmarshal(raw, &p) != nil || p == nil || *p < 0 || *p > 100 {
		return nil, fmt.Errorf("static XML Opacity must be a number between 0 and 100")
	}
	return p, nil
}
