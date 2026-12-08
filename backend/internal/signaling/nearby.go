package signaling

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	// MaxLobby caps how many devices one network's lobby lists.
	MaxLobby = 50
	// MaxPairs caps the paired devices one client may name when it joins, and MaxPairGroup the clients sharing one
	// pair (the two devices, plus a few open tabs of each).
	MaxPairs     = 64
	MaxPairGroup = 10
	// maxNets caps the extra network tokens per join (one per IP family is all a client needs).
	maxNets = 4
	// NetTokenTTL is how long a network token from /api/net stays valid.
	NetTokenTTL = 5 * time.Minute
)

var (
	pairTag = regexp.MustCompile(`^[0-9a-f]{32}$`)
	lanID   = regexp.MustCompile(`^[0-9A-Za-z_-]{1,64}$`)
)

// nearbyPeer is a client in the device list. It belongs to groups: "n:<network key>" for every network it proved it
// is on, and "p:<tag>" for every device it is paired with. Others in a shared pair group always see it; others in a
// shared network group see it unless it is hidden.
type nearbyPeer struct {
	id, device string
	nets       []string // "n:..." groups
	pairs      []string // "p:..." groups
	client     json.RawMessage
	hidden     bool   // listed only to paired devices, and cannot be invited by anyone else on the network
	lan        string // its id on the local network (mDNS, beacons), so clients can merge the two lists exactly
	reach      string // secret handle it announces on the local network: anyone who heard it can invite it from anywhere
}

func (p *nearbyPeer) groups() []string { return append(append([]string(nil), p.nets...), p.pairs...) }

// sharedPair is a pair group both are in ("" if none).
func sharedPair(a, b *nearbyPeer) string {
	for _, x := range a.pairs {
		for _, y := range b.pairs {
			if x == y {
				return x
			}
		}
	}
	return ""
}

func sharedNet(a, b *nearbyPeer) bool {
	for _, x := range a.nets {
		for _, y := range b.nets {
			if x == y {
				return true
			}
		}
	}
	return false
}

// canSee says whether viewer lists p.
func canSee(viewer, p *nearbyPeer) bool {
	return sharedPair(viewer, p) != "" || (!p.hidden && sharedNet(viewer, p))
}

// NetworkKey groups clients that probably share a LAN: the same public IPv4, the same IPv6 /64, or any private,
// loopback or link-local address (a server that sees those is itself on the LAN, e.g. self-hosted at home).
// shortcut: same public IP also groups unrelated users behind one carrier-grade NAT or office; paired devices and
// the local network's reach tokens are the precise routes, this one is the zero-setup guess.
func NetworkKey(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return ip // unknown format: a lobby of one
	}
	a = a.Unmap()
	switch {
	case a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast():
		return "lan"
	case a.Is6():
		p, _ := a.Prefix(64)
		return p.String()
	}
	return a.String()
}

// NetToken proves, for NetTokenTTL, that its holder reached the server from ip's network. A device whose browser
// or app talks to the server over IPv6 fetches one over IPv4 too (and the other way round) and joins with both, so
// it shares a list with devices on the same Wi-Fi that only have the other family.
func (h *Hub) NetToken(ip string, now time.Time) string {
	body := base64.RawURLEncoding.EncodeToString([]byte(NetworkKey(ip))) + "." + strconv.FormatInt(now.Add(NetTokenTTL).Unix(), 10)
	return body + "." + h.netSig(body)
}

func (h *Hub) netSig(body string) string {
	m := hmac.New(sha256.New, h.netSecret)
	m.Write([]byte(body))
	return hex.EncodeToString(m.Sum(nil)[:16])
}

