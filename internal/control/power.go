package control

import (
	"errors"
	"fmt"
	"net"
	"nexlab/internal/core"
	"time"
)

const (
	WOLMagicPacketSize = 102
	DefaultWOLPort     = 9
)

var (
	ErrInvalidMACAddress   = errors.New("control: invalid MAC address")
	ErrUnsupportedPowerAct = errors.New("control: unsupported power action")
)

type PowerExecutor interface {
	Shutdown(timeoutSec uint32, message string, force bool) error
	Reboot(timeoutSec uint32, message string, force bool) error
	Logoff() error
}

type PowerOptions struct {
	Executor       PowerExecutor
	BroadcastAddr  string
	ShutdownDelay  uint32
	ShutdownReason string
	UDPSender      func(addr string, packet []byte) error
}

type PowerController struct {
	executor       PowerExecutor
	broadcastAddr  string
	shutdownDelay  uint32
	shutdownReason string
	udpSender      func(addr string, packet []byte) error
}

func NewPowerController(opts PowerOptions) *PowerController {
	exec := opts.Executor
	if exec == nil {
		exec = newPlatformPowerExecutor()
	}
	bcast := opts.BroadcastAddr
	if bcast == "" {
		bcast = fmt.Sprintf("255.255.255.255:%d", DefaultWOLPort)
	}
	reason := opts.ShutdownReason
	if reason == "" {
		reason = "NexLab Classroom Management"
	}
	sender := opts.UDPSender
	if sender == nil {
		sender = sendUDPBroadcast
	}
	return &PowerController{
		executor:       exec,
		broadcastAddr:  bcast,
		shutdownDelay:  opts.ShutdownDelay,
		shutdownReason: reason,
		udpSender:      sender,
	}
}

func BuildWOLMagicPacket(macAddr string) ([]byte, error) {
	hw, err := net.ParseMAC(macAddr)
	if err != nil || len(hw) != 6 {
		return nil, fmt.Errorf("%w: %q", ErrInvalidMACAddress, macAddr)
	}
	pkt := make([]byte, WOLMagicPacketSize)
	for i := 0; i < 6; i++ {
		pkt[i] = 0xFF
	}
	for rep := 0; rep < 16; rep++ {
		offset := 6 + rep*6
		copy(pkt[offset:offset+6], hw)
	}
	return pkt, nil
}

func (p *PowerController) Execute(cmd core.PowerCommand) error {
	switch cmd.Action {
	case core.PowerWake:
		pkt, err := BuildWOLMagicPacket(cmd.MAC)
		if err != nil {
			return err
		}
		return p.udpSender(p.broadcastAddr, pkt)
	case core.PowerShutdown:
		return p.executor.Shutdown(p.shutdownTimeout(cmd), p.shutdownMessage(cmd), cmd.Force)
	case core.PowerReboot:
		return p.executor.Reboot(p.shutdownTimeout(cmd), p.shutdownMessage(cmd), cmd.Force)
	case core.PowerLogoff:
		return p.executor.Logoff()
	default:
		return fmt.Errorf("%w: %q", ErrUnsupportedPowerAct, cmd.Action)
	}
}

// shutdownTimeout is the countdown the student machine waits before it powers
// off: the teacher's requested seconds, else the configured default.
func (p *PowerController) shutdownTimeout(cmd core.PowerCommand) uint32 {
	if cmd.Seconds > 0 {
		return cmd.Seconds
	}
	return p.shutdownDelay
}

// shutdownMessage is the text the student machine shows while it counts down.
func (p *PowerController) shutdownMessage(cmd core.PowerCommand) string {
	if cmd.Message != "" {
		return cmd.Message
	}
	return p.shutdownReason
}

func sendUDPBroadcast(addr string, packet []byte) error {
	udpAddr, err := net.ResolveUDPAddr("udp4", addr)
	if err != nil {
		return err
	}
	conn, err := net.DialUDP("udp4", nil, udpAddr)
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetWriteDeadline(time.Now().Add(3 * time.Second))
	n, err := conn.Write(packet)
	if err != nil {
		return err
	}
	if n != len(packet) {
		return fmt.Errorf("control: short WOL packet write: %d/%d", n, len(packet))
	}
	return nil
}
