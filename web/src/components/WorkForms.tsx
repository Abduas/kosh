import { Archive, ArchiveRestore, ChevronLeft, KeyRound, LoaderCircle, Search, ShieldCheck, Trash2 } from 'lucide-react'
import { useRef, useState, type ReactNode } from 'react'
import { toast } from 'sonner'
import { api, errorMessage, type Billing, type DomainInfo, type ItemKind, type ProjectStatus, type WorkBill, type WorkClient, type WorkItem, type WorkLogin, type WorkPlan, type WorkProject } from '../lib/api'
import { money, ymd } from '../lib/format'
import { haptic } from '../lib/look'
import { useData, useDeleteWork, useSaveWork, useWork, useWorkAction } from '../lib/queries'
import { navigate } from '../lib/router'
import { closeWorkSheet, openWorkSheet, workSheet, type WorkSheet } from '../lib/store'
import { shortDay } from '../lib/vehicles'
import { billingKinds, billTotal, everyLabel, itemKinds, projectStatuses } from '../lib/work'
import { ColorPicker, MoneyInput } from './Forms'
import { Sheet } from './Sheet'
import { Button, Field, Glyph, Segmented, TextArea, TextInput, Toggle, cn } from './ui'

/** Hosts every Work sheet; open one with openWorkSheet. */
export function WorkSheets() {
  const { sheet, key } = workSheet.use((s) => s)
  const [shown, setShown] = useState<WorkSheet | null>(sheet)
  if (sheet && sheet !== shown) setShown(sheet)
  const s = sheet ?? shown
  const titles: Record<WorkSheet['kind'], string> = {
    menu: 'Add',
    client: s?.kind === 'client' && s.editing ? 'Edit client' : 'New client',
    project: s?.kind === 'project' && s.editing ? 'Edit project' : 'New project',
    item: s?.kind === 'item' ? (s.editing ? `Edit ${itemKinds[s.editing.kind].short.toLowerCase()}` : 'Something that renews') : '',
    renew: s?.kind === 'renew' ? `Renew ${s.item.name}` : '',
    login: s?.kind === 'login' && s.editing ? 'Edit account' : 'Which account',
    plan: s?.kind === 'plan' && s.editing ? 'Edit AMC' : 'AMC or retainer',
    bill: s?.kind === 'bill' && s.editing ? 'Edit bill' : 'New bill',
    pay: 'Mark paid',
  }
  return (
    <Sheet open={!!sheet} onOpenChange={(o) => !o && closeWorkSheet()} title={s ? titles[s.kind] : ''}>
      {s?.kind === 'menu' && <AddMenu clientId={s.clientId} />}
      {s?.kind === 'client' && <ClientForm key={key} client={s.editing} />}
      {s?.kind === 'project' && <ProjectForm key={key} project={s.editing} clientId={s.clientId} />}
      {s?.kind === 'item' && <ItemForm key={key} item={s.editing} preset={s.preset} />}
      {s?.kind === 'renew' && <RenewForm key={key} item={s.item} />}
      {s?.kind === 'login' && <LoginForm key={key} login={s.editing} clientId={s.clientId} forItem={s.forItem} />}
      {s?.kind === 'plan' && <PlanForm key={key} plan={s.editing} clientId={s.clientId} projectId={s.projectId} />}
      {s?.kind === 'bill' && <BillForm key={key} bill={s.editing} clientId={s.clientId} />}
      {s?.kind === 'pay' && <PayForm key={key} bill={s.bill} />}
    </Sheet>
  )
}

// ---- The Work + button ----

function AddMenu({ clientId }: { clientId?: number }) {
  const w = useWork().data
  const hasClient = (w?.clients.filter((c) => !c.archived).length ?? 0) > 0
  const item = (icon: string, label: string, hint: string, onClick: () => void, color: string) => (
    <button key={label} onClick={() => { haptic(6); onClick() }} className="press flex items-center gap-3 rounded-2xl bg-surface-2 p-3 text-left">
      <Glyph icon={icon} color={color} size={42} />
      <span className="min-w-0">
        <span className="block text-[15px] font-semibold">{label}</span>
        <span className="block text-[12px] text-ink-3">{hint}</span>
      </span>
    </button>
  )
  return (
    <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
      {item('🌐', 'Domain', 'Type it; Kosh looks up the rest', () => openWorkSheet({ kind: 'item', preset: { kind: 'domain', clientId } }), itemKinds.domain.color)}
      {item('🗄️', 'Hosting, SSL, email…', 'Anything else that renews', () => openWorkSheet({ kind: 'item', preset: { kind: 'hosting', clientId } }), itemKinds.hosting.color)}
      {item('👤', 'Client', 'Who you build for', () => openWorkSheet({ kind: 'client' }), '#7C5CFF')}
      {item('🧱', 'Project', 'A website or app', () => openWorkSheet({ kind: 'project', clientId }), '#F97316')}
      {hasClient && item('🔁', 'AMC or retainer', 'Billed every month or year', () => openWorkSheet({ kind: 'plan', clientId }), '#22C55E')}
      {hasClient && item('🧾', 'One-off bill', 'Extra work, a balance due', () => openWorkSheet({ kind: 'bill', clientId }), '#EC4899')}
      {item('🔑', 'Account', 'Which login a domain or host is under', () => openWorkSheet({ kind: 'login', clientId }), '#64748B')}
    </div>
  )
}

