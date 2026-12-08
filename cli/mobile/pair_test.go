package mobile

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"
)

type pairEvents struct {
	sas  chan string
	code chan [2]string
	end  chan [3]string
}

func newPairEvents() *pairEvents {
	return &pairEvents{sas: make(chan string, 1), code: make(chan [2]string, 1), end: make(chan [3]string, 1)}
}
func (p *pairEvents) OnCode(code, link string)       { p.code <- [2]string{code, link} }
func (p *pairEvents) OnSAS(sas string)               { p.sas <- sas }
func (p *pairEvents) OnEnd(secret, peer, err string) { p.end <- [3]string{secret, peer, err} }

// pairOffer accepts a pairing (checking the code) and then any offer, recording what it saw.
type pairOffer struct {
	offerEvents
	pairSAS chan string
	secret  chan string
	tag     chan string
}

func (o *pairOffer) OnPair(_, sas string) bool { o.pairSAS <- sas; return true }
func (o *pairOffer) OnPaired(secret, _ string) { o.secret <- secret }
func (o *pairOffer) OnOffer(offer *Offer) bool {
	o.tag <- offer.Pair()
	o.sas <- offer.SAS()
	return true
}
func newPairOffer() *pairOffer {
	return &pairOffer{offerEvents: offerEvents{recvEvents: recvEvents{end: make(chan string, 1)}, sas: make(chan string, 1)},
		pairSAS: make(chan string, 1), secret: make(chan string, 1), tag: make(chan string, 1)}
}

func invite(t *testing.T, n *nearbyEvents) [4]string {
	t.Helper()
	select {
	case inv := <-n.invite:
		return inv
	case <-time.After(10 * time.Second):
		t.Fatal("no invite")
		return [4]string{}
	}
}

// Pair two devices through the server, then send between them: the paired send shows no code, and the receiver
// is told which pairing the sender proved.
func TestPairThroughTheServerThenSendWithoutACode(t *testing.T) {
	if serverURL == "" {
		t.Skip("backend binary unavailable")
	}
	t.Cleanup(func() { _ = SetPairs("[]") })
	rcvList, sndList := newNearbyEvents(), newNearbyEvents()
	// other test binaries announce devices on this machine's network too: find ours by a unique name, in the
	// server's list (not "lan:...")
	phone := fmt.Sprintf("Phone-%d", time.Now().UnixNano())
	rcvNearby, sndNearby := NewNearbyJob(serverURL, phone, false), NewNearbyJob(serverURL, "Laptop", true)
	rcvNearby.Start(rcvList)
	sndNearby.Start(sndList)
	t.Cleanup(rcvNearby.Stop)
	t.Cleanup(sndNearby.Stop)
	find := func(paired string) string {
		deadline := time.After(10 * time.Second)
		for {
			for i := int32(0); i < sndNearby.DeviceCount(); i++ {
				if id := sndNearby.DeviceID(i); sndNearby.DeviceName(i) == phone && !strings.HasPrefix(id, "lan:") && sndNearby.DevicePair(i) == paired {
					return id
				}
			}
			select {
			case <-sndList.changed:
			case <-deadline:
				t.Fatalf("the phone never showed up (paired %q)", paired)
			}
		}
	}

	pe := newPairEvents()
	NewPairJob(serverURL, "Laptop").StartNearby(sndNearby, find(""), pe)
	var inv [4]string
	select {
	case inv = <-rcvList.invite:
	case e := <-pe.end:
		t.Fatalf("the pairing ended before the invite: %q", e)
	case <-time.After(10 * time.Second):
		t.Fatal("no invite")
	}
	rev := newPairOffer()
	NewReceiveJob(serverURL, phone, false).StartNearby(inv[2], inv[3], newSink(t), rev)
	sndSAS, rcvSAS, rcvSecret := <-pe.sas, <-rev.pairSAS, <-rev.secret
	res := <-pe.end
	if res[2] != "" || res[0] == "" || res[0] != rcvSecret || res[1] != phone || len(sndSAS) != 6 || sndSAS != rcvSAS {
		t.Fatalf("pairing: %q, codes %q/%q", res, sndSAS, rcvSAS)
	}
	<-rev.end

	// both sides keep the pairing: the lists rejoin with it, and the laptop sees the phone as paired
	if err := SetPairs(fmt.Sprintf(`[{"secret":%q,"name":"Phone","added":1}]`, res[0])); err != nil {
		t.Fatal(err)
	}
	tag := PairTag(res[0])
	id := find(tag)

	data := bytes.Repeat([]byte("paired"), 50_000)
	send := NewSendJob(serverURL, "Laptop", false)
	send.AddFile(writeTemp(t, data), "p.bin", "application/octet-stream", int64(len(data)))
	sev := &peerEvents{sendEvents: sendEvents{room: make(chan [2]string, 1), end: make(chan string, 1)}, waiting: make(chan string, 1)}
	send.StartNearby(sndNearby, id, sev)
	t.Cleanup(send.Cancel)
	select {
	case inv = <-rcvList.invite:
	case e := <-sev.end:
		t.Fatalf("the send ended before the invite: %q", e)
	case <-time.After(10 * time.Second):
		t.Fatal("no invite")
	}
	sink := newSink(t)
	rev = newPairOffer()
	NewReceiveJob(serverURL, phone, false).StartNearby(inv[2], inv[3], sink, rev)
	if got, sas := <-rev.tag, <-rev.sas; got != tag || sas != "" {
		t.Fatalf("offer pair %q sas %q", got, sas)
	}
	if err := wait(t, rev.end); err != "" || !bytes.Equal(sink.published["p.bin"], data) {
		t.Fatalf("receive: %q", err)
	}
}

func TestSetPairsRejectsMalformedSecrets(t *testing.T) {
	if SetPairs(`[{"secret":"nope"}]`) == nil || SetPairs(`not json`) == nil {
		t.Fatal("bad input accepted")
	}
}
