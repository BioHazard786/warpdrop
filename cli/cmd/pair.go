package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"github.com/BioHazard786/Warpdrop/cli/internal/config"
	"github.com/BioHazard786/Warpdrop/cli/internal/lan"
	"github.com/BioHazard786/Warpdrop/cli/internal/nearby"
	"github.com/BioHazard786/Warpdrop/cli/internal/protocol"
	"github.com/BioHazard786/Warpdrop/cli/internal/transfer"
	"github.com/BioHazard786/Warpdrop/cli/internal/ui"
)

// Pairings live next to the config file, in pairs.json (owner-only: the secrets authenticate transfers).

var pairsMu sync.Mutex

func pairsPath() (string, error) {
	p, err := config.Path()
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(p), "pairs.json"), nil
}

func loadPairs() nearby.Pairs {
	pairsMu.Lock()
	defer pairsMu.Unlock()
	path, err := pairsPath()
	if err != nil {
		return nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var ps nearby.Pairs
	if json.Unmarshal(b, &ps) != nil {
		ui.PrintWarningf("%s is not valid JSON: ignoring your paired devices", path)
		return nil
	}
	return ps
}

func savePairs(ps nearby.Pairs) error {
	pairsMu.Lock()
	defer pairsMu.Unlock()
	path, err := pairsPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(ps, "", "  ")
	tmp, err := os.CreateTemp(filepath.Dir(path), ".pairs-*") // 0600
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// addPair keeps a new pairing; pairing again with a device of the same name replaces the old one.
func addPair(p transfer.Pairing) {
	ps := loadPairs()
	out := nearby.Pairs{{Secret: p.Secret, Name: p.Peer, Added: time.Now().UnixMilli()}}
	for _, o := range ps {
		if !strings.EqualFold(o.Name, p.Peer) {
			out = append(out, o)
		}
	}
	if err := savePairs(out); err != nil {
		ui.PrintErrorf("Could not save the pairing: %v", err)
		return
	}
	ui.PrintSuccessf("Paired with %s. It will see this device on any network, and transfers need no code.", p.Peer)
}

// findPair is the one pairing whose name matches.
func findPair(ps nearby.Pairs, name string) (int, error) {
	hit := -1
	for i, p := range ps {
		if strings.EqualFold(p.Name, name) || strings.Contains(strings.ToLower(p.Name), strings.ToLower(name)) {
			if hit >= 0 {
				return -1, fmt.Errorf("%q matches more than one paired device: be more specific", name)
			}
			hit = i
		}
	}
	if hit < 0 {
		return -1, fmt.Errorf("no paired device named %q (see `warpdrop pair list`)", name)
	}
	return hit, nil
}

// pairHooks answers pairing requests in a receive: ask, compare the code, keep the pairing.
func pairHooks(h *transfer.ReceiveHooks) {
	h.PairSecret = loadPairs().Secret
	h.OnPair = func(from, sas string) bool {
		fmt.Println()
		if sas != "" {
			ui.PrintInfof("%s wants to pair. Code %s: it must match the code on %s's screen", from, fmtSAS(sas), from)
		} else {
			ui.PrintInfof("%s wants to pair with this device", from)
		}
		return confirm(fmt.Sprintf("Pair with %s? Paired devices see each other anywhere and send without a code.", from), false)
	}
	h.Paired = addPair
}

var flagPairTo string
var flagPairCode bool

var pairCmd = &cobra.Command{
	Use:   "pair",
	Short: "Pair with another device, so the two see each other on any network",
	Long: `Pair this device with another one. Paired devices are listed to each other wherever they are (another
network, behind a VPN) and send to each other without comparing a code.

Pair with a device on this network (both screens show a code to compare), or with --code from anywhere: type the
code it prints on the other device with ` + "`warpdrop pair join <code>`" + ` (or open the link there).

Examples:
  warpdrop pair                 # pick a device on this network
  warpdrop pair --to phone      # by name
  warpdrop pair --code          # print a pairing code for a device elsewhere
  warpdrop pair join 4821-amber-otter-kite-moth
  warpdrop pair list
  warpdrop pair auto phone on   # accept phone's transfers without asking
  warpdrop pair remove phone`,
	Args: cobra.NoArgs,
	RunE: runPair,
}

func runPair(cmd *cobra.Command, _ []string) error {
	ctx := cmd.Context()
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	h := transfer.SendHooks{OnPeer: func(v transfer.PeerView) {
		if v.Status == "waiting" && v.SAS != "" {
			ui.PrintInfof("Code %s: confirm it matches on %s", fmtSAS(v.SAS), v.Device)
		}
	}}
	var p transfer.Pairing
	if flagPairCode {
		srv, err := cfg.Fetch(ctx)
		if err != nil {
			return err
		}
		h.OnRoom = func(room, secret string) {
			fmt.Println()
			ui.RenderRoomInfo(room+"-"+secret, cfg.ShareLink(room, secret))
			fmt.Println()
			ui.PrintInfo("On the other device: `warpdrop pair join <code>`, open the link, or Pair with code in the app. Waiting... (Ctrl-C to stop)")
		}
		p, err = transfer.RunPairCode(ctx, cfg, srv, deviceName(), h)
		if err != nil {
			return err
		}
	} else {
		srv, ferr := cfg.Fetch(ctx)
		f, err := startFinder(ctx, cfg, ferr == nil, lan.NewID())
		if err != nil {
			return err
		}
		if f.lobby != nil {
			defer f.lobby.Close()
		}
		d, err := pickDevice(ctx, f, flagPairTo, "Pair with")
		if err != nil {
			return err
		}
		ui.PrintInfof("Asking %s to pair...", d.Name)
		p, err = pairWith(ctx, cfg, srv, ferr, f.lobby, d, h)
		if err != nil {
			return err
		}
	}
	if p.Secret == "" {
		return errInterrupted
	}
	addPair(p)
	return nil
}

// pairWith pairs with d: directly over the local network when it answers there, otherwise through the server.
func pairWith(ctx context.Context, cfg config.Config, srv config.Server, srvErr error, lobby *nearby.Lobby, d nearby.Device, h transfer.SendHooks) (transfer.Pairing, error) {
	if d.LAN != nil {
		c, err := lan.Dial(ctx, *d.LAN)
		if err == nil {
			return transfer.RunPairLAN(ctx, c, d.Name, deviceName(), h)
		}
		if !d.Invitable() || lobby == nil {
			return transfer.Pairing{}, err
		}
		ui.PrintWarningf("%v: using the server instead", err)
	}
	if lobby == nil {
		return transfer.Pairing{}, fmt.Errorf("cannot reach the server: %v", srvErr)
	}
	return transfer.RunPairNearby(ctx, cfg, srv, deviceName(), h, func(roomID, token string) error {
		return lobby.Invite(d, roomID, token, true)
	})
}

func init() {
	rootCmd.AddCommand(pairCmd)
	pairCmd.Flags().StringVar(&flagPairTo, "to", "", "Pair with the nearby device with this name")
	pairCmd.Flags().BoolVar(&flagPairCode, "code", false, "Print a pairing code for a device on another network")
	pairCmd.AddCommand(
		&cobra.Command{Use: "join <code|link>", Short: "Pair using the code shown by the other device", Args: cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				share, ok := protocol.ParseShare(args[0])
				if !ok || share.Secret == "" {
					return errors.New("that is not a full pairing code or link (it needs the words)")
				}
				cfg, err := loadConfig()
				if err != nil {
					return err
				}
				srv, err := cfg.Fetch(cmd.Context())
				if err != nil {
					return err
				}
				paired := false
				h := transfer.ReceiveHooks{OnOffer: func(string, []protocol.NamedFile) bool {
					ui.PrintError("that code is for receiving files: use `warpdrop receive`")
					return false
				}}
				pairHooks(&h)
				done := h.Paired
				h.Paired = func(p transfer.Pairing) { paired = true; done(p) }
				sink, err := transfer.NewDiskSink(os.TempDir())
				if err != nil {
					return err
				}
				defer sink.Close()
				if err := transfer.RunReceive(cmd.Context(), cfg, srv, share.RoomID, share.Secret, deviceName(), sink, h); err != nil {
					return err
				}
				if !paired {
					return errors.New("not paired")
				}
				return nil
			}},
		&cobra.Command{Use: "list", Short: "List paired devices", Args: cobra.NoArgs,
			RunE: func(*cobra.Command, []string) error {
				ps := loadPairs()
				if len(ps) == 0 {
					ui.PrintInfo("No paired devices yet: `warpdrop pair` to pair one.")
					return nil
				}
				for _, p := range ps {
					auto := ""
					if p.Auto {
						auto = "  (accepts automatically)"
					}
					fmt.Printf("  %s  paired %s%s\n", p.Name, time.UnixMilli(p.Added).Format("2 Jan 2006"), auto)
				}
				return nil
			}},
		&cobra.Command{Use: "remove <name>", Short: "Forget a paired device", Args: cobra.ExactArgs(1),
			RunE: func(_ *cobra.Command, args []string) error {
				ps := loadPairs()
				i, err := findPair(ps, args[0])
				if err != nil {
					return err
				}
				name := ps[i].Name
				if err := savePairs(append(ps[:i:i], ps[i+1:]...)); err != nil {
					return err
				}
				ui.PrintSuccessf("Forgot %s. It will no longer see this device away from your network.", name)
				return nil
			}},
		&cobra.Command{Use: "auto <name> on|off", Short: "Accept a paired device's transfers without asking", Args: cobra.ExactArgs(2),
			RunE: func(_ *cobra.Command, args []string) error {
				if args[1] != "on" && args[1] != "off" {
					return errors.New("say on or off")
				}
				ps := loadPairs()
				i, err := findPair(ps, args[0])
				if err != nil {
					return err
				}
				ps[i].Auto = args[1] == "on"
				if err := savePairs(ps); err != nil {
					return err
				}
				ui.PrintSuccessf("%s: accept automatically %s", ps[i].Name, args[1])
				return nil
			}},
	)
}
