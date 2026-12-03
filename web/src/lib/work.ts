import { differenceInCalendarDays, parseISO } from 'date-fns'
import { toast } from 'sonner'
import type { Billing, ItemKind, Prefs, ProjectStatus, Work, WorkBill, WorkClient, WorkItem } from './api'
import { money } from './format'
import { shortDay } from './vehicles'

// ---- Labels ----

export const itemKinds: Record<ItemKind, { label: string; short: string; icon: string; color: string }> = {
  domain: { label: 'Domain', short: 'Domain', icon: '🌐', color: '#0EA5E9' },
  hosting: { label: 'Hosting', short: 'Hosting', icon: '🗄️', color: '#8B5CF6' },
  ssl: { label: 'SSL certificate', short: 'SSL', icon: '🔒', color: '#22C55E' },
  email: { label: 'Email', short: 'Email', icon: '✉️', color: '#F97316' },
  server: { label: 'Server / VPS', short: 'Server', icon: '🖥️', color: '#64748B' },
  app_store: { label: 'App store account', short: 'App store', icon: '📱', color: '#EC4899' },
  software: { label: 'Software / SaaS', short: 'Software', icon: '🧩', color: '#14B8A6' },
  other: { label: 'Other', short: 'Other', icon: '🔁', color: '#94A3B8' },
}

export const billingKinds: Record<Billing, { label: string; hint: string }> = {
  bill: { label: 'I pay, then bill the client', hint: 'Kosh makes the bill ahead of the renewal, so their money comes in first.' },
  amc: { label: 'Covered by their AMC', hint: 'You pay; the AMC already covers it.' },
  client: { label: 'The client pays the provider', hint: 'Kosh only reminds you to remind them.' },
  mine: { label: 'Mine, nobody is billed', hint: 'Your own, or a cost you absorb.' },
}

export const projectStatuses: Record<ProjectStatus, { label: string; tone: string }> = {
  building: { label: 'Building', tone: 'bg-accent/12 text-accent' },
  live: { label: 'Live', tone: 'bg-pos/12 text-pos' },
  paused: { label: 'Paused', tone: 'bg-warn/12 text-warn' },
  handed_over: { label: 'Handed over', tone: 'bg-surface-2 text-ink-2' },
  closed: { label: 'Closed', tone: 'bg-surface-2 text-ink-3' },
}

export function everyLabel(months: number): string {
  if (months === 12) return 'Yearly'
  if (months === 1) return 'Monthly'
  if (months === 3) return 'Quarterly'
  if (months === 6) return 'Every 6 months'
  if (months % 12 === 0) return `Every ${months / 12} years`
  return `Every ${months} months`
}

export const hasWork = (prefs: Prefs | undefined) => !!prefs?.modules?.includes('work')

// ---- How soon ----

export type Urgency = 'expired' | 'soon' | 'ok' | 'none'

export function daysTo(date: string, today: string): number {
  return differenceInCalendarDays(parseISO(date), parseISO(today))
}

export function itemUrgency(it: WorkItem, today: string): { state: Urgency; days: number } {
  if (!it.expiresOn) return { state: 'none', days: Infinity }
  const days = daysTo(it.expiresOn, today)
  return { state: days < 0 ? 'expired' : days <= 30 ? 'soon' : 'ok', days }
}

/** "Expires in 12 days", "Expired 3 days ago", "Renews 14 Mar". */
export function itemDue(it: WorkItem, today: string): string {
  if (!it.expiresOn) return it.kind === 'domain' ? 'Expiry not known yet' : 'No expiry date'
  const d = daysTo(it.expiresOn, today)
  if (d < 0) return `Expired ${-d === 1 ? 'yesterday' : `${-d} days ago`}`
  if (d === 0) return 'Expires today'
  if (d === 1) return 'Expires tomorrow'
  if (d <= 60) return `${it.autoRenew ? 'Renews' : 'Expires'} in ${d} days`
  return `${it.autoRenew ? 'Renews' : 'Expires'} ${shortDay(it.expiresOn)}`
}

export const urgencyTone: Record<Urgency, string> = { expired: 'text-neg', soon: 'text-warn', ok: 'text-ink-3', none: 'text-ink-3' }

/**
 * Where a lapsed domain is. Most endings give a grace period of about 30
 * days to renew at the normal price, then about 30 days of redemption at a
 * much higher one, then it's released for anyone to register.
 */
export function domainStage(it: WorkItem, today: string): string | null {
  if (it.kind !== 'domain') return null
  const st = it.domainStatus
  if (st.some((s) => s.includes('pending delete'))) return 'Being deleted: anyone can register it soon'
  if (st.some((s) => s.includes('redemption'))) return 'In redemption: it costs much more to get back now'
  if (!it.expiresOn) return null
  const d = daysTo(it.expiresOn, today)
  if (d < 0 && d >= -30) return `In the grace period: renew in the next ${30 + d} days at the normal price`
  if (d < -30) return 'Past the grace period: check with the registrar right away'
  return null
}

