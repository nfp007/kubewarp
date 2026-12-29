// SPDX-License-Identifier: GPL-3.0-or-later

package version

import "testing"

func TestString(t *testing.T) {
	Version, Commit, Date = "1.2.3", "abc123", "2026-11-12"
	want := "kubewarp 1.2.3 (commit abc123, built 2026-11-12)"
	if got := String(); got != want {
		t.Fatalf("String() = %q, want %q", got, want)
	}
}
