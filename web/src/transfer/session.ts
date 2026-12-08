// Drivers that run the pure machines over a Transport: handshake, hashing, flow control, resume.
import { createXXHash64 } from "hash-wasm"
import {
  commit,
  deriveKeys,
  mac,
  newPairSecret,
  sas as sasCode,
  newEphemeral,
  toHex,
  fromHex,
  transcript,
  verifyMac,
  type Ephemeral,
} from "./handshake"
import {
  type REffect,
  type REvent,
  type RState,
  type SEffect,
  type SEvent,
  type SState,
  receiverInit,
  receiverStep,
  senderInit,
  senderStep,
} from "./machine"
import {
  ACK_EVERY,
  type CancelReason,
  type FileEntry,
  type Frame,
  HANDSHAKE_TIMEOUT_MS,
  HIGH_WATER,
  MAX_UNACKED,
  PROTOCOL_V,
  encodeFrame,
  parseFrame,
  sanitizeName,
} from "./protocol"
import { type Transport, type Wire, chunkSizeFor } from "./transport"

/** No frame for this long while a transfer is in flight means the link is dead (NAT timeout, sleeping laptop). */
export const STALL_MS = 30_000

/** A sink (the browser's download) that accepts nothing for this long is treated as broken, not slow. */
export const SINK_STALL_MS = 60_000

/** Rejects if `p` has not settled within `ms`, so a stuck download surfaces as an error instead of a silent hang. */
function bounded<T>(p: Promise<T>, ms: number, what: string): Promise<T> {
  let timer: ReturnType<typeof setTimeout>
  const timeout = new Promise<never>((_, rej) => {
    timer = setTimeout(
      () => rej(new Error(`${what} stalled: the browser stopped accepting data`)),
      ms,
    )
  })
  return Promise.race([p, timeout]).finally(() => clearTimeout(timer))
}

export type Result =
  | { status: "done" }
  | { status: "failed"; reason: CancelReason; byPeer: boolean; error?: string } // error: local cause, when there is one
  | { status: "closed" } // transport lost; the caller may resume on a new one

// ------------------------------------------------------------------ inbox
/** Buffers incoming frames so the handshake can await them, then hands the rest to a handler in order. */
class Inbox {
  private q: (Wire | null)[] = []
  private waiter: ((w: Wire | null) => void) | null = null
  private handler: ((w: Wire | null) => void) | null = null
  constructor(t: Transport) {
    t.onframe = (f) => this.push(f)
    t.onclose = () => this.push(null)
  }
  private push(w: Wire | null) {
    if (this.handler) return this.handler(w)
    if (this.waiter) {
      const w2 = this.waiter
      this.waiter = null
      return w2(w)
    }
    this.q.push(w)
  }
  /** Next frame, `null` on close, `undefined` on timeout. */
  next(ms: number): Promise<Wire | null | undefined> {
    if (this.q.length) return Promise.resolve(this.q.shift()!)
    return new Promise((res) => {
      const t = setTimeout(() => ((this.waiter = null), res(undefined)), ms)
      this.waiter = (w) => (clearTimeout(t), res(w))
    })
  }
  setHandler(h: (w: Wire | null) => void) {
    this.handler = h
    for (const w of this.q.splice(0)) h(w)
  }
}

/**
 * peerDevice is the name the peer put in its hello: a label for the UI, not covered by the MAC. sas is set in
 * nearby mode only. pair is the tag of the pairing that authenticated the session; mode "pair" means the sender
 * wants to pair rather than send files.
 */
type HandshakeOutcome =
  | { ok: true; peerDevice: string; sas: string; pair: string; mode: string }
  | { ok: false; result: Result }