export function isLocked(it: WorkItem): boolean {
  return it.domainStatus.some((s) => s.includes('transfer prohibited'))
}

// ---- Bills ----

export const billTotal = (b: WorkBill) => b.amount + b.tax

export function billState(b: WorkBill, today: string): { label: string; tone: string } {
  if (b.status === 'paid') return { label: b.paidOn ? `Paid ${shortDay(b.paidOn)}` : 'Paid', tone: 'text-pos' }
  if (b.status === 'waived') return { label: 'Waived', tone: 'text-ink-3' }
  const d = daysTo(b.dueOn, today)
  if (d < 0) return { label: `${-d} ${-d === 1 ? 'day' : 'days'} late`, tone: 'text-neg' }
  if (d === 0) return { label: 'Due today', tone: 'text-warn' }
  if (d <= 7) return { label: `Due in ${d} ${d === 1 ? 'day' : 'days'}`, tone: 'text-warn' }
  return { label: `Due ${shortDay(b.dueOn)}`, tone: 'text-ink-3' }
}

export function openBills(w: Work | undefined): WorkBill[] {
  return (w?.bills ?? []).filter((b) => b.status === 'open').sort((a, b) => a.dueOn.localeCompare(b.dueOn))
}

/** What's still to be paid, and how much of it is late. */
export function toCollect(w: Work | undefined): { total: number; late: number; count: number } {
  const today = w?.today ?? ''
  let total = 0
  let late = 0
  const open = openBills(w)
  for (const b of open) {
    total += billTotal(b)
    if (b.dueOn < today) late += billTotal(b)
  }
  return { total, late, count: open.length }
}

/** Paid in the year to date, from bills marked paid. */
export function collectedThisYear(w: Work | undefined): number {
  const year = (w?.today ?? '').slice(0, 4)
  return (w?.bills ?? []).filter((b) => b.status === 'paid' && b.paidOn?.startsWith(year)).reduce((s, b) => s + billTotal(b), 0)
}

/** Renewals and bills that need you soon, most urgent first. */
export type Attention = { kind: 'item'; item: WorkItem; days: number } | { kind: 'bill'; bill: WorkBill; days: number }

export function needsAttention(w: Work | undefined, within = 30): Attention[] {
  if (!w) return []
  const out: Attention[] = []
  for (const it of w.items) {
    if (it.archived || !it.expiresOn) continue
    const days = daysTo(it.expiresOn, w.today)
    if (days <= (it.autoRenew ? 7 : within) && days >= -60) out.push({ kind: 'item', item: it, days })
  }
  for (const b of openBills(w)) {
    const days = daysTo(b.dueOn, w.today)
    if (days <= Math.min(within, 14)) out.push({ kind: 'bill', bill: b, days })
  }
  return out.sort((a, b) => a.days - b.days)
}

/** Yearly cost and charge for one client, from what renews and their AMCs. */
export function clientYear(w: Work, clientId: number): { cost: number; charge: number } {
  let cost = 0
  let charge = 0
  for (const it of w.items) {
    if (it.archived || it.clientId !== clientId) continue
    const perYear = 12 / it.everyMonths
    if (it.billing !== 'client') cost += it.cost * perYear
    if (it.billing === 'bill') charge += it.charge * perYear
  }
  for (const p of w.plans) {
    if (p.active && p.clientId === clientId) charge += p.amount * (12 / p.everyMonths)
  }
  return { cost: Math.round(cost), charge: Math.round(charge) }
}

// ---- Asking to be paid ----

/** The message for a payment request: what it's for, the amount and how to pay. */
export function requestText(b: WorkBill, client: WorkClient | undefined, prefs: Prefs, today: string): string {
  const first = client?.name.split(' ')[0] ?? 'there'
  const late = b.dueOn < today
  const lines = [
    `Hi ${first}, ${late ? 'a reminder about' : 'this is for'} ${b.title}: ${money(billTotal(b))}${b.tax ? ` (incl. GST ${money(b.tax)})` : ''}, ${late ? `which was due on ${shortDay(b.dueOn)}` : `due by ${shortDay(b.dueOn)}`}.`,
  ]
  if (prefs.upiId) lines.push(`You can pay on UPI: ${prefs.upiId}`)
  lines.push('Thank you!')
  if (prefs.businessName) lines.push(`— ${prefs.businessName}`)
  return lines.join('\n')
}

/** Opens WhatsApp to the client with the message, or the share sheet. */
export async function sendRequest(text: string, phone: string): Promise<boolean> {
  const digits = phone.replace(/\D/g, '')
  if (digits.length >= 10) {
    const intl = digits.length === 10 ? '91' + digits : digits
    window.open(`https://wa.me/${intl}?text=${encodeURIComponent(text)}`, '_blank', 'noopener')
    return true
  }
  if (navigator.share) {
    try {
      await navigator.share({ text })
      return true
    } catch {
      return false
    }
  }
  try {
    await navigator.clipboard.writeText(text)
    toast.success('Copied. Paste it in any chat.')
    return true
  } catch {
    return false
  }
}
