package transport

import (
	"errors"
	"io"
	"net"
	"time"
)

type wakeInterface struct {
	local     net.IP
	broadcast net.IP
	mac       string
}

func wakeInterfaces(cfg NetworkConfig) []wakeInterface {
	interfaces, err := interfaceEnumerator()
	if err != nil {
		return nil
	}
	var result []wakeInterface
	for _, iface := range usableInterfacesWithConfig(interfaces, cfg) {
		if iface.Flags&net.FlagBroadcast == 0 || len(iface.HardwareAddr) != 6 {
			continue
		}
		addresses, err := interfaceAddressEnumerator(iface)
		if err != nil {
			continue
		}
		for _, addr := range addresses {
			network, ok := addr.(*net.IPNet)
			if !ok {
				continue
			}
			ip := network.IP.To4()
			prefix, bits := network.Mask.Size()
			if !ip.IsGlobalUnicast() || bits != 32 || prefix < 1 || prefix > 30 {
				continue
			}
			broadcast := make(net.IP, 4)
			for index := range broadcast {
				broadcast[index] = ip[index] | ^network.Mask[index]
			}
			result = append(result, wakeInterface{ip, broadcast, iface.HardwareAddr.String()})
		}
	}
	return result
}

func WakeMAC(local, peer string, cfg NetworkConfig) string {
	host, _, _ := net.SplitHostPort(local)
	ip := net.ParseIP(host)
	if ip == nil || ip.IsUnspecified() {
		remote, err := net.ResolveUDPAddr("udp4", peer)
		if err != nil {
			return ""
		}
		conn, err := net.DialUDP("udp4", nil, remote)
		if err != nil {
			return ""
		}
		ip = conn.LocalAddr().(*net.UDPAddr).IP
		_ = conn.Close()
	}
	for _, adapter := range wakeInterfaces(cfg) {
		if adapter.local.Equal(ip) {
			return adapter.mac
		}
	}
	return ""
}

func SendWakePacket(addr string, packet []byte) error {
	target, err := net.ResolveUDPAddr("udp4", addr)
	if err != nil {
		return err
	}
	if !target.IP.Equal(net.IPv4bcast) {
		return sendWakeDatagrams(nil, target, packet)
	}
	adapters := wakeInterfaces(DefaultNetworkConfig())
	var failures []error
	if err := sendWakeDatagrams(nil, target, packet); err != nil {
		failures = append(failures, err)
	}
	for _, adapter := range adapters {
		destination := &net.UDPAddr{IP: adapter.broadcast, Port: target.Port}
		if err := sendWakeDatagrams(adapter.local, destination, packet); err != nil {
			failures = append(failures, err)
		}
	}
	if len(failures) == len(adapters)+1 {
		return errors.Join(failures...)
	}
	return nil
}

func sendWakeDatagrams(local net.IP, destination *net.UDPAddr, packet []byte) error {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: local})
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetWriteDeadline(time.Now().Add(time.Second))
	var failure error
	sent := false
	for range 3 {
		written, err := conn.WriteToUDP(packet, destination)
		if err == nil && written != len(packet) {
			err = io.ErrShortWrite
		}
		if err != nil {
			failure = err
		} else {
			sent = true
		}
	}
	if sent {
		return nil
	}
	return failure
}