// ---- Small pieces ----

function Select<T extends string | number>({ value, onChange, options, className }: { value: T; onChange: (v: T) => void; options: { value: T; label: string }[]; className?: string }) {
  return (
    <select
      value={value}
      onChange={(e) => {
        const raw = e.target.value
        onChange((typeof value === 'number' ? Number(raw) : raw) as T)
      }}
      className={cn('h-12 w-full rounded-2xl bg-surface-2 px-4 text-[15px] font-medium outline-none', className)}
    >
      {options.map((o) => (
        <option key={String(o.value)} value={o.value}>
          {o.label}
        </option>
      ))}
    </select>
  )
}

function DateInput({ value, onChange }: { value: string; onChange: (v: string) => void }) {
  return <TextInput type="date" value={value} onChange={(e) => onChange(e.target.value)} className="appearance-none text-left" />
}

function NumberInput({ value, onChange, suffix }: { value: string; onChange: (v: string) => void; suffix?: string }) {
  return (
    <div className="relative">
      <TextInput inputMode="numeric" value={value} onChange={(e) => onChange(e.target.value.replace(/[^0-9]/g, '').slice(0, 3))} className="pr-16 font-semibold tnum" />
      {suffix && <span className="pointer-events-none absolute right-4 top-1/2 -translate-y-1/2 text-[14px] font-semibold text-ink-3">{suffix}</span>}
    </div>
  )
}

function ConfirmDelete({ label, onConfirm, busy }: { label: string; onConfirm: () => void; busy?: boolean }) {
  const [sure, setSure] = useState(false)
  return (
    <Button
      variant="danger"
      size="lg"
      loading={busy}
      aria-label={label}
      onClick={() => {
        if (!sure) {
          setSure(true)
          haptic(10)
          setTimeout(() => setSure(false), 3000)
          return
        }
        onConfirm()
      }}
      icon={<Trash2 className="size-5" />}
    >
      {sure ? 'Sure?' : undefined}
    </Button>
  )
}

const everyOptions = [1, 3, 6, 12, 24, 36].map((m) => ({ value: m, label: everyLabel(m) }))

function useClientOptions(none: string) {
  const w = useWork().data
  const clients = w?.clients.filter((c) => !c.archived) ?? []
  return [{ value: 0, label: none }, ...clients.map((c) => ({ value: c.id, label: c.company ? `${c.name} · ${c.company}` : c.name }))]
}

function AccountSelect({ value, onChange, label, hint }: { value: number; onChange: (id: number) => void; label: string; hint: ReactNode }) {
  const d = useData()
  return (
    <Field label={label} hint={hint}>
      <Select value={value} onChange={onChange} options={[{ value: 0, label: 'Not tracked in Money' }, ...d.activeAccounts.map((a) => ({ value: a.id, label: `${a.icon} ${a.name}` }))]} />
    </Field>
  )
}

function lastAccountId(accounts: { id: number }[]): number {
  try {
    const id = Number(localStorage.getItem('kosh:lastAccount'))
    return accounts.find((a) => a.id === id)?.id ?? accounts[0]?.id ?? 0
  } catch {
    return accounts[0]?.id ?? 0
  }
}

function done(msg: string) {
  haptic(15)
  toast.success(msg)
  closeWorkSheet()
}

const clientColors = ['#7C5CFF', '#0EA5E9', '#F97316', '#22C55E', '#EC4899', '#14B8A6', '#EF4444', '#64748B']

// ---- Client ----