interface HsOpts {
  /** Sender: the tag of the pairing whose secret is passed as `secret`. */
  pair?: string
  /** Sender: "pair" to pair instead of sending files. */
  mode?: "pair"
  /** Receiver without words: the secret of the pairing a paired sender names ("" if unknown). */
  pairSecret?: (tag: string) => string | Promise<string>
}
const authFailed: HandshakeOutcome = {
  ok: false,
  result: { status: "failed", reason: "auth_failed", byPeer: false },
}
const closedOut: HandshakeOutcome = { ok: false, result: { status: "closed" } }
const protocolFailed: HandshakeOutcome = {
  ok: false,
  result: { status: "failed", reason: "protocol_error", byPeer: false },
}

/**
 * An empty secret means nearby mode: there are no shared words, so the sender commits to its key first (the
 * receiver reveals nothing until it has seen the commitment) and the users compare the returned `sas` instead.
 */
async function handshake(
  role: "sender" | "receiver",
  t: Transport,
  inbox: Inbox,
  roomId: string,
  secret: string,
  device: string,
  o: HsOpts = {},
): Promise<HandshakeOutcome> {
  let nearby = secret === ""
  let pair = ""
  const deadline = Date.now() + HANDSHAKE_TIMEOUT_MS
  /** The next frame, which must be a `type`; otherwise the outcome to end with. */
  const expect = async <T extends Frame["t"]>(
    type: T,
  ): Promise<Extract<Frame, { t: T }> | HandshakeOutcome> => {
    const w = await inbox.next(Math.max(1, deadline - Date.now()))
    if (w === undefined || w === null) return closedOut
    const f = typeof w === "string" ? parseFrame(w) : null
    if (f === null) return protocolFailed
    if (f.t === "cancel")
      return { ok: false, result: { status: "failed", reason: f.reason, byPeer: true } }
    return f.t === type ? (f as Extract<Frame, { t: T }>) : protocolFailed
  }
  const failure = (x: object): x is HandshakeOutcome => "ok" in x
  const hello = (pub: string, extra: Partial<Extract<Frame, { t: "hello" }>> = {}): Frame => ({
    t: "hello",
    v: PROTOCOL_V,
    client: "web/2",
    device,
    pub,
    ...extra,
  })

  const eph: Ephemeral = await newEphemeral()
  let peerDevice: string
  let peerPub: Uint8Array
  let mode = o.mode ?? ""
  if (nearby && role === "sender") {
    t.send(encodeFrame(hello("", { commit: await commit(eph.pub), mode: o.mode })))
    const h = await expect("hello")
    if (failure(h)) return h
    if (h.v !== PROTOCOL_V || h.commit !== undefined) return protocolFailed
    t.send(encodeFrame({ t: "reveal", pub: toHex(eph.pub) }))
    peerDevice = h.device
    peerPub = fromHex(h.pub)
  } else if (nearby) {
    const h = await expect("hello")
    if (failure(h)) return h
    if (h.v !== PROTOCOL_V) return protocolFailed
    mode = h.mode ?? ""
    peerDevice = h.device
    if (h.commit === undefined) {
      // a paired sender: authenticated by the pairing's secret, if this device still has it
      if (!h.pair) return protocolFailed
      secret = (await o.pairSecret?.(h.pair)) ?? ""
      if (!secret) {
        t.send(encodeFrame({ t: "cancel", reason: "auth_failed" })) // its key would not match ours either
        return authFailed
      }
      nearby = false
      pair = h.pair
      t.send(encodeFrame(hello(toHex(eph.pub))))
      peerPub = fromHex(h.pub)
    } else {
      t.send(encodeFrame(hello(toHex(eph.pub)))) // only now: the sender is already bound to its key
      const r = await expect("reveal")
      if (failure(r)) return r
      peerPub = fromHex(r.pub)
      if ((await commit(peerPub)) !== h.commit) return protocolFailed
    }
  } else {
    pair = o.pair ?? ""
    t.send(encodeFrame(hello(toHex(eph.pub), { pair: o.pair, mode: o.mode })))
    const h = await expect("hello")
    if (failure(h)) return h
    if (h.v !== PROTOCOL_V || h.commit !== undefined) return protocolFailed
    if (role === "receiver") mode = h.mode ?? ""
    peerDevice = h.device
    peerPub = fromHex(h.pub)
  }
  if (peerPub.length !== 32) return protocolFailed

  const keys = await deriveKeys(secret, roomId, eph, peerPub)
  const [senderPub, receiverPub] = role === "sender" ? [eph.pub, peerPub] : [peerPub, eph.pub]
  const [senderFp, receiverFp] =
    role === "sender"
      ? [t.localFingerprint(), t.remoteFingerprint()]
      : [t.remoteFingerprint(), t.localFingerprint()]
  const tr = transcript(senderPub, receiverPub, senderFp, receiverFp)

  if (role === "receiver")
    t.send(encodeFrame({ t: "auth", mac: await mac(keys.authKey, "recv", tr) }))
  const a = await expect("auth")
  if (failure(a)) return a
  const ok = await verifyMac(keys.authKey, role === "sender" ? "recv" : "send", tr, a.mac)
  if (!ok) {
    t.send(encodeFrame({ t: "cancel", reason: "auth_failed" }))
    return authFailed
  }
  if (role === "sender")
    t.send(encodeFrame({ t: "auth", mac: await mac(keys.authKey, "send", tr) }))
  await t.enableCrypto(keys.sessionKey, role)
  return { ok: true, peerDevice, sas: nearby ? await sasCode(keys.authKey, tr) : "", pair, mode }
}

