import { IconBrandBrave } from "@/components/brave-icon"
import { Orb } from "@/components/orb"
import { Section } from "@/components/section"
import {
  Empty,
  EmptyContent,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty"
import { Kbd } from "@/components/ui/kbd"
import { Toggle } from "@/components/ui/toggle"
import { splitDevice } from "@/lib/format"
import { cn } from "@/lib/utils"
import {
  IconBrandAndroid,
  IconBrandApple,
  IconBrandChrome,
  IconBrandEdge,
  IconBrandFirefox,
  IconBrandOpera,
  IconBrandSafari,
  IconBrandVivaldi,
  IconBrandWindows,
  IconCheck,
  IconDeviceDesktop,
  IconEye,
  IconEyeOff,
  IconLink,
  IconPencil,
  IconShieldLock,
  IconTerminal2,
  IconWifiOff,
  IconX,
} from "@tabler/icons-react"
import { type ComponentType, useState } from "react"

// First match wins: the browser's own logo, else the OS's, else a generic screen.
const ICONS: [RegExp, ComponentType<{ className?: string }>][] = [
  [/\(CLI[^)]*\)$/, IconTerminal2],
  [/^Brave\b/, IconBrandBrave],
  [/^Edge\b/, IconBrandEdge],
  [/^Opera\b/, IconBrandOpera],
  [/^Vivaldi\b/, IconBrandVivaldi],
  [/^Firefox\b/, IconBrandFirefox],
  [/^Safari\b/, IconBrandSafari],
  [/^Chrome\b/, IconBrandChrome],
  [/ on Android$/, IconBrandAndroid],
  [/ on (iOS|iPadOS|macOS)$/, IconBrandApple],
  [/ on Windows$/, IconBrandWindows],
]
const iconFor = (name: string) => ICONS.find(([re]) => re.test(name))?.[1] ?? IconDeviceDesktop

/** What a tile shows while a transfer to that device is under way or just ended. */
export interface TileStatus {
  tone: "live" | "done" | "error"
  /** One short line under the name: "Sending 42%", "Declined". */
  label: string
  /** 0–1 fills the ring; undefined while live spins it. */
  progress?: number
}

type Device = { id: string; name: string; pair?: string }

