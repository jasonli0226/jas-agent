package main

import (
	"slices"
	"testing"

	"github.com/jasonli0226/jas-agent/settings"
)

// The /settings picker relies on this order: basic keys first, then the rest
// grouped in settings.Groups order.
func TestChatBackend_ListSettingsOrder(t *testing.T) {
	b := &chatBackend{e: testEnv(t)}
	lines := b.ListSettings()
	seenAdvanced, group := false, -1
	for _, l := range lines {
		spec, plain := settings.LookupKey(l.Key)
		if !plain {
			continue
		}
		if l.Group != spec.Group || l.Summary != spec.Summary || l.Basic != spec.Basic {
			t.Errorf("%s: line metadata %q/%q/%v differs from its KeySpec", l.Key, l.Group, l.Summary, l.Basic)
		}
		if l.Basic {
			if seenAdvanced {
				t.Errorf("basic key %s comes after an advanced key", l.Key)
			}
			continue
		}
		seenAdvanced = true
		g := slices.Index(settings.Groups, l.Group)
		if g < group {
			t.Errorf("%s (group %s) is out of group order", l.Key, l.Group)
		}
		group = g
	}
	if !seenAdvanced {
		t.Fatal("ListSettings returned no advanced keys")
	}
}
