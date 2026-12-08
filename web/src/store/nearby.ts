import { create } from "zustand"
import { findPair, usePairs } from "@/store/pairs"
import { usePairing } from "@/store/pairing"
import { useReceive } from "@/store/receive"
import { useSend } from "@/store/send"
import { deviceName, saveName } from "@/transfer/device"
import { type Invite, NearbyLobby, type NearbyDevice } from "@/transfer/nearby"

const KEY = "warpdrop.nearby.visible"
// Visible by default, like PairDrop: a device nobody can see can't be sent to. The choice is remembered per browser.
const wasVisible = () => {
  try {
    return localStorage.getItem(KEY) !== "0"
  } catch {
    return true
  }
}

interface NearbyState {
  /** Listed to other devices on this network. Off still lets this device see them and send. */
  visible: boolean
  connected: boolean
  /** What other devices see this one as. */
  name: string
  devices: NearbyDevice[]
  /** The server thinks this device is behind a VPN or proxy: devices on the same Wi-Fi may not see it. */
  vpn: boolean
  /** Someone picked this device and wants to send; the user has not answered yet. */
  incoming: Invite | null
  setVisible(v: boolean): void
  /** Changes the name others see; blank goes back to the guessed one. */
  rename(name: string): void
  connect(): void
  disconnect(): void
  /** Close the prompt without answering (the sender gives up after a minute). */
  dismiss(): void
  /** Turn the prompt's invite down; the sender is told at once. */
  decline(): void
  /** Invite `device` into the nearby share, starting one with `files` if none is running. */
  sendTo(device: NearbyDevice, files?: File[]): void
  /** Ask `device` to pair with this one. */
  pairWith(device: NearbyDevice): void
}

let lobby: NearbyLobby | null = null

export const useNearby = create<NearbyState>((set, get) => {
  const join = () => {
    let live = false // this lobby's socket has been open; only then does a drop clear the list
    // assigned after construction: Signaling reports "connecting" synchronously from inside the constructor
    let me: NearbyLobby | null = null
    const pairs = usePairs.getState().pairs.map((p) => p.tag)
    me = new NearbyLobby(
      { hidden: !get().visible, pairs },
      {
        // a replaced lobby (visibility toggle) may still report while closing: ignore it
        devices: (devices) => lobby === me && set({ devices }),
        open: (connected) => {
          if (lobby !== me || connected === live) return
          live = connected
          set(connected ? { connected } : { connected, devices: [], vpn: false })
        },
        vpn: (vpn) => lobby === me && set({ vpn }),
        invite: (i) => {
          if (lobby !== me) return
          // one at a time, and never over a transfer that is already running: say so, so the sender stops waiting
          if (get().incoming || useReceive.getState().status !== "idle") me?.decline(i, "busy")
          else set({ incoming: i })
        },
      },
    )
    lobby = me
  }
  const leave = () => {
    lobby?.close()
    lobby = null
    set({ connected: false, devices: [], vpn: false })
  }
  // the server fixes visibility and name at join time, so a change rejoins; the current list stays on screen until the new one arrives
  const rejoin = () => {
    if (!lobby) return
    const old = lobby
    join()
    old.close()
  }
  // the server groups devices by their pairings when they join: a new or forgotten pairing rejoins
  let tags = usePairs
    .getState()
    .pairs.map((p) => p.tag)
    .join()
  usePairs.subscribe((s) => {
    const now = s.pairs.map((p) => p.tag).join()
    if (now === tags) return
    tags = now
    rejoin()
  })
  return {
    visible: wasVisible(),
    name: deviceName(),
    connected: false,
    devices: [],
    vpn: false,
    incoming: null,
    setVisible(visible) {
      try {
        localStorage.setItem(KEY, visible ? "1" : "0")
      } catch {
        // private mode: the choice just won't be remembered
      }
      set({ visible })
      rejoin()
    },
    rename(name) {
      set({ name: saveName(name) })
      rejoin()
    },
    connect() {
      if (!lobby) join()
    },
    disconnect: leave,
    dismiss: () => set({ incoming: null }),
    decline() {
      const i = get().incoming
      if (i) lobby?.decline(i, "declined")
      set({ incoming: null })
    },
    sendTo(device, files) {
      const send = useSend.getState()
      if (files?.length) send.start(files, true)
      else if (send.mode !== "nearby" || send.phase === "idle") return
      const p = findPair(device.pair)
      useSend
        .getState()
        .invite(
          device,
          (roomId, token) => lobby?.invite(device.id, roomId, token) ?? false,
          p && { deviceId: device.id, tag: p.tag, secret: p.secret },
        )
    },
    pairWith(device) {
      usePairing
        .getState()
        .withDevice(
          device.name,
          (roomId, token) => lobby?.invite(device.id, roomId, token, "pair") ?? false,
        )
    },
  }
})