function ClientForm({ client }: { client?: WorkClient }) {
  const save = useSaveWork<WorkClient>('clients')
  const del = useDeleteWork('clients')
  const count = useWork().data?.clients.length ?? 0
  const [name, setName] = useState(client?.name ?? '')
  const [company, setCompany] = useState(client?.company ?? '')
  const [phone, setPhone] = useState(client?.phone ?? '')
  const [email, setEmail] = useState(client?.email ?? '')
  const [address, setAddress] = useState(client?.address ?? '')
  const [note, setNote] = useState(client?.note ?? '')
  const [color, setColor] = useState(client?.color ?? clientColors[count % clientColors.length])
  const submit = () =>
    save.mutate(
      { id: client?.id, body: { name, company, phone, email, address, note, color } },
      {
        onSuccess: (c) => {
          done(client ? 'Saved' : `${c.name} added`)
          if (!client) navigate(`/work/clients/${c.id}`)
        },
      },
    )
  return (
    <div className="space-y-5">
      <Field label="Name">
        <TextInput value={name} onChange={(e) => setName(e.target.value)} placeholder="Ahmed" maxLength={60} autoFocus={!client} />
      </Field>
      <Field label="Business">
        <TextInput value={company} onChange={(e) => setCompany(e.target.value)} placeholder="Ahmed Traders" maxLength={80} />
      </Field>
      <Field label="WhatsApp number" hint="Payment requests open WhatsApp to this number.">
        <TextInput value={phone} onChange={(e) => setPhone(e.target.value)} placeholder="98765 43210" inputMode="tel" maxLength={20} />
      </Field>
      <Field label="Email">
        <TextInput value={email} onChange={(e) => setEmail(e.target.value.trim())} placeholder="ahmed@example.com" inputMode="email" autoCapitalize="none" maxLength={120} />
      </Field>
      <Field label="Address" hint="Printed under their name on invoices.">
        <TextArea value={address} onChange={(e) => setAddress(e.target.value)} placeholder={'Broadway\nErnakulam, Kerala 682031'} maxLength={300} />
      </Field>
      <Field label="Note">
        <TextInput value={note} onChange={(e) => setNote(e.target.value)} placeholder="Prefers calls after 6" maxLength={1000} />
      </Field>
      <Field label="Colour">
        <ColorPicker value={color} onChange={setColor} />
      </Field>
      <div className="flex gap-2 pt-1">
        {client && (
          <>
            <ConfirmDelete
              label="Delete client"
              busy={del.isPending}
              onConfirm={() => del.mutate(client.id, { onSuccess: () => { done('Deleted, with their AMCs and bills. Money keeps its entries.'); navigate('/work/clients', { replace: true }) } })}
            />
            <Button
              variant="secondary"
              size="lg"
              aria-label={client.archived ? 'Unarchive' : 'Archive'}
              icon={client.archived ? <ArchiveRestore className="size-5" /> : <Archive className="size-5" />}
              onClick={() => save.mutate({ id: client.id, body: { archived: !client.archived } }, { onSuccess: () => done(client.archived ? 'Back with your clients' : 'Archived') })}
            />
          </>
        )}
        <Button size="lg" className="flex-1" loading={save.isPending} onClick={submit}>
          {client ? 'Save' : 'Add client'}
        </Button>
      </div>
    </div>
  )
}

// ---- Project ----

function ProjectForm({ project, clientId }: { project?: WorkProject; clientId?: number }) {
  const save = useSaveWork<WorkProject>('projects')
  const del = useDeleteWork('projects')
  const clientOptions = useClientOptions('My own project')
  const [name, setName] = useState(project?.name ?? '')
  const [client, setClient] = useState(project?.clientId ?? clientId ?? 0)
  const [url, setUrl] = useState(project?.url ?? '')
  const [status, setStatus] = useState<ProjectStatus>(project?.status ?? 'live')
  const [startedOn, setStartedOn] = useState(project?.startedOn ?? '')
  const [note, setNote] = useState(project?.note ?? '')
  const submit = () =>
    save.mutate(
      { id: project?.id, body: { name, clientId: client || null, url, status, startedOn, note } },
      { onSuccess: (p) => { done(project ? 'Saved' : `${p.name} added`); if (!project) navigate(`/work/projects/${p.id}`) } },
    )
  return (
    <div className="space-y-5">
      <Field label="Name">
        <TextInput value={name} onChange={(e) => setName(e.target.value)} placeholder="Ahmed Traders website" maxLength={80} autoFocus={!project} />
      </Field>
      <Field label="Client">
        <Select value={client} onChange={setClient} options={clientOptions} />
      </Field>
      <Field label="Link">
        <TextInput value={url} onChange={(e) => setUrl(e.target.value.trim())} placeholder="ahmedtraders.in" inputMode="url" autoCapitalize="none" spellCheck={false} maxLength={300} />
      </Field>
      <Field label="Where it is">
        <Select value={status} onChange={setStatus} options={(Object.keys(projectStatuses) as ProjectStatus[]).map((s) => ({ value: s, label: projectStatuses[s].label }))} />
      </Field>
      <Field label="Started">
        <DateInput value={startedOn} onChange={setStartedOn} />
      </Field>
      <Field label="Note">
        <TextInput value={note} onChange={(e) => setNote(e.target.value)} placeholder="Built with Next.js, hosted on Hostinger" maxLength={1000} />
      </Field>
      <div className="flex gap-2 pt-1">
        {project && <ConfirmDelete label="Delete project" busy={del.isPending} onConfirm={() => del.mutate(project.id, { onSuccess: () => { done('Deleted'); navigate('/work', { replace: true }) } })} />}
        <Button size="lg" className="flex-1" loading={save.isPending} onClick={submit}>
          {project ? 'Save' : 'Add project'}
        </Button>
      </div>
    </div>
  )
}

