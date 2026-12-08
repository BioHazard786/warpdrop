// Package server wires HTTP routes: /ws, /relay/<ticket>, /api/config, /healthz and the embedded SPA.
package server

import (
	"encoding/json"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/gorilla/websocket"

	"github.com/BioHazard786/Warpdrop/backend/internal/config"
	"github.com/BioHazard786/Warpdrop/backend/internal/ice"
	"github.com/BioHazard786/Warpdrop/backend/internal/ratelimit"
	"github.com/BioHazard786/Warpdrop/backend/internal/relay"
	"github.com/BioHazard786/Warpdrop/backend/internal/signaling"
	"github.com/BioHazard786/Warpdrop/backend/internal/version"
	"github.com/BioHazard786/Warpdrop/backend/internal/vpn"
)

const (
	maxConnsPerIP = 20
	// The nearby list holds one idle socket per open tab for as long as the tab is open, so it has its own pool:
	// otherwise a household or office behind one address would use up the transfer cap just by having tabs open.
	maxLobbyConnsPerIP = 100
)

// contentPolicy is the SPA's CSP; extra are origins it may also fetch from (the nearby IPv4/IPv6-only hosts).
func contentPolicy(extra []string) string {
	connect := strings.TrimSpace("'self' ws: wss: " + strings.Join(extra, " "))
	return "default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; style-src 'self' 'unsafe-inline'; " +
		"img-src 'self' data: blob:; font-src 'self' data:; connect-src " + connect + "; " +
		"frame-src 'self'; worker-src 'self'; object-src 'none'; base-uri 'self'; frame-ancestors 'self'"
}

type Server struct {
	cfg   config.Config
	hub   *signaling.Hub
	relay *relay.Relay
	conns *ratelimit.Conns
	lobby *ratelimit.Conns // /ws?lobby=1
	up    websocket.Upgrader
	spa   fs.FS
	csp   string
	// VPN flags client addresses on VPN and hosting networks for the nearby list; main loads its table.
	VPN *vpn.Detector
}

// New builds the handler. spa may be nil (API only).
func New(cfg config.Config, spa fs.FS) (*Server, http.Handler) {
	s := &Server{cfg: cfg, conns: ratelimit.NewConns(maxConnsPerIP), lobby: ratelimit.NewConns(maxLobbyConnsPerIP), spa: spa,
		VPN: &vpn.Detector{}}
	var origins []string
	for _, u := range cfg.NearbyNetURLs {
		if p, err := url.Parse(u); err == nil && p.Host != "" {
			origins = append(origins, p.Scheme+"://"+p.Host)
		}
	}
	s.csp = contentPolicy(origins)
	s.up = websocket.Upgrader{ReadBufferSize: 32 << 10, WriteBufferSize: 32 << 10, CheckOrigin: s.checkOrigin}
	var tickets signaling.Tickets
	if cfg.RelayEnabled {
		s.relay = relay.New(cfg.RelayMaxMbps, cfg.RelayMaxConns, websocket.Upgrader{
			ReadBufferSize: 64 << 10, WriteBufferSize: 64 << 10, CheckOrigin: s.checkOrigin,
		})
		tickets = s.relay
	}
	s.hub = signaling.NewHub(tickets)
	s.hub.VPN = s.VPN.Is
	if k := cfg.RateScale; k > 0 && k != 1 {
		s.hub.Create = ratelimit.NewIP(10*k, max(1, int(5*k)))
		s.hub.Join = ratelimit.NewIP(30*k, max(1, int(10*k)))
		s.hub.Relay = ratelimit.NewIP(30*k, max(1, int(10*k)))
		s.hub.Invite = ratelimit.NewIP(30*k, max(1, int(10*k)))
		s.hub.Lobby = ratelimit.NewIP(60*k, max(1, int(20*k)))
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /ws", s.serveWS)
	if s.relay != nil {
		mux.HandleFunc("GET /relay/{ticket}", s.relay.Handler)
	}
	mux.HandleFunc("GET /api/config", s.serveConfig)
	mux.HandleFunc("GET /api/net", s.serveNet)
	mux.HandleFunc("GET /.well-known/assetlinks.json", s.serveAssetLinks)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	mux.HandleFunc("GET /", s.serveSPA)
	return s, mux
}

// Hub exposes the signaling hub (tests, janitor).
func (s *Server) Hub() *signaling.Hub { return s.hub }

// Janitor sweeps idle rate-limit buckets until stop is closed.
func (s *Server) Janitor(stop <-chan struct{}) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			for _, l := range []*ratelimit.IP{s.hub.Create, s.hub.Join, s.hub.Relay, s.hub.Invite, s.hub.Lobby} {
				l.Sweep(10 * time.Minute)
			}
		case <-stop:
			return
		}
	}
}

// checkOrigin allows no Origin (CLI), the same host, and ALLOWED_ORIGINS.
func (s *Server) checkOrigin(r *http.Request) bool {
	o := r.Header.Get("Origin")
	if o == "" {
		return true
	}
	u, err := url.Parse(o)
	if err != nil {
		return false
	}
	if strings.EqualFold(u.Host, r.Host) {
		return true
	}
	for _, a := range s.cfg.AllowedOrigins {
		if strings.EqualFold(a, o) {
			return true
		}
	}
	slog.Warn("origin rejected", "origin", o, "host", r.Host, "path", r.URL.Path)
	return false
}

