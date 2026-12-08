// Package vpn tells whether a client address belongs to a VPN, proxy or hosting network, so the nearby list can
// explain why it is empty ("you're on a VPN") instead of just showing nothing. It reads the public-domain
// iptoasn.com dataset (IP range -> network) and keeps only the ranges of networks that VPNs and proxies exit from.
// Client addresses never leave the server.
package vpn

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// DefaultSource is the iptoasn.com combined IPv4+IPv6 table, refreshed there hourly.
const DefaultSource = "https://iptoasn.com/data/ip2asn-combined.tsv.gz"

// asns are networks whose client traffic is (almost) always a VPN, relay or proxy exit, or a server.
var asns = map[int]bool{
	13335: true, 209242: true, // Cloudflare (WARP)
	36183: true,               // Akamai's iCloud Private Relay egress
	54113: true,               // Fastly (Private Relay)
	9009:  true,               // M247 (many VPN brands)
	60068: true, 212238: true, // Datacamp / CDN77
	39351:  true,              // 31173 Services (Mullvad)
	209103: true, 62371: true, // Proton
	136787: true, 147049: true, 207137: true, // NordVPN's networks (Tefincom, PacketHub)
	394711: true, 400587: true, // ExpressVPN
	46562: true,                                                                               // Performive
	14061: true, 63949: true, 20473: true, 16276: true, 24940: true, 51167: true, 12876: true, // DO, Linode, Vultr, OVH, Hetzner, Contabo, Scaleway
	16509: true, 14618: true, 396982: true, 8075: true, 31898: true, // AWS, Google Cloud, Azure, Oracle Cloud
	60781: true, 28753: true, 30633: true, // Leaseweb
}

// names catches the long tail by the network's registered description.
var names = regexp.MustCompile(`(?i)\b(vpn|proxy|mullvad|proton|nord|surfshark|windscribe|ivpn|airvpn|torguard|` +
	`private internet access|hide\.me|cyberghost|kape|datacamp|m247|packethub|tefincom|xtom|zenlayer|quadranet|psychz|` +
	`datapacket|hosting|hostinger|digitalocean|linode|vultr|choopa|hetzner|ovh|contabo|leaseweb|scaleway|` +
	`amazon|google-cloud|oracle-bmc|alibaba|tencent cloud|server|datacenter|data center|colocation|vps)\b`)

// Detector answers Is from the last table loaded; until one loads it says no.
type Detector struct {
	ranges atomic.Pointer[[]span]
}

type span struct{ lo, hi netip.Addr }

// Is reports whether ip is in a flagged network.
func (d *Detector) Is(ip string) bool {
	a, err := netip.ParseAddr(ip)
	p := d.ranges.Load()
	if err != nil || p == nil {
		return false
	}
	a = a.Unmap()
	rs := *p
	i := sort.Search(len(rs), func(i int) bool { return rs[i].lo.Compare(a) > 0 }) - 1
	return i >= 0 && a.Compare(rs[i].hi) <= 0
}

// Load replaces the table with the flagged ranges in r (TSV: start, end, ASN, country, description; gzip or plain).
func (d *Detector) Load(r io.Reader) (int, error) {
	br := bufio.NewReaderSize(r, 1<<16)
	if magic, _ := br.Peek(2); bytes.Equal(magic, []byte{0x1f, 0x8b}) {
		z, err := gzip.NewReader(br)
		if err != nil {
			return 0, err
		}
		defer z.Close()
		br = bufio.NewReaderSize(z, 1<<16)
	}
	var rs []span
	sc := bufio.NewScanner(br)
	for sc.Scan() {
		f := strings.SplitN(sc.Text(), "\t", 5)
		if len(f) < 5 {
			continue
		}
		asn, _ := strconv.Atoi(f[2])
		if asn == 0 || !(asns[asn] || names.MatchString(f[4])) {
			continue
		}
		lo, err1 := netip.ParseAddr(f[0])
		hi, err2 := netip.ParseAddr(f[1])
		if err1 == nil && err2 == nil && lo.Is4() == hi.Is4() && lo.Compare(hi) <= 0 {
			rs = append(rs, span{lo.Unmap(), hi.Unmap()})
		}
	}
	if err := sc.Err(); err != nil {
		return 0, err
	}
	if len(rs) == 0 {
		return 0, fmt.Errorf("no ranges found: not an ip2asn table?")
	}
	sort.Slice(rs, func(i, j int) bool { return rs[i].lo.Less(rs[j].lo) })
	d.ranges.Store(&rs)
	return len(rs), nil
}

// Run loads src (a URL or a file path) now and then once a day until ctx ends. Failures are logged and leave the
// previous table in place.
func (d *Detector) Run(ctx context.Context, src string) {
	for {
		start := time.Now()
		n, err := d.fetch(ctx, src)
		next := 24 * time.Hour
		if err != nil {
			slog.Warn("vpn table load failed", "source", src, "err", err)
			next = time.Hour // a failed first load would otherwise leave detection off for a day
		} else {
			slog.Info("vpn table loaded", "ranges", n, "seconds", time.Since(start).Seconds())
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(next):
		}
	}
}

func (d *Detector) fetch(ctx context.Context, src string) (int, error) {
	if !strings.HasPrefix(src, "http://") && !strings.HasPrefix(src, "https://") {
		f, err := os.Open(src)
		if err != nil {
			return 0, err
		}
		defer f.Close()
		return d.Load(f)
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, src, nil)
	if err != nil {
		return 0, err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("%s: %s", src, res.Status)
	}
	return d.Load(res.Body)
}
