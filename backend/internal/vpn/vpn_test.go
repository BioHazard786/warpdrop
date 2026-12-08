package vpn

import (
	"bytes"
	"compress/gzip"
	"strings"
	"testing"
)

const table = "1.0.0.0\t1.0.0.255\t13335\tUS\tCLOUDFLARENET\n" +
	"49.36.0.0\t49.36.255.255\t55836\tIN\tRELIANCEJIO-IN Reliance Jio Infocomm Limited\n" +
	"185.65.134.0\t185.65.135.255\t39351\tSE\t31173 Services AB\n" +
	"192.0.2.0\t192.0.2.255\t64500\tDE\tEXAMPLE-VPN Some VPN GmbH\n" +
	"2a09:bac0::\t2a09:bac7:ffff:ffff:ffff:ffff:ffff:ffff\t13335\tUS\tCLOUDFLARENET\n" +
	"2405:200::\t2405:203:ffff:ffff:ffff:ffff:ffff:ffff\t55836\tIN\tRELIANCEJIO-IN\n" +
	"0.0.0.0\t0.255.255.255\t0\tNone\tNot routed\n"

func TestFlagsVPNNetworksOnly(t *testing.T) {
	var d Detector
	if d.Is("1.0.0.1") {
		t.Fatal("flagged before any table loaded")
	}
	var gz bytes.Buffer
	w := gzip.NewWriter(&gz)
	_, _ = w.Write([]byte(table))
	_ = w.Close()
	if n, err := d.Load(&gz); err != nil || n != 4 {
		t.Fatalf("load: %d %v", n, err)
	}
	for ip, want := range map[string]bool{
		"1.0.0.1": true, "::ffff:1.0.0.1": true, "185.65.135.9": true, "192.0.2.7": true,
		"2a09:bac5:d69d:3446::535:43": true,
		"49.36.10.1":                  false, "2405:201:6822:917c::1": false, "8.8.8.8": false, "junk": false,
	} {
		if d.Is(ip) != want {
			t.Errorf("%s: want %v", ip, want)
		}
	}
	if _, err := d.Load(strings.NewReader("not a table\n")); err == nil || !d.Is("1.0.0.1") {
		t.Fatal("a bad table must fail and keep the old one")
	}
}
