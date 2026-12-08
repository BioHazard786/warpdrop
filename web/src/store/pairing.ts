import { create } from "zustand"
import { usePairs } from "@/store/pairs"
import { SenderRoom, type SenderEvent } from "@/transfer/sender"

interface PairingState {
  /** waiting: for the other device to join, then for its user to confirm; done: paired; failed: see error. */
  phase: "idle" | "waiting" | "done" | "failed"
  /** The device being paired with, when picked from the list; "" for a code. */
  device: string
  /** Code pairing: what to type (or the link to open) on the other device. */
  code: string
  link: string
  /** The 6-digit code both screens show (pairing with a listed device). */
  sas: string
  /** The paired device's name, once done. */
  peer: string
  error: string
  /** Pair with a listed device: `invite` delivers the pairing invite through the device list. */
  withDevice(name: string, invite: (roomId: string, token: string) => boolean): void
  /** Pair with a device anywhere: shows a code for it to enter. */
  withCode(): void
  cancel(): void
}

let room: SenderRoom | null = null

export const usePairing = create<PairingState>((set) => {
  const blank = {
    phase: "idle" as const,
    device: "",
    code: "",
    link: "",
    sas: "",
    peer: "",
    error: "",
  }
  const stop = () => {
    const old = room
    room = null
    old?.stop()
  }
  const start = (device: string, invite?: (roomId: string, token: string) => boolean) => {
    stop()
    set({ ...blank, phase: "waiting", device })
    const r = new SenderRoom(
      [],
      (e: SenderEvent) => {
        if (room !== r) return
        switch (e.t) {
          case "room":
            if (e.secret)
              set({
                code: `${e.roomId}-${e.secret}`,
                link: `${location.origin}/r/${e.roomId}#${e.secret}`,
              })
            break
          case "status":
            if (e.status === "error") set({ phase: "failed", error: e.error ?? "Could not start" })
            break
          case "declined":
            set({
              phase: "failed",
              error:
                e.reason === "busy"
                  ? `${device} is busy. Try again in a moment.`
                  : `${device} declined.`,
            })
            stop()
            break
          case "peer":
            if (e.peer.sas) set({ sas: e.peer.sas })
            if (e.peer.status === "failed") {
              set({ phase: "failed", error: e.peer.reason ?? "The pairing failed." })
              stop()
            }
            break
          case "paired":
            void usePairs.getState().add(e.secret, e.peer)
            set({ phase: "done", peer: e.peer })
            stop()
            break
        }
      },
      !!invite,
      true,
    )
    room = r
    if (invite)
      r.invite((roomId, token) => {
        const ok = room === r && invite(roomId, token)
        if (!ok) set({ phase: "failed", error: `Couldn't reach ${device}.` })
        return ok
      })
    void r.start()
  }
  return {
    ...blank,
    withDevice: (name, invite) => start(name, invite),
    withCode: () => start(""),
    cancel() {
      stop()
      set(blank)
    },
  }
})