/** A peer-chosen device name, trimmed for display (same limits the sender applies to receiver names). */
function senderName(device: string): string {
  const name = [...device.trim()].slice(0, 64).join("")
  return name || "sender"
}

/** Tell the peer why (protocol errors only; auth failures were already announced) and close, so it never waits out the timeout. */
function failHandshake(t: Transport, result: Result): Result {
  if (result.status === "failed" && !result.byPeer && result.reason === "protocol_error") {
    t.send(encodeFrame({ t: "cancel", reason: "protocol_error" }))
  }
  if (result.status !== "closed") t.close()
  return result
}

// ------------------------------------------------------------------ sender
export interface FileSource extends FileEntry {
  /** Bytes [start, end) as a stream. */
  stream(start: number, end?: number): ReadableStream<Uint8Array>
}

export interface SenderOptions {
  transport: Transport
  roomId: string
  secret: string
  device: string
  files: FileSource[]
  onProgress?: (idx: number, bytes: number) => void
  onFileDone?: (idx: number) => void
  /** The handshake passed and the file list is out: now it's up to the receiver to accept. */
  onOffered?: () => void
  /** Nearby mode only (empty secret): the code to show; the receiver's screen must show the same one. */
  onSas?: (sas: string) => void
  /** Sending to a paired device: its pairing authenticates the session (used instead of `secret`), no code. */
  pair?: PairKey
}

/** A pairing as the protocol needs it: tag (what the other side looks it up by) and secret. */
export interface PairKey {
  tag: string
  secret: string
}

export class SenderSession {
  private abort = new AbortController()
  private acked = 0
  private idx = 0 // file being streamed, for progress reports
  private ackWaiters: (() => void)[] = []
  private resolve!: (r: Result) => void
  private state: SState
  private o: SenderOptions
  private t: Transport
  private result = new Promise<Result>((r) => (this.resolve = r))

  constructor(o: SenderOptions) {
    this.o = o
    this.t = o.transport
    this.state = senderInit(o.files)
  }

  /** Stop sending and tell the receiver. */
  cancel() {
    this.dispatch({ e: "cancel" })
  }