// ---- Something that renews ----

function ItemForm({ item, preset }: { item?: WorkItem; preset?: { kind?: ItemKind; clientId?: number; projectId?: number } }) {
  const w = useWork().data
  const save = useSaveWork<WorkItem>('items')
  const del = useDeleteWork('items')
  const clientOptions = useClientOptions('Mine (no client)')
  const [kind, setKind] = useState<ItemKind>(item?.kind ?? preset?.kind ?? 'domain')
  const [name, setName] = useState(item?.name ?? '')
  const [client, setClient] = useState(item?.clientId ?? preset?.clientId ?? 0)
  const [project, setProject] = useState(item?.projectId ?? preset?.projectId ?? 0)
  const [provider, setProvider] = useState(item?.provider ?? '')
  const [login, setLogin] = useState(item?.loginId ?? 0)
  const [expiresOn, setExpiresOn] = useState(item?.expiresOn ?? '')
  const [autoRenew, setAutoRenew] = useState(item?.autoRenew ?? false)
  const [every, setEvery] = useState(item?.everyMonths ?? 12)
  const [cost, setCost] = useState(item?.cost ?? 0)
  const [billing, setBilling] = useState<Billing>(item?.billing ?? (preset?.clientId ? 'bill' : 'mine'))
  const [charge, setCharge] = useState(item?.charge ?? 0)
  const [collect, setCollect] = useState(String(item?.collectDays ?? 30))
  const [note, setNote] = useState(item?.note ?? '')
  const [found, setFound] = useState<DomainInfo | null>(null)
  const [looking, setLooking] = useState(false)
  const [lookErr, setLookErr] = useState('')
  // Adding an account happens inside this sheet, so nothing typed above is lost.
  const [addingLogin, setAddingLogin] = useState(false)
  const loginField = useRef<HTMLDivElement>(null)

  const projects = (w?.projects ?? []).filter((p) => !client || p.clientId === client || p.id === project)
  const logins = w?.logins ?? []

  const lookUp = async () => {
    if (kind !== 'domain' || !name.trim() || looking) return
    setLooking(true)
    setLookErr('')
    try {
      const info = await api<DomainInfo>('POST', '/api/work/lookup', { domain: name })
      setFound(info)
      setName(info.domain)
      if (info.expiresOn) setExpiresOn(info.expiresOn)
      if (info.registrar && !provider) setProvider(info.registrar)
      haptic(8)
    } catch (e) {
      setFound(null)
      setLookErr(errorMessage(e))
    } finally {
      setLooking(false)
    }
  }

  const startAddingLogin = () => {
    loginField.current?.closest('[data-sheet-body]')?.scrollTo({ top: 0 })
    setAddingLogin(true)
  }
  const stopAddingLogin = (added?: WorkLogin) => {
    if (added) setLogin(added.id)
    setAddingLogin(false)
    requestAnimationFrame(() => loginField.current?.scrollIntoView({ block: 'center' }))
  }

  const submit = () => {
    const body: Record<string, unknown> = {
      kind, name, clientId: client || null, projectId: project || null, provider, loginId: login || null, expiresOn, autoRenew,
      everyMonths: every, cost, billing, charge: billing === 'bill' ? charge : 0, collectDays: Number(collect) || 0, note,
    }
    // A new domain whose date wasn't found yet: let the server look it up.
    if (!item && kind === 'domain' && !expiresOn) body.lookup = true
    save.mutate({ id: item?.id, body }, { onSuccess: (it) => done(item ? 'Saved' : `${it.name} added${!it.expiresOn ? '. Add its expiry date when you know it.' : ''}`) })
  }

  return (
    <>
    {addingLogin && (
      <div className="space-y-4">
        <button type="button" onClick={() => stopAddingLogin()} className="press -mt-1 inline-flex items-center gap-1 text-[14px] font-semibold text-accent">
          <ChevronLeft className="size-4" /> Back to {name.trim() || itemKinds[kind].short.toLowerCase()}
        </button>
        <LoginForm clientId={client || undefined} onSaved={stopAddingLogin} />
      </div>
    )}
    <div hidden={addingLogin} className="space-y-5">
      {!item && (
        <div className="grid grid-cols-4 gap-2">
          {(Object.keys(itemKinds) as ItemKind[]).map((k) => (
            <button
              key={k}
              type="button"
              onClick={() => { setKind(k); setFound(null); setLookErr('') }}
              className={cn('press flex flex-col items-center gap-1 rounded-2xl px-1 py-2.5 text-[11px] font-semibold', kind === k ? 'bg-ink text-bg' : 'bg-surface-2 text-ink-2')}
            >
              <span className="text-[22px]">{itemKinds[k].icon}</span>
              {itemKinds[k].short}
            </button>
          ))}
        </div>
      )}

      {kind === 'domain' ? (
        <Field
          label="Domain"
          hint={
            lookErr ? <span className="text-warn">{lookErr}</span> : found ? (
              <span className="text-pos">
                Found at {found.registrar || 'the registry'}
                {found.expiresOn ? `, expires ${shortDay(found.expiresOn)}` : ''}
              </span>
            ) : 'Paste a link or type it. Kosh asks the registry for its expiry and registrar.'
          }
        >
          <div className="relative">
            <TextInput
              value={name}
              onChange={(e) => { setName(e.target.value); setFound(null) }}
              onBlur={() => !item && !found && name.includes('.') && lookUp()}
              placeholder="client.com"
              inputMode="url"
              autoCapitalize="none"
              spellCheck={false}
              className="pr-14 font-semibold"
              autoFocus={!item}
            />
            <button type="button" aria-label="Look it up" onClick={lookUp} className="press absolute right-1.5 top-1/2 grid h-9 w-11 -translate-y-1/2 place-items-center rounded-xl bg-surface-3 text-ink-2">
              {looking ? <LoaderCircle className="size-[18px] animate-spin" /> : <Search className="size-[18px]" />}
            </button>
          </div>
        </Field>
      ) : (
        <Field label="Name">
          <TextInput value={name} onChange={(e) => setName(e.target.value)} placeholder={kind === 'hosting' ? 'Hostinger Business · ahmedtraders.in' : kind === 'email' ? 'Google Workspace · 3 users' : 'What it is'} maxLength={80} autoFocus={!item} />
        </Field>
      )}

      <div className="grid grid-cols-2 gap-3">
        <Field label="Client">
          <Select value={client} onChange={(v) => { setClient(v); if (v && billing === 'mine') setBilling('bill'); if (!v) setBilling('mine') }} options={clientOptions} />
        </Field>
        <Field label="Project">
          <Select value={project} onChange={setProject} options={[{ value: 0, label: 'None' }, ...projects.map((p) => ({ value: p.id, label: p.name }))]} />
        </Field>
      </div>

      <div className="grid grid-cols-2 gap-3">
        <Field label={autoRenew ? 'Renews on' : 'Expires on'}>
          <DateInput value={expiresOn} onChange={setExpiresOn} />
        </Field>
        <Field label="Renews">
          <Select value={every} onChange={setEvery} options={everyOptions} />
        </Field>
      </div>
      <div className="flex items-center justify-between gap-3 rounded-2xl bg-surface-2 px-4 py-3">
        <div>
          <p className="text-[15px] font-medium">Auto-renews</p>
          <p className="text-[12px] text-ink-3">Kosh still warns you a week before, in case the card fails.</p>
        </div>
        <Toggle checked={autoRenew} onChange={setAutoRenew} label="Auto-renews" />
      </div>

      <Field label="Bought from">
        <TextInput value={provider} onChange={(e) => setProvider(e.target.value)} placeholder={kind === 'domain' ? 'GoDaddy, Hostinger, Namecheap…' : 'Hostinger, AWS, Google…'} maxLength={80} />
      </Field>
      <div ref={loginField}>
        <Field
          label="Under which account"
          hint={
            <button type="button" onClick={startAddingLogin} className="font-semibold text-accent">
              + Add an account
            </button>
          }
        >
          <Select value={login} onChange={setLogin} options={[{ value: 0, label: 'Not noted' }, ...logins.map((l) => ({ value: l.id, label: `${l.provider} · ${l.username || 'no login noted'}${l.owner === 'client' ? ' (client’s)' : ''}` }))]} />
        </Field>
      </div>

      <Field label="Costs you each renewal">
        <MoneyInput value={cost} onChange={setCost} />
      </Field>
      <Field label="Who pays" hint={billingKinds[billing].hint}>
        <Select value={billing} onChange={setBilling} options={(Object.keys(billingKinds) as Billing[]).map((b) => ({ value: b, label: billingKinds[b].label }))} />
      </Field>
      {billing === 'bill' && (
        <div className="grid grid-cols-2 gap-3">
          <Field label="You charge" hint={cost && charge ? `${money(charge - cost)} margin` : undefined}>
            <MoneyInput value={charge} onChange={setCharge} />
          </Field>
          <Field label="Bill them">
            <NumberInput value={collect} onChange={setCollect} suffix="days before" />
          </Field>
        </div>
      )}
      <Field label="Note">
        <TextInput value={note} onChange={(e) => setNote(e.target.value)} placeholder="DNS on Cloudflare" maxLength={1000} />
      </Field>

      <div className="flex gap-2 pt-1">
        {item && (
          <>
            <ConfirmDelete label="Delete" busy={del.isPending} onConfirm={() => del.mutate(item.id, { onSuccess: () => { done('Deleted'); navigate('/work/renewals', { replace: true }) } })} />
            <Button
              variant="secondary"
              size="lg"
              aria-label={item.archived ? 'Unarchive' : 'Archive (no longer yours to renew)'}
              icon={item.archived ? <ArchiveRestore className="size-5" /> : <Archive className="size-5" />}
              onClick={() => save.mutate({ id: item.id, body: { archived: !item.archived } }, { onSuccess: () => done(item.archived ? 'Tracking it again' : 'Archived: no more reminders') })}
            />
          </>
        )}
        <Button size="lg" className="flex-1" loading={save.isPending} onClick={submit}>
          {item ? 'Save' : 'Add'}
        </Button>
      </div>
    </div>
    </>
  )
}

