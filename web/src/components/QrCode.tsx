import { useEffect, useState } from 'react'
import { Skeleton, cn } from './ui'

// The QR writer (and its WebAssembly) loads only when a code is shown, and
// comes from Kosh itself like the scanner's reader.
let ready: Promise<typeof import('zxing-wasm/writer')> | null = null
function loadWriter() {
  ready ??= Promise.all([import('zxing-wasm/writer'), import('zxing-wasm/writer/zxing_writer.wasm?url')]).then(async ([zx, wasm]) => {
    await zx.prepareZXingModule({
      overrides: { locateFile: (path: string, prefix: string) => (path.endsWith('.wasm') ? wasm.default : prefix + path) },
      fireImmediately: true,
    })
    return zx
  })
  ready.catch(() => {
    ready = null
  })
  return ready
}

/**
 * The writer's SVG has a fixed pixel size and no viewBox: give it one so it
 * fills its box, with sharp module edges.
 */
function scalable(svg: string): string {
  return svg
    .replace(/<\?xml[^>]*\?>/, '')
    .replace(/<svg([^>]*?)\swidth="(\d+)"\s+height="(\d+)"/, '<svg$1 viewBox="0 0 $2 $3" width="100%" height="100%" shape-rendering="crispEdges"')
}

/** A QR code for text, drawn dark on white so any camera reads it. */
export function QrCode({ text, className }: { text: string; className?: string }) {
  const [svg, setSvg] = useState<string | null>(null)
  const [failed, setFailed] = useState(false)
  useEffect(() => {
    let live = true
    setSvg(null)
    setFailed(false)
    loadWriter()
      .then((zx) => zx.writeBarcode(text, { format: 'QRCode', ecLevel: 'M', withQuietZones: true }))
      .then((r) => {
        if (!live) return
        if (r.error || !r.svg) setFailed(true)
        else setSvg(scalable(r.svg))
      })
      .catch(() => live && setFailed(true))
    return () => {
      live = false
    }
  }, [text])

  if (failed) return <p className={cn('grid place-items-center text-center text-[13px] text-ink-3', className)}>Couldn't draw the QR code. Share the link instead.</p>
  if (!svg) return <Skeleton className={cn('rounded-2xl', className)} />
  return (
    <div
      className={cn('overflow-hidden rounded-2xl bg-white p-2 [&>svg]:block [&>svg]:size-full', className)}
      role="img"
      aria-label="QR code for the link"
      dangerouslySetInnerHTML={{ __html: svg }}
    />
  )
}
