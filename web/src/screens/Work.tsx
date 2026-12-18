import { Briefcase, ChevronRight, ExternalLink, FileText, Globe, Lock, LockOpen, MessageCircle, Pencil, Plus, RefreshCw, Settings as SettingsIcon, TriangleAlert, Undo2 } from 'lucide-react'
import { AnimatePresence } from 'motion/react'
import { useMemo, useState, type ReactNode } from 'react'
import { toast } from 'sonner'
import { InvoiceViewer } from '../components/InvoiceViewer'
import { BigAmount } from '../components/Money'
import { Sheet } from '../components/Sheet'
import { Avatar, Button, Card, EmptyState, Glyph, IconButton, ListRow, ScreenHeader, SectionTitle, Segmented, Skeleton, cn } from '../components/ui'
import type { ItemKind, Work, WorkBill, WorkClient, WorkItem } from '../lib/api'
import { money } from '../lib/format'
import { haptic } from '../lib/look'
import { useData, useWork, useWorkAction } from '../lib/queries'
import { navigate } from '../lib/router'
import { openWorkSheet } from '../lib/store'
import { shortDay } from '../lib/vehicles'
import {
  billState,
  billTotal,
  billingKinds,
  clientYear,
  collectedThisYear,
  daysTo,
  domainStage,
  everyLabel,
  isLocked,
  itemDue,
  itemKinds,
  itemUrgency,
  needsAttention,
  openBills,
  projectStatuses,
  requestText,
  sendRequest,
  toCollect,
  urgencyTone,
  type Attention,
} from '../lib/work'
import { SpaceSwitch } from './Garage'

// ---- Shared rows ----

function clientOf(w: Work, id: number | null | undefined): WorkClient | undefined {
  return id ? w.clients.find((c) => c.id === id) : undefined
}

function ItemGlyph({ kind, size = 40 }: { kind: ItemKind; size?: number }) {
  return <Glyph icon={itemKinds[kind].icon} color={itemKinds[kind].color} size={size} />
}

function ItemRow({ it, w, showClient = true }: { it: WorkItem; w: Work; showClient?: boolean }) {
  const u = itemUrgency(it, w.today)
  const client = clientOf(w, it.clientId)
  const sub = [showClient && client?.name, it.provider, it.kind !== 'domain' && itemKinds[it.kind].short].filter(Boolean).join(' · ')
  return (
    <ListRow
      onClick={() => navigate(`/work/items/${it.id}`)}
      left={<ItemGlyph kind={it.kind} />}
      title={it.name}
      subtitle={sub || itemKinds[it.kind].label}
      right={<span className={cn('shrink-0 text-right text-[13px] font-semibold', urgencyTone[u.state])}>{itemDue(it, w.today).replace(/^(Expires|Renews) /, '')}</span>}
      className={it.archived ? 'opacity-60' : undefined}
    />
  )
}

function BillRow({ b, w, showClient = true }: { b: WorkBill; w: Work; showClient?: boolean }) {
  const [open, setOpen] = useState(false)
  const [invoice, setInvoice] = useState(false)
  const client = clientOf(w, b.clientId)
  const st = billState(b, w.today)
  return (
    <>
      <ListRow
        onClick={() => { haptic(5); setOpen(true) }}
        left={showClient && client ? <Avatar name={client.name} color={client.color} /> : <BillGlyph b={b} w={w} />}
        title={b.title}
        subtitle={
          <>
            {showClient && client ? `${client.name} · ` : ''}
            <span className={st.tone}>{st.label}</span>
            {b.status === 'open' && b.requestedOn ? ` · asked ${shortDay(b.requestedOn)}` : ''}
          </>
        }
        right={<span className={cn('shrink-0 text-[15px] font-semibold tnum', b.status !== 'open' && 'text-ink-3')}>{money(billTotal(b))}</span>}
      />
      <Sheet open={open} onOpenChange={setOpen} title={b.title} description={`${client?.name ?? ''} · ${money(billTotal(b))}${b.tax ? ` incl. ${money(b.tax)} GST` : ''}`}>
        {open && <BillActions b={b} w={w} onDone={() => setOpen(false)} onInvoice={() => { setOpen(false); setInvoice(true) }} />}
      </Sheet>
      <AnimatePresence>{invoice && <InvoiceViewer bill={b} client={client} onClose={() => setInvoice(false)} />}</AnimatePresence>
    </>
  )
}

/** What a bill is for: the AMC, the thing it renews, or one-off work. */
function BillGlyph({ b, w }: { b: WorkBill; w: Work }) {
  if (b.source === 'plan') return <Glyph icon="🔁" color="#22C55E" />
  const it = b.source === 'item' ? w.items.find((i) => i.id === b.sourceId) : undefined
  return it ? <ItemGlyph kind={it.kind} /> : <Glyph icon="🧾" color="#EC4899" />
}