// ---- Renewing ----

function addMonths(date: string, months: number): string {
  const [y, m, d] = date.split('-').map(Number)
  const first = new Date(Date.UTC(y, m - 1 + months, 1))
  const last = new Date(Date.UTC(first.getUTCFullYear(), first.getUTCMonth() + 1, 0)).getUTCDate()
  return new Date(Date.UTC(first.getUTCFullYear(), first.getUTCMonth(), Math.min(d, last))).toISOString().slice(0, 10)
}

function RenewForm({ item }: { item: WorkItem }) {
  const d = useData()
  const renew = useWorkAction<WorkItem>('items', 'renew')
  const today = ymd(new Date())
  const [expiresOn, setExpiresOn] = useState(addMonths(item.expiresOn ?? today, item.everyMonths))
  const [amount, setAmount] = useState(item.cost)
  const [account, setAccount] = useState(item.cost ? lastAccountId(d.activeAccounts) : 0)
  const [date, setDate] = useState(today)
  const submit = () =>
    renew.mutate(
      { id: item.id, body: { expiresOn, amount, date, ...(account && amount ? { accountId: account } : {}) } },
      { onSuccess: () => done(`Renewed till ${shortDay(expiresOn)}`) },
    )
  return (
    <div className="space-y-5">
      <Field label="Now expires on">
        <DateInput value={expiresOn} onChange={setExpiresOn} />
      </Field>
      <Field label="It cost">
        <MoneyInput value={amount} onChange={setAmount} />
      </Field>
      <AccountSelect label="Paid from" value={account} onChange={setAccount} hint={account && amount ? 'Also saved as an expense in Money, under Domains & hosting.' : 'Not added to Money.'} />
      <Field label="Paid on">
        <DateInput value={date} onChange={setDate} />
      </Field>
      <Button size="lg" className="w-full" loading={renew.isPending} onClick={submit}>
        Renewed
      </Button>
    </div>
  )
}

