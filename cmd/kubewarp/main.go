// SPDX-License-Identifier: GPL-3.0-or-later

// Command kubewarp switches kube configs and keeps their login status fresh. See
// docs/features.md for what is implemented and planned.
package main

import (
	"os"

	"github.com/nfp007/kubewarp/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:], cli.OSEnv()))
}
