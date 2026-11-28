// SPDX-License-Identifier: GPL-3.0-only
// Copyright (C) 2026 Diamond Bond

package studio

import (
	"strings"
	"testing"
)

func TestValidName(t *testing.T) {
	for name, want := range map[string]bool{"HD 600.txt": true, "Ünïcode ½.txt": true, ".txt": false,
		".hidden.txt": false, "a.TXT": false, "a.peq": false, "a/b.txt": false, `a\b.txt`: false, "a:b.txt": false,
		"a*.txt": false, "a?.txt": false, `a".txt`: false, "a<.txt": false, "a|.txt": false, "a\n.txt": false,
		"../a.txt": false, strings.Repeat("a", 60) + ".txt": true, strings.Repeat("a", 61) + ".txt": false} {
		if validName(name) != want {
			t.Errorf("%q: %v", name, !want)
		}
	}
}
