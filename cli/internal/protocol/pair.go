package protocol

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"time"
)

// Pairing (PROTOCOL.md section 8): two devices that once compared a code, or shared words, keep a long-term secret.
// Afterwards the server lists them to each other wherever they are, and their transfers are authenticated by the
// secret instead of a code.

// NewPairSecret is 32 random bytes, hex.
func NewPairSecret() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// PairTag names a pairing to the server and in hellos without revealing its secret: the first 16 bytes of
// HMAC-SHA256(secret bytes, "warpdrop/2/pair-tag"), hex. "" for a malformed secret.
func PairTag(secret string) string {
	k, err := hex.DecodeString(secret)
	if err != nil || len(k) != 32 {
		return ""
	}
	m := hmac.New(sha256.New, k)
	m.Write([]byte("warpdrop/2/pair-tag"))
	return hex.EncodeToString(m.Sum(nil)[:16])
}

type PairOptions struct {
	RoomID, Secret, Device string // Secret: share-code words, or "" to compare a code
	OnSAS                  func(sas string)
}

// RunPairSender asks the device at the other end of t to pair. It returns the new pairing's secret and the other
// device's name once the other side accepted; Result says why not otherwise.
func RunPairSender(ctx context.Context, t Transport, o PairOptions) (secret, peer string, res Result) {
	hs, r := handshake(ctx, RoleSender, t, o.RoomID, o.Secret, o.Device, hsOpts{mode: "pair"})
	if r != nil {
		return "", "", failHandshake(t, *r)
	}
	if o.OnSAS != nil {
		o.OnSAS(hs.sas)
	}
	secret = NewPairSecret()
	_ = t.SendText(Encode(NewPairOffer(secret)))
	defer t.Close()
	for {
		w, err := t.Recv(ctx)
		if err != nil {
			if ctx.Err() != nil {
				_ = t.SendText(Encode(NewCancel(ReasonUser)))
				return "", "", failed(ReasonUser, false)
			}
			return "", "", Result{Status: StatusFailed, Reason: ReasonClosed}
		}
		if !w.IsText {
			continue
		}
		f, err := ParseFrame(w.Text)
		switch f := f.(type) {
		case PairOK:
			return secret, senderName(hs.peer), Result{Status: StatusDone}
		case Cancel:
			return "", "", failed(f.Reason, true)
		}
		if err != nil {
			return "", "", failed(ReasonProtocolError, false)
		}
	}
}

// receivePairing is the receiving side of a pairing session, after the handshake.
func receivePairing(ctx context.Context, t Transport, o ReceiverOptions, from, sas string) Result {
	defer t.Close()
	w, err := t.Recv(ctx)
	if err != nil {
		return Result{Status: StatusFailed, Reason: ReasonClosed}
	}
	f, _ := ParseFrame(w.Text)
	offer, ok := f.(PairOffer)
	if !w.IsText || !ok {
		_ = t.SendText(Encode(NewCancel(ReasonProtocolError)))
		return failed(ReasonProtocolError, false)
	}
	if o.OnPair == nil || !o.OnPair(from, sas) {
		_ = t.SendText(Encode(NewCancel(ReasonDeclined)))
		return failed(ReasonDeclined, false)
	}
	if o.Paired != nil {
		o.Paired(offer.Secret, from)
	}
	_ = t.SendText(Encode(NewPairOK()))
	WaitPeerClose(t, 2*time.Second) // let pair_ok reach the sender before hanging up
	return Result{Status: StatusDone}
}
