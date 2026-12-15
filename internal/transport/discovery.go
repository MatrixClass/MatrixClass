package transport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"sync"
	"time"

	"nexlab/internal/protocol"
)

const (
	DefaultDiscoveryPort     = 39101
	DefaultDiscoveryInterval = 1 * time.Second
)

var (
	ErrDiscoveryTimeout = errors.New("discovery: timed out waiting for teacher beacon")
)

type DiscoveredTeacher struct {
	Beacon protocol.DiscoveryBeacon
	Host   string
	Addr   *net.UDPAddr
}

type DiscoveryConfig struct {
	ProbeAddr     string
	Port          int
	BroadcastAddr string
	Interval      time.Duration
	Network       NetworkConfig
}

var (
	interfaceEnumerator        = net.Interfaces
	interfaceAddressEnumerator = func(iface net.Interface) ([]net.Addr, error) { return iface.Addrs() }
)

func usableInterfaces(interfaces []net.Interface) []net.Interface {
	return usableInterfacesWithConfig(interfaces, NetworkConfig{Mode: NetworkModeMulti})
}

func usableInterfacesWithConfig(interfaces []net.Interface, network NetworkConfig) []net.Interface {
	usable := make([]net.Interface, 0, len(interfaces))
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		if iface.Flags&(net.FlagBroadcast|net.FlagMulticast) == 0 {
			continue
		}
		if interfaceIgnored(iface, network) {
			continue
		}
		usable = append(usable, iface)
	}
	return usable
}

func DefaultDiscoveryConfig() DiscoveryConfig {
	return DiscoveryConfig{
		ProbeAddr:     "255.255.255.255:39100",
		Port:          DefaultDiscoveryPort,
		BroadcastAddr: fmt.Sprintf("255.255.255.255:%d", DefaultDiscoveryPort),
		Interval:      DefaultDiscoveryInterval,
	}
}

// BeaconBroadcaster periodically broadcasts a teacher's DiscoveryBeacon over UDP.
type BeaconBroadcaster struct {
	beacon   protocol.DiscoveryBeacon
	targets  []*net.UDPAddr
	port     int
	explicit string
	mu       sync.RWMutex
	interval time.Duration
	network  NetworkConfig
	conn     *net.UDPConn
	done     chan struct{}
	once     sync.Once
}

func collectBroadcastTargets(port int, explicit string) []*net.UDPAddr {
	return collectBroadcastTargetsWithConfig(port, explicit, DefaultNetworkConfig())
}

func collectBroadcastTargetsWithConfig(port int, explicit string, network NetworkConfig) []*net.UDPAddr {
	seen := make(map[string]struct{})
	var addrs []*net.UDPAddr
	add := func(host string) {
		u, err := net.ResolveUDPAddr("udp4", net.JoinHostPort(host, fmt.Sprintf("%d", port)))
		if err != nil {
			return
		}
		key := u.String()
		if _, ok := seen[key]; !ok {
			seen[key] = struct{}{}
			addrs = append(addrs, u)
		}
	}

	if explicit != "" {
		if u, err := net.ResolveUDPAddr("udp4", explicit); err == nil {
			seen[u.String()] = struct{}{}
			addrs = append(addrs, u)
			if u.IP.String() != net.IPv4bcast.String() {
				return addrs
			}
		}
	}

	add("255.255.255.255")
	if ifaces, err := interfaceEnumerator(); err == nil {
		for _, iface := range usableInterfacesWithConfig(ifaces, network) {
			if iface.Flags&net.FlagBroadcast == 0 {
				continue
			}
			ifAddrs, err := interfaceAddressEnumerator(iface)
			if err != nil {
				continue
			}
			for _, a := range ifAddrs {
				ipNet, ok := a.(*net.IPNet)
				if !ok {
					continue
				}
				ip4 := ipNet.IP.To4()
				if ip4 == nil || len(ipNet.Mask) != 4 {
					continue
				}
				bcast := make(net.IP, 4)
				for i := 0; i < 4; i++ {
					bcast[i] = ip4[i] | ^ipNet.Mask[i]
				}
				add(bcast.String())
			}
		}
	}
	return addrs
}

func StartBeaconBroadcaster(ctx context.Context, beacon protocol.DiscoveryBeacon, cfg DiscoveryConfig) (*BeaconBroadcaster, error) {
	if cfg.Port <= 0 {
		cfg.Port = DefaultDiscoveryPort
	}
	if cfg.Interval <= 0 {
		cfg.Interval = DefaultDiscoveryInterval
	}
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: 0})
	if err != nil {
		return nil, err
	}
	targets := collectBroadcastTargetsWithConfig(cfg.Port, cfg.BroadcastAddr, cfg.Network)
	b := &BeaconBroadcaster{
		beacon:   beacon,
		targets:  targets,
		port:     cfg.Port,
		explicit: cfg.BroadcastAddr,
		interval: cfg.Interval,
		network:  cfg.Network.normalized(),
		conn:     conn,
		done:     make(chan struct{}),
	}
	go b.loop(ctx)
	return b, nil
}

func (b *BeaconBroadcaster) loop(ctx context.Context) {
	payload, err := json.Marshal(b.beacon)
	if err != nil {
		return
	}
	var lastError time.Time
	send := func() {
		b.refreshTargets()
		b.mu.RLock()
		targets := append([]*net.UDPAddr(nil), b.targets...)
		b.mu.RUnlock()
		for _, target := range targets {
			if _, err := b.conn.WriteToUDP(payload, target); err != nil && ctx.Err() == nil && time.Since(lastError) > 30*time.Second {
				log.Printf("discovery: broadcast to %s failed: %v", target, err)
				lastError = time.Now()
			}
		}
	}
	send()
	ticker := time.NewTicker(b.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			_ = b.Close()
			return
		case <-b.done:
			return
		case <-ticker.C:
			send()
		}
	}
}

