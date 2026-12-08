package mobile

import (
	"context"
	"encoding/json"
	"errors"
	"sync"

	"github.com/BioHazard786/Warpdrop/cli/internal/config"
	"github.com/BioHazard786/Warpdrop/cli/internal/lan"
	"github.com/BioHazard786/Warpdrop/cli/internal/nearby"
	"github.com/BioHazard786/Warpdrop/cli/internal/protocol"
	"github.com/BioHazard786/Warpdrop/cli/internal/transfer"
)

// ---- pairings ----
//
// The app owns the pairings (it stores them) and hands the current list to Go with SetPairs whenever it changes;
// every job uses that list: the nearby list (paired devices are listed wherever they are), sends to a paired device
// (no code), and receives (a paired sender is recognised, Offer.Pair says which).

var (
	pairsMu sync.Mutex
	pairs   nearby.Pairs
	// pairsChanged is closed and replaced on every SetPairs, so running nearby jobs rejoin with the new list.
	pairsChanged = make(chan struct{})
)

// SetPairs replaces the pairings: a JSON array of {secret, name, auto, added}. Malformed input is an error and
// changes nothing.
func SetPairs(jsonList string) error {
	var ps nearby.Pairs
	if err := json.Unmarshal([]byte(jsonList), &ps); err != nil {
		return err
	}
	for _, p := range ps {
		if p.Tag() == "" {
			return errors.New("a pairing has a malformed secret")
		}
	}
	pairsMu.Lock()
	pairs = ps
	close(pairsChanged)
	pairsChanged = make(chan struct{})
	pairsMu.Unlock()
	return nil
}

func currentPairs() (nearby.Pairs, <-chan struct{}) {
	pairsMu.Lock()
	defer pairsMu.Unlock()
	return pairs, pairsChanged
}

func pairKey(tag string) transfer.PairKey {
	ps, _ := currentPairs()
	if p, ok := ps.Find(tag); ok {
		return transfer.PairKey{Tag: tag, Secret: p.Secret}
	}
	return transfer.PairKey{}
}

// PairTag is the tag of a pairing secret (how the device list names a paired device).
func PairTag(secret string) string { return protocol.PairTag(secret) }

// PairListener hears how a pairing goes. Calls never overlap.
type PairListener interface {
	// OnCode: pairing with a code; show code (and link, e.g. as a QR code) to the other device.
	OnCode(code, link string)
	// OnSAS: the code both screens show; the other device's user confirms it matches.
	OnSAS(sas string)
	// OnEnd is the last call: secret and peer (the other device's name) are set when the pairing was made;
	// store them (SetPairs). Otherwise err says why not ("" when cancelled).
	OnEnd(secret, peer, err string)
}

// PairJob pairs this device with another one.
type PairJob struct {
	server, device string
	mu             sync.Mutex
	cancel         context.CancelFunc
}

func NewPairJob(server, device string) *PairJob { return &PairJob{server: server, device: device} }

// StartNearby pairs with a device from n's list: directly over the local network when possible, otherwise through
// the server. Both screens show a code.
func (j *PairJob) StartNearby(n *NearbyJob, deviceID string, l PairListener) {
	j.start(l, func(ctx context.Context, cfg config.Config, h transfer.SendHooks) (transfer.Pairing, error) {
		d, ok := n.lookup(deviceID)
		if !ok {
			return transfer.Pairing{}, errors.New("that device is no longer on the list")
		}
		if d.LAN != nil {
			if c, err := lan.Dial(ctx, *d.LAN); err == nil {
				return transfer.RunPairLAN(ctx, c, d.Name, j.device, h)
			}
		}
		lobby := n.lobby()
		if lobby == nil || !d.Invitable() {
			return transfer.Pairing{}, errors.New("cannot reach that device: not connected to the server")
		}
		srv, err := cfg.Fetch(ctx)
		if err != nil {
			return transfer.Pairing{}, err
		}
		return transfer.RunPairNearby(ctx, cfg, srv, j.device, h, func(roomID, token string) error {
			return lobby.Invite(d, roomID, token, true)
		})
	})
}

// StartCode pairs with a device anywhere: l.OnCode gets a code to type (or a link to open) on the other device,
// which joins like a share code (ReceiveJob.Start) and confirms there.
func (j *PairJob) StartCode(l PairListener) {
	j.start(l, func(ctx context.Context, cfg config.Config, h transfer.SendHooks) (transfer.Pairing, error) {
		srv, err := cfg.Fetch(ctx)
		if err != nil {
			return transfer.Pairing{}, err
		}
		h.OnRoom = func(room, secret string) { l.OnCode(room+"-"+secret, cfg.ShareLink(room, secret)) }
		return transfer.RunPairCode(ctx, cfg, srv, j.device, h)
	})
}

func (j *PairJob) start(l PairListener, run func(context.Context, config.Config, transfer.SendHooks) (transfer.Pairing, error)) {
	ctx, cancel := context.WithCancel(context.Background())
	j.mu.Lock()
	j.cancel = cancel
	j.mu.Unlock()
	var cb sync.Mutex
	go func() {
		cfg, err := config.Resolve(j.server, false)
		var p transfer.Pairing
		if err == nil {
			var shown string
			p, err = run(ctx, cfg, transfer.SendHooks{OnPeer: func(v transfer.PeerView) {
				cb.Lock()
				defer cb.Unlock()
				if v.SAS != "" && v.SAS != shown {
					shown = v.SAS
					l.OnSAS(v.SAS)
				}
			}})
		}
		cb.Lock()
		defer cb.Unlock()
		if err == nil && p.Secret == "" && ctx.Err() == nil {
			err = errors.New("the pairing did not finish")
		}
		l.OnEnd(p.Secret, p.Peer, errString(err))
	}()
}

func (j *PairJob) Cancel() {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.cancel != nil {
		j.cancel()
	}
}
