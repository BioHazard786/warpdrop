import { CliBox } from "@/components/cli-box"
import { QR } from "@/components/qr"
import { Section } from "@/components/section"
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
  AlertDialogTrigger,
} from "@/components/ui/alert-dialog"
import { Button } from "@/components/ui/button"
import { Spinner } from "@/components/ui/spinner"
import { Toggle } from "@/components/ui/toggle"
import { formatCode } from "@/lib/format"
import { usePairs } from "@/store/pairs"
import { usePairing } from "@/store/pairing"
import { IconBolt, IconLink, IconQrcode, IconTrash } from "@tabler/icons-react"
import { type ReactNode, useState } from "react"

/** A pairing as the list shows it (the web app and the desktop app each feed it from their own state). */
export interface PairedView {
  tag: string
  name: string
  auto: boolean
  added: number
}

/** The paired devices: accept automatically, forget, rename (when `onRename` is given); and pairing with a code. */
export function PairedList({
  pairs,
  onAuto,
  onForget,
  onRename,
  onPairWithCode,
}: {
  pairs: PairedView[]
  onAuto: (tag: string, auto: boolean) => void
  onForget: (tag: string) => void
  onRename?: (tag: string, name: string) => void
  onPairWithCode: () => void
}) {
  return (
    <Section
      title="Your devices"
      aside={
        <Button variant="outline" size="sm" onClick={onPairWithCode}>
          <IconQrcode data-icon="inline-start" /> Pair with a code
        </Button>
      }
    >
      {pairs.length === 0 ? (
        <p className="text-sm text-muted-foreground">
          Pair your own devices once and they find each other on any network, even behind a VPN, and
          send without a code. Tap <span className="font-medium text-foreground">Pair</span> above
          for a device on this Wi-Fi, or use a code for one elsewhere.
        </p>
      ) : (
        <ul className="flex flex-col divide-y rounded-xl border" aria-label="Paired devices">
          {pairs.map((p) => (
            <PairRow
              key={p.tag}
              pair={p}
              onAuto={(on) => onAuto(p.tag, on)}
              onForget={() => onForget(p.tag)}
              onRename={onRename && ((name) => onRename(p.tag, name))}
            />
          ))}
        </ul>
      )}
    </Section>
  )
}

/** The web app's list, from this browser's saved pairings. */
export function PairedDevices() {
  const { pairs, setAuto, remove, rename } = usePairs()
  return (
    <PairedList
      pairs={pairs}
      onAuto={setAuto}
      onForget={remove}
      onRename={rename}
      onPairWithCode={usePairing.getState().withCode}
    />
  )
}

function PairRow({
  pair,
  onAuto,
  onForget,
  onRename,
}: {
  pair: PairedView
  onAuto: (auto: boolean) => void
  onForget: () => void
  onRename?: (name: string) => void
}) {
  const [draft, setDraft] = useState<string | null>(null)
  const save = () => {
    if (draft !== null) onRename?.(draft)
    setDraft(null)
  }
  return (
    <li className="flex flex-wrap items-center gap-3 px-3 py-2.5">
      <span className="grid size-8 shrink-0 place-items-center rounded-full bg-muted">
        <IconLink className="size-4" />
      </span>
      <span className="flex min-w-0 flex-1 flex-col">
        {draft !== null ? (
          <input
            autoFocus
            value={draft}
            maxLength={64}
            aria-label="Device name"
            onChange={(e) => setDraft(e.target.value)}
            onFocus={(e) => e.target.select()}
            onBlur={save}
            onKeyDown={(e) => {
              if (e.key === "Enter") save()
              if (e.key === "Escape") setDraft(null)
            }}
            className="border-b border-input bg-transparent text-sm font-medium outline-none focus:border-ring"
          />
        ) : onRename ? (
          <button
            type="button"
            onClick={() => setDraft(pair.name)}
            className="truncate text-left text-sm font-medium hover:underline"
            aria-label={`${pair.name}: rename`}
          >
            {pair.name}
          </button>
        ) : (
          <span className="truncate text-sm font-medium">{pair.name}</span>
        )}
        <span className="font-mono text-xs text-muted-foreground">
          paired {new Date(pair.added).toLocaleDateString()}
        </span>
      </span>
      <Toggle
        size="sm"
        pressed={pair.auto}
        onPressedChange={onAuto}
        aria-label={`Accept files from ${pair.name} without asking`}
        title="Accept files from this device without asking"
      >
        <IconBolt data-icon="inline-start" />
        {pair.auto ? "Auto-accept on" : "Ask first"}
      </Toggle>
      <AlertDialog>
        <AlertDialogTrigger
          render={<Button variant="ghost" size="icon-sm" aria-label={`Forget ${pair.name}`} />}
        >
          <IconTrash />
        </AlertDialogTrigger>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Forget {pair.name}?</AlertDialogTitle>
            <AlertDialogDescription>
              It will only see this device on the same network again, and transfers will ask for a
              code. Pair again any time.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Keep</AlertDialogCancel>
            <AlertDialogAction variant="destructive" onClick={onForget}>
              Forget
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </li>
  )
}

