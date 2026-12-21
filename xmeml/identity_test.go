package xmeml

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	tl "github.com/AasheeshLikePanner/vgit/timeline"
)

func repeatedClipsXML(starts, sourceStarts []int) []byte {
	var xml strings.Builder
	xml.WriteString(`<xmeml version="4"><sequence><name>Repeats</name><duration>100</duration>
		<rate><timebase>25</timebase></rate><media><video><track>`)
	for i, start := range starts {
		in := sourceStarts[i]
		// These XML IDs are allocated on every export, not stable identities.
		fmt.Fprintf(&xml, `<clipitem id="clipitem-%d"><name>Take</name><start>%d</start><end>%d</end>
			<in>%d</in><out>%d</out><file id="source"><pathurl>file:///take.mov</pathurl><duration>200</duration></file>
			</clipitem>`, i+1, start, start+20, in, in+20)
	}
	xml.WriteString(`</track></video></media></sequence></xmeml>`)
	return []byte(xml.String())
}

func clipIDsByFrame(t *tl.Timeline) map[int64]tl.ItemID {
	ids := map[int64]tl.ItemID{}
	for id, span := range t.Derive() {
		if t.Items[id].Kind == tl.KClip {
			ids[span.Start.Frame(t.Rate)] = id
		}
	}
	return ids
}

func TestRepeatedPremiereClipIdentity(t *testing.T) {
	doc := repeatedClipsXML([]int{10, 50}, []int{0, 0})
	prev, err := Import(doc, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	initial := clipIDsByFrame(prev)
	t.Run("exact repeat", func(t *testing.T) {
		again, err := Import(doc, prev, nil)
		if err != nil || !bytes.Equal(tl.Canon(prev), tl.Canon(again)) {
			t.Fatalf("an unchanged repeated sequence should save as a no-op: %v", err)
		}
	})
	t.Run("survivor stays in its slot", func(t *testing.T) {
		after, err := Import(repeatedClipsXML([]int{50}, []int{0}), prev, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := clipIDsByFrame(after)[50]; got != initial[50] {
			t.Fatalf("surviving occurrence kept %q, want the identity of that position, %q", got, initial[50])
		}
	})
	t.Run("moved and deleted repeats", func(t *testing.T) {
		_, err := Import(repeatedClipsXML([]int{30}, []int{0}), prev, nil)
		if err == nil || !strings.Contains(err.Error(), "ambiguous clip identity") {
			t.Fatalf("cannot tell which previous occurrence survived: %v", err)
		}
	})
	t.Run("trimmed and moved repeat", func(t *testing.T) {
		_, err := Import(repeatedClipsXML([]int{30}, []int{1}), prev, nil)
		if err == nil || !strings.Contains(err.Error(), "ambiguous clip identity") {
			t.Fatalf("equal-overlap candidates must not silently retain the first identity: %v", err)
		}
	})
	t.Run("same-source addition and move", func(t *testing.T) {
		first, err := Import(repeatedClipsXML([]int{10}, []int{0}), nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		_, err = Import(repeatedClipsXML([]int{30, 60}, []int{0, 0}), first, nil)
		if err == nil || !strings.Contains(err.Error(), "ambiguous clip identity") {
			t.Fatalf("cannot tell which occurrence kept the previous identity: %v", err)
		}
	})
	t.Run("different source ranges can move", func(t *testing.T) {
		first, err := Import(repeatedClipsXML([]int{10, 50}, []int{0, 30}), nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		after, err := Import(repeatedClipsXML([]int{15, 65}, []int{0, 30}), first, nil)
		if err != nil {
			t.Fatal(err)
		}
		a, b := clipIDsByFrame(first), clipIDsByFrame(after)
		if b[15] != a[10] || b[65] != a[50] {
			t.Fatalf("distinct source ranges lost identities: before=%v after=%v", a, b)
		}
	})
}