function BillActions({ b, w, onDone, onInvoice }: { b: WorkBill; w: Work; onDone: () => void; onInvoice: () => void }) {
  const d = useData()
  const requested = useWorkAction<WorkBill>('bills', 'requested')
  const unpay = useWorkAction<WorkBill>('bills', 'unpay')
  const client = clientOf(w, b.clientId)
  const st = billState(b, w.today)
  const request = async () => {
    haptic(8)
    const sent = await sendRequest(requestText(b, client, d.user.prefs, w.today), client?.phone ?? '')
    if (sent) requested.mutate({ id: b.id })
    onDone()
  }
  const row = (icon: ReactNode, label: string, hint: string, onClick: () => void, tone = 'bg-surface-2') => (
    <button onClick={onClick} className={cn('press flex w-full items-center gap-3 rounded-2xl p-3 text-left', tone)}>
      <span className="grid size-10 place-items-center rounded-xl bg-surface text-ink-2">{icon}</span>
      <span className="min-w-0">
        <span className="block text-[15px] font-semibold">{label}</span>
        <span className="block text-[12px] text-ink-3">{hint}</span>
      </span>
    </button>
  )
  return (
    <div className="space-y-2">
      <p className={cn('pb-1 text-[14px] font-semibold', st.tone)}>
        {st.label}
        {b.source === 'item' ? ' · renewal' : b.source === 'plan' ? ' · AMC' : ''}
      </p>
      {b.status === 'open' && (
        <>
          {row(<MessageCircle className="size-5 text-pos" />, 'Ask for payment', client?.phone ? `WhatsApp ${client.name}${d.user.prefs.upiId ? ' with your UPI ID' : ''}` : 'Share the message', request)}
          {row(<span className="text-[18px]">✅</span>, 'Mark paid', 'Add it to Money as income', () => { onDone(); openWorkSheet({ kind: 'pay', bill: b }) })}
        </>
      )}
      {b.status !== 'waived' &&
        row(
          <FileText className="size-5 text-accent" />,
          'Invoice',
          `${b.invoiceNo ? `${b.invoiceNo} · ` : ''}${b.status === 'paid' ? 'Marked paid, to print or send' : 'PDF to send or print, with a UPI QR'}`,
          onInvoice,
        )}
      {b.status === 'paid' &&
        row(<Undo2 className="size-5" />, 'Not paid after all', b.transactionId ? 'Also removes the income from Money' : 'Opens it again', () =>
          unpay.mutate({ id: b.id }, { onSuccess: () => { toast.success('Open again'); onDone() } }),
        )}
      {row(<Pencil className="size-5" />, 'Edit', 'Amount, due date, waive or delete', () => { onDone(); openWorkSheet({ kind: 'bill', editing: b }) })}
      {!d.user.prefs.upiId && b.status === 'open' && (
        <button onClick={() => { onDone(); navigate('/settings') }} className="w-full pt-2 text-center text-[13px] font-semibold text-accent">
          Add your UPI ID in Settings so requests include it
        </button>
      )}
    </div>
  )
}

function Rows({ children }: { children: ReactNode[] }) {
  const list = children.filter(Boolean)
  if (!list.length) return null
  return (
    <div className="overflow-hidden rounded-[22px] bg-surface shadow-card">
      {list.map((c, i) => (
        <div key={i}>
          {i > 0 && <div className="ml-[68px] h-px bg-line" />}
          {c}
        </div>
      ))}
    </div>
  )
}

function AddRow({ label, onClick }: { label: string; onClick: () => void }) {
  return (
    <button onClick={onClick} className="press flex w-full items-center justify-center gap-1.5 rounded-[20px] py-3 text-[14px] font-semibold text-accent">
      <Plus className="size-4" strokeWidth={2.6} /> {label}
    </button>
  )
}

function Stat({ label, value, sub, tone }: { label: string; value: string; sub?: string; tone?: string }) {
  return (
    <div className="rounded-2xl bg-surface px-3 py-3 shadow-card">
      <p className="text-[12px] font-medium text-ink-3">{label}</p>
      <p className={cn('mt-0.5 truncate text-[17px] font-semibold tracking-tight tnum', tone)}>{value}</p>
      {sub && <p className="truncate text-[11px] text-ink-3">{sub}</p>}
    </div>
  )
}

function Loading() {
  return <Skeleton className="mt-16 h-64 w-full rounded-[22px]" />
}

// ---- Work: the first screen ----

