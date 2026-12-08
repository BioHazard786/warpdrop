package lan

import (
	"net"
	"regexp"
)

var vpnName = regexp.MustCompile(`(?i)^(tun|tap|wg|utun|ipsec|ppp|nordlynx|proton|mullvad|wgcf|cloudflarewarp)|wireguard|openvpn|vpn|wintun|tap-windows`)

// VPN reports whether this machine reaches the internet through a tunnel (WireGuard, OpenVPN, WARP, IPsec, ...).
// It asks the OS which interface would carry a packet to a public address (nothing is sent) and looks at that
// interface: tunnels are point-to-point, have no hardware address, or are named like one. A VPN that only routes
// some traffic (split tunnel, or Tailscale without an exit node) is not reported, which is right: it leaves the
// local network alone.
// shortcut: judged by interface shape and name; a VPN adapter that looks like Ethernet (some TAP drivers) is missed.
func VPN() bool {
	for _, target := range []string{"1.1.1.1:53", "[2606:4700:4700::1111]:53"} {
		c, err := net.Dial("udp", target) // UDP "connect" only picks a route
		if err != nil {
			continue
		}
		ip := c.LocalAddr().(*net.UDPAddr).IP
		c.Close()
		if i := interfaceWith(ip); i != nil && tunnel(*i) {
			return true
		}
	}
	return false
}

func interfaceWith(ip net.IP) *net.Interface {
	all, _ := net.Interfaces()
	for _, i := range all {
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && n.IP.Equal(ip) {
				return &i
			}
		}
	}
	return nil
}

func tunnel(i net.Interface) bool {
	if i.Flags&net.FlagLoopback != 0 || wwan.MatchString(i.Name) {
		return false
	}
	return i.Flags&net.FlagPointToPoint != 0 || len(i.HardwareAddr) == 0 || vpnName.MatchString(i.Name)
}

// wwan are mobile-broadband modems: no hardware address, but not a VPN.
var wwan = regexp.MustCompile(`(?i)^(wwan|rmnet|ccmni|usb\d)`)