  async run(): Promise<Result> {
    const inbox = new Inbox(this.t)
    const p = this.o.pair
    const hs = await handshake(
      "sender",
      this.t,
      inbox,
      this.o.roomId,
      p ? p.secret : this.o.secret,
      this.o.device,
      { pair: p?.tag },
    )
    if (!hs.ok) {
      this.finish(failHandshake(this.t, hs.result))
      return this.result
    }
    const manifest = encodeFrame({
      t: "manifest",
      files: this.o.files.map(({ id, name, size, type }) => ({ id, name, size, type })),
    })
    if (manifest.length > this.t.maxMessage) {
      // the peer's SCTP/relay limit: it could never receive this frame, so say so instead of wedging the link
      this.finish(
        failHandshake(this.t, { status: "failed", reason: "protocol_error", byPeer: false }),
      )
      return this.result
    }
    if (hs.sas) this.o.onSas?.(hs.sas)
    this.t.send(manifest)
    this.o.onOffered?.()
    inbox.setHandler((w) => {
      if (w === null) return this.dispatch({ e: "closed" })
      if (typeof w !== "string") return this.dispatch({ e: "bad" })
      const f = parseFrame(w)
      this.dispatch(f ? { e: "frame", f } : { e: "bad" })
    })
    return this.result
  }

  private finish(r: Result) {
    this.abort.abort()
    for (const w of this.ackWaiters.splice(0)) w()
    this.resolve(r)
  }

  private dispatch(ev: SEvent) {
    const r = senderStep(this.state, ev)
    this.state = r.state
    for (const fx of r.fx) this.apply(fx)
  }

  private apply(fx: SEffect) {
    switch (fx.k) {
      case "send":
        this.t.send(encodeFrame(fx.f))
        break
      case "stream_file":
        void this.streamFile(fx.idx, fx.offset)
        break
      case "ack":
        this.acked = Math.max(this.acked, fx.bytes)
        this.o.onProgress?.(this.idx, this.acked) // receiver-confirmed bytes, not what sits in our send buffer
        for (const w of this.ackWaiters.splice(0)) w()
        break
      case "file_acked":
        this.o.onProgress?.(fx.idx, this.o.files[fx.idx]!.size)
        this.o.onFileDone?.(fx.idx)
        break
      case "complete":
        this.finish({ status: "done" })
        this.t.close() // the receiver confirmed the last file and waits for this close before leaving, so nothing is lost
        break
      case "abort":
        if (fx.reason === "closed") this.finish({ status: "closed" })
        else {
          this.finish({ status: "failed", reason: fx.reason, byPeer: fx.byPeer })
          this.t.close()
        }
        break
    }
  }

  private async streamFile(idx: number, offset: number) {
    const file = this.o.files[idx]!
    const signal = this.abort.signal
    const hasher = await createXXHash64()
    hasher.init()
    this.idx = idx
    this.acked = offset
    try {
      if (offset > 0) await this.rehash(file, offset, hasher, signal)
      this.t.send(encodeFrame({ t: "file_start", id: file.id, offset }))
      this.o.onProgress?.(idx, offset)
      const size = chunkSizeFor(this.t)
      let sent = offset
      const reader = file.stream(offset).getReader()
      try {
        for (;;) {
          const { done, value } = await reader.read()
          if (signal.aborted) return
          if (done) break
          for (let i = 0; i < value.length; i += size) {
            const part = value.subarray(i, i + size)
            // flow control: receiver-confirmed window first, then the socket's own buffer
            while (sent - this.acked >= MAX_UNACKED && !signal.aborted) {
              const before = this.acked
              let timer: ReturnType<typeof setTimeout> | undefined
              await Promise.race([
                new Promise<void>((r) => this.ackWaiters.push(r)),
                new Promise<void>((r) => (timer = setTimeout(r, STALL_MS))),
              ])
              clearTimeout(timer)
              if (this.acked === before && !signal.aborted) return void this.t.close() // receiver went silent: end as "closed" so it can resume
            }
            if (this.t.buffered > HIGH_WATER) await this.t.drain()
            if (signal.aborted) return
            this.t.send(part)
            hasher.update(part)
            sent += part.length
          }
        }
      } finally {
        void reader.cancel().catch(() => {})
      }
      if (sent !== file.size) throw new Error("file changed while sending")
      this.t.send(encodeFrame({ t: "file_end", id: file.id, hash: hasher.digest("hex") }))
      this.dispatch({ e: "streamed", idx })
    } catch {
      if (!signal.aborted) this.dispatch({ e: "cancel" }) // unreadable file: tell the receiver instead of hanging it
    }
  }

