//go:build windows

package main

import (
	"net"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// GetIfEntry2 rather than x/sys' GetIfEntry2Ex: the Ex export only exists on
// Windows 10 1703+, the student also runs on Windows 7.
var procGetIfEntry2 = syscall.NewLazyDLL("iphlpapi.dll").NewProc("GetIfEntry2")

// linkSpeedMbps reports the negotiated link speed of the adapter that owns the
// classroom connection's local address, 0 when it cannot be determined. The
// socket's local address is often the unspecified address, so the adapter is
// found by dialing the teacher instead (same fallback as WakeMAC).
func linkSpeedMbps(local, peer string) int {
	ip := localIP(local)
	if ip == nil {
		if remote, err := net.ResolveUDPAddr("udp4", peer); err == nil {
			if conn, err := net.DialUDP("udp4", nil, remote); err == nil {
				ip = conn.LocalAddr().(*net.UDPAddr).IP
				_ = conn.Close()
			}
		}
	}
	if ip == nil {
		return 0
	}
	ifaces, err := net.Interfaces()
	if err != nil {
		return 0
	}
	for _, iface := range ifaces {
		if len(iface.HardwareAddr) != 6 || iface.Flags&net.FlagUp == 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); !ok || !n.IP.Equal(ip) {
				continue
			}
			row := windows.MibIfRow2{InterfaceIndex: uint32(iface.Index)}
			if r, _, _ := procGetIfEntry2.Call(uintptr(unsafe.Pointer(&row))); r != 0 {
				return 0
			}
			// TransmitLinkSpeed is the negotiated rate in bits per second;
			// a disconnected adapter reports 0.
			return int(row.TransmitLinkSpeed / 1_000_000)
		}
	}
	return 0
}

func localIP(local string) net.IP {
	if host, _, err := net.SplitHostPort(local); err == nil {
		local = host
	}
	ip := net.ParseIP(local)
	if ip == nil || ip.IsUnspecified() {
		return nil
	}
	return ip
}
