package protocol

import (
	"context"
	"testing"
	"time"
)

func TestPairThenSendWithoutACode(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// 1. pair, comparing the code
	st, rt := NewMemPair(true)
	var rSecret, rFrom, rSAS string
	rDone := make(chan Result, 1)
	go func() {
		rDone <- RunReceiver(ctx, rt, ReceiverOptions{RoomID: "lan", Device: "Phone",
			OnPair:  func(from, sas string) bool { rFrom, rSAS = from, sas; return true },
			Paired:  func(secret, _ string) { rSecret = secret },
			OnOffer: func([]NamedFile) bool { t.Error("a pairing must not offer files"); return false }})
	}()
	var sSAS string
	secret, peer, res := RunPairSender(ctx, st, PairOptions{RoomID: "lan", Device: "Laptop", OnSAS: func(s string) { sSAS = s }})
	if r := <-rDone; res.Status != StatusDone || r.Status != StatusDone {
		t.Fatalf("pairing: sender %v receiver %v", res, r)
	}
	if secret == "" || secret != rSecret || peer != "Phone" || rFrom != "Laptop" || sSAS == "" || sSAS != rSAS {
		t.Fatalf("secret %q/%q peer %q from %q sas %q/%q", secret, rSecret, peer, rFrom, sSAS, rSAS)
	}
	tag := PairTag(secret)
	if len(tag) != 32 || PairTag("zz") != "" {
		t.Fatalf("tag %q", tag)
	}

	// 2. a paired transfer: no code, and the receiver learns which pairing it was
	st, rt = NewMemPair(true)
	state := &ReceiveState{}
	sink := newSink()
	rDone = make(chan Result, 1)
	go func() {
		rDone <- RunReceiver(ctx, rt, ReceiverOptions{RoomID: "4821", Device: "Phone", Sink: sink, State: state,
			PairSecret: func(tg string) string { return map[string]string{tag: secret}[tg] },
			OnOffer:    func([]NamedFile) bool { return true }})
	}()
	data := pattern(70_000, 3)
	var codeShown string
	res = RunSender(ctx, st, SenderOptions{RoomID: "4821", Secret: secret, Pair: tag, Device: "Laptop",
		Files: []Source{src(0, "a.bin", data)}, OnSAS: func(s string) { codeShown = s }})
	if r := <-rDone; res.Status != StatusDone || r.Status != StatusDone {
		t.Fatalf("paired send: sender %v receiver %v", res, r)
	}
	if state.Pair != tag || state.SAS != "" || codeShown != "" {
		t.Fatalf("pair %q sas %q shown %q", state.Pair, state.SAS, codeShown)
	}

	// 3. the receiver forgot the pairing: refused, never a silent downgrade to a code
	st, rt = NewMemPair(true)
	rDone = make(chan Result, 1)
	go func() {
		rDone <- RunReceiver(ctx, rt, ReceiverOptions{RoomID: "4821", Device: "Phone", Sink: newSink(), State: &ReceiveState{},
			PairSecret: func(string) string { return "" }, OnOffer: func([]NamedFile) bool { return true }})
	}()
	res = RunSender(ctx, st, SenderOptions{RoomID: "4821", Secret: secret, Pair: tag, Device: "Laptop",
		Files: []Source{src(0, "a.bin", data)}})
	if r := <-rDone; res.Reason != ReasonAuthFailed || r.Reason != ReasonAuthFailed {
		t.Fatalf("forgotten pairing: sender %v receiver %v", res, r)
	}
}

func TestPairingDeclined(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	st, rt := NewMemPair(true)
	go RunReceiver(ctx, rt, ReceiverOptions{RoomID: "lan", Device: "Phone", OnPair: func(string, string) bool { return false }})
	if _, _, res := RunPairSender(ctx, st, PairOptions{RoomID: "lan", Device: "Laptop"}); res.Reason != ReasonDeclined || !res.ByPeer {
		t.Fatalf("got %v", res)
	}
}