  private async rehash(
    file: FileSource,
    upTo: number,
    hasher: { update(b: Uint8Array): unknown },
    signal: AbortSignal,
  ) {
    const reader = file.stream(0, upTo).getReader()
    for (;;) {
      const { done, value } = await reader.read()
      if (done || signal.aborted) return
      hasher.update(value)
    }
  }
}

// ------------------------------------------------------------------ receiver
export interface FileWriter {
  write(chunk: Uint8Array): Promise<void>
  close(): Promise<void>
  abort(): Promise<void>
}

export interface Sink {
  /** Called once per file, in order. `offset` is always 0 unless the writer is being kept across a resume. */
  open(file: FileEntry & { safeName: string }, idx: number): Promise<FileWriter>
}

/** Receiver state that survives transport changes so a transfer can resume. */
export class ReceiveState {
  manifest: string | null = null
  files: (FileEntry & { safeName: string })[] = []
  accepted = false
  /** Nearby mode only: the 6-digit code to show beside the offer. */
  sas = ""
  /** The tag of the pairing the sender proved (a paired device's transfer: no code), or "". */
  pair = ""
  nextIdx = 0
  cur: {
    idx: number
    bytes: number
    writer: FileWriter
    hasher: Awaited<ReturnType<typeof createXXHash64>>
  } | null = null
  sinceAck = 0

  /** Give up for good: abort the partial download (resuming keeps it; abandoning must not). */
  discard() {
    void this.cur?.writer.abort().catch(() => {})
    this.cur = null
  }
}

export interface ReceiverOptions {
  transport: Transport
  roomId: string
  secret: string
  device: string
  sink: Sink
  state: ReceiveState
  /** Ask the user. Called once per transfer, not again on resume. [from] is the sender's device name. */
  onOffer: (files: (FileEntry & { safeName: string })[], from: string) => Promise<boolean>
  onProgress?: (idx: number, bytes: number) => void
  onFileDone?: (idx: number) => void
  /** Overrides SINK_STALL_MS (tests). */
  sinkTimeoutMs?: number
  /** Without words: the secret of the pairing a paired sender names, "" if this device does not have it. */
  pairSecret?: (tag: string) => string | Promise<string>
  /**
   * The sender asks to pair instead of sending files: ask the user. `sas` is the code to compare ("" when the
   * session was opened with words, which already prove who it is). Without this, pairing requests are declined.
   */
  onPair?: (from: string, sas: string) => Promise<boolean>
  /** The pairing was made: keep `secret` (and `from`, the other device's name). */
  onPaired?: (secret: string, from: string) => void
}

export class ReceiverSession {
  private rs: RState = receiverInit
  private resolve!: (r: Result) => void
  private result = new Promise<Result>((r) => (this.resolve = r))
  private chain: Promise<void> = Promise.resolve()
  private onPeerClosed!: () => void // declared first: a later field declaration would reset the assignment below
  private peerClosed = new Promise<void>((r) => (this.onPeerClosed = r))
  private o: ReceiverOptions
  private t: Transport
  private st: ReceiveState
  private sender = "sender"

  constructor(o: ReceiverOptions) {
    this.o = o
    this.t = o.transport
    this.st = o.state
  }

  /** After finishing, wait (briefly) for the sender to close so our last frame is flushed before we hang up. */
  waitPeerClose(ms: number): Promise<void> {
    return Promise.race([this.peerClosed, new Promise<void>((r) => setTimeout(r, ms))])
  }

  cancel() {
    this.enqueue({ e: "cancel" })
  }

