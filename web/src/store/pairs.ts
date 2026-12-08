import { z } from "zod"
import { create } from "zustand"
import { pairTag } from "@/transfer/handshake"

/** A device this browser paired with: it lists this one wherever it is, and their transfers need no code. */
export interface Pair {
  secret: string
  /** The pairing's public name (what the server and hellos call it). */
  tag: string
  /** What to call the other device: its name when paired, or what the user renamed it to. */
  name: string
  /** Accept its transfers without asking. */
  auto: boolean
  added: number
}

const KEY = "warpdrop.pairs"
const stored = z.array(
  z.object({
    secret: z.string().regex(/^[0-9a-f]{64}$/),
    tag: z.string().regex(/^[0-9a-f]{32}$/),
    name: z.string().max(64),
    auto: z.boolean(),
    added: z.number(),
  }),
)

// shortcut: the secrets sit in localStorage, readable by any script on this origin (the same trust the page's own
// code has); move them to a non-extractable CryptoKey in IndexedDB if the site ever serves third-party scripts.
function load(): Pair[] {
  try {
    const r = stored.safeParse(JSON.parse(localStorage.getItem(KEY) ?? "[]"))
    return r.success ? r.data : []
  } catch {
    return []
  }
}

interface PairsState {
  pairs: Pair[]
  /** Keep a new pairing. Pairing again with a device of the same name replaces the old pairing. */
  add(secret: string, name: string): Promise<void>
  remove(tag: string): void
  rename(tag: string, name: string): void
  setAuto(tag: string, auto: boolean): void
}

export const usePairs = create<PairsState>((set, get) => {
  const save = (pairs: Pair[]) => {
    set({ pairs })
    try {
      localStorage.setItem(KEY, JSON.stringify(pairs))
    } catch {
      // private mode: kept for this tab only
    }
  }
  const edit = (tag: string, patch: Partial<Pair>) =>
    save(get().pairs.map((p) => (p.tag === tag ? { ...p, ...patch } : p)))
  return {
    pairs: load(),
    async add(secret, name) {
      const tag = await pairTag(secret)
      if (!tag) return
      const others = get().pairs.filter(
        (p) => p.tag !== tag && p.name.toLowerCase() !== name.toLowerCase(),
      )
      save([{ secret, tag, name, auto: false, added: Date.now() }, ...others])
    },
    remove: (tag) => save(get().pairs.filter((p) => p.tag !== tag)),
    rename: (tag, name) => name.trim() && edit(tag, { name: name.trim().slice(0, 64) }),
    setAuto: (tag, auto) => edit(tag, { auto }),
  }
})

/** The pairing with this tag, if this browser has it. */
export const findPair = (tag: string | undefined) =>
  tag ? usePairs.getState().pairs.find((p) => p.tag === tag) : undefined

// another tab paired or forgot a device: follow it
if (typeof window !== "undefined")
  window.addEventListener("storage", (e) => {
    if (e.key === KEY) usePairs.setState({ pairs: load() })
  })
