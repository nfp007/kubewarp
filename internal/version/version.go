// SPDX-License-Identifier: GPL-3.0-or-later

// Package version holds build information set at link time by goreleaser.
package version

// Set with -ldflags "-X github.com/nfp007/kubewarp/internal/version.Version=...".
var (
	Version = "dev"
	Commit  = "none"
	Date    = "unknown"
)

// String returns the one-line version shown by `kubewarp version`.
func String() string {
	return "kubewarp " + Version + " (commit " + Commit + ", built " + Date + ")"
}
