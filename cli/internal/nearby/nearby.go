// Package nearby is the client for the server's device list: who else is online on this network, and every device
// this one is paired with, wherever it is, plus invites to start a transfer or a pairing with one of them. The
// transfer itself still runs through internal/transfer.
package nearby

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/BioHazard786/Warpdrop/cli/internal/config"
	"github.com/BioHazard786/Warpdrop/cli/internal/lan"
	"github.com/BioHazard786/Warpdrop/cli/internal/protocol"
	"github.com/BioHazard786/Warpdrop/cli/internal/signaling"
)

// Device is another client in the list. ID is only valid for this lobby connection ("lan:..." when the device was
// found on the local network but is not in the server's list). LAN is set when it can also be reached directly.
// Pair is the tag of the pairing with it, when it is a paired device.
type Device struct {
	ID    string
	Name  string
	LAN   *lan.Peer
	Pair  string
	LanID string // its id on the local network, as the server lists it
}

// InLobby says whether the server lists this device (so it can be invited by its ID).
func (d Device) InLobby() bool { return !strings.HasPrefix(d.ID, "lan:") }

// Invitable says whether the server can deliver an invite to it: listed, or heard on the local network with the
// handle it announced there (a VPN gives devices on one Wi-Fi different public addresses, so different lists).
func (d Device) Invitable() bool { return d.InLobby() || (d.LAN != nil && d.LAN.Reach != "") }

// Merge combines the server's list with devices found on the local network. One device in both lists appears
// once, reachable either way: callers prefer the direct route. The two are matched by the local-network id the
// device gave the server; a server too old to pass it on is matched by name.
// shortcut: by name, two devices with the same name on one network collapse into one entry on old servers.
func Merge(lobby []Device, peers []lan.Peer) []Device {
	out := append([]Device(nil), lobby...)
	byLan, byName := map[string]int{}, map[string]int{}
	for i, d := range out {
		if d.LanID != "" {
			byLan[d.LanID] = i
		} else {
			byName[strings.ToLower(d.Name)] = i
		}
	}
	for _, p := range peers {
		i, ok := byLan[p.ID]
		if !ok {
			i, ok = byName[strings.ToLower(p.Name)]
		}
		if ok && out[i].LAN == nil {
			out[i].LAN = &p
			continue
		}
		out = append(out, Device{ID: "lan:" + p.ID, Name: p.Name, LAN: &p})
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Name < out[j].Name || (out[i].Name == out[j].Name && out[i].ID < out[j].ID)
	})
	return out
}

// Event is a change in the list, or an invite from Device: Kind "invite" to receive files, "pair" to pair.
type Event struct {
	Kind   string // "joined" | "left" | "invite" | "pair"
	Device Device
	// invites only: pass both to transfer.RunReceiveNearby
	RoomID, Ticket string
}

// Lobby is a live membership in the device list. Events is closed when the connection ends.
type Lobby struct {
	Events <-chan Event
	// Reach is this device's handle at the server: announce it on the local network (lan.Listener.SetReach) so a
	// device there that cannot connect directly can invite this one anyway.
	Reach string
	// VPN: the server thinks this device's address belongs to a VPN, proxy or hosting network.
	VPN  bool
	sig  *signaling.Client
	mu   sync.Mutex
	list map[string]Device
}

type wireDevice struct {
	PeerID string `json:"peer_id"`
	Device string `json:"device"`
	Lan    string `json:"lan"`
	Pair   string `json:"pair"`
}

func (w wireDevice) device() Device {
	name := protocol.DisplayName(w.Device)
	if name == "" {
		name = "device"
	}
	return Device{ID: w.PeerID, Name: name, Pair: w.Pair, LanID: w.Lan}
}

// JoinOptions say who this device is in the list.
type JoinOptions struct {
	Device string
	// Hidden: it can see and invite others, but only its paired devices list it (and only they can invite it).
	Hidden bool
	// Pairs are the tags of the devices it is paired with: those list it wherever they are.
	Pairs []string
	// LanID is its id on the local network (mDNS, beacons), so others merge the two lists exactly.
	LanID string
}

