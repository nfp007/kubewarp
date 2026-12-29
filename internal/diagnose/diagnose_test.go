// SPDX-License-Identifier: GPL-3.0-or-later

package diagnose

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestDiagnose(t *testing.T) {
	now := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name     string
		online   bool
		server   string
		addrs    []string
		teleport bool
		iface    bool
		tsh      string
		tshErr   error
		want     string
	}{
		{name: "offline", server: "https://api.x.example.com:6443", want: "network down"},
		{name: "local", online: true, server: "https://127.0.0.1:40000", want: "local endpoint"},
		{name: "localhost", online: true, server: "https://localhost:6443", want: "local endpoint"},
		{name: "dns", online: true, server: "https://api.x.example.com:6443", want: "DNS: api.x.example.com does not resolve"},
		{name: "plain", online: true, server: "https://api.x.example.com:6443", addrs: []string{"192.0.2.1"}, want: "unreachable: boom"},
		{name: "vnet down", online: true, teleport: true, server: "https://api.x.example.com:6443", addrs: []string{"100.64.0.5"}, want: "Teleport VNet is not running"},
		{name: "tsh logged out", online: true, teleport: true, iface: true, server: "https://api.x.example.com:6443", tshErr: errors.New("exit status 1"), want: "not logged in"},
		{name: "tsh expired", online: true, teleport: true, iface: true, server: "https://api.x.example.com:6443", tsh: `{"active":{"valid_until":"2030-01-01T11:00:00Z"}}`, want: "tsh session expired"},
		{name: "tsh ok no dns", online: true, teleport: true, iface: true, server: "https://api.x.example.com:6443", tsh: `{"active":{"valid_until":"2030-01-01T13:00:00Z"}}`, want: "does not resolve (no VNet app"},
		{name: "tsh ok vnet addr", online: true, teleport: true, iface: true, server: "https://api.x.example.com:6443", addrs: []string{"fd12::1"}, tsh: `{"active":{"valid_until":"2030-01-01T13:00:00Z"}}`, want: "Teleport OK, but https://api.x.example.com:6443 unreachable"},
		{name: "teleport public addr", online: true, teleport: true, server: "https://api.x.example.com:6443", addrs: []string{"192.0.2.1"}, want: "unreachable: boom"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := &Diagnoser{
				ProbeURL:   "https://probe.example",
				Teleport:   tt.teleport,
				Online:     func(context.Context) bool { return tt.online },
				LookupHost: func(context.Context, string) ([]string, error) { return tt.addrs, nil },
				HasIface:   func(string) bool { return tt.iface },
				TshStatus:  func(context.Context) ([]byte, error) { return []byte(tt.tsh), tt.tshErr },
				Now:        func() time.Time { return now },
			}
			if got := d.Diagnose(context.Background(), tt.server, "boom"); !strings.Contains(got, tt.want) {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}
