// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// The licences in the repository must be those of the modules in use.
func TestUpToDate(t *testing.T) {
	root := filepath.Join("..", "..")
	text, table, err := generate(root)
	if err != nil {
		t.Fatal(err)
	}
	// The texts themselves, not only the names: one of each kind, and a NOTICE.
	for _, s := range []string{"TERMS AND CONDITIONS FOR USE, REPRODUCTION", "Permission is hereby granted", "Redistributions in binary form", ": NOTICE\n"} {
		if !bytes.Contains(text, []byte(s)) {
			t.Errorf("%s has no %q", textFile, s)
		}
	}
	for file, want := range map[string][]byte{textFile: text, tableFile: table} {
		got, err := os.ReadFile(filepath.Join(root, file))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s does not match the modules in use: run mise run licenses", file)
		}
	}
}

func TestKind(t *testing.T) {
	const bsd = "Redistribution and use in source and binary forms, with or without modification"
	for text, want := range map[string]string{
		"Apache License\n   Version 2.0, January 2004":                                  "Apache-2.0",
		"Permission is hereby granted, free of charge,\nto any person obtaining a copy": "MIT",
		bsd: "BSD-2-Clause",
		bsd + " may be used to endorse or promote products": "BSD-3-Clause",
		bsd + " All advertising materials":                  "",
		"All rights reserved.":                              "",
	} {
		if got := kind(text); got != want {
			t.Errorf("kind(%q) = %q, want %q", text, got, want)
		}
	}
}
