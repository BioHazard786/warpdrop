import { AsciiLogo } from "@/components/ascii-logo"
import { Section } from "@/components/section"
import { IconBrandGithub, IconExternalLink } from "@tabler/icons-react"
import { fetchConfig } from "@/transfer/signaling"
import { createFileRoute } from "@tanstack/react-router"

export const Route = createFileRoute("/about")({
  // the web app is embedded in the server, so the server's version is the app's version
  loader: () => fetchConfig().catch(() => undefined),
  component: About,
})

const GITHUB = "https://github.com/BioHazard786"

const link = "inline-flex items-center gap-1 underline underline-offset-4 hover:text-foreground"

function About() {
  const config = Route.useLoaderData()
  const turn = config?.iceServers.some((s) => s.username)
  return (
    <>
      <section className="flex flex-col gap-5">
        <AsciiLogo />
        <div className="flex flex-col gap-2">
          <h1 className="font-serif text-2xl tracking-tight text-balance sm:text-3xl">
            Send files to another device.
          </h1>
          <p className="text-base leading-relaxed text-pretty text-muted-foreground">
            Device to device, encrypted end to end. Like AirDrop, without the cloud or the walled
            garden.
          </p>
        </div>
      </section>

      <Section title="The Warp family">
        <p className="text-sm leading-relaxed text-muted-foreground">
          Warpdrop is part of Warp, a family of small open-source tools. See them all at{" "}
          <a href="https://warplabs.info" target="_blank" rel="noreferrer" className={link}>
            warplabs.info <IconExternalLink className="size-3.5" />
          </a>
          , or read the{" "}
          <a href={`${GITHUB}/warpdrop`} target="_blank" rel="noreferrer" className={link}>
            <IconBrandGithub className="size-3.5" /> Warpdrop source
          </a>
          .
        </p>
      </Section>

      <Section title="The developer">
        <p className="text-sm leading-relaxed text-muted-foreground">
          Built and maintained by Mohd Zaid (
          <a href={GITHUB} target="_blank" rel="noreferrer" className={link}>
            @BioHazard786
          </a>
          ). Everything here is open source: bug reports, ideas and pull requests are welcome.
        </p>
      </Section>

      <Section title="This server" aside={config?.version}>
        {config ? (
          <dl className="grid grid-cols-[auto_1fr] gap-x-6 gap-y-1 font-mono text-xs">
            <dt className="text-muted-foreground">relay fallback</dt>
            <dd>{config.relay ? "on" : "off"}</dd>
            <dt className="text-muted-foreground">TURN server</dt>
            <dd>{turn ? "on" : "off"}</dd>
            <dt className="text-muted-foreground">receivers per share</dt>
            <dd>{config.maxReceivers}</dd>
          </dl>
        ) : (
          <p className="font-mono text-xs text-muted-foreground">Server info unavailable.</p>
        )}
      </Section>
    </>
  )
}
