package autostart

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"
)

const (
	flagsUp       = net.FlagUp | net.FlagBroadcast
	flagsLoopback = net.FlagUp | net.FlagLoopback
)

func links(entries ...Link) LinkSource {
	return func() ([]Link, error) { return entries, nil }
}

func TestWaitForNetworkReturnsWhenReadyImmediately(t *testing.T) {
	calls := 0
	err := WaitForNetwork(context.Background(), time.Second, func() bool { calls++; return true })
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if calls != 1 {
		t.Fatalf("probe calls = %d, want 1", calls)
	}
}

func TestWaitForNetworkPollsUntilReady(t *testing.T) {
	calls := 0
	err := WaitForNetwork(context.Background(), 5*time.Second, func() bool {
		calls++
		return calls >= 3
	})
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if calls != 3 {
		t.Fatalf("probe calls = %d, want 3", calls)
	}
}

func TestWaitForNetworkTimesOut(t *testing.T) {
	err := WaitForNetwork(context.Background(), 50*time.Millisecond, func() bool { return false })
	if !errors.Is(err, ErrNetworkUnavailable) {
		t.Fatalf("err = %v, want ErrNetworkUnavailable", err)
	}
}

func TestWaitForNetworkHonoursContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := WaitForNetwork(ctx, time.Minute, func() bool { return false }); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

func TestUsableNetwork(t *testing.T) {
	cases := []struct {
		name string
		src  LinkSource
		want bool
	}{
		{"no links", links(), false},
		{"nil error path", func() ([]Link, error) { return nil, errors.New("boom") }, false},
		{"loopback only", links(Link{Flags: flagsLoopback, IPs: []net.IP{net.ParseIP("127.0.0.1")}}), false},
		{"link local only", links(Link{Flags: flagsUp, IPs: []net.IP{net.ParseIP("169.254.10.2")}}), false},
		{"down interface", links(Link{Flags: net.FlagBroadcast, IPs: []net.IP{net.ParseIP("192.168.1.9")}}), false},
		{"ipv6 only", links(Link{Flags: flagsUp, IPs: []net.IP{net.ParseIP("fe80::1"), net.ParseIP("2001:db8::1")}}), false},
		{"lan address", links(Link{Flags: flagsUp, IPs: []net.IP{net.ParseIP("192.168.1.9")}}), true},
		{"lan via wireless", links(
			Link{Flags: flagsLoopback, IPs: []net.IP{net.ParseIP("127.0.0.1")}},
			Link{Flags: flagsUp, IPs: []net.IP{net.ParseIP("10.20.30.40")}},
		), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := UsableNetwork(tc.src); got != tc.want {
				t.Fatalf("UsableNetwork = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestSystemLinksDoesNotPanic(t *testing.T) {
	if _, err := SystemLinks(); err != nil {
		t.Fatalf("SystemLinks: %v", err)
	}
}