/** Devices on the same network, presentational: the web app and the desktop app each feed it from their own state. */
export function NearbyDevices({
  devices,
  visible,
  connected,
  self,
  onRename,
  setVisible,
  status,
  onPick,
  vpn,
  onPair,
}: {
  /** pair: set on the devices this one is paired with (they are listed wherever they are). */
  devices: Device[]
  visible: boolean
  connected: boolean
  /** This device's own name, shown as "You appear as". */
  self?: string
  /** Makes the name editable in place; leave out when the host has its own settings. */
  onRename?: (name: string) => void
  /** Shows the Visible/Hidden toggle; leave out when the host has its own. */
  setVisible?: (v: boolean) => void
  /** The transfer to that device, if any. A live one turns the tile into a cancel button. */
  status?: (device: { id: string; name: string }) => TileStatus | undefined
  /** Tapped: send to it, or cancel it when its status is live. */
  onPick: (device: Device) => void
  /** This device looks like it is on a VPN or proxy: say what that means for finding devices. */
  vpn?: boolean
  /** Shows a Pair button: the next tap on a device pairs with it instead of sending. */
  onPair?: (device: Device) => void
}) {
  const [pairing, setPairing] = useState(false)
  const pickable = devices.filter((d) => !d.pair)
  return (
    <Section
      title="Nearby devices"
      aside={
        <>
          {onPair && (
            <Toggle
              size="sm"
              pressed={pairing}
              onPressedChange={setPairing}
              aria-label="Pair with a device: it then sees this one on any network"
            >
              <IconLink data-icon="inline-start" />
              Pair
            </Toggle>
          )}
          {setVisible && (
            <Toggle
              size="sm"
              pressed={visible}
              onPressedChange={setVisible}
              aria-label="Let other devices on this network see this one"
            >
              {visible ? (
                <IconEye data-icon="inline-start" />
              ) : (
                <IconEyeOff data-icon="inline-start" />
              )}
              {visible ? "Visible" : "Hidden"}
            </Toggle>
          )}
        </>
      }
    >
      {self && (
        <p className="text-sm text-muted-foreground">
          You appear as <SelfName name={self} onRename={onRename} />
          {visible
            ? " to everyone on this network."
            : ". Only your paired devices can see this one."}
        </p>
      )}
      {vpn && (
        <p role="note" className="flex gap-2 text-sm text-muted-foreground">
          <IconShieldLock className="mt-0.5 size-4 shrink-0" />
          <span>
            You seem to be on a VPN or proxy. Devices on your Wi-Fi may not find this one, and
            transfers can be slower. Paired devices still find each other anywhere.
          </span>
        </p>
      )}
      {pairing && (
        <p role="status" className="text-sm text-foreground">
          {pickable.length
            ? "Tap a device to pair with it. Paired devices see each other on any network and send without a code."
            : "Every device here is already paired. To pair one elsewhere, use a pairing code."}
        </p>
      )}
      {devices.length === 0 ? (
        <Empty className="gap-4 border-2 border-input border-dashed py-8">
          <EmptyHeader>
            {connected ? (
              <Orb variant="calm" listening className="mx-auto size-28" />
            ) : (
              <EmptyMedia variant="icon" className="size-11 rounded-xl">
                <IconWifiOff className="size-5" />
              </EmptyMedia>
            )}
            <EmptyTitle className={cn("text-base", connected && "shimmer")} role="status">
              {connected ? "Looking for devices on this network" : "Not connected"}
            </EmptyTitle>
            <EmptyDescription>
              Open WarpDrop on another device on the same Wi-Fi and it shows up here. For a
              different network, use a link.
            </EmptyDescription>
          </EmptyHeader>
          <EmptyContent className="flex-row flex-wrap justify-center font-mono text-xs text-muted-foreground">
            <Kbd>same Wi-Fi</Kbd>
            <Kbd>no code to share</Kbd>
            <Kbd>they accept first</Kbd>
          </EmptyContent>
        </Empty>
      ) : (
        <ul
          aria-label="Devices on this network"
          className="grid grid-cols-[repeat(auto-fill,minmax(6.5rem,1fr))] gap-2"
        >
          {devices.map((d) => (
            <DeviceTile
              key={d.id}
              device={d}
              status={status?.(d)}
              pairing={pairing}
              onPick={() => {
                if (!pairing) return onPick(d)
                setPairing(false)
                onPair?.(d)
              }}
            />
          ))}
        </ul>
      )}
    </Section>
  )
}

function DeviceTile({
  device,
  status,
  pairing,
  onPick,
}: {
  device: Device
  status?: TileStatus
  /** Pair mode: a tap pairs; already paired devices sit it out. */
  pairing?: boolean
  onPick: () => void
}) {
  const Icon = iconFor(device.name)
  const { title, detail } = splitDevice(device.name)
  const live = status?.tone === "live" && !pairing
  return (
    <li className="animate-in fade-in zoom-in-95 duration-300">
      <button
        type="button"
        onClick={onPick}
        disabled={pairing && !!device.pair}
        title={device.name}
        aria-label={
          pairing
            ? `Pair with ${device.name}`
            : live
              ? `Cancel sending to ${device.name}`
              : `Send files to ${device.name}${device.pair ? " (paired)" : ""}`
        }
        className="group/tile flex disabled:opacity-40 w-full flex-col items-center gap-2 rounded-2xl px-1.5 pt-3 pb-2.5 text-center transition-colors outline-none hover:bg-muted/60 focus-visible:ring-3 focus-visible:ring-ring/50"
      >
        <span className="relative grid size-18 place-items-center">
          <Ring status={status} />
          <span
            className={cn(
              "grid size-14 place-items-center rounded-full bg-muted text-foreground transition-colors duration-200",
              !live && "group-hover/tile:bg-foreground group-hover/tile:text-background",
              status?.tone === "error" && "bg-destructive/10 text-destructive",
            )}
          >
            <Icon className="size-7 [stroke-width:1.5]" />
          </span>
          {live && (
            <span className="absolute -top-0.5 -right-0.5 grid size-6 place-items-center rounded-full border bg-background opacity-0 shadow-sm transition-opacity group-hover/tile:opacity-100 group-focus-visible/tile:opacity-100">
              <IconX className="size-3.5" />
            </span>
          )}
          {device.pair && (
            <span
              title="Paired: no code needed"
              className="absolute -bottom-0.5 -left-0.5 grid size-6 place-items-center rounded-full border bg-background text-foreground shadow-sm"
            >
              <IconLink className="size-3.5" />
            </span>
          )}
          {status?.tone === "done" && (
            <span className="absolute -right-0.5 -bottom-0.5 grid size-6 place-items-center rounded-full bg-foreground text-background shadow-sm animate-in zoom-in-50 duration-300">
              <IconCheck className="size-3.5" stroke={3} />
            </span>
          )}
        </span>
        <span className="flex w-full min-w-0 flex-col gap-0.5">
          <span className="truncate text-sm font-medium">{title}</span>
          <span
            key={
              status ? `${status.tone}${status.progress === undefined ? status.label : ""}` : "idle"
            }
            className={cn(
              "truncate font-mono text-xs text-muted-foreground tabular-nums animate-in fade-in duration-300",
              status?.tone === "error" && "text-destructive",
              live && status?.progress === undefined && "shimmer",
            )}
          >
            {pairing && !device.pair
              ? "Pair"
              : (status?.label ?? (device.pair ? "Paired" : detail || "Nearby"))}
          </span>
        </span>
      </button>
    </li>
  )
}

