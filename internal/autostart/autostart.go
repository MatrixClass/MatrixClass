// Package autostart holds the client side of "start with Windows / at logon".
//
// The installer registers the launcher (see packaging/windows/matrixclass-role.nsi
// and packaging/linux/matrixclass-student-autostart.desktop); this package only
// decides when it is safe to connect. At logon the machine often has no usable
// address for a few seconds, and a classroom client that gives up during that
// window looks broken to the teacher, so the boot path waits for the network.
package autostart

import (
	"context"
	"errors"
	"net"
	"time"
)

// DefaultBootWait bounds how long a boot-time start waits for the network.
const DefaultBootWait = 90 * time.Second

// ErrNetworkUnavailable is returned when the wait timed out.
var ErrNetworkUnavailable = errors.New("autostart: no usable network interface yet")

// Link is one interface plus its addresses, kept separate from net.Interface so
// the check stays testable.
type Link struct {
	Flags net.Flags
	IPs   []net.IP
}

// LinkSource lists the machine's links.
type LinkSource func() ([]Link, error)

// SystemLinks reads the real interfaces.
func SystemLinks() ([]Link, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	links := make([]Link, 0, len(ifaces))
	for _, iface := range ifaces {
		link := Link{Flags: iface.Flags}
		addrs, err := iface.Addrs()
		if err != nil {
			links = append(links, link)
			continue
		}
		for _, addr := range addrs {
			switch v := addr.(type) {
			case *net.IPNet:
				link.IPs = append(link.IPs, v.IP)
			case *net.IPAddr:
				link.IPs = append(link.IPs, v.IP)
			}
		}
		links = append(links, link)
	}
	return links, nil
}

// UsableNetwork reports whether at least one link can carry classroom traffic:
// up, not loopback, with a routable IPv4 address (169.254/16 link-local means
// DHCP has not finished, so the machine would only see itself on the wire).
func UsableNetwork(src LinkSource) bool {
	if src == nil {
		src = SystemLinks
	}
	links, err := src()
	if err != nil {
		return false
	}
	for _, link := range links {
		if link.Flags&net.FlagUp == 0 || link.Flags&net.FlagLoopback != 0 {
			continue
		}
		for _, ip := range link.IPs {
			ip4 := ip.To4()
			if ip4 == nil || ip4.IsLoopback() || ip4.IsLinkLocalUnicast() {
				continue
			}
			return true
		}
	}
	return false
}

// WaitForNetwork polls probe until it reports a usable network, ctx ends, or
// the timeout elapses. A nil probe falls back to UsableNetwork.
func WaitForNetwork(ctx context.Context, timeout time.Duration, probe func() bool) error {
	if probe == nil {
		probe = func() bool { return UsableNetwork(nil) }
	}
	if timeout <= 0 {
		timeout = DefaultBootWait
	}
	if probe() {
		return nil
	}
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return ErrNetworkUnavailable
		case <-ticker.C:
			if probe() {
				return nil
			}
		}
	}
}