// netFromToken returns the network key a token proves, if it is genuine and fresh.
func (h *Hub) netFromToken(tok string, now time.Time) (string, bool) {
	i := strings.LastIndexByte(tok, '.')
	if i < 0 || len(tok) > 256 || !hmac.Equal([]byte(tok[i+1:]), []byte(h.netSig(tok[:i]))) {
		return "", false
	}
	key, exp, ok := strings.Cut(tok[:i], ".")
	e, err := strconv.ParseInt(exp, 10, 64)
	k, kerr := base64.RawURLEncoding.DecodeString(key)
	if !ok || err != nil || kerr != nil || now.Unix() > e {
		return "", false
	}
	return string(k), true
}

func (h *Hub) nearbyJoin(c *Client, m in) {
	if m.V != Version {
		c.send(errMsg(ErrUnsupported, "protocol v2 required"))
		return
	}
	if c.room != nil || c.lobby != nil || len(m.Device) > 128 || len(m.Pairs) > MaxPairs || len(m.Nets) > maxNets ||
		(m.Lan != "" && !lanID.MatchString(m.Lan)) {
		c.send(errMsg(ErrBadRequest, "bad nearby join"))
		return
	}
	for _, t := range m.Pairs {
		if !pairTag.MatchString(t) {
			c.send(errMsg(ErrBadRequest, "bad pair tag"))
			return
		}
	}
	if !h.Lobby.Allow(c.ip) {
		slog.Warn("rate limited", "action", "nearby_join", "ip", c.ip)
		c.send(errMsg(ErrRateLimited, "too many attempts"))
		return
	}
	home := "n:" + NetworkKey(c.ip)
	if len(h.lobbies[home]) >= MaxLobby {
		c.send(errMsg(ErrRoomFull, "too many devices on this network"))
		return
	}
	p := &nearbyPeer{id: randHex(4), device: m.Device, client: m.Client, hidden: m.Hidden, lan: m.Lan,
		reach: randHex(16), nets: []string{home}}
	add := func(list *[]string, g string, max int) {
		for _, x := range *list {
			if x == g {
				return
			}
		}
		if len(h.lobbies[g]) < max { // a full extra group is skipped, not fatal: the home network still works
			*list = append(*list, g)
		}
	}
	now := time.Now()
	for _, t := range m.Nets {
		if k, ok := h.netFromToken(t, now); ok {
			add(&p.nets, "n:"+k, MaxLobby)
		}
	}
	for _, t := range m.Pairs {
		add(&p.pairs, "p:"+t, MaxPairGroup)
	}
	others := h.around(p)
	devices := make([]map[string]any, 0, len(others))
	for _, o := range others {
		if canSee(p, o.lobby) {
			devices = append(devices, peerInfo(o.lobby, p))
		}
	}
	for _, g := range p.groups() {
		if h.lobbies[g] == nil {
			h.lobbies[g] = map[string]*Client{}
		}
		h.lobbies[g][p.id] = c
	}
	c.lobby = p
	h.reach[p.reach] = c
	vpn := h.VPN != nil && h.VPN(c.ip)
	slog.Info("nearby joined", "ip", c.ip, "device", p.device, "hidden", p.hidden, "networks", len(p.nets),
		"pairs", len(p.pairs), "vpn", vpn, "peers", len(others))
	c.send(msg(map[string]any{"t": "nearby_joined", "peer_id": p.id, "devices": devices, "reach": p.reach, "vpn": vpn}))
	for _, o := range others {
		if canSee(o.lobby, p) {
			o.send(msg(map[string]any{"t": "nearby_peer", "peer": peerInfo(p, o.lobby)}))
		}
	}
}

// around lists every other client in any of p's groups, once each.
func (h *Hub) around(p *nearbyPeer) map[string]*Client {
	out := map[string]*Client{}
	for _, g := range p.groups() {
		for id, o := range h.lobbies[g] {
			if id != p.id {
				out[id] = o
			}
		}
	}
	return out
}

