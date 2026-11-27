// Package netguard builds HTTP clients for fetching user-supplied URLs. They
// refuse to connect to loopback, private, link-local and other internal
// addresses (SSRF protection). The check runs on the resolved IP at dial time,
// so DNS names pointing inside the network and redirects are covered too.
package netguard

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"syscall"
	"time"
)

// AllowPrivateEnv, when "true", disables the check (e.g. to reach an API on
// your own network). Read when a client is created.
const AllowPrivateEnv = "OPENOBSERVATORY_ALLOW_PRIVATE_NETWORKS"

// blockedNets are internal ranges not covered by the net.IP predicates.
var blockedNets = mustCIDRs(
	"0.0.0.0/8",     // "this network"
	"100.64.0.0/10", // carrier-grade NAT
	"192.0.0.0/24",  // IETF protocol assignments
	"198.18.0.0/15", // benchmarking
	"240.0.0.0/4",   // reserved
)

func mustCIDRs(cidrs ...string) []*net.IPNet {
	out := make([]*net.IPNet, 0, len(cidrs))
	for _, c := range cidrs {
		_, n, err := net.ParseCIDR(c)
		if err != nil {
			panic(err)
		}
		out = append(out, n)
	}
	return out
}

// Allowed reports whether ip is a public address the plugin may connect to.
func Allowed(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() || ip.IsMulticast() ||
		ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsInterfaceLocalMulticast() {
		return false
	}
	for _, n := range blockedNets {
		if n.Contains(ip) {
			return false
		}
	}
	return true
}

// BlockedError is returned (wrapped) when a connection target is internal.
type BlockedError struct{ Addr string }

func (e *BlockedError) Error() string {
	return fmt.Sprintf("refusing to connect to %s: private, loopback and link-local addresses are blocked (set %s=true to allow)", e.Addr, AllowPrivateEnv)
}

// NewClient returns an HTTP client that only connects to public addresses.
func NewClient(timeout time.Duration) *http.Client {
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	if os.Getenv(AllowPrivateEnv) != "true" {
		dialer.Control = func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			if !Allowed(net.ParseIP(host)) {
				return &BlockedError{Addr: host}
			}
			return nil
		}
	}
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			Proxy:               nil, // a proxy would hide the real destination from the check
			DialContext:         dialer.DialContext,
			ForceAttemptHTTP2:   true,
			TLSHandshakeTimeout: 10 * time.Second,
			MaxIdleConns:        10,
			IdleConnTimeout:     90 * time.Second,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("stopped after 5 redirects")
			}
			if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
				return fmt.Errorf("redirect to unsupported scheme %q", req.URL.Scheme)
			}
			return nil
		},
	}
}
