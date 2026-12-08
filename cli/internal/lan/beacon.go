package lan

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/BioHazard786/Warpdrop/cli/internal/protocol"
)

// Beacons are the fallback for networks that drop mDNS (many office, campus and mesh Wi-Fi setups filter multicast).
// Every device sends a small JSON beacon by UDP broadcast, answers probes with a unicast beacon, and, while it has
// heard nobody, probes every address on its subnet directly: broadcast and unicast often get through where
// multicast does not.
//
// shortcut: a second WarpDrop on the same machine cannot bind BeaconPort, so it hears no broadcasts; it still finds
// devices by probing (their answers come back to its own port). Set SO_REUSEADDR/SO_REUSEPORT if that matters.

const (
	BeaconPort  = 53319
	beaconEvery = 5 * time.Second
	beaconStale = 16 * time.Second // three missed beacons
	sweepAfter  = 4 * time.Second  // first sweep, if nobody answered the broadcast probe by then
	sweepEvery  = time.Minute      // later sweeps, while the list is still empty
	sweepMax    = 1024             // hosts probed per network at most (a /22)
)

// Announce is what this device says about itself. Port 0 means it is not reachable (hidden): it then sends no
// beacons and answers no probes, but still listens and probes.
type Announce struct {
	ID, Name, Client, Reach string
	Port                    int
}

type beacon struct {
	T      string `json:"t"` // "warpdrop" (a beacon) or "warpdrop_probe"
	V      int    `json:"v"`
	ID     string `json:"id"`
	Name   string `json:"name,omitempty"`
	Client string `json:"client,omitempty"`
	Port   int    `json:"port,omitempty"`
	Reach  string `json:"r,omitempty"`
}

var (
	idOK    = regexp.MustCompile(`^[0-9A-Za-z_-]{1,64}$`)
	reachOK = regexp.MustCompile(`^[0-9a-f]{32}$`)
)

// parseBeacon validates one datagram from anyone on the network.
func parseBeacon(b []byte) (beacon, bool) {
	var m beacon
	if len(b) > 1024 || json.Unmarshal(b, &m) != nil || m.V != 2 || !idOK.MatchString(m.ID) {
		return beacon{}, false
	}
	switch m.T {
	case "warpdrop_probe":
		return m, true
	case "warpdrop":
		return m, m.Port > 0 && m.Port < 65536 && len(m.Name) <= 128 && len(m.Client) <= 32 && (m.Reach == "" || reachOK.MatchString(m.Reach))
	}
	return beacon{}, false
}

// Beacon runs the fallback discovery until ctx ends, calling onChange with the whole sorted list whenever it
// changes. self is asked each time this device announces itself. nets lists the IPv4 networks to broadcast to and
// sweep (nil: this machine's LAN interfaces; Android passes its Wi-Fi network, which Go cannot read there).
func Beacon(ctx context.Context, self func() Announce, nets func() []netip.Prefix, onChange func([]Peer)) error {
	if nets == nil {
		nets = localNets
	}
	c, err := net.ListenUDP("udp4", &net.UDPAddr{Port: BeaconPort})
	if err != nil { // taken (another WarpDrop here): probes still work, answers come back to our own port
		if c, err = net.ListenUDP("udp4", &net.UDPAddr{}); err != nil {
			return err
		}
	}
	b := &beacons{c: c, self: self, nets: nets, onChange: onChange, seen: map[string]heard{}}
	go func() {
		<-ctx.Done()
		c.Close()
	}()
	go b.read()
	b.send(beacon{T: "warpdrop_probe", V: 2, ID: self().ID}, b.broadcasts())
	b.announce()
	tick := time.NewTicker(beaconEvery)
	defer tick.Stop()
	sweep := time.After(sweepAfter)
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
			b.announce()
			b.prune()
		case <-sweep:
			if b.empty() {
				b.sweep()
			}
			sweep = time.After(sweepEvery)
		}
	}
}

type heard struct {
	p  Peer
	at time.Time
}

type beacons struct {
	c        *net.UDPConn
	self     func() Announce
	nets     func() []netip.Prefix
	onChange func([]Peer)
	mu       sync.Mutex
	seen     map[string]heard
}

func (b *beacons) mine() (beacon, bool) {
	a := b.self()
	return beacon{T: "warpdrop", V: 2, ID: a.ID, Name: truncate(a.Name, 120), Client: a.Client, Port: a.Port, Reach: a.Reach}, a.Port > 0
}

