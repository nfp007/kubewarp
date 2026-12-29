// SPDX-License-Identifier: GPL-3.0-or-later

// Package palette holds the cluster colours as the menu and the prompts draw them.
package palette

// Default is used for a colour that is not in the list.
const Default = "blue"

// codes are xterm 256-colour codes and their RGB values.
var codes = map[string][2]string{
	"red": {"196", "ff0000"}, "green": {"46", "00ff00"}, "yellow": {"226", "ffff00"},
	"blue": {"33", "0087ff"}, "magenta": {"201", "ff00ff"}, "cyan": {"51", "00ffff"},
	"orange": {"214", "ffaf00"}, "white": {"231", "ffffff"}, "black": {"240", "585858"},
}

func get(color string) [2]string {
	if c, ok := codes[color]; ok {
		return c
	}
	return codes[Default]
}

// Code returns the xterm 256-colour code of a cluster colour.
func Code(color string) string { return get(color)[0] }

// Hex returns the RGB value of a cluster colour, without "#".
func Hex(color string) string { return get(color)[1] }
