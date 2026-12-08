package lan

import (
	"context"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestParseBeaconRejectsJunk(t *testing.T) {
	for in, ok := range map[string]bool{
		`{"t":"warpdrop","v":2,"id":"abc","name":"Phone","port":4000,"r":"0123456789abcdef0123456789abcdef"}`: true,
		`{"t":"warpdrop_probe","v":2,"id":"abc"}`:                                                             true,
		`{"t":"warpdrop","v":2,"id":"abc","name":"Phone","port":0}`:                                           false,
		`{"t":"warpdrop","v":2,"id":"a b","name":"Phone","port":4000}`:                                        false,
		`{"t":"warpdrop","v":2,"id":"abc","port":4000,"r":"nope"}`:                                            false,
		`{"t":"warpdrop","v":1,"id":"abc","port":4000}`:                                                       false,
		`{"t":"other","v":2,"id":"abc"}`:                                                                      false,
		`garbage`:                                                                                             false,
	} {
		if _, got := parseBeacon([]byte(in)); got != ok {
			t.Errorf("%s: got %v", in, got)
		}
	}
}

func TestLastAddr(t *testing.T) {
	for in, want := range map[string]string{"192.168.29.100/24": "192.168.29.255", "10.1.2.3/22": "10.1.3.255", "127.0.0.1/30": "127.0.0.3"} {
		if got := lastAddr(netip.MustParsePrefix(in)).String(); got != want {
			t.Errorf("%s: got %s want %s", in, got, want)
		}
	}
}

// A device that is not announcing finds one that is, by probing (broadcast, or the sweep where broadcasts drop).
func TestProbeFindsADevice(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	loop := func() []netip.Prefix { return []netip.Prefix{netip.MustParsePrefix("127.0.0.1/30")} }
	go Beacon(ctx, func() Announce {
		return Announce{ID: "phone", Name: "Phone", Port: 4000, Reach: "0123456789abcdef0123456789abcdef"}
	}, loop, func([]Peer) {})
	time.Sleep(100 * time.Millisecond) // let it take BeaconPort
	found := make(chan []Peer, 4)
	go Beacon(ctx, func() Announce { return Announce{ID: "laptop"} }, loop, func(p []Peer) { found <- p })
	select {
	case p := <-found:
		if len(p) != 1 || p[0].ID != "phone" || !strings.HasSuffix(p[0].Addrs[0], ":4000") || p[0].Reach == "" {
			t.Fatalf("got %+v", p)
		}
	case <-ctx.Done():
		t.Fatal("the sweep found nobody")
	}
}

func TestTunnelShapes(t *testing.T) {
	mac := net.HardwareAddr{1, 2, 3, 4, 5, 6}
	for _, c := range []struct {
		i    net.Interface
		want bool
	}{
		{net.Interface{Name: "wlp0s20f3", HardwareAddr: mac, Flags: net.FlagUp | net.FlagBroadcast}, false},
		{net.Interface{Name: "wire", Flags: net.FlagUp | net.FlagPointToPoint}, true}, // WireGuard from NetworkManager
		{net.Interface{Name: "wgcf-profile", Flags: net.FlagUp}, true},
		{net.Interface{Name: "tun0", Flags: net.FlagUp}, true},
		{net.Interface{Name: "ProtonVPN", HardwareAddr: mac, Flags: net.FlagUp}, true},
		{net.Interface{Name: "wwan0", Flags: net.FlagUp}, false},
		{net.Interface{Name: "lo", Flags: net.FlagUp | net.FlagLoopback}, false},
	} {
		if got := tunnel(c.i); got != c.want {
			t.Errorf("%s: got %v", c.i.Name, got)
		}
	}
}
