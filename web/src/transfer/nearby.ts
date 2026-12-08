import { deviceName } from "./device"
import { Signaling, fetchConfig, wsUrl } from "./signaling"

export interface NearbyDevice {
  id: string
  name: string
  /** The tag of our pairing with it, when it is one of our paired devices. */
  pair?: string
}

export interface Invite {
  from: NearbyDevice
  roomId: string
  ticket: string
  /** "pair": it wants to pair with this device rather than send files. */
  kind: "files" | "pair"
}

/** The device name shown to others, trimmed the way the CLI trims it. */
const label = (n: string) => [...n.trim()].slice(0, 64).join("") || "Device"
const device = (d: { peer_id: string; device: string; pair?: string }): NearbyDevice => ({
  id: d.peer_id,
  name: label(d.device),
  ...(d.pair ? { pair: d.pair } : {}),
})

/**
 * Signed proofs of this browser's other public addresses. A dual-stack browser reaches the server over IPv6 or IPv4,
 * whichever it prefers, while a CLI on the same Wi-Fi may use the other: asking the server's IPv4-only and IPv6-only
 * hosts lets the server list us on both networks. Any that fail (no IPv6 here) are skipped.
 */
async function netTokens(): Promise<string[]> {
  const urls = (await fetchConfig().catch(() => null))?.netUrls ?? []
  const got = await Promise.all(
    urls.slice(0, 4).map(async (u) => {
      try {
        const r = await fetch(`${u.replace(/\/$/, "")}/api/net`, {
          cache: "no-store",
          signal: AbortSignal.timeout(3000),
        })
        const { token } = (await r.json()) as { token?: unknown }
        return typeof token === "string" ? token : ""
      } catch {
        return ""
      }
    }),
  )
  return got.filter(Boolean)
}

/**
 * Membership in the device list: devices on the same network (the server groups clients by network), plus every
 * device this one is paired with, wherever it is. While connected this client sees them, can invite one, and is
 * listed to them too: to everyone on the network unless `hidden`, and to its paired devices always.
 */
export class NearbyLobby {
  private sig: Signaling
  private list = new Map<string, NearbyDevice>()
  private on: {
    devices: (d: NearbyDevice[]) => void
    invite: (i: Invite) => void
    open: (connected: boolean) => void
    /** The server thinks this device is behind a VPN or proxy. */
    vpn?: (vpn: boolean) => void
  }

  /** `pairs` are the tags of this device's pairings. */
  constructor(o: { hidden: boolean; pairs: string[] }, on: NearbyLobby["on"]) {
    this.on = on
    const name = deviceName()
    this.sig = new Signaling({
      url: wsUrl("/ws?lobby=1"), // its own connection pool on the server: an idle tab must not use up the transfer cap
      // every (re)connect joins afresh: the server dropped us from the list with the old socket
      onOpen: () =>
        void netTokens().then((nets) =>
          this.sig.send({
            t: "nearby_join",
            v: 2,
            device: name,
            hidden: o.hidden,
            client: { device: name },
            ...(o.pairs.length ? { pairs: o.pairs.slice(0, 64) } : {}),
            ...(nets.length ? { nets } : {}),
          }),
        ),
      onStatus: (s) => on.open(s === "open"),
      onMessage: (m) => {
        switch (m.t) {
          case "nearby_joined":
            this.list = new Map(m.devices.map((d) => [d.peer_id, device(d)]))
            on.vpn?.(m.vpn ?? false)
            this.publish()
            break
          case "nearby_peer":
            this.list.set(m.peer.peer_id, device(m.peer))
            this.publish()
            break
          case "nearby_peer_left":
            if (this.list.delete(m.peer_id)) this.publish()
            break
          case "nearby_invite":
            on.invite({
              from: device(m.peer),
              roomId: m.room_id,
              ticket: m.ticket,
              kind: m.kind === "pair" ? "pair" : "files",
            })
            break
        }
      },
    })
    this.sig.connect()
  }

  private publish() {
    this.on.devices([...this.list.values()].sort((a, b) => a.name.localeCompare(b.name)))
  }

  /** Ask `deviceId` to join the room this client just created (`roomId` and `token` come from room_created). */
  invite(deviceId: string, roomId: string, token: string, kind: "files" | "pair" = "files") {
    return this.sig.send({
      t: "nearby_invite",
      to: deviceId,
      room_id: roomId,
      token,
      ...(kind === "pair" ? { kind } : {}),
    })
  }

  /** Turn an invite down so the sender stops waiting. */
  decline(i: Invite, reason: "declined" | "busy") {
    this.sig.send({ t: "nearby_decline", room_id: i.roomId, ticket: i.ticket, reason })
  }

  close() {
    this.sig.close()
  }
}
