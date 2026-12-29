// SPDX-License-Identifier: GPL-3.0-or-later

package cli

import (
	"context"

	"github.com/nfp007/kubewarp/internal/check"
	"github.com/nfp007/kubewarp/internal/kubeconfig"
	"github.com/nfp007/kubewarp/internal/manage"
	"github.com/nfp007/kubewarp/internal/status"
)

// setServer changes the API server of name. What the user accepted for the old host, its
// certificates or no certificate checks at all, does not apply to another one: it is
// removed first, so a failure on the way leaves the stricter setting.
func setServer(store manage.Store, chk *check.Checker, name, server string) error {
	file := store.Paths.KubeConfig(name)
	info, err := kubeconfig.Read(file)
	if err != nil {
		return err
	}
	if cl, ok := liveCluster(store, name); ok && !kubeconfig.SameHost(info.Server, server) {
		ctx, cancel := context.WithTimeout(context.Background(), certTimeout)
		defer cancel()
		if err := chk.Untrust(ctx, cl); err != nil {
			return err
		}
		if err := chk.Secure(ctx, cl); err != nil {
			return err
		}
		if err := store.SetCertState(name, nil, false); err != nil {
			return err
		}
	}
	if err := kubeconfig.SetServer(file, server); err != nil {
		return err
	}
	_ = status.Remove(store.Paths.StatusDir(), name) // it describes the old server
	return nil
}