func (b *beacons) announce() {
	if m, ok := b.mine(); ok {
		b.send(m, b.broadcasts())
	}
}

func (b *beacons) send(m beacon, to []netip.Addr) {
	msg, _ := json.Marshal(m)
	for _, a := range to {
		_, _ = b.c.WriteToUDPAddrPort(msg, netip.AddrPortFrom(a, BeaconPort))
	}
}

func (b *beacons) broadcasts() []netip.Addr {
	out := []netip.Addr{netip.AddrFrom4([4]byte{255, 255, 255, 255})}
	for _, n := range b.nets() {
		out = append(out, lastAddr(n))
	}
	return out
}

// sweep probes every host of every local network directly, for networks that drop broadcasts too.
func (b *beacons) sweep() {
	m, _ := json.Marshal(beacon{T: "warpdrop_probe", V: 2, ID: b.self().ID})
	for _, n := range b.nets() {
		hosts := 0
		for a := n.Masked().Addr().Next(); n.Contains(a) && hosts < sweepMax; a = a.Next() {
			if a == lastAddr(n) {
				break
			}
			hosts++
			_, _ = b.c.WriteToUDPAddrPort(m, netip.AddrPortFrom(a, BeaconPort))
			if hosts%64 == 0 {
				time.Sleep(5 * time.Millisecond) // don't flood the access point's queue
			}
		}
	}
}

func (b *beacons) read() {
	buf := make([]byte, 2048)
	for {
		n, from, err := b.c.ReadFromUDPAddrPort(buf)
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil {
			continue
		}
		m, ok := parseBeacon(buf[:n])
		if !ok || m.ID == b.self().ID {
			continue
		}
		if m.T == "warpdrop_probe" {
			if mine, ok := b.mine(); ok {
				msg, _ := json.Marshal(mine)
				_, _ = b.c.WriteToUDPAddrPort(msg, from)
			}
			continue
		}
		name := protocol.DisplayName(m.Name)
		if name == "" {
			name = "device"
		}
		p := Peer{ID: m.ID, Name: name, Reach: m.Reach, Addrs: []string{netip.AddrPortFrom(from.Addr().Unmap(), uint16(m.Port)).String()}}
		b.mu.Lock()
		old, had := b.seen[m.ID]
		b.seen[m.ID] = heard{p, time.Now()}
		changed := !had || old.p.Name != p.Name || old.p.Reach != p.Reach || old.p.Addrs[0] != p.Addrs[0]
		b.mu.Unlock()
		if changed {
			b.report()
		}
	}
}

func (b *beacons) prune() {
	b.mu.Lock()
	changed := false
	for id, h := range b.seen {
		if time.Since(h.at) > beaconStale {
			delete(b.seen, id)
			changed = true
		}
	}
	b.mu.Unlock()
	if changed {
		b.report()
	}
}

func (b *beacons) empty() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.seen) == 0
}

func (b *beacons) report() {
	b.mu.Lock()
	out := make([]Peer, 0, len(b.seen))
	for _, h := range b.seen {
		out = append(out, h.p)
	}
	b.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	b.onChange(out)
}

func lastAddr(n netip.Prefix) netip.Addr {
	a := n.Masked().Addr().As4()
	host := uint32(1)<<(32-n.Bits()) - 1
	v := (uint32(a[0])<<24 | uint32(a[1])<<16 | uint32(a[2])<<8 | uint32(a[3])) | host
	return netip.AddrFrom4([4]byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)})
}

// localNets is this machine's LAN IPv4 networks (same filter as the mDNS announcement), /30 and wider.
func localNets() []netip.Prefix {
	var out []netip.Prefix
	ifaces, _ := lanAddrs()
	for _, i := range ifaces {
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil {
				ones, _ := n.Mask.Size()
				ip, _ := netip.AddrFromSlice(n.IP.To4())
				if ones >= 8 && ones <= 30 && !ip.IsLinkLocalUnicast() {
					out = append(out, netip.PrefixFrom(ip, ones))
				}
			}
		}
	}
	return out
}

// ParseNet parses "192.168.1.23/24" (an address with its prefix length) for apps that pass their own network.
func ParseNet(s string) (netip.Prefix, error) {
	p, err := netip.ParsePrefix(strings.TrimSpace(s))
	if err != nil || !p.Addr().Is4() || p.Bits() < 8 || p.Bits() > 30 {
		return netip.Prefix{}, fmt.Errorf("not an IPv4 network: %q", s)
	}
	return p, nil
}