// ---- Which account ----

/**
 * forItem: a renewal the new account is for; it's linked once saved.
 * onSaved: used when the form sits inside another one, which takes the
 * new account back instead of the sheet closing.
 */
function LoginForm({ login, clientId, forItem, onSaved }: { login?: WorkLogin; clientId?: number; forItem?: number; onSaved?: (l: WorkLogin) => void }) {
  const save = useSaveWork<WorkLogin>('logins')
  const link = useSaveWork<WorkItem>('items')
  const del = useDeleteWork('logins')
  const clientOptions = useClientOptions('None')
  const [provider, setProvider] = useState(login?.provider ?? '')
  const [username, setUsername] = useState(login?.username ?? '')
  const [owner, setOwner] = useState<'me' | 'client'>(login?.owner ?? 'me')
  const [client, setClient] = useState(login?.clientId ?? clientId ?? 0)
  const [savedIn, setSavedIn] = useState(login?.savedIn ?? '')
  const [twoFactor, setTwoFactor] = useState(login?.twoFactor ?? false)
  const [note, setNote] = useState(login?.note ?? '')
  const submit = () =>
    save.mutate(
      { id: login?.id, body: { provider, username, owner, clientId: client || null, savedIn, twoFactor, note } },
      {
        onSuccess: (l) => {
          if (onSaved) {
            haptic(15)
            toast.success('Account added')
            onSaved(l)
          } else if (forItem && !login) {
            link.mutate({ id: forItem, body: { loginId: l.id } }, { onSuccess: () => done('Account added') })
          } else {
            done(login ? 'Saved' : 'Account added')
          }
        },
      },
    )
  return (
    <div className="space-y-5">
      <p className="flex items-start gap-2 rounded-2xl bg-surface-2 px-4 py-3 text-[13px] text-ink-2">
        <ShieldCheck className="mt-0.5 size-4 shrink-0 text-pos" />
        Kosh never keeps passwords here. Note where the password lives, like your password manager.
      </p>
      <Field label="Provider">
        <TextInput value={provider} onChange={(e) => setProvider(e.target.value)} placeholder="GoDaddy, Hostinger, Cloudflare…" maxLength={60} autoFocus={!login} />
      </Field>
      <Field label="Login email or username">
        <TextInput value={username} onChange={(e) => setUsername(e.target.value.trim())} placeholder="you@gmail.com" autoCapitalize="none" spellCheck={false} maxLength={120} />
      </Field>
      <Field label="Whose account">
        <Segmented id="login-owner" value={owner} onChange={setOwner} options={[{ value: 'me', label: 'Mine' }, { value: 'client', label: 'The client’s' }]} />
      </Field>
      <Field label="Client">
        <Select value={client} onChange={setClient} options={clientOptions} />
      </Field>
      <Field label="Password kept in">
        <TextInput value={savedIn} onChange={(e) => setSavedIn(e.target.value)} placeholder="Bitwarden · Hostinger – Ahmed" maxLength={120} />
      </Field>
      <div className="flex items-center justify-between gap-3 rounded-2xl bg-surface-2 px-4 py-3">
        <div className="flex items-center gap-2">
          <KeyRound className="size-4 text-ink-3" />
          <p className="text-[15px] font-medium">Two-step login is on</p>
        </div>
        <Toggle checked={twoFactor} onChange={setTwoFactor} label="Two-step login" />
      </div>
      <Field label="Note">
        <TextInput value={note} onChange={(e) => setNote(e.target.value)} placeholder="OTP goes to Ahmed's phone" maxLength={500} />
      </Field>
      <div className="flex gap-2 pt-1">
        {login && <ConfirmDelete label="Delete account" busy={del.isPending} onConfirm={() => del.mutate(login.id, { onSuccess: () => done('Deleted') })} />}
        <Button size="lg" className="flex-1" loading={save.isPending || link.isPending} onClick={submit}>
          {login ? 'Save' : 'Add account'}
        </Button>
      </div>
    </div>
  )
}