// peerInfo is p as viewer sees it: pair is the tag of the pairing they share, so viewer knows which of its paired
// devices this is.
func peerInfo(p, viewer *nearbyPeer) map[string]any {
	m := map[string]any{"peer_id": p.id, "device": p.device, "client": p.client}
	if p.lan != "" {
		m["lan"] = p.lan
	}
	if t := sharedPair(viewer, p); t != "" {
		m["pair"] = strings.TrimPrefix(t, "p:")
	}
	return m
}

// nearbyLeave removes c from its lobby (it asked to hide, or its socket is gone).
func (h *Hub) nearbyLeave(c *Client) {
	p := c.lobby
	if p == nil {
		return
	}
	c.lobby = nil
	others := h.around(p)
	for _, g := range p.groups() {
		delete(h.lobbies[g], p.id)
		if len(h.lobbies[g]) == 0 {
			delete(h.lobbies, g)
		}
	}
	delete(h.reach, p.reach)
	slog.Info("nearby left", "ip", c.ip, "device", p.device, "peers", len(others))
	gone := msg(map[string]any{"t": "nearby_peer_left", "peer_id": p.id})
	for _, o := range others {
		if canSee(o.lobby, p) {
			o.send(gone)
		}
	}
}

// nearbyInvite asks a device to join the sender's room. The device is either one the sender can see (to: its peer id)
// or one it heard on its local network (reach: the handle that device announces there, which works across lobbies:
// VPNs give devices on one Wi-Fi different public addresses). Only the room's creator (it holds the token) can
// invite, and the room must have been created with nearby:true so nobody can join it without a ticket.
// kind "pair" asks to pair instead of to send files.
func (h *Hub) nearbyInvite(c *Client, m in) {
	p := c.lobby
	if p == nil || (m.To == "") == (m.Reach == "") || m.To == p.id {
		c.send(errMsg(ErrBadRequest, "join the nearby list first"))
		return
	}
	var dst *Client
	if m.To != "" {
		if o := h.around(p)[m.To]; o != nil && canSee(p, o.lobby) {
			dst = o
		}
	} else if o := h.reach[m.Reach]; o != nil && o != c {
		dst = o
	}
	r := h.rooms[m.RoomID]
	if dst == nil || r == nil || !r.gated || subtle.ConstantTimeCompare([]byte(r.token), []byte(m.Token)) != 1 ||
		(m.Kind != "" && m.Kind != "pair") {
		c.send(errMsg(ErrNotFound, "peer or room not found"))
		return
	}
	if len(r.tickets) >= MaxReceivers {
		c.send(errMsg(ErrRoomFull, "too many pending invites"))
		return
	}
	if !h.Invite.Allow(c.ip) {
		slog.Warn("rate limited", "action", "nearby_invite", "ip", c.ip)
		c.send(errMsg(ErrRateLimited, "too many invites"))
		return
	}
	ticket := randHex(8)
	r.tickets[ticket] = m.To + m.Reach // echoed in invite_declined exactly as the sender named the device
	inv := map[string]any{"t": "nearby_invite", "peer": peerInfo(p, dst.lobby), "room_id": r.id, "ticket": ticket}
	if m.Kind != "" {
		inv["kind"] = m.Kind
	}
	dst.send(msg(inv))
}

// nearbyDecline turns an invite down: the ticket is spent and the room's sender hears invite_declined with the
// device as it named it, so it can stop waiting. Only whoever holds the ticket can do this.
func (h *Hub) nearbyDecline(c *Client, m in) {
	p := c.lobby
	r := h.rooms[m.RoomID]
	invited, ok := "", false
	if r != nil {
		invited, ok = r.tickets[m.Ticket]
	}
	if p == nil || !ok || !r.gated {
		return // nothing to tell: the room or invite is already gone
	}
	delete(r.tickets, m.Ticket)
	reason := "declined"
	if m.Reason == "busy" {
		reason = "busy"
	}
	if r.sender != nil {
		r.sender.send(msg(map[string]any{"t": "invite_declined", "peer_id": invited, "device": p.device, "reason": reason}))
	}
}
