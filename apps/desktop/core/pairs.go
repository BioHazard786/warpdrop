package core

import (
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/BioHazard786/Warpdrop/cli/mobile"
)

// Pairings: devices that compared a code once keep a shared secret. They list each other on any network and send
// without a code. The secrets live in pairs.json in the state folder (owner-only), the same format as the CLI's.

const pairsFile = "pairs.json"

type storedPair struct {
	Secret string `json:"secret"`
	Name   string `json:"name"`
	Auto   bool   `json:"auto,omitempty"`
	Added  int64  `json:"added"`
}

// PairedDevice is a pairing as the UI sees it: never the secret.
type PairedDevice struct {
	Tag   string `json:"tag"`
	Name  string `json:"name"`
	Auto  bool   `json:"auto"` // accept its files without asking
	Added int64  `json:"added"`
}

// loadPairs reads the saved pairings and hands them to the Go core (lists, sends and receives use them).
func (e *Engine) loadPairs() {
	var ps []storedPair
	e.readJSON(pairsFile, &ps)
	e.mu.Lock()
	e.pairs = nil
	for _, p := range ps {
		if mobile.PairTag(p.Secret) != "" {
			e.pairs = append(e.pairs, p)
		}
	}
	e.mu.Unlock()
	e.setCorePairs()
}

// setCorePairs gives the core the current list, which rejoins the device list with it.
func (e *Engine) setCorePairs() {
	e.mu.Lock()
	ps := append([]storedPair{}, e.pairs...)
	e.mu.Unlock()
	b, _ := json.Marshal(ps)
	_ = mobile.SetPairs(string(b)) // every entry was checked on the way in
}

// applyPairs hands a changed list to the core and tells the UI.
func (e *Engine) applyPairs() {
	e.setCorePairs()
	e.emit("pairs", e.Pairs())
}

// Pairs lists the paired devices, newest first.
func (e *Engine) Pairs() []PairedDevice {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.pairsLocked()
}

func (e *Engine) pairsLocked() []PairedDevice {
	out := []PairedDevice{}
	for _, p := range e.pairs {
		out = append(out, PairedDevice{Tag: mobile.PairTag(p.Secret), Name: p.Name, Auto: p.Auto, Added: p.Added})
	}
	return out
}

// changePairs edits the list, saves it, and applies it. Saving first: a pairing the disk does not have would be
// forgotten on the next start while the other device still trusts it.
func (e *Engine) changePairs(f func([]storedPair) []storedPair) error {
	e.mu.Lock()
	next := f(append([]storedPair(nil), e.pairs...))
	e.mu.Unlock()
	if err := e.writeJSON(pairsFile, next); err != nil {
		return err
	}
	e.mu.Lock()
	e.pairs = next
	e.mu.Unlock()
	e.applyPairs()
	return nil
}

// addPair keeps a new pairing; pairing again with a device of the same name replaces the old one.
func (e *Engine) addPair(secret, name string) error {
	if mobile.PairTag(secret) == "" {
		return errors.New("malformed pairing")
	}
	return e.changePairs(func(ps []storedPair) []storedPair {
		out := []storedPair{{Secret: secret, Name: name, Added: time.Now().UnixMilli()}}
		for _, p := range ps {
			if p.Secret != secret && !strings.EqualFold(p.Name, name) {
				out = append(out, p)
			}
		}
		return out
	})
}

// ForgetPair removes a pairing: that device then only sees this one on the same network, and asks for a code.
func (e *Engine) ForgetPair(tag string) error {
	return e.changePairs(func(ps []storedPair) []storedPair {
		out := ps[:0]
		for _, p := range ps {
			if mobile.PairTag(p.Secret) != tag {
				out = append(out, p)
			}
		}
		return out
	})
}

// SetPairAuto chooses whether that paired device's files are accepted without asking.
func (e *Engine) SetPairAuto(tag string, auto bool) error {
	return e.changePairs(func(ps []storedPair) []storedPair {
		for i := range ps {
			if mobile.PairTag(ps[i].Secret) == tag {
				ps[i].Auto = auto
			}
		}
		return ps
	})
}

// autoAccept says whether the paired device with this tag sends without asking.
func (e *Engine) autoAccept(tag string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, p := range e.pairs {
		if tag != "" && mobile.PairTag(p.Secret) == tag {
			return p.Auto
		}
	}
	return false
}

// PairWith asks a device from the nearby list to pair; the pairing is a transfer of kind "pair" (its SAS is the code
// both screens show). Returns its id.
func (e *Engine) PairWith(deviceID string) (string, error) {
	e.mu.Lock()
	n, server, device := e.nearby, e.server, e.device
	name := ""
	for _, d := range e.devices {
		if d.ID == deviceID {
			name = d.Name
		}
	}
	e.mu.Unlock()
	if n == nil || name == "" {
		return "", errors.New("that device is no longer on the list")
	}
	job := mobile.NewPairJob(server, device)
	id := e.add("pair", nil, job.Cancel)
	e.update(id, func(r *rec) { r.t.Peer, r.t.Nearby, r.t.To = name, true, deviceID })
	job.StartNearby(n, deviceID, &pairing{e: e, id: id})
	return id, nil
}

// PairWithCode pairs with a device anywhere: the transfer's Code and Link are what to enter (or scan) there.
func (e *Engine) PairWithCode() (string, error) {
	server, device, _ := e.conn()
	job := mobile.NewPairJob(server, device)
	id := e.add("pair", nil, job.Cancel)
	job.StartCode(&pairing{e: e, id: id})
	return id, nil
}

type pairing struct {
	e  *Engine
	id string
}

func (p *pairing) OnCode(code, link string) {
	p.e.update(p.id, func(r *rec) { r.t.Status, r.t.Code, r.t.Link = "listening", code, link })
}

func (p *pairing) OnSAS(sas string) {
	p.e.update(p.id, func(r *rec) { r.t.Status, r.t.SAS = "waiting", sas })
}

func (p *pairing) OnEnd(secret, peer, err string) {
	if secret != "" {
		if serr := p.e.addPair(secret, peer); serr != nil {
			err = "paired, but could not save it: " + serr.Error()
		}
	}
	p.e.update(p.id, func(r *rec) {
		r.t.Done = true
		switch {
		case err != "":
			r.t.Status, r.t.Error = "failed", err
		case secret != "":
			r.t.Status, r.t.Peer = "done", peer
		default:
			r.t.Status = "cancelled"
		}
	})
}

// ---- the receiving side of a pairing: a receive whose sender asks to pair

func (r *receiver) OnPair(from, sas string) bool {
	if r.cur == "" {
		r.begin()
	}
	var ch chan bool
	r.e.update(r.cur, func(x *rec) {
		x.t.Pairing, x.t.Peer, x.t.SAS, x.t.Status, ch = true, from, sas, "offered", x.decide
	})
	if ch == nil {
		return false
	}
	ok := <-ch
	if !ok {
		r.e.update(r.cur, func(x *rec) {
			if x.t.Status != "cancelled" {
				x.t.Status = "declined"
			}
		})
	}
	return ok
}

func (r *receiver) OnPaired(secret, from string) {
	err := r.e.addPair(secret, from)
	r.e.update(r.cur, func(x *rec) {
		x.t.Status = "done"
		if err != nil {
			x.t.Status, x.t.Error = "failed", "could not save the pairing: "+err.Error()
		}
	})
}
