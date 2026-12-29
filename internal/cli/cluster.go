// SPDX-License-Identifier: GPL-3.0-or-later

package cli

import (
	"strconv"
	"strings"

	"github.com/nfp007/kubewarp/internal/config"
)

// findCluster returns the cluster the user named, by name or by its number in kw list. A
// name always wins: a cluster may be called "1". Use the returned cluster's name from here
// on, never arg.
func findCluster(env Env, cfg *config.Config, arg string) (config.Cluster, error) {
	if cl, ok := cfg.Find(arg); ok {
		return cl, nil
	}
	fn := fnName(env)
	if arg == "" || strings.Trim(arg, "0123456789") != "" {
		return config.Cluster{}, usagef("unknown cluster %q (%s list shows them; new kubeconfigs: %s import)", arg, fn, fn)
	}
	// 007 is no number from the list. A number too large for an int is out of range too.
	if n, err := strconv.Atoi(arg); err == nil && arg[0] != '0' && n <= len(cfg.Clusters) {
		return cfg.Clusters[n-1], nil
	}
	return config.Cluster{}, usagef("unknown cluster %q: you have %s (%s list shows their numbers)", arg, plural(len(cfg.Clusters), "cluster"), fn)
}

// clusterNames returns the names of the clusters the user named (see findCluster).
func clusterNames(env Env, cfg *config.Config, args []string) ([]string, error) {
	names := make([]string, 0, len(args))
	for _, a := range args {
		cl, err := findCluster(env, cfg, a)
		if err != nil {
			return nil, err
		}
		names = append(names, cl.Name)
	}
	return names, nil
}
