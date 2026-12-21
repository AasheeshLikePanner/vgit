package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRenderReceiptRejectsAmbiguousFields(t *testing.T) {
	const digest = "0000000000000000000000000000000000000000000000000000000000000000"
	for _, tc := range []struct{ name, input, want string }{
		{"ordinary", `{"schema":"vgit-premiere-render-pin-1","native_project":{"sha256":"` + digest + `","bytes":1}}`, ""},
		{"duplicate", `{"schema":"old","schema":"vgit-premiere-render-pin-1"}`, "duplicate field"},
		{"nested duplicate", `{"native_project":{"sha256":"` + digest + `","bytes":2,"bytes":1}}`, "duplicate field"},
		{"escaped duplicate", `{"schema":"old","sc\u0068ema":"vgit-premiere-render-pin-1"}`, "duplicate field"},
		{"case alias", `{"Schema":"vgit-premiere-render-pin-1"}`, "noncanonical field"},
		{"trailing", `{"schema":"vgit-premiere-render-pin-1"}{}`, "trailing content"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "pin.json")
			if err := os.WriteFile(p, []byte(tc.input), 0o600); err != nil {
				t.Fatal(err)
			}
			var out renderPin
			_, err := readRenderJSON(context.Background(), p, "render pin", &out)
			if tc.want == "" && err != nil {
				t.Fatal(err)
			}
			if tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("want %q, got %v", tc.want, err)
			}
		})
	}
}
