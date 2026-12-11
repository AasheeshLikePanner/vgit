package timeline

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// metaCells describes the saved timeline settings shared by diff and merge.
// Media locators are handled separately from editorial settings.
func metaCells(t *Timeline) map[string]json.RawMessage {
	cells := map[string]json.RawMessage{"name": Canon(t.Name), "rate": Canon(t.Rate)}
	for k, v := range t.Extra {
		cells["extra."+k] = v
	}
	for k, v := range t.Lanes {
		cells["lane."+strconv.Itoa(k)] = Canon(v)
	}
	return cells
}

func metaFields(versions ...map[string]json.RawMessage) []string {
	seen := map[string]bool{}
	var fields []string
	for _, cells := range versions {
		for field := range cells {
			if !seen[field] {
				fields = append(fields, field)
				seen[field] = true
			}
		}
	}
	sort.Strings(fields)
	return fields
}

func (t *Timeline) setMeta(field string, value []byte) error {
	switch field {
	case "name":
		return json.Unmarshal(value, &t.Name)
	case "rate":
		return json.Unmarshal(value, &t.Rate)
	}
	if key, ok := strings.CutPrefix(field, "extra."); ok {
		if len(value) == 0 {
			delete(t.Extra, key)
			return nil
		}
		if t.Extra == nil {
			t.Extra = map[string]json.RawMessage{}
		}
		t.Extra[key] = append(json.RawMessage(nil), value...)
		return nil
	}
	if key, ok := strings.CutPrefix(field, "lane."); ok {
		lane, err := strconv.Atoi(key)
		if err != nil {
			return err
		}
		if len(value) == 0 {
			delete(t.Lanes, lane)
			return nil
		}
		var settings Lane
		if err := json.Unmarshal(value, &settings); err != nil {
			return err
		}
		if t.Lanes == nil {
			t.Lanes = map[int]Lane{}
		}
		t.Lanes[lane] = settings
		return nil
	}
	return fmt.Errorf("unknown timeline setting %q", field)
}