// Join enters the device list.
func Join(ctx context.Context, cfg config.Config, o JoinOptions) (*Lobby, error) {
	var nets []string
	if srv, err := cfg.Fetch(ctx); err == nil {
		nets = srv.NetTokens(ctx)
	}
	sig, err := signaling.Dial(ctx, cfg.WSURL("/ws?lobby=1"))
	if err != nil {
		return nil, fmt.Errorf("cannot connect to the server: %w", err)
	}
	join := map[string]any{"t": "nearby_join", "v": 2, "device": o.Device, "hidden": o.Hidden,
		"client": map[string]any{"device": o.Device}}
	if len(o.Pairs) > 0 {
		join["pairs"] = o.Pairs
	}
	if o.LanID != "" {
		join["lan"] = o.LanID
	}
	if len(nets) > 0 {
		join["nets"] = nets
	}
	if err := sig.Send(join); err != nil {
		sig.Close()
		return nil, err
	}
	timeout := time.After(10 * time.Second)
	for {
		select {
		case m, ok := <-sig.In:
			if !ok {
				return nil, errors.New("the server closed the connection")
			}
			switch m.T {
			case "nearby_joined":
				return start(ctx, sig, m), nil
			case "error":
				sig.Close()
				return nil, fmt.Errorf("server: %s", m.Message)
			}
		case <-timeout:
			sig.Close()
			return nil, errors.New("the server did not answer")
		case <-ctx.Done():
			sig.Close()
			return nil, ctx.Err()
		}
	}
}

func start(ctx context.Context, sig *signaling.Client, joined signaling.Message) *Lobby {
	events := make(chan Event, 16)
	l := &Lobby{Events: events, sig: sig, list: map[string]Device{}, Reach: joined.Reach, VPN: joined.VPN}
	var first []wireDevice
	_ = json.Unmarshal(joined.Devices, &first)
	for _, w := range first {
		l.list[w.PeerID] = w.device()
	}
	emit := func(e Event) {
		select {
		case events <- e:
		case <-ctx.Done():
		}
	}
	go func() {
		defer close(events)
		for m := range sig.In {
			var w wireDevice
			switch m.T {
			case "nearby_peer":
				if json.Unmarshal(m.Peer, &w) == nil {
					d := w.device()
					l.mu.Lock()
					l.list[d.ID] = d
					l.mu.Unlock()
					emit(Event{Kind: "joined", Device: d})
				}
			case "nearby_peer_left":
				l.mu.Lock()
				d, ok := l.list[m.PeerID]
				delete(l.list, m.PeerID)
				l.mu.Unlock()
				if ok {
					emit(Event{Kind: "left", Device: d})
				}
			case "nearby_invite":
				if json.Unmarshal(m.Peer, &w) == nil && m.RoomID != "" && m.Ticket != "" {
					kind := "invite"
					if m.Kind == "pair" {
						kind = "pair"
					}
					emit(Event{Kind: kind, Device: w.device(), RoomID: m.RoomID, Ticket: m.Ticket})
				}
			}
		}
	}()
	return l
}

// Devices lists everyone currently visible, sorted by name.
func (l *Lobby) Devices() []Device {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]Device, 0, len(l.list))
	for _, d := range l.list {
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Name < out[j].Name || (out[i].Name == out[j].Name && out[i].ID < out[j].ID)
	})
	return out
}

// Invite asks d to join the room this client just created (roomID and token come from room_created): to receive
// files, or with pair set, to pair.
func (l *Lobby) Invite(d Device, roomID, token string, pair bool) error {
	m := map[string]any{"t": "nearby_invite", "room_id": roomID, "token": token}
	switch {
	case d.InLobby():
		m["to"] = d.ID
	case d.LAN != nil && d.LAN.Reach != "":
		m["reach"] = d.LAN.Reach
	default:
		return errors.New("that device can only be reached on the local network")
	}
	if pair {
		m["kind"] = "pair"
	}
	return l.sig.Send(m)
}

// Decline turns an invite down so the sender stops waiting. reason is "declined" or "busy".
func (l *Lobby) Decline(roomID, ticket, reason string) error {
	return l.sig.Send(map[string]any{"t": "nearby_decline", "room_id": roomID, "ticket": ticket, "reason": reason})
}

// Close removes this client from the list.
func (l *Lobby) Close() { l.sig.Close() }

// Pair is a remembered pairing with another device.
type Pair struct {
	Secret string `json:"secret"`
	Name   string `json:"name"`           // what to call the other device (its name when paired, or the user's)
	Auto   bool   `json:"auto,omitempty"` // accept its transfers without asking
	Added  int64  `json:"added"`          // unix ms
}

// Tag names the pairing to the server and in hellos.
func (p Pair) Tag() string { return protocol.PairTag(p.Secret) }

// Pairs is a device's pairings.
type Pairs []Pair

// Tags are what Join wants.
func (ps Pairs) Tags() []string {
	out := make([]string, 0, len(ps))
	for _, p := range ps {
		if t := p.Tag(); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// Find looks a pairing up by its tag.
func (ps Pairs) Find(tag string) (Pair, bool) {
	for _, p := range ps {
		if tag != "" && p.Tag() == tag {
			return p, true
		}
	}
	return Pair{}, false
}

// Secret is ReceiveHooks.PairSecret for these pairings.
func (ps Pairs) Secret(tag string) string {
	p, _ := ps.Find(tag)
	return p.Secret
}
