import { PairingDialog } from "@/components/paired-devices"
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog"
import { useNearby } from "@/store/nearby"
import { findPair } from "@/store/pairs"
import type { Invite } from "@/transfer/nearby"
import { useNavigate } from "@tanstack/react-router"
import { useEffect, useRef } from "react"

/** Keeps this tab in the nearby list, and asks before opening a transfer (or a pairing) someone started toward it. */
export function NearbyHost() {
  const { incoming, dismiss, decline } = useNearby()
  const navigate = useNavigate()
  const last = useRef<Invite | null>(null)
  if (incoming) last.current = incoming // keep the name on screen while the dialog fades out

  useEffect(() => {
    useNearby.getState().connect()
    return () => useNearby.getState().disconnect()
  }, [])

  const open = (i: Invite) => {
    void navigate({ to: "/r/$roomId", params: { roomId: i.roomId }, hash: `n-${i.ticket}` })
    dismiss()
  }
  // a paired device set to send without asking: straight to the transfer, which accepts on its own too
  const auto = incoming?.kind === "files" && findPair(incoming.from.pair)?.auto
  useEffect(() => {
    if (auto && incoming) open(incoming)
  })

  const shown = incoming ?? last.current
  const pair = shown?.kind === "pair"
  const paired = !pair && !!findPair(shown?.from.pair)
  return (
    <>
      <AlertDialog open={!!incoming && !auto} onOpenChange={(o) => !o && dismiss()}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {shown?.from.name}{" "}
              {pair ? "wants to pair with this device" : "wants to send you files"}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {pair
                ? "Paired devices see each other on any network and send without a code. You'll both see a 6-digit code to compare first."
                : paired
                  ? "It's one of your paired devices, so there's no code to check. You'll see the file list first."
                  : "Nothing is saved yet. You'll see the file list and a 6-digit code to check with them first."}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel onClick={decline}>Decline</AlertDialogCancel>
            <AlertDialogAction onClick={() => incoming && open(incoming)}>Review</AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
      <PairingDialog />
    </>
  )
}