export function WorkHome() {
  const q = useWork()
  const w = q.data
  const due = toCollect(w)
  const attention = needsAttention(w)
  const empty = w && w.clients.length === 0 && w.items.length === 0

  return (
    <div>
      <header className="flex items-center justify-between pt-1">
        <span className="size-10" />
        <SpaceSwitch space="work" />
        <IconButton label="Settings" onClick={() => navigate('/settings')} className="md:invisible">
          <SettingsIcon className="size-[21px]" />
        </IconButton>
      </header>

      <section className="flex flex-col items-center pb-7 pt-3 text-center">
        <p className="rounded-full bg-surface px-3 py-1 text-[13px] font-medium text-ink-2">To collect</p>
        <div className="mt-3 font-rounded text-[54px] font-medium leading-none tracking-[-0.02em]">{w ? <BigAmount value={due.total} /> : <Skeleton className="mx-auto h-12 w-40" />}</div>
        {w && (
          <p className="mt-3 text-[14px] font-medium text-ink-3">
            {due.late > 0 ? <span className="text-neg">{money(due.late)} late</span> : due.count ? `${due.count} ${due.count === 1 ? 'bill' : 'bills'} open` : 'Nothing owed'}
            {' · '}
            {money(collectedThisYear(w))} collected this year
          </p>
        )}
      </section>

      {!w && q.isLoading && <Skeleton className="h-40 w-full rounded-[22px]" />}
      {empty && (
        <Card>
          <EmptyState
            icon={<Briefcase className="size-7" />}
            title="Your client work, in one place"
            body="Add a domain and Kosh looks up when it expires. Add clients and AMCs, and Kosh reminds you to collect before you have to pay for renewals."
            action={<Button onClick={() => openWorkSheet({ kind: 'item', preset: { kind: 'domain' } })}>Add a domain</Button>}
          />
        </Card>
      )}

      {w && attention.length > 0 && (
        <>
          <SectionTitle title="Needs you" />
          <Rows>
            {attention.slice(0, 6).map((a) => (a.kind === 'item' ? <ItemRow key={`i${a.item.id}`} it={a.item} w={w} /> : <BillRow key={`b${a.bill.id}`} b={a.bill} w={w} />))}
          </Rows>
          {attention.length > 6 && <p className="px-4 pt-2 text-[13px] text-ink-3">And {attention.length - 6} more in Renewals and Bills</p>}
        </>
      )}

      {w && !empty && attention.length === 0 && (
        <Card className="flex items-center gap-3 px-4 py-4">
          <Glyph icon="✅" color="#22C55E" />
          <div>
            <p className="text-[15px] font-semibold">All clear for the next 30 days</p>
            <p className="text-[13px] text-ink-3">{nextUp(w)}</p>
          </div>
        </Card>
      )}

      {w && !empty && <UpcomingYear w={w} />}
    </div>
  )
}

function nextUp(w: Work): string {
  const next = w.items.filter((i) => !i.archived && i.expiresOn && i.expiresOn >= w.today).sort((a, b) => a.expiresOn!.localeCompare(b.expiresOn!))[0]
  return next ? `Next: ${next.name}, ${shortDay(next.expiresOn!)}` : 'Kosh will tell you before anything renews.'
}

/** The next twelve months: what renews and what you'll bill, month by month. */
function UpcomingYear({ w }: { w: Work }) {
  const months = useMemo(() => {
    const out: { key: string; label: string; renew: number; bill: number; count: number }[] = []
    const start = new Date(w.today + 'T00:00:00')
    for (let i = 0; i < 12; i++) {
      const d = new Date(start.getFullYear(), start.getMonth() + i, 1)
      out.push({ key: `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}`, label: d.toLocaleString('en-IN', { month: 'short' }), renew: 0, bill: 0, count: 0 })
    }
    const at = (date: string) => out.find((m) => date.startsWith(m.key))
    for (const it of w.items) {
      if (it.archived || !it.expiresOn) continue
      let date = it.expiresOn
      for (let n = 0; n < 12 && date < out[11].key + '-32'; n++) {
        const m = date >= w.today ? at(date) : undefined
        if (m) {
          m.count++
          if (it.billing !== 'client') m.renew += it.cost
          if (it.billing === 'bill') m.bill += it.charge
        }
        const [y, mo, dd] = date.split('-').map(Number)
        date = new Date(Date.UTC(y, mo - 1 + it.everyMonths, dd)).toISOString().slice(0, 10)
      }
    }
    for (const p of w.plans) {
      if (!p.active) continue
      let date = p.nextOn
      for (let n = 0; n < 24 && date < out[11].key + '-32'; n++) {
        const m = at(date)
        if (m) m.bill += p.amount
        const [y, mo, dd] = date.split('-').map(Number)
        date = new Date(Date.UTC(y, mo - 1 + p.everyMonths, dd)).toISOString().slice(0, 10)
      }
    }
    return out
  }, [w])
  const max = Math.max(1, ...months.map((m) => Math.max(m.renew, m.bill)))
  const totalBill = months.reduce((s, m) => s + m.bill, 0)
  const totalRenew = months.reduce((s, m) => s + m.renew, 0)
  if (!totalBill && !totalRenew) return null
  return (
    <>
      <SectionTitle title="Next 12 months" />
      <Card className="px-4 py-4">
        <div className="flex h-24 items-end gap-1.5">
          {months.map((m) => (
            <div key={m.key} className="flex flex-1 flex-col items-center gap-1">
              <div className="flex h-20 w-full items-end justify-center gap-[2px]">
                <div className="w-1/2 rounded-t-[3px] bg-accent" style={{ height: `${(m.bill / max) * 100}%`, minHeight: m.bill ? 2 : 0 }} title={`Bill ${money(m.bill)}`} />
                <div className="w-1/2 rounded-t-[3px] bg-ink-3/40" style={{ height: `${(m.renew / max) * 100}%`, minHeight: m.renew ? 2 : 0 }} title={`Renewals ${money(m.renew)}`} />
              </div>
              <span className="text-[10px] font-medium text-ink-3">{m.label}</span>
            </div>
          ))}
        </div>
        <div className="mt-3 flex justify-between text-[13px]">
          <span className="flex items-center gap-1.5"><span className="size-2 rounded-full bg-accent" /> To bill <b className="tnum">{money(totalBill, { compact: true })}</b></span>
          <span className="flex items-center gap-1.5"><span className="size-2 rounded-full bg-ink-3/40" /> Renewals cost <b className="tnum">{money(totalRenew, { compact: true })}</b></span>
        </div>
      </Card>
    </>
  )
}