/** A pairing this device started, as the dialog shows it. */
export interface PairingView {
  phase: "idle" | "waiting" | "done" | "failed"
  /** Who it is with, when picked from the list; "" for a code. */
  device: string
  code: string
  link: string
  sas: string
  peer: string
  error: string
}

/** The pairing in progress, started here (with a listed device or with a code): one dialog through to the end. */
export function PairingPanel({ p, onClose }: { p: PairingView; onClose: () => void }) {
  const who = p.device || "the other device"
  let title: string
  let body: ReactNode
  if (p.phase === "done") {
    title = `Paired with ${p.peer}`
    body = (
      <AlertDialogDescription>
        You'll see each other on any network now, and transfers between you need no code. Manage it
        under Your devices.
      </AlertDialogDescription>
    )
  } else if (p.phase === "failed") {
    title = "Not paired"
    body = <AlertDialogDescription>{p.error}</AlertDialogDescription>
  } else if (p.sas) {
    title = "Compare the code"
    body = (
      <>
        <p
          className="font-pixel text-5xl leading-none tabular-nums"
          aria-label={`Pairing code ${formatCode(p.sas).replace(" ", ", ")}`}
        >
          {formatCode(p.sas)}
        </p>
        <AlertDialogDescription>
          {who} shows a code too. Only if they match should it accept: otherwise someone may be in
          the middle.
        </AlertDialogDescription>
      </>
    )
  } else if (p.device) {
    title = `Asking ${p.device} to pair`
    body = (
      <AlertDialogDescription className="flex items-center gap-2">
        <Spinner /> Waiting for it to answer. Both screens will show a code to compare.
      </AlertDialogDescription>
    )
  } else {
    title = "Pair with a device anywhere"
    body = p.code ? (
      <div className="flex w-full min-w-0 flex-col items-center gap-4 sm:items-start">
        <QR value={p.link} size={160} />
        <AlertDialogDescription>
          On the other device, scan this or open the link. In the CLI, run:
        </AlertDialogDescription>
        <CliBox command={`warpdrop pair join ${p.code}`} />
        <p className="text-xs text-muted-foreground">
          In the apps, enter <span className="font-mono">{p.code}</span> under Receive. The code
          works once and only while this stays open.
        </p>
      </div>
    ) : (
      <AlertDialogDescription className="flex items-center gap-2">
        <Spinner /> Making a code…
      </AlertDialogDescription>
    )
  }
  const over = p.phase === "done" || p.phase === "failed"
  return (
    <AlertDialog open={p.phase !== "idle"} onOpenChange={(o) => !o && onClose()}>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>{title}</AlertDialogTitle>
          {body}
        </AlertDialogHeader>
        <AlertDialogFooter>
          {over ? (
            <AlertDialogAction onClick={onClose}>Done</AlertDialogAction>
          ) : (
            <AlertDialogCancel onClick={onClose}>Cancel</AlertDialogCancel>
          )}
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}

/** The web app's pairing dialog. */
export function PairingDialog() {
  const p = usePairing()
  return <PairingPanel p={p} onClose={p.cancel} />
}