// ClientIP returns the peer IP, honoring X-Forwarded-For only when the direct peer is a trusted proxy.
func ClientIP(r *http.Request, trusted []netip.Prefix) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if len(trusted) == 0 {
		return host
	}
	isTrusted := func(ip string) bool {
		a, err := netip.ParseAddr(ip)
		if err != nil {
			return false
		}
		for _, p := range trusted {
			if p.Contains(a.Unmap()) {
				return true
			}
		}
		return false
	}
	if !isTrusted(host) {
		return host
	}
	// walk X-Forwarded-For right to left; the first hop that is not a trusted proxy is the client
	hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for i := len(hops) - 1; i >= 0; i-- {
		h := strings.TrimSpace(hops[i])
		if h == "" {
			continue
		}
		if !isTrusted(h) {
			return h
		}
	}
	return host
}

func (s *Server) serveWS(w http.ResponseWriter, r *http.Request) {
	ip := ClientIP(r, s.cfg.TrustedProxies)
	pool, max, lobby := s.conns, maxConnsPerIP, r.URL.Query().Get("lobby") == "1"
	if lobby {
		pool, max = s.lobby, maxLobbyConnsPerIP
	}
	if !pool.Acquire(ip) {
		slog.Warn("too many connections", "ip", ip, "max", max, "lobby", lobby)
		http.Error(w, "too many connections", http.StatusTooManyRequests)
		return
	}
	defer pool.Release(ip)
	conn, err := s.up.Upgrade(w, r, nil)
	if err != nil {
		slog.Debug("ws upgrade failed", "ip", ip, "err", err) // Upgrade already wrote the response
		return
	}
	c := signaling.NewClient(s.hub, conn, ip)
	c.LobbyOnly = lobby
	c.Serve()
}

func (s *Server) serveConfig(w http.ResponseWriter, _ *http.Request) {
	c := ice.Build(s.cfg.STUNURLs, s.cfg.TURNURLs, s.cfg.TURNSecret, s.relay != nil, signaling.MaxReceivers, time.Now())
	c.Version = version.Version
	c.NetURLs = s.cfg.NearbyNetURLs
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if err := json.NewEncoder(w).Encode(c); err != nil {
		slog.Warn("config encode failed", "err", err)
	}
}

// serveNet hands out a token proving which network the caller reached this server from (see Hub.NetToken). The web
// app fetches it from this server's IPv4-only and IPv6-only hostnames, which are other origins: only the site itself
// (a parent domain of the host asked, or ALLOWED_ORIGINS) may read it, so no other website can learn a visitor's token.
func (s *Server) serveNet(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Vary", "Origin")
	if o := r.Header.Get("Origin"); o != "" {
		if !s.netOriginOK(o, r.Host) {
			http.Error(w, "origin not allowed", http.StatusForbidden)
			return
		}
		h.Set("Access-Control-Allow-Origin", o)
	}
	h.Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"token": s.hub.NetToken(ClientIP(r, s.cfg.TrustedProxies), time.Now())})
}

func (s *Server) netOriginOK(origin, host string) bool {
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	h := strings.ToLower(hostOnly(host))
	o := strings.ToLower(u.Hostname())
	if h == o || strings.HasSuffix(h, "."+o) {
		return true
	}
	for _, a := range s.cfg.AllowedOrigins {
		if strings.EqualFold(a, origin) {
			return true
		}
	}
	return false
}

func hostOnly(hostport string) string {
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		return h
	}
	return hostport
}

// serveAssetLinks lets Android verify that this domain's /r/ links belong to the app (Digital Asset Links).
func (s *Server) serveAssetLinks(w http.ResponseWriter, r *http.Request) {
	if len(s.cfg.AndroidCertSHA256) == 0 {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	_ = json.NewEncoder(w).Encode([]any{map[string]any{
		"relation": []string{"delegate_permission/common.handle_all_urls"},
		"target": map[string]any{
			"namespace":                "android_app",
			"package_name":             s.cfg.AndroidPackage,
			"sha256_cert_fingerprints": s.cfg.AndroidCertSHA256,
		},
	}})
}

func (s *Server) serveSPA(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Security-Policy", s.csp)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	if s.spa == nil {
		http.NotFound(w, r)
		return
	}
	name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if name == "" {
		name = "index.html"
	}
	if strings.HasPrefix(name, "api/") || strings.HasPrefix(name, "relay/") || name == "ws" {
		http.NotFound(w, r) // never serve the SPA for backend paths
		return
	}
	if st, err := fs.Stat(s.spa, name); err != nil || st.IsDir() {
		if strings.HasPrefix(name, "assets/") || path.Ext(name) != "" {
			http.NotFound(w, r) // a missing asset must 404, not return HTML
			return
		}
		name = "index.html" // client-side route
	}
	if strings.HasPrefix(name, "assets/") {
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		h.Set("Cache-Control", "no-cache")
	}
	if name == "sw.js" {
		h.Set("Service-Worker-Allowed", "/")
	}
	http.ServeFileFS(w, r, s.spa, name)
}
