import { motion } from 'motion/react'
import { Download, LoaderCircle, Printer, Share, X } from 'lucide-react'
import { useEffect, useMemo, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import type { WorkBill, WorkClient } from '../lib/api'
import { money } from '../lib/format'
import { queryClient, useWorkAction } from '../lib/queries'
import { useBackToClose } from '../lib/router'
import { billTotal } from '../lib/work'
import { PdfPages } from './PaperViewer'

/**
 * A bill's invoice, full screen: the PDF the server makes, ready to send
 * (WhatsApp, Mail, Files, and Print from the iPhone's share sheet) or, on a
 * computer, to print or download. The PDF is fetched before the buttons
 * show, so sharing runs straight from the tap, as iOS requires.
 */
export function InvoiceViewer({ bill, client, onClose }: { bill: WorkBill; client?: WorkClient; onClose: () => void }) {
  useBackToClose(true, onClose)
  const requested = useWorkAction<WorkBill>('bills', 'requested')
  const [file, setFile] = useState<File | null>(null)
  const [error, setError] = useState<string | null>(null)
  const frame = useRef<HTMLIFrameElement | null>(null)
  const id = bill.id

  useEffect(() => {
    let live = true
    ;(async () => {
      let res: Response
      try {
        res = await fetch(`/api/work/bills/${id}/invoice.pdf`, { credentials: 'same-origin' })
      } catch {
        if (live) setError("You're offline. Invoices are made on the server, so connect and try again.")
        return
      }
      if (!res.ok) {
        let msg = "Couldn't make the invoice"
        try {
          msg = (await res.json()).error ?? msg
        } catch {}
        if (live) setError(msg)
        return
      }
      const no = res.headers.get('X-Invoice-No') ?? ''
      const blob = await res.blob()
      if (!live) return
      setFile(new File([blob], `Invoice ${no.replaceAll('/', '-')}.pdf`.replace(' .pdf', '.pdf'), { type: 'application/pdf' }))
      // The first invoice gives the bill its number.
      if (!bill.invoiceNo) queryClient.invalidateQueries({ queryKey: ['work'] })
    })()
    return () => {
      live = false
    }
    // Made once per opening; the bill refreshing underneath doesn't redo it.
  }, [id])

  useEffect(() => () => frame.current?.remove(), [])

  const touch = useMemo(() => window.matchMedia('(pointer: coarse)').matches, [])
  const canShare = !!file && !!navigator.canShare?.({ files: [file] })
  const first = client?.name.split(' ')[0]

  const share = async () => {
    if (!file) return
    try {
      await navigator.share({ files: [file], title: file.name.replace(/\.pdf$/, '') })
    } catch {
      return // closed the sheet
    }
    // Sending the invoice is asking for the money.
    if (bill.status === 'open' && !bill.requestedOn) requested.mutate({ id: bill.id })
  }

  const download = () => {
    if (!file) return
    const url = URL.createObjectURL(file)
    const a = document.createElement('a')
    a.href = url
    a.download = file.name
    a.click()
    setTimeout(() => URL.revokeObjectURL(url), 10_000)
  }

  // Prints the PDF itself from a hidden frame, so the page around it isn't printed.
  const print = () => {
    if (!file) return
    frame.current?.remove()
    const url = URL.createObjectURL(file)
    const f = document.createElement('iframe')
    f.style.cssText = 'position:fixed;right:0;bottom:0;width:0;height:0;border:0'
    f.src = url
    f.onload = () => {
      try {
        f.contentWindow?.focus()
        f.contentWindow?.print()
      } catch {
        window.open(url, '_blank', 'noopener')
      }
    }
    document.body.appendChild(f)
    frame.current = f
  }

  const button = 'press flex h-12 flex-1 items-center justify-center gap-2 rounded-2xl text-[15px] font-semibold disabled:opacity-40'

  return createPortal(
    <motion.div
      initial={{ opacity: 0 }}
      animate={{ opacity: 1 }}
      exit={{ opacity: 0 }}
      transition={{ duration: 0.2 }}
      className="fixed inset-0 z-[60] flex flex-col bg-black text-white"
    >
      <div className="flex shrink-0 items-center gap-2 px-3 pb-2 pt-[max(env(safe-area-inset-top),12px)]">
        <button onClick={onClose} aria-label="Close" className="press grid size-10 place-items-center rounded-full bg-white/12">
          <X className="size-5" />
        </button>
        <div className="min-w-0 flex-1 text-center">
          <p className="truncate text-[16px] font-semibold">{bill.invoiceNo ? `Invoice ${bill.invoiceNo}` : 'Invoice'}</p>
          <p className="truncate text-[12px] font-medium text-white/60">
            {client?.name ? `${client.name} · ` : ''}
            {money(billTotal(bill))}
            {bill.status === 'paid' ? ' · paid' : ''}
          </p>
        </div>
        <span className="size-10" />
      </div>

      <div className="min-h-0 flex-1 overflow-auto overscroll-contain px-3" style={{ touchAction: 'pan-x pan-y pinch-zoom' }}>
        {error ? (
          <p className="px-8 pt-24 text-center text-[15px] text-white/70">{error}</p>
        ) : !file ? (
          <div className="grid h-full place-items-center">
            <LoaderCircle className="size-7 animate-spin text-white/60" />
          </div>
        ) : (
          <div className="mx-auto max-w-[720px]">
            <PdfPages blob={file} />
          </div>
        )}
      </div>

      {!error && (
        <div className="mx-auto w-full max-w-[720px] shrink-0 space-y-2 px-4 pb-[max(env(safe-area-inset-bottom),16px)] pt-3">
          {touch && canShare ? (
            <>
              <button onClick={share} disabled={!file} className={`${button} w-full bg-white text-black`}>
                <Share className="size-[18px]" /> {first ? `Send to ${first} or print` : 'Send or print'}
              </button>
              <p className="text-center text-[12px] text-white/50">Pick WhatsApp to send it, or Print. Save to Files keeps a copy.</p>
            </>
          ) : (
            <div className="flex gap-2">
              <button onClick={print} disabled={!file} className={`${button} bg-white text-black`}>
                <Printer className="size-[18px]" /> Print
              </button>
              <button onClick={download} disabled={!file} className={`${button} bg-white/12`}>
                <Download className="size-[18px]" /> Download
              </button>
              {canShare && (
                <button onClick={share} aria-label="Share" className="press grid size-12 shrink-0 place-items-center rounded-2xl bg-white/12">
                  <Share className="size-[18px]" />
                </button>
              )}
            </div>
          )}
        </div>
      )}
    </motion.div>,
    document.body,
  )
}
