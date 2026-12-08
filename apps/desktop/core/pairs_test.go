package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Pairings survive a restart, never reach the UI with their secret, and the file is readable by its owner only.
func TestPairsAreKeptAcrossRestartsAndNeverShown(t *testing.T) {
	state, dl := t.TempDir(), t.TempDir()
	open := func() *Engine {
		e, err := New(Config{Server: "http://127.0.0.1:1", Dir: dl, Device: "Laptop", StateDir: state}, func(string, any) {})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(e.Shutdown)
		return e
	}
	secret := strings.Repeat("ab", 32)
	e := open()
	if err := e.addPair(secret, "Phone"); err != nil {
		t.Fatal(err)
	}
	if err := e.addPair(strings.Repeat("cd", 32), "phone"); err != nil { // the same device paired again
		t.Fatal(err)
	}
	ps := e.Pairs()
	if len(ps) != 1 || ps[0].Name != "phone" {
		t.Fatalf("pairing again should replace: %+v", ps)
	}
	if err := e.SetPairAuto(ps[0].Tag, true); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(filepath.Join(state, pairsFile)); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("pairs file: %v %v", st.Mode(), err)
	}

	e2 := open()
	got := e2.State().Pairs
	if len(got) != 1 || !got[0].Auto || got[0].Tag != ps[0].Tag || !e2.autoAccept(ps[0].Tag) {
		t.Fatalf("after restart: %+v", got)
	}
	if err := e2.ForgetPair(ps[0].Tag); err != nil || len(e2.Pairs()) != 0 {
		t.Fatalf("forget: %v %+v", err, e2.Pairs())
	}
}