// ---- AMC ----

function PlanForm({ plan, clientId, projectId }: { plan?: WorkPlan; clientId?: number; projectId?: number }) {
  const w = useWork().data
  const save = useSaveWork<WorkPlan>('plans')
  const del = useDeleteWork('plans')
  const clientOptions = useClientOptions('Pick a client')
  const [client, setClient] = useState(plan?.clientId ?? clientId ?? 0)
  const [project, setProject] = useState(plan?.projectId ?? projectId ?? 0)
  const [title, setTitle] = useState(plan?.title ?? 'Website AMC')
  const [amount, setAmount] = useState(plan?.amount ?? 0)
  const [every, setEvery] = useState(plan?.everyMonths ?? 12)
  const [nextOn, setNextOn] = useState(plan?.nextOn ?? ymd(new Date()))
  const [active, setActive] = useState(plan?.active ?? true)
  const [note, setNote] = useState(plan?.note ?? '')
  const projects = (w?.projects ?? []).filter((p) => p.clientId === client)
  const submit = () =>
    save.mutate(
      { id: plan?.id, body: { clientId: client, projectId: project || null, title, amount, everyMonths: every, nextOn, active, note } },
      { onSuccess: () => done(plan ? 'Saved' : 'AMC added. Kosh makes each bill a month before it’s due.') },
    )
  return (
    <div className="space-y-5">
      <Field label="Client">
        <Select value={client} onChange={(v) => { setClient(v); setProject(0) }} options={clientOptions.slice(clientId || plan ? 1 : 0)} />
      </Field>
      {projects.length > 0 && (
        <Field label="Project">
          <Select value={project} onChange={setProject} options={[{ value: 0, label: 'All their work' }, ...projects.map((p) => ({ value: p.id, label: p.name }))]} />
        </Field>
      )}
      <Field label="What it is">
        <TextInput value={title} onChange={(e) => setTitle(e.target.value)} placeholder="Website AMC" maxLength={80} />
      </Field>
      <div className="grid grid-cols-2 gap-3">
        <Field label="Amount">
          <MoneyInput value={amount} onChange={setAmount} />
        </Field>
        <Field label="Billed">
          <Select value={every} onChange={setEvery} options={everyOptions} />
        </Field>
      </div>
      <Field label="Next payment due" hint="Earlier dates are billed too, so you see what's still owed.">
        <DateInput value={nextOn} onChange={setNextOn} />
      </Field>
      {plan && (
        <div className="flex items-center justify-between gap-3 rounded-2xl bg-surface-2 px-4 py-3">
          <p className="text-[15px] font-medium">Active</p>
          <Toggle checked={active} onChange={setActive} label="Active" />
        </div>
      )}
      <Field label="Note">
        <TextInput value={note} onChange={(e) => setNote(e.target.value)} placeholder="Includes 2 hours of changes a month" maxLength={1000} />
      </Field>
      <div className="flex gap-2 pt-1">
        {plan && <ConfirmDelete label="Delete AMC" busy={del.isPending} onConfirm={() => del.mutate(plan.id, { onSuccess: () => done('Deleted. Bills it made stay.') })} />}
        <Button size="lg" className="flex-1" loading={save.isPending} onClick={submit} disabled={!client}>
          {plan ? 'Save' : 'Add AMC'}
        </Button>
      </div>
    </div>
  )
}