/** On other spaces' first screens: one row when a renewal or bill is close. */
export function WorkDueRow() {
  const d = useData()
  const on = !!d.user.prefs.modules?.includes('work')
  const w = useWork(on).data
  const items = on ? needsAttention(w, 7) : []
  if (!items.length) return null
  const first = items[0]
  const late = items.some((a) => a.days < 0)
  return (
    <button onClick={() => navigate('/work')} className="press mb-5 flex w-full items-center gap-3 rounded-2xl bg-surface px-4 py-3 text-left">
      <span className={cn('grid size-9 shrink-0 place-items-center rounded-xl', late ? 'bg-neg/12 text-neg' : 'bg-warn/12 text-warn')}>
        <TriangleAlert className="size-[18px]" />
      </span>
      <span className="min-w-0 flex-1">
        <span className="block truncate text-[15px] font-semibold tracking-tight">{attentionTitle(first, w!)}</span>
        <span className="block text-[12px] text-ink-3">{items.length > 1 ? `And ${items.length - 1} more in Work` : 'Work'}</span>
      </span>
      <ChevronRight className="size-4 text-ink-3" />
    </button>
  )
}

function attentionTitle(a: Attention, w: Work): string {
  if (a.kind === 'item') return `${a.item.name}: ${itemDue(a.item, w.today).toLowerCase()}`
  const c = clientOf(w, a.bill.clientId)
  return `${money(billTotal(a.bill))} from ${c?.name ?? 'a client'}: ${billState(a.bill, w.today).label.toLowerCase()}`
}

// ---- Clients ----

export function Clients() {
  const w = useWork().data
  const [showArchived, setShowArchived] = useState(false)
  if (!w) return <Loading />
  const active = w.clients.filter((c) => !c.archived)
  const archived = w.clients.filter((c) => c.archived)
  const owed = (id: number) => openBills(w).filter((b) => b.clientId === id).reduce((s, b) => s + billTotal(b), 0)
  const row = (c: WorkClient) => {
    const items = w.items.filter((i) => i.clientId === c.id && !i.archived).length
    const due = owed(c.id)
    return (
      <ListRow
        key={c.id}
        onClick={() => navigate(`/work/clients/${c.id}`)}
        left={<Avatar name={c.name} color={c.color} />}
        title={c.name}
        subtitle={[c.company, items ? `${items} ${items === 1 ? 'renewal' : 'renewals'}` : ''].filter(Boolean).join(' · ') || 'No renewals yet'}
        right={due ? <span className="text-[15px] font-semibold tnum">{money(due)}</span> : undefined}
        chevron={!due}
        className={c.archived ? 'opacity-60' : undefined}
      />
    )
  }
  return (
    <div>
      <ScreenHeader title="Clients" subtitle={active.length ? `${active.length} ${active.length === 1 ? 'client' : 'clients'}` : undefined} />
      {active.length === 0 ? (
        <Card>
          <EmptyState icon={<Briefcase className="size-7" />} title="No clients yet" body="Add who you build for, then their domains, hosting and AMCs." action={<Button onClick={() => openWorkSheet({ kind: 'client' })}>Add a client</Button>} />
        </Card>
      ) : (
        <>
          <Rows>{active.map(row)}</Rows>
          <AddRow label="Add a client" onClick={() => openWorkSheet({ kind: 'client' })} />
        </>
      )}
      <ProjectsList w={w} />
      {archived.length > 0 && (
        <>
          <SectionTitle title={`Archived · ${archived.length}`} action={<button onClick={() => setShowArchived(!showArchived)} className="text-[13px] font-semibold text-accent">{showArchived ? 'Hide' : 'Show'}</button>} />
          {showArchived && <Rows>{archived.map(row)}</Rows>}
        </>
      )}
    </div>
  )
}

