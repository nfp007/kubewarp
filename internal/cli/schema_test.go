// SPDX-License-Identifier: GPL-3.0-or-later

package cli

import (
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The schema of the cluster list refuses the names that no cluster can have, in small and
// capital letters, and no others.
func TestSchemaReservedNames(t *testing.T) {
	data, err := os.ReadFile("../../docs/cluster-list.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var s struct {
		Definitions struct {
			Cluster struct {
				Properties struct {
					Name struct {
						Not struct {
							AnyOf []struct{ Pattern string }
						}
					}
				}
			}
		}
	}
	if err := json.Unmarshal(data, &s); err != nil {
		t.Fatal(err)
	}
	fold := regexp.MustCompile("[a-z]")
	var words []string
	for _, n := range slices.Sorted(slices.Values(reservedNames())) {
		words = append(words, fold.ReplaceAllStringFunc(n, func(c string) string { return "[" + strings.ToUpper(c) + c + "]" }))
	}
	want := "^(" + strings.Join(words, "|") + ")$"
	for _, p := range s.Definitions.Cluster.Properties.Name.Not.AnyOf {
		if p.Pattern == want {
			return
		}
	}
	t.Errorf("docs/cluster-list.schema.json: name.not.anyOf has no pattern %s", want)
}