// ---- Bill ----

function BillForm({ bill, clientId }: { bill?: WorkBill; clientId?: number }) {
  const d = useData()
  const save = useSaveWork<WorkBill>('bills')
  const del = useDeleteWork('bills')
  const clientOptions = useClientOptions('Pick a client')
  const prefs = d.user.prefs
  const gst = !!(prefs.gstOn && prefs.gstin)
  const rate = prefs.gstRate ?? 18
  const [client, setClient] = useState(bill?.clientId ?? clientId ?? 0)
  const [title, setTitle] = useState(bill?.title ?? '')
  const [amount, setAmount] = useState(bill?.amount ?? 0)
  const [tax, setTax] = useState<number | null>(bill ? bill.tax : null)
  const [dueOn, setDueOn] = useState(bill?.dueOn ?? ymd(new Date()))
  const [note, setNote] = useState(bill?.note ?? '')
  const shownTax = tax ?? (gst ? Math.round((amount * rate) / 100) : 0)
  const submit = () =>
    save.mutate(
      { id: bill?.id, body: { clientId: client, title, amount, dueOn, note, ...(tax !== null || bill ? { tax: shownTax } : {}) } },
      { onSuccess: () => done(bill ? 'Saved' : 'Bill added') },
    )
  return (
    <div className="space-y-5">
      <Field label="Client">
        <Select value={client} onChange={setClient} options={clientOptions.slice(clientId || bill ? 1 : 0)} />
      </Field>
      <Field label="For">
        <TextInput value={title} onChange={(e) => setTitle(e.target.value)} placeholder="New product page" maxLength={120} autoFocus={!bill} />
      </Field>
      <Field label="Amount" hint={shownTax ? `+ ${money(shownTax)} GST${bill ? '' : ` at ${rate}%`} = ${money(amount + shownTax)}` : gst ? undefined : 'No GST: turn it on in Settings → Work once you’re registered.'}>
        <MoneyInput value={amount} onChange={setAmount} />
      </Field>
      {bill && bill.tax > 0 && (
        <Field label="GST on this bill">
          <MoneyInput value={bill.tax} onChange={setTax} />
        </Field>
      )}
      <Field label="Due">
        <DateInput value={dueOn} onChange={setDueOn} />
      </Field>
      <Field label="Note">
        <TextInput value={note} onChange={(e) => setNote(e.target.value)} placeholder="50% advance received" maxLength={1000} />
      </Field>
      <div className="flex gap-2 pt-1">
        {bill && (
          <>
            <ConfirmDelete label="Delete bill" busy={del.isPending} onConfirm={() => del.mutate(bill.id, { onSuccess: () => done('Deleted') })} />
            {bill.status !== 'paid' && (
              <Button variant="secondary" size="lg" onClick={() => save.mutate({ id: bill.id, body: { status: bill.status === 'waived' ? 'open' : 'waived' } }, { onSuccess: () => done(bill.status === 'waived' ? 'Open again' : 'Waived') })}>
                {bill.status === 'waived' ? 'Reopen' : 'Waive'}
              </Button>
            )}
          </>
        )}
        <Button size="lg" className="flex-1" loading={save.isPending} onClick={submit} disabled={!client}>
          {bill ? 'Save' : 'Add bill'}
        </Button>
      </div>
    </div>
  )
}

// ---- Paid ----

function PayForm({ bill }: { bill: WorkBill }) {
  const d = useData()
  const pay = useWorkAction<WorkBill>('bills', 'pay')
  const [amount, setAmount] = useState(billTotal(bill))
  const [account, setAccount] = useState(lastAccountId(d.activeAccounts))
  const [date, setDate] = useState(ymd(new Date()))
  const submit = () =>
    pay.mutate(
      { id: bill.id, body: { amount, date, ...(account ? { accountId: account } : {}) } },
      {
        onSuccess: () => {
          try {
            if (account) localStorage.setItem('kosh:lastAccount', String(account))
          } catch {}
          done(account ? `${money(amount)} added to Money` : 'Marked paid')
        },
      },
    )
  return (
    <div className="space-y-5">
      <p className="text-[15px] text-ink-2">{bill.title}</p>
      <Field label="Received" hint={amount !== billTotal(bill) ? `The bill was ${money(billTotal(bill))}` : undefined}>
        <MoneyInput value={amount} onChange={setAmount} />
      </Field>
      <AccountSelect label="Paid into" value={account} onChange={setAccount} hint={account ? 'Saved as income in Money, under Client work.' : 'Only marks the bill paid.'} />
      <Field label="On">
        <DateInput value={date} onChange={setDate} />
      </Field>
      <Button size="lg" className="w-full" loading={pay.isPending} onClick={submit}>
        Mark paid
      </Button>
    </div>
  )
}