function ProjectsList({ w, clientId }: { w: Work; clientId?: number }) {
  const list = w.projects.filter((p) => (clientId ? p.clientId === clientId : true))
  const own = clientId ? [] : list.filter((p) => !p.clientId)
  const shown = clientId ? list : own
  if (!shown.length) return null
  return (
    <>
      <SectionTitle title={clientId ? 'Projects' : 'My own projects'} />
      <Rows>
        {shown.map((p) => (
          <ListRow
            key={p.id}
            onClick={() => navigate(`/work/projects/${p.id}`)}
            left={<Glyph icon="🧱" color="#F97316" />}
            title={p.name}
            subtitle={p.url.replace(/^https?:\/\//, '') || projectStatuses[p.status].label}
            right={<span className={cn('rounded-full px-2 py-0.5 text-[11px] font-semibold', projectStatuses[p.status].tone)}>{projectStatuses[p.status].label}</span>}
          />
        ))}
      </Rows>
    </>
  )
}

export function ClientDetail({ id }: { id: number }) {
  const w = useWork().data
  if (!w) return <Loading />
  const c = w.clients.find((x) => x.id === id)
  if (!c) {
    return (
      <div>
        <ScreenHeader title="Not found" back="/work/clients" />
        <EmptyState icon={<Briefcase className="size-7" />} title="This client isn't in Kosh" />
      </div>
    )
  }
  const items = w.items.filter((i) => i.clientId === id)
  const plans = w.plans.filter((p) => p.clientId === id)
  const bills = w.bills.filter((b) => b.clientId === id)
  const open = bills.filter((b) => b.status === 'open')
  const done = bills.filter((b) => b.status !== 'open').slice(0, 5)
  const year = clientYear(w, id)
  const logins = w.logins.filter((l) => l.clientId === id || items.some((i) => i.loginId === l.id))
  const owed = open.reduce((s, b) => s + billTotal(b), 0)

  return (
    <div>
      <ScreenHeader
        title={c.name}
        subtitle={c.company || undefined}
        back="/work/clients"
        actions={
          <IconButton label="Edit client" onClick={() => openWorkSheet({ kind: 'client', editing: c })} className="bg-surface">
            <Pencil className="size-[18px]" />
          </IconButton>
        }
      />
      <div className="grid grid-cols-3 gap-2">
        <Stat label="Owes you" value={money(owed)} tone={open.some((b) => b.dueOn < w.today) ? 'text-neg' : undefined} sub={open.length ? `${open.length} open` : 'All paid'} />
        <Stat label="Bills a year" value={money(year.charge, { compact: true })} sub="AMC + renewals" />
        <Stat label="You keep" value={money(year.charge - year.cost, { compact: true })} tone={year.charge - year.cost < 0 ? 'text-neg' : 'text-pos'} sub={`after ${money(year.cost, { compact: true })} costs`} />
      </div>
      {(c.phone || c.note) && (
        <p className="mt-3 px-1 text-[13px] text-ink-3">
          {c.phone && <a href={`tel:${c.phone.replace(/\s/g, '')}`} className="font-semibold text-accent">{c.phone}</a>}
          {c.phone && c.note ? ' · ' : ''}
          {c.note}
        </p>
      )}

      <SectionTitle title="Bills" action={<button onClick={() => openWorkSheet({ kind: 'bill', clientId: id })} className="text-[13px] font-semibold text-accent">New bill</button>} />
      {open.length + done.length > 0 ? (
        <Rows>{[...open, ...done].map((b) => <BillRow key={b.id} b={b} w={w} showClient={false} />)}</Rows>
      ) : (
        <p className="px-4 text-[13px] text-ink-3">No bills yet. AMCs and renewals you charge for make their own.</p>
      )}

      <SectionTitle title="AMCs" />
      <Rows>
        {plans.map((p) => (
          <ListRow
            key={p.id}
            onClick={() => openWorkSheet({ kind: 'plan', editing: p })}
            left={<Glyph icon="🔁" color="#22C55E" />}
            title={p.title}
            subtitle={p.active ? `${everyLabel(p.everyMonths)} · next ${shortDay(p.nextOn)}` : 'Stopped'}
            right={<span className="text-[15px] font-semibold tnum">{money(p.amount)}</span>}
            className={p.active ? undefined : 'opacity-60'}
          />
        ))}
      </Rows>
      <AddRow label="Add an AMC" onClick={() => openWorkSheet({ kind: 'plan', clientId: id })} />

      <SectionTitle title="Renewals" />
      <Rows>{items.map((it) => <ItemRow key={it.id} it={it} w={w} showClient={false} />)}</Rows>
      <AddRow label="Add a domain, hosting…" onClick={() => openWorkSheet({ kind: 'menu', clientId: id })} />

      <ProjectsList w={w} clientId={id} />

      {logins.length > 0 && (
        <>
          <SectionTitle title="Accounts" />
          <Rows>
            {logins.map((l) => (
              <ListRow
                key={l.id}
                onClick={() => openWorkSheet({ kind: 'login', editing: l })}
                left={<Glyph icon="🔑" color="#64748B" />}
                title={`${l.provider}${l.owner === 'client' ? ' (theirs)' : ' (yours)'}`}
                subtitle={[l.username, l.savedIn && `in ${l.savedIn}`, l.twoFactor ? '2-step on' : ''].filter(Boolean).join(' · ')}
              />
            ))}
          </Rows>
        </>
      )}
    </div>
  )
}

// ---- One project ----

export function ProjectDetail({ id }: { id: number }) {
  const w = useWork().data
  if (!w) return <Loading />
  const p = w.projects.find((x) => x.id === id)
  if (!p) {
    return (
      <div>
        <ScreenHeader title="Not found" back="/work/clients" />
        <EmptyState icon={<Briefcase className="size-7" />} title="This project isn't in Kosh" />
      </div>
    )
  }
  const client = clientOf(w, p.clientId)
  const items = w.items.filter((i) => i.projectId === id)
  const plans = w.plans.filter((x) => x.projectId === id)
  return (
    <div>
      <ScreenHeader
        title={p.name}
        subtitle={[client?.name ?? 'Your own', projectStatuses[p.status].label].join(' · ')}
        back={client ? `/work/clients/${client.id}` : '/work/clients'}
        actions={
          <IconButton label="Edit project" onClick={() => openWorkSheet({ kind: 'project', editing: p })} className="bg-surface">
            <Pencil className="size-[18px]" />
          </IconButton>
        }
      />
      {p.url && (
        <a href={p.url} target="_blank" rel="noopener noreferrer" className="press mb-2 flex items-center gap-2 rounded-2xl bg-surface px-4 py-3 text-[15px] font-semibold text-accent shadow-card">
          <Globe className="size-4" /> {p.url.replace(/^https?:\/\//, '')} <ExternalLink className="ml-auto size-4" />
        </a>
      )}
      {p.note && <p className="px-1 text-[13px] text-ink-3">{p.note}</p>}
      <SectionTitle title="What it runs on" />
      <Rows>{items.map((it) => <ItemRow key={it.id} it={it} w={w} showClient={false} />)}</Rows>
      <AddRow label="Add a domain, hosting…" onClick={() => openWorkSheet({ kind: 'item', preset: { kind: items.some((i) => i.kind === 'domain') ? 'hosting' : 'domain', clientId: p.clientId ?? undefined, projectId: id } })} />
      {client && (
        <>
          <SectionTitle title="AMCs" />
          <Rows>
            {plans.map((x) => (
              <ListRow key={x.id} onClick={() => openWorkSheet({ kind: 'plan', editing: x })} left={<Glyph icon="🔁" color="#22C55E" />} title={x.title} subtitle={`${everyLabel(x.everyMonths)} · next ${shortDay(x.nextOn)}`} right={<span className="text-[15px] font-semibold tnum">{money(x.amount)}</span>} />
            ))}
          </Rows>
          <AddRow label="Add an AMC" onClick={() => openWorkSheet({ kind: 'plan', clientId: client.id, projectId: id })} />
        </>
      )}
    </div>
  )
}

// ---- Renewals ----

type KindFilter = 'all' | 'domain' | 'hosting' | 'other'

export function Renewals() {
  const w = useWork().data
  const [filter, setFilter] = useState<KindFilter>('all')
  const [showArchived, setShowArchived] = useState(false)
  if (!w) return <Loading />
  const match = (it: WorkItem) => filter === 'all' || it.kind === filter || (filter === 'other' && it.kind !== 'domain' && it.kind !== 'hosting')
  const list = w.items.filter((i) => !i.archived && match(i))
  const groups: { title: string; items: WorkItem[] }[] = [
    { title: 'Expired', items: list.filter((i) => i.expiresOn && i.expiresOn < w.today) },
    { title: 'Next 30 days', items: list.filter((i) => i.expiresOn && i.expiresOn >= w.today && daysTo(i.expiresOn, w.today) <= 30) },
    { title: 'Later', items: list.filter((i) => i.expiresOn && daysTo(i.expiresOn, w.today) > 30) },
    { title: 'No date yet', items: list.filter((i) => !i.expiresOn) },
  ]
  const archived = w.items.filter((i) => i.archived)
  const yearCost = list.reduce((s, i) => s + (i.billing === 'client' ? 0 : (i.cost * 12) / i.everyMonths), 0)
  return (
    <div>
      <ScreenHeader title="Renewals" subtitle={list.length ? `${money(Math.round(yearCost))} a year to keep them going` : undefined} />
      {w.items.length > 0 && (
        <Segmented
          id="renewal-kind"
          value={filter}
          onChange={setFilter}
          size="sm"
          className="mb-2"
          options={[
            { value: 'all', label: 'All' },
            { value: 'domain', label: 'Domains' },
            { value: 'hosting', label: 'Hosting' },
            { value: 'other', label: 'Other' },
          ]}
        />
      )}
      {list.length === 0 && w.items.length === 0 && (
        <Card>
          <EmptyState icon={<Globe className="size-7" />} title="Nothing renewing yet" body="Add your domains and hosting. Kosh tells you before each one expires." action={<Button onClick={() => openWorkSheet({ kind: 'item', preset: { kind: 'domain' } })}>Add a domain</Button>} />
        </Card>
      )}
      {groups
        .filter((g) => g.items.length)
        .map((g) => (
          <div key={g.title}>
            <SectionTitle title={`${g.title} · ${g.items.length}`} />
            <Rows>{g.items.map((it) => <ItemRow key={it.id} it={it} w={w} />)}</Rows>
          </div>
        ))}
      {w.items.length > 0 && <AddRow label="Add something that renews" onClick={() => openWorkSheet({ kind: 'item', preset: { kind: filter === 'all' || filter === 'other' ? 'domain' : filter } })} />}
      {archived.length > 0 && (
        <>
          <SectionTitle title={`Archived · ${archived.length}`} action={<button onClick={() => setShowArchived(!showArchived)} className="text-[13px] font-semibold text-accent">{showArchived ? 'Hide' : 'Show'}</button>} />
          {showArchived && <Rows>{archived.map((it) => <ItemRow key={it.id} it={it} w={w} />)}</Rows>}
        </>
      )}
    </div>
  )
}

// ---- One renewable thing ----

export function ItemDetail({ id }: { id: number }) {
  const w = useWork().data
  const check = useWorkAction<WorkItem>('items', 'check')
  if (!w) return <Loading />
  const it = w.items.find((x) => x.id === id)
  if (!it) {
    return (
      <div>
        <ScreenHeader title="Not found" back="/work/renewals" />
        <EmptyState icon={<Globe className="size-7" />} title="This isn't in Kosh" />
      </div>
    )
  }
  const client = clientOf(w, it.clientId)
  const project = w.projects.find((p) => p.id === it.projectId)
  const login = w.logins.find((l) => l.id === it.loginId)
  const u = itemUrgency(it, w.today)
  const stage = domainStage(it, w.today)
  const history = w.renewals.filter((r) => r.itemId === id)
  const bills = w.bills.filter((b) => b.source === 'item' && b.sourceId === id)

  const detail = (label: string, value: ReactNode, onClick?: () => void) => (
    <ListRow key={label} title={<span className="text-[13px] font-medium text-ink-3">{label}</span>} subtitle={<span className="whitespace-normal text-[15px] text-ink">{value}</span>} onClick={onClick} chevron={!!onClick} />
  )

  return (
    <div>
      <ScreenHeader
        title={it.name}
        subtitle={[itemKinds[it.kind].label, client?.name].filter(Boolean).join(' · ')}
        back={client ? `/work/clients/${client.id}` : '/work/renewals'}
        actions={
          <IconButton label="Edit" onClick={() => openWorkSheet({ kind: 'item', editing: it })} className="bg-surface">
            <Pencil className="size-[18px]" />
          </IconButton>
        }
      />

      <Card className="flex items-center gap-3 px-4 py-4">
        <ItemGlyph kind={it.kind} size={48} />
        <div className="min-w-0 flex-1">
          <p className={cn('text-[19px] font-semibold tracking-tight', urgencyTone[u.state] === 'text-ink-3' ? '' : urgencyTone[u.state])}>{itemDue(it, w.today)}</p>
          <p className="text-[13px] text-ink-3">
            {it.expiresOn ? (u.days > 60 ? `In ${u.days} days · ` : u.days >= 0 ? `${shortDay(it.expiresOn)} · ` : '') : ''}
            {everyLabel(it.everyMonths).toLowerCase()}
            {it.autoRenew ? ' · auto-renews' : ''}
          </p>
        </div>
      </Card>

      {(stage || it.checkNote) && (
        <div className="mt-2 flex items-start gap-2 rounded-2xl bg-warn/10 px-4 py-3 text-[13px] text-warn">
          <TriangleAlert className="mt-0.5 size-4 shrink-0" />
          <span>{stage ?? it.checkNote}</span>
        </div>
      )}

      <div className={cn('mt-3 grid gap-2', it.kind === 'domain' ? 'grid-cols-2' : 'grid-cols-1')}>
        <Button size="lg" onClick={() => openWorkSheet({ kind: 'renew', item: it })} icon={<RefreshCw className="size-5" />}>
          Renewed
        </Button>
        {it.kind === 'domain' && (
          <Button variant="secondary" size="lg" loading={check.isPending} onClick={() => check.mutate({ id }, { onSuccess: (x) => (x.checkNote ? toast(x.checkNote) : toast.success(`Checked: ${x.expiresOn ? `expires ${shortDay(x.expiresOn)}` : 'no date from the registry'}`)) })}>
            Check now
          </Button>
        )}
      </div>

      <SectionTitle title="Details" />
      <Rows>
        {[
          project && detail('Project', project.name, () => navigate(`/work/projects/${project.id}`)),
          detail('Bought from', it.provider || 'Not noted'),
          login
            ? detail('Account', [`${login.provider} · ${login.username || 'login not noted'}`, login.owner === 'client' ? 'the client’s' : 'yours', login.savedIn && `password in ${login.savedIn}`, login.twoFactor ? '2-step on' : '2-step off'].filter(Boolean).join(' · '), () => openWorkSheet({ kind: 'login', editing: login }))
            : detail('Account', <button onClick={() => openWorkSheet({ kind: 'login', clientId: it.clientId ?? undefined, forItem: it.id })} className="font-semibold text-accent">Note which account it's under</button>),
          detail('Costs you', it.cost ? `${money(it.cost)} ${everyLabel(it.everyMonths).toLowerCase()}` : 'Not noted'),
          detail('Who pays', billingKinds[it.billing].label + (it.billing === 'bill' ? `: ${money(it.charge)}, billed ${it.collectDays} days before` : '')),
          it.kind === 'domain' && it.registrar && detail('Registrar', it.registrar),
          it.kind === 'domain' && it.checkedAt && detail('Transfer lock', isLocked(it) ? <span className="inline-flex items-center gap-1"><Lock className="size-3.5" /> Locked</span> : <span className="inline-flex items-center gap-1 text-warn"><LockOpen className="size-3.5" /> Unlocked: anyone with the code can move it</span>),
          it.kind === 'domain' && it.nameservers.length > 0 && detail('Nameservers', it.nameservers.join(', ')),
          it.registeredOn && detail('Registered', shortDay(it.registeredOn) + ' ' + it.registeredOn.slice(0, 4)),
          it.kind === 'domain' && detail('Last checked', it.checkedAt ? new Date(it.checkedAt).toLocaleString('en-IN', { day: 'numeric', month: 'short', hour: 'numeric', minute: '2-digit' }) : 'Not yet'),
          it.note && detail('Note', it.note),
        ]}
      </Rows>

      {bills.length > 0 && (
        <>
          <SectionTitle title="Bills" />
          <Rows>{bills.map((b) => <BillRow key={b.id} b={b} w={w} />)}</Rows>
        </>
      )}

      {history.length > 0 && (
        <>
          <SectionTitle title="Renewed" />
          <Rows>
            {history.map((r) => (
              <ListRow
                key={r.id}
                left={<Glyph icon={r.source === 'lookup' ? '🔎' : '🔁'} color="#94A3B8" />}
                title={`Till ${shortDay(r.toDate)} ${r.toDate.slice(0, 4)}`}
                subtitle={r.source === 'lookup' ? `Seen at the registry, ${shortDay(r.renewedOn)}` : `${shortDay(r.renewedOn)} ${r.renewedOn.slice(0, 4)}${r.transactionId ? ' · in Money' : ''}`}
                right={r.amount ? <span className="text-[15px] font-semibold tnum">{money(r.amount)}</span> : undefined}
              />
            ))}
          </Rows>
        </>
      )}
    </div>
  )
}

// ---- Bills ----

export function Bills() {
  const w = useWork().data
  const [tab, setTab] = useState<'open' | 'done'>('open')
  if (!w) return <Loading />
  const due = toCollect(w)
  const open = openBills(w)
  const done = w.bills.filter((b) => b.status !== 'open').sort((a, b) => (b.paidOn ?? b.dueOn).localeCompare(a.paidOn ?? a.dueOn))
  const late = open.filter((b) => b.dueOn < w.today)
  const soon = open.filter((b) => b.dueOn >= w.today)
  return (
    <div>
      <ScreenHeader title="Bills" subtitle={due.total ? `${money(due.total)} to collect${due.late ? `, ${money(due.late)} late` : ''}` : 'Nothing owed right now'} />
      <Segmented id="bills-tab" value={tab} onChange={setTab} size="sm" className="mb-2" options={[{ value: 'open', label: `Open${open.length ? ` · ${open.length}` : ''}` }, { value: 'done', label: 'Paid & waived' }]} />
      {tab === 'open' && (
        <>
          {open.length === 0 && (
            <Card>
              <EmptyState
                icon={<span className="text-[28px]">🧾</span>}
                title="No open bills"
                body="AMCs and renewals you charge for are billed here a month before they're due. Add one-off work with New bill."
                action={w.clients.length ? <Button onClick={() => openWorkSheet({ kind: 'bill' })}>New bill</Button> : <Button onClick={() => openWorkSheet({ kind: 'client' })}>Add a client</Button>}
              />
            </Card>
          )}
          {late.length > 0 && (
            <>
              <SectionTitle title="Late" />
              <Rows>{late.map((b) => <BillRow key={b.id} b={b} w={w} />)}</Rows>
            </>
          )}
          {soon.length > 0 && (
            <>
              <SectionTitle title="Coming up" />
              <Rows>{soon.map((b) => <BillRow key={b.id} b={b} w={w} />)}</Rows>
            </>
          )}
          {open.length > 0 && <AddRow label="New bill" onClick={() => openWorkSheet({ kind: 'bill' })} />}
        </>
      )}
      {tab === 'done' && (done.length ? <Rows>{done.slice(0, 100).map((b) => <BillRow key={b.id} b={b} w={w} />)}</Rows> : <p className="px-4 pt-4 text-[14px] text-ink-3">Paid bills show up here.</p>)}
    </div>
  )
}
