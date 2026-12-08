import { mkdtemp, readFile, writeFile } from "node:fs/promises"
import { tmpdir } from "node:os"
import { join } from "node:path"
import { expect, test } from "@playwright/test"
import { BASE, CODE_RE, acceptAndRead, acceptButton, file, runCli, sha } from "./helpers"

// The CLI keeps its pairings in pairs.json under its config dir; a fresh one per test keeps the user's own out of it.
async function cliHome() {
  const dir = await mkdtemp(join(tmpdir(), "wd-e2e-pair-"))
  return { dir, env: { XDG_CONFIG_HOME: dir, HOME: dir } }
}

test.describe("pairing across implementations", () => {
  test("CLI pairs with a browser by code, then sends to it with no code to compare", async ({ browser }) => {
    const home = await cliHome()
    const pair = runCli(["pair", "--code"], undefined, home.env)
    const [, room, secret] = await pair.waitFor(CODE_RE)

    const ctx = await browser.newContext()
    const page = await ctx.newPage()
    await page.goto(`${BASE}/r/${room}#${secret}`)
    await expect(page.getByText(/wants to pair with this one/)).toBeVisible({ timeout: 30_000 })
    await page.getByRole("button", { name: "Pair", exact: true }).click()
    await expect(page.getByText(/^Paired with /)).toBeVisible({ timeout: 20_000 })
    expect(await pair.exited, pair.output()).toBe(0)

    // both sides kept the same secret
    const cliPairs = JSON.parse(await readFile(join(home.dir, "warpdrop", "pairs.json"), "utf8"))
    const webPairs = JSON.parse((await page.evaluate(() => localStorage.getItem("warpdrop.pairs")))!)
    expect(cliPairs).toHaveLength(1)
    expect(webPairs).toHaveLength(1)
    expect(webPairs[0].secret).toBe(cliPairs[0].secret)

    // a paired send: the browser waits in the device list, the CLI picks it by name
    await page.goto("/")
    const f = file("paired.bin", 800_000, 11)
    const src = join(home.dir, f.name)
    await writeFile(src, f.buffer)
    const send = runCli(["send", "--to", "Chrome", src], undefined, home.env)
    await page.getByRole("button", { name: "Review" }).click({ timeout: 30_000 })
    await expect(acceptButton(page)).toBeVisible({ timeout: 30_000 })
    await expect(page.getByText("From one of your paired devices: no code to check.")).toBeVisible()
    await expect(page.getByLabel(/Verification code/)).toHaveCount(0)
    const { bytes } = await acceptAndRead(page)
    expect(sha(bytes)).toBe(sha(f.buffer))
    expect(await send.exited, send.output()).toBe(0)
    await ctx.close()
  })
})