func (b *BeaconBroadcaster) refreshTargets() {
	targets := collectBroadcastTargetsWithConfig(b.port, b.explicit, b.network)
	b.mu.Lock()
	b.targets = targets
	b.mu.Unlock()
}

func (b *BeaconBroadcaster) Close() error {
	var err error
	b.once.Do(func() {
		close(b.done)
		if b.conn != nil {
			err = b.conn.Close()
		}
	})
	return err
}

// ListenDiscovery listens on a UDP port for DiscoveryBeacon matching channel (empty channel accepts any).
func ListenDiscovery(ctx context.Context, listenAddr string, channel string) (DiscoveredTeacher, error) {
	return ListenDiscoveryFiltered(ctx, listenAddr, channel, nil)
}

// ListenDiscoveryFiltered is ListenDiscovery with an extra acceptance check,
// used to skip beacons that are unsigned or signed by an untrusted teacher.
func ListenDiscoveryFiltered(ctx context.Context, listenAddr string, channel string, accept func(protocol.DiscoveryBeacon) bool) (DiscoveredTeacher, error) {
	return listenDiscovery(ctx, listenAddr, channel, accept, DiscoveryConfig{}, nil)
}

const probeLabel = "MatrixClass/discovery/v1\x00"

func discoveryProbe(channel string) []byte {
	packet := make([]byte, 1024)
	copy(packet, probeLabel+channel)
	return packet
}

func (listener *KCPListener) enableDiscovery(beacon protocol.DiscoveryBeacon) {
	answer, err := json.Marshal(beacon)
	probe := discoveryProbe(beacon.Channel)
	if err != nil || len(answer) > len(probe) || len(beacon.Channel) > 64 {
		return
	}
	listener.discovery.Store(&discoveryReply{probe: probe, answer: answer})
}

type discoveryReply struct{ probe, answer []byte }

func (reply *discoveryReply) matches(data []byte) bool {
	return reply != nil && len(data) == len(reply.probe) && bytes.Equal(data, reply.probe)
}

func listenDiscovery(ctx context.Context, listenAddr string, channel string, accept func(protocol.DiscoveryBeacon) bool, cfg DiscoveryConfig, report func(string)) (DiscoveredTeacher, error) {
	if listenAddr == "" {
		listenAddr = fmt.Sprintf(":%d", DefaultDiscoveryPort)
	}
	pc, err := net.ListenPacket("udp4", listenAddr)
	if err != nil && cfg.ProbeAddr != "" {
		host, _, _ := net.SplitHostPort(listenAddr)
		log.Printf("discovery: cannot bind %s: %v; using active discovery", listenAddr, err)
		pc, err = net.ListenPacket("udp4", net.JoinHostPort(host, "0"))
	}
	if err != nil {
		return DiscoveredTeacher{}, err
	}
	defer pc.Close()

	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = pc.Close()
		case <-done:
		}
	}()
	defer close(done)

	buf := make([]byte, 8192)
	var probePort int
	if cfg.ProbeAddr != "" {
		target, err := net.ResolveUDPAddr("udp4", cfg.ProbeAddr)
		if err != nil {
			return DiscoveredTeacher{}, err
		}
		probePort = target.Port
	}
	probe := discoveryProbe(channel)
	nextProbe := time.Now()
	nextReport := nextProbe.Add(4 * time.Second)
	otherChannel := false
	for {
		if ctx.Err() != nil {
			return DiscoveredTeacher{}, ctx.Err()
		}
		if probePort > 0 && !time.Now().Before(nextProbe) {
			for _, target := range collectBroadcastTargetsWithConfig(probePort, cfg.ProbeAddr, cfg.Network) {
				_, _ = pc.WriteTo(probe, target)
			}
			nextProbe = time.Now().Add(3 * time.Second)
		}
		if report != nil && !time.Now().Before(nextReport) {
			if cfg.Network.TeacherIP != "" {
				report("指定教师机未响应，请核对 IP、频道和 UDP 39100")
			} else if otherChannel {
				report("收到其他频道的广播，请核对两端频道 ID")
			} else {
				report("未收到教师端响应，请检查网络或在参数设置填写教师机 IP")
			}
			otherChannel = false
			nextReport = time.Now().Add(15 * time.Second)
		}
		_ = pc.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
		n, addr, err := pc.ReadFrom(buf)
		if err != nil {
			if ctx.Err() != nil {
				return DiscoveredTeacher{}, ctx.Err()
			}
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				continue
			}
			return DiscoveredTeacher{}, err
		}
		var beacon protocol.DiscoveryBeacon
		if cfg.Network.TeacherIP != "" {
			peer, ok := addr.(*net.UDPAddr)
			if !ok || peer.IP.String() != cfg.Network.TeacherIP {
				continue
			}
		}
		if err := json.Unmarshal(buf[:n], &beacon); err != nil {
			continue
		}
		if beacon.Role != "" && beacon.Role != "teacher" {
			continue
		}
		if channel != "" && beacon.Channel != channel {
			otherChannel = true
			continue
		}
		if beacon.KCPPort < 1 || beacon.KCPPort > 65535 {
			continue
		}
		if accept != nil && !accept(beacon) {
			nextReport = time.Now().Add(15 * time.Second)
			continue
		}
		udpAddr, _ := addr.(*net.UDPAddr)
		host := ""
		if udpAddr != nil {
			host = udpAddr.IP.String()
		}
		return DiscoveredTeacher{
			Beacon: beacon,
			Host:   host,
			Addr:   udpAddr,
		}, nil
	}
}
