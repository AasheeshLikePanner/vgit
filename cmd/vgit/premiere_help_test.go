package main

import (
	"io"
	"os"
	"strings"
	"testing"
)

func TestPremiereHelpRoutes(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("PATH", "")
	for _, test := range []struct {
		args  []string
		wants []string
	}{
		{nil, []string{"help scratch-controls", "preview-sequence", "snapshot-project"}},
		{[]string{"--help"}, []string{"help scratch-controls", "inspect cut.xml"}},
		{[]string{"help", "scratch-controls"}, []string{"premiere-list-scratch-controls.py", "--reviewed-sha256", "not bundled", "read-only verification"}},
	} {
		read, write, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		orig := os.Stdout
		os.Stdout = write
		func() { defer func() { os.Stdout = orig; _ = write.Close() }(); err = run("premiere", test.args) }()
		b, e := io.ReadAll(read)
		_ = read.Close()
		if err != nil || e != nil {
			t.Fatalf("help %v: %v %v", test.args, err, e)
		}
		for _, want := range test.wants {
			if !strings.Contains(string(b), want) {
				t.Errorf("help %v missing %q", test.args, want)
			}
		}
	}
	if err := run("premiere", []string{"help", "typo"}); err == nil {
		t.Fatal("accepted unknown help topic")
	}
	entries, err := os.ReadDir(".")
	if err != nil || len(entries) != 0 {
		t.Fatalf("help wrote files: %v %v", entries, err)
	}
}
