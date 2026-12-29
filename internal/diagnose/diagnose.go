// SPDX-License-Identifier: GPL-3.0-or-later

// Package diagnose explains why a cluster is unreachable: no network, local endpoint
// down, DNS, or (optionally) Teleport VNet state. It only reports; it never logs in or
// changes anything.
package diagnose

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os/exec"
	"strings"
	"time"
)

// DefaultProbeURL is fetched to tell "no network" from "cluster unreachable".
const DefaultProbeURL = "https://1.1.1.1"

// Diagnoser holds the checks. Fields are replaceable in tests.
type Diagnoser struct {
	ProbeURL string
	Teleport bool // check Teleport VNet when the host looks like a VNet address

	Online     func(ctx context.Context) bool
	LookupHost func(ctx context.Context, host string) ([]string, error)
	HasIface   func(name string) bool
	TshStatus  func(ctx context.Context) ([]byte, error) // tsh status --format=json
	Now        func() time.Time
}

// New returns a Diagnoser using the real network and tsh.
func New(probeURL string, teleport bool, tshPath string) *Diagnoser {
	if probeURL == "" {
		probeURL = DefaultProbeURL
	}
	d := &Diagnoser{ProbeURL: probeURL, Teleport: teleport, Now: time.Now}
	d.Online = func(ctx context.Context) bool {
		ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodHead, d.ProbeURL, http.NoBody)
		if err != nil {
			return false
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return false
		}
		_ = resp.Body.Close()
		return true
	}
	d.LookupHost = net.DefaultResolver.LookupHost
	d.HasIface = func(name string) bool { _, err := net.InterfaceByName(name); return err == nil }
	d.TshStatus = func(ctx context.Context) ([]byte, error) {
		if tshPath == "" {
			return nil, exec.ErrNotFound
		}
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		return exec.CommandContext(ctx, tshPath, "status", "--format=json").Output()
	}
	return d
}

// Diagnose returns a one-line reason why server is unreachable. errLine is the error the
// client printed.
func (d *Diagnoser) Diagnose(ctx context.Context, server, errLine string) string {
	if !d.Online(ctx) {
		return fmt.Sprintf("network down (%s unreachable)", d.ProbeURL)
	}
	u, err := url.Parse(server)
	if err != nil || u.Hostname() == "" {
		return fmt.Sprintf("invalid server URL %q", server)
	}
	host := u.Hostname()
	if host == "localhost" || isLoopback(host) {
		return fmt.Sprintf("local endpoint %s not answering (cluster or tunnel down?)", server)
	}
	addrs, _ := d.LookupHost(ctx, host)
	if d.Teleport && (len(addrs) == 0 || anyVNet(addrs)) {
		return d.teleport(ctx, server, host, len(addrs) > 0, errLine)
	}
	if len(addrs) == 0 {
		return fmt.Sprintf("DNS: %s does not resolve", host)
	}
	return fmt.Sprintf("%s unreachable: %s", server, errLine)
}

func (d *Diagnoser) teleport(ctx context.Context, server, host string, resolved bool, errLine string) string {
	if !d.HasIface("TeleportVNet") {
		return "Teleport VNet is not running: start VNet in Teleport Connect (or tsh vnet)"
	}
	out, err := d.TshStatus(ctx)
	if err != nil && len(out) == 0 {
		if strings.Contains(err.Error(), exec.ErrNotFound.Error()) {
			return "Teleport VNet is up, but tsh is not installed to check the session"
		}
		return "tsh: not logged in (tsh status)"
	}
	var st struct {
		Active struct {
			ValidUntil time.Time `json:"valid_until"`
		} `json:"active"`
	}
	if json.Unmarshal(out, &st) != nil || st.Active.ValidUntil.IsZero() {
		return "tsh: not logged in (tsh status)"
	}
	if !st.Active.ValidUntil.After(d.Now()) {
		return fmt.Sprintf("tsh session expired at %s: run tsh login", st.Active.ValidUntil.Local().Format(time.DateTime))
	}
	if !resolved {
		return fmt.Sprintf("Teleport OK, but %s does not resolve (no VNet app for it?)", host)
	}
	return fmt.Sprintf("Teleport OK, but %s unreachable: %s", server, errLine)
}

func isLoopback(host string) bool {
	a, err := netip.ParseAddr(strings.Trim(host, "[]"))
	return err == nil && a.IsLoopback()
}

var vnetPrefixes = []netip.Prefix{
	netip.MustParsePrefix("100.64.0.0/10"), // carrier-grade NAT range used by VNet
	netip.MustParsePrefix("fd00::/8"),      // unique local IPv6
}

func anyVNet(addrs []string) bool {
	for _, s := range addrs {
		a, err := netip.ParseAddr(s)
		if err != nil {
			continue
		}
		for _, p := range vnetPrefixes {
			if p.Contains(a) {
				return true
			}
		}
	}
	return false
}
