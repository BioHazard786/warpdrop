import { useTheme } from "@/components/theme-provider"
import { cn } from "@/lib/utils"
import MetallicPaint from "@/components/metallic-paint"
import { useEffect, useState } from "react"

// The alpha channel is the shape MetallicPaint fills, so this is a thick rounded check on a transparent square.
const CHECK = `data:image/svg+xml;utf8,${encodeURIComponent(
  '<svg xmlns="http://www.w3.org/2000/svg" width="512" height="512" viewBox="0 0 512 512"><path d="M96 272l112 112 208-240" fill="none" stroke="#fff" stroke-width="72" stroke-linecap="round" stroke-linejoin="round"/></svg>',
)}`

/** How long the chrome flows before it settles; a finished screen can stay open for hours, and WebGL never idles. */
const FLOW_MS = 6000

/** The "it arrived" mark: a liquid-chrome check that plays, then holds still (it still tilts under the pointer). */
export function ChromeCheck({ className }: { className?: string }) {
  const light = useTheme().theme === "light"
  const [still, setStill] = useState(false)
  useEffect(() => {
    const t = setTimeout(() => setStill(true), FLOW_MS)
    return () => clearTimeout(t)
  }, [])
  return (
    <div aria-hidden className={cn("size-52 shrink-0", className)}>
      <MetallicPaint imageSrc={CHECK} lightMode={light} scale={0.7} paused={still} />
    </div>
  )
}
