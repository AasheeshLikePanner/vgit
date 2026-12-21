package main

import (
	"strings"
	"testing"
)

func TestPremiereInspectExplainsNonXMLRoutes(t *testing.T) {
	for name, want := range map[string]string{
		"cut.OTIO":       "vgit status cut.otio",
		"project.PRPROJ": "vgit premiere snapshot-project",
		"review.mp4":     "export the Premiere sequence as Final Cut Pro XML",
	} {
		if err := cmdPremiere([]string{"inspect", name, "-json"}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("inspect %s: got %v, want %q", name, err, want)
		}
	}
}