  async run(): Promise<Result> {
    const inbox = new Inbox(this.t)
    const hs = await handshake(
      "receiver",
      this.t,
      inbox,
      this.o.roomId,
      this.o.secret,
      this.o.device,
      { pairSecret: this.o.pairSecret },
    )
    if (!hs.ok) {
      this.resolve(failHandshake(this.t, hs.result))
      return this.result
    }
    this.sender = senderName(hs.peerDevice)
    this.st.sas = hs.sas
    this.st.pair = hs.pair
    if (hs.mode === "pair") {
      this.resolve(await receivePairing(this.t, inbox, this.o, this.sender, hs.sas))
      return this.result
    }
    let last = Date.now()
    const watchdog = setInterval(() => {
      const busy =
        this.rs.s === "streaming" || this.rs.s === "await_start" || this.rs.s === "verifying"
      if (busy && Date.now() - last > STALL_MS) this.t.close() // not while the user is still deciding
    }, 5000)
    void this.result.finally(() => clearInterval(watchdog))
    inbox.setHandler((w) => {
      last = Date.now()
      if (w === null) {
        this.onPeerClosed()
        return this.enqueue({ e: "closed" })
      }
      if (typeof w !== "string") return this.enqueue({ e: "chunk", n: w.length }, w)
      const f = parseFrame(w)
      this.enqueue(f ? { e: "frame", f } : { e: "bad" })
    })
    return this.result
  }

  /** Frames are processed strictly in order, each fully awaited, so a slow sink delays acks and therefore the sender. */
  private enqueue(ev: REvent, chunk?: Uint8Array) {
    this.chain = this.chain
      .then(() => this.step(ev, chunk))
      .catch((e) => this.fail("protocol_error", e instanceof Error ? e.message : String(e)))
  }

  private async step(ev: REvent, chunk?: Uint8Array) {
    const before = this.rs
    const r = receiverStep(this.rs, ev)
    this.rs = r.state
    if (chunk && r.state.s === "streaming" && before.s === "streaming") await this.writeChunk(chunk)
    for (const fx of r.fx) await this.apply(fx)
  }

  private async writeChunk(chunk: Uint8Array) {
    const cur = this.st.cur!
    await bounded(
      cur.writer.write(chunk),
      this.o.sinkTimeoutMs ?? SINK_STALL_MS,
      "writing the download",
    )
    cur.hasher.update(chunk)
    cur.bytes += chunk.length
    this.st.sinceAck += chunk.length
    this.o.onProgress?.(cur.idx, cur.bytes)
    if (this.st.sinceAck >= ACK_EVERY) {
      this.st.sinceAck = 0
      this.t.send(encodeFrame({ t: "ack", id: this.st.files[cur.idx]!.id, bytes: cur.bytes }))
    }
  }

  private async apply(fx: REffect) {
    const st = this.st
    switch (fx.k) {
      case "send":
        this.t.send(encodeFrame(fx.f))
        break
      case "offer": {
        const key = JSON.stringify(fx.files.map(({ id, name, size }) => [id, name, size]))
        if (st.manifest !== null && st.manifest !== key) return this.fail("protocol_error") // manifest changed mid-transfer
        const first = st.manifest === null
        st.manifest = key
        st.files = fx.files
        const ok = st.accepted || (first && (await this.o.onOffer(fx.files, this.sender)))
        if (!ok) return void this.enqueue({ e: "decline" })
        st.accepted = true
        const resume = st.cur
          ? { idx: st.cur.idx, offset: st.cur.bytes }
          : { idx: st.nextIdx, offset: 0 }
        this.enqueue({ e: "accept", resume })
        break
      }
      case "begin_file": {
        if (!(st.cur && st.cur.idx === fx.idx && st.cur.bytes === fx.offset)) {
          if (fx.offset !== 0) return this.fail("protocol_error")
          const writer = await this.o.sink.open(st.files[fx.idx]!, fx.idx)
          const hasher = await createXXHash64()
          hasher.init()
          st.cur = { idx: fx.idx, bytes: 0, writer, hasher }
          st.sinceAck = 0
        }
        break
      }
      case "verify": {
        const cur = st.cur!
        this.enqueue({ e: "verified", ok: cur.hasher.digest("hex") === fx.hash })
        break
      }
      case "finish_file": {
        await bounded(
          st.cur!.writer.close(),
          this.o.sinkTimeoutMs ?? SINK_STALL_MS,
          "finishing the download",
        )
        st.cur = null
        st.nextIdx = fx.idx + 1
        this.o.onFileDone?.(fx.idx)
        break
      }
      case "complete":
        this.resolve({ status: "done" })
        break
      case "abort":
        if (fx.reason === "closed") return void this.resolve({ status: "closed" }) // keep writers for a resume
        await st.cur?.writer.abort().catch(() => {})
        st.cur = null
        this.resolve({ status: "failed", reason: fx.reason, byPeer: fx.byPeer })
        this.t.close()
        break
    }
  }

