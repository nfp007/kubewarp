// SPDX-License-Identifier: GPL-3.0-or-later

package palette

import (
	"testing"

	"github.com/nfp007/kubewarp/internal/config"
)

func TestEveryClusterColour(t *testing.T) {
	for _, c := range config.Colors {
		if _, ok := codes[c]; !ok {
			t.Errorf("no code for %s", c)
		}
	}
	if len(codes) != len(config.Colors) || Code("nope") != Code(Default) || Hex("red") != "ff0000" {
		t.Error("palette and config.Colors differ")
	}
}