const R = 34
const C = 2 * Math.PI * R

/** Thin ring around the avatar: fills with progress, spins while waiting, full when done or failed. */
function Ring({ status }: { status?: TileStatus }) {
  if (!status) return null
  const spinning = status.tone === "live" && status.progress === undefined
  const fill = status.tone === "live" ? (status.progress ?? 0.25) : 1
  return (
    <svg
      viewBox="0 0 72 72"
      className={cn(
        "absolute inset-0 -rotate-90",
        spinning && "animate-spin [animation-duration:1.4s]",
      )}
      role={status.tone === "live" && !spinning ? "progressbar" : undefined}
      aria-valuenow={!spinning && status.tone === "live" ? Math.round(fill * 100) : undefined}
      aria-valuemin={0}
      aria-valuemax={100}
      aria-hidden={spinning || status.tone !== "live" || undefined}
    >
      <circle cx="36" cy="36" r={R} fill="none" strokeWidth="3" className="stroke-muted" />
      <circle
        cx="36"
        cy="36"
        r={R}
        fill="none"
        strokeWidth="3"
        strokeLinecap="round"
        strokeDasharray={C}
        strokeDashoffset={C * (1 - fill)}
        className={cn(
          "transition-[stroke-dashoffset] duration-500 ease-out",
          status.tone === "error" ? "stroke-destructive/60" : "stroke-foreground",
          status.tone === "done" && "opacity-40",
        )}
      />
    </svg>
  )
}

/** The device's own name; with `onRename` a tap turns it into a field (Enter or leaving saves, Esc cancels, empty restores the default). */
function SelfName({ name, onRename }: { name: string; onRename?: (name: string) => void }) {
  const [draft, setDraft] = useState<string | null>(null)
  if (!onRename) return <span className="font-medium text-foreground">{name}</span>
  const done = (save: boolean) => {
    if (save && draft !== null && draft.trim() !== name) onRename(draft)
    setDraft(null)
  }
  if (draft === null)
    return (
      <button
        type="button"
        onClick={() => setDraft(name)}
        aria-label={`Device name: ${name}. Change it`}
        className="inline-flex items-center gap-1 font-medium text-foreground underline decoration-dotted underline-offset-4 hover:decoration-solid"
      >
        {name}
        <IconPencil className="size-3.5 text-muted-foreground" />
      </button>
    )
  return (
    <input
      autoFocus
      value={draft}
      maxLength={64}
      placeholder="Device name"
      aria-label="Device name"
      onChange={(e) => setDraft(e.target.value)}
      onFocus={(e) => e.target.select()}
      onBlur={() => done(true)}
      onKeyDown={(e) => {
        if (e.key === "Enter") done(true)
        if (e.key === "Escape") done(false)
      }}
      className="w-48 max-w-full border-b border-input bg-transparent font-medium text-foreground outline-none focus:border-ring"
    />
  )
}