  private fail(reason: CancelReason, error?: string) {
    this.t.send(encodeFrame({ t: "cancel", reason }))
    void this.st.cur?.writer.abort().catch(() => {})
    this.st.cur = null
    this.resolve({ status: "failed", reason, byPeer: false, error })
    this.t.close()
  }
}

// ------------------------------------------------------------------ pairing (PROTOCOL.md section 8)
const fail = (reason: CancelReason, byPeer: boolean): Result => ({
  status: "failed",
  reason,
  byPeer,
})

/** The receiving side of a pairing session, after the handshake: the offer, the user's answer, pair_ok. */
async function receivePairing(
  t: Transport,
  inbox: Inbox,
  o: ReceiverOptions,
  from: string,
  sas: string,
): Promise<Result> {
  const w = await inbox.next(HANDSHAKE_TIMEOUT_MS)
  if (w === null || w === undefined) return (t.close(), { status: "closed" })
  const f = typeof w === "string" ? parseFrame(w) : null
  if (f?.t === "cancel") return (t.close(), fail(f.reason, true))
  if (f?.t !== "pair") return failHandshake(t, fail("protocol_error", false))
  // the sender sends nothing more until we answer: anything that arrives meanwhile means it gave up
  let gone = false
  const peerEnd = inbox.next(24 * 3600_000).then(() => void (gone = true))
  const yes = o.onPair ? await o.onPair(from, sas) : false
  if (gone) return (t.close(), fail("user", true))
  if (!yes) {
    t.send(encodeFrame({ t: "cancel", reason: "declined" }))
    t.close()
    return fail("declined", false)
  }
  o.onPaired?.(f.secret, from)
  t.send(encodeFrame({ t: "pair_ok" }))
  await Promise.race([peerEnd, new Promise((r) => setTimeout(r, 2000))]) // let pair_ok reach the sender first
  t.close()
  return { status: "done" }
}

export interface PairSenderOptions {
  transport: Transport
  roomId: string
  /** Share-code words, or "" to compare a code. */
  secret: string
  device: string
  onSas?: (sas: string) => void
}

/** Ask the device at the other end to pair. On success, the new pairing's secret and the other device's name. */
export async function runPairSender(
  o: PairSenderOptions,
): Promise<{ status: "paired"; secret: string; peer: string } | Result> {
  const t = o.transport
  const inbox = new Inbox(t)
  const hs = await handshake("sender", t, inbox, o.roomId, o.secret, o.device, { mode: "pair" })
  if (!hs.ok) return failHandshake(t, hs.result)
  if (hs.sas) o.onSas?.(hs.sas)
  const secret = newPairSecret()
  t.send(encodeFrame({ t: "pair", secret }))
  for (;;) {
    const w = await inbox.next(24 * 3600_000) // the other user may take a while to answer
    if (w === null || w === undefined) return { status: "closed" }
    if (typeof w !== "string") continue
    const f = parseFrame(w)
    if (f?.t === "pair_ok") {
      t.close()
      return { status: "paired", secret, peer: senderName(hs.peerDevice) }
    }
    if (f?.t === "cancel") return (t.close(), fail(f.reason, true))
    if (!f) return failHandshake(t, fail("protocol_error", false))
  }
}

export { sanitizeName }
export type { Frame }
