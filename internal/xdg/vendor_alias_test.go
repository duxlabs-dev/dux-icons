package xdg

import (
	"slices"
	"testing"
)

func TestGlyphNamesVendorAliases(t *testing.T) {
	got := GlyphNames("jamesdsp", &AppRecord{Icons: []string{"jamesdsp"}})
	if !slices.Contains(got, "me.timschneeberger.jdsp4linux") {
		t.Fatalf("expected me.timschneeberger.jdsp4linux in %v", got)
	}
}
