// Command kubewarp switches kube configs, keeps their login status fresh and integrates
// with OpenShift MCP servers. See docs/features.md for what is implemented.
package main

import (
	"os"

	"github.com/nfp007/kubewarp/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:], cli.OSEnv()))
}
