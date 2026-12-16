import { Minus, Plus, Trash2 } from 'lucide-react'
import { useState } from 'react'
import { toast } from 'sonner'
import { errorMessage } from '../lib/api'
import { localNow, money } from '../lib/format'
import { purities, useDeleteInvest, useInvest, usePayZakat, useSaveGoal, useSaveMetal, useSavePlan, useSaveRate, type InvestBucket, type InvestGoal, type InvestMetal, type Metal } from '../lib/invest'
import { haptic } from '../lib/look'
import { useData } from '../lib/queries'
import { closeInvestSheet, investSheet, openInvestSheet, type InvestSheet } from '../lib/store'
import { MoneyInput } from './Forms'
import { Sheet } from './Sheet'
import { Button, Field, Glyph, Segmented, TextInput, Toggle, cn } from './ui'

/** Hosts every Invest sheet; open one with openInvestSheet. */
export function InvestSheets() {
  const { sheet, key } = investSheet.use((s) => s)
  const [shown, setShown] = useState<InvestSheet | null>(sheet)
  if (sheet && sheet !== shown) setShown(sheet)
  const s = sheet ?? shown
  const titles: Record<InvestSheet['kind'], string> = {
    menu: 'Add',
    metal: s?.kind === 'metal' && s.editing ? `Edit ${s.editing.name}` : 'Gold or silver',
    goal: s?.kind === 'goal' && s.editing ? 'Edit goal' : 'New goal',
    rate: s?.kind === 'rate' ? `Today’s ${s.metal} rate` : '',
    plan: 'Your plan',
    'zakat-settings': 'Zakat settings',
    'pay-zakat': 'Record zakat given',
  }
  return (
    <Sheet open={!!sheet} onOpenChange={(o) => !o && closeInvestSheet()} title={s ? titles[s.kind] : ''}>
      {s?.kind === 'menu' && <AddMenu />}
      {s?.kind === 'metal' && <MetalForm key={key} metal={s.editing} kind={s.metal} />}
      {s?.kind === 'goal' && <GoalForm key={key} goal={s.editing} />}
      {s?.kind === 'rate' && <RateForm key={key} metal={s.metal} />}
      {s?.kind === 'plan' && <PlanForm key={key} />}
      {s?.kind === 'zakat-settings' && <ZakatSettingsForm key={key} />}
      {s?.kind === 'pay-zakat' && <PayZakatForm key={key} amount={s.amount} />}
    </Sheet>
  )
}

function AddMenu() {
  const item = (icon: string, color: string, label: string, hint: string, sheet: InvestSheet) => (
    <button key={label} onClick={() => { haptic(6); openInvestSheet(sheet) }} className="press flex items-center gap-3 rounded-2xl bg-surface-2 p-3 text-left">
      <Glyph icon={icon} color={color} size={42} />
      <span className="min-w-0">
        <span className="block text-[15px] font-semibold">{label}</span>
        <span className="block text-[12px] text-ink-3">{hint}</span>
      </span>
    </button>
  )
  return (
    <div className="grid gap-2">
      {item('🪙', '#EAB308', 'Gold', 'Jewellery, coins or bars you own', { kind: 'metal', metal: 'gold' })}
      {item('🥈', '#94A3B8', 'Silver', 'Silver you own', { kind: 'metal', metal: 'silver' })}
      {item('🎯', '#7C5CFF', 'Goal', 'Hajj, a bike, a home: Kosh works out each month', { kind: 'goal' })}
      {item('📈', '#22C55E', 'Today’s gold rate', 'To value your gold and work out zakat', { kind: 'rate', metal: 'gold' })}
      {item('📉', '#64748B', 'Today’s silver rate', 'Nisab is usually counted in silver', { kind: 'rate', metal: 'silver' })}
    </div>
  )
}

function Select<T extends string | number>({ value, onChange, options }: { value: T; onChange: (v: T) => void; options: { value: T; label: string }[] }) {
  return (
    <select
      value={value}
      onChange={(e) => onChange((typeof value === 'number' ? Number(e.target.value) : e.target.value) as T)}
      className="h-12 w-full rounded-2xl bg-surface-2 px-4 text-[15px] font-medium outline-none"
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

function DeleteButton({ label, onConfirm, pending }: { label: string; onConfirm: () => void; pending?: boolean }) {
  const [sure, setSure] = useState(false)
  return (
    <Button
      variant="ghost"
      className={cn('w-full', sure ? 'text-neg' : 'text-ink-3')}
      loading={pending}
      icon={<Trash2 className="size-4" />}
      onClick={() => {
        if (!sure) {
          setSure(true)
          haptic(10)
          setTimeout(() => setSure(false), 3000)
          return
        }
        onConfirm()
      }}
    >
      {sure ? 'Tap again to delete' : label}
    </Button>
  )
}

// ---- Gold and silver ----

function MetalForm({ metal: editing, kind }: { metal?: InvestMetal; kind?: Metal }) {
  const [metal, setMetal] = useState<Metal>(editing?.metal ?? kind ?? 'gold')
  const [name, setName] = useState(editing?.name ?? '')
  const [gramsText, setGrams] = useState(editing ? String(editing.weightMg / 1000) : '')
  const [fineness, setFineness] = useState(editing?.fineness ?? (metal === 'gold' ? 916 : 999))
  const [boughtOn, setBoughtOn] = useState(editing?.boughtOn ?? '')
  const [cost, setCost] = useState(editing?.cost ?? 0)
  const [note, setNote] = useState(editing?.note ?? '')
  const [sold, setSold] = useState(!!editing?.soldOn)
  const save = useSaveMetal()
  const del = useDeleteInvest('metals')
  const grams = Number(gramsText.replace(',', '.'))

  const submit = () => {
    if (!(grams > 0)) return toast.error('Enter its weight in grams')
    const body: Record<string, unknown> = { metal, name: name.trim() || (metal === 'gold' ? 'Gold' : 'Silver'), grams, fineness, boughtOn, cost, note }
    if (editing) body.soldOn = sold ? editing.soldOn ?? new Date().toISOString().slice(0, 10) : ''
    save.mutate(
      { id: editing?.id, body },
      {
        onSuccess: () => {
          haptic(12)
          toast.success(editing ? 'Saved' : `${body.name} added`)
          closeInvestSheet()
        },
        onError: (e) => toast.error(errorMessage(e)),
      },
    )
  }

  return (
    <div className="space-y-4">
      {!editing && (
        <Segmented
          id="metal"
          value={metal}
          onChange={(m) => {
            setMetal(m)
            setFineness(m === 'gold' ? 916 : 999)
          }}
          options={[
            { value: 'gold', label: '🪙 Gold' },
            { value: 'silver', label: '🥈 Silver' },
          ]}
        />
      )}
      <Field label="What it is">
        <TextInput value={name} onChange={(e) => setName(e.target.value)} placeholder={metal === 'gold' ? 'Necklace, ring, 10 g coin…' : 'Anklets, coins, bar…'} maxLength={60} />
      </Field>
      <div className="grid grid-cols-2 gap-3">
        <Field label="Weight">
          <div className="relative">
            <TextInput inputMode="decimal" value={gramsText} onChange={(e) => setGrams(e.target.value)} placeholder="0" className="pr-10" />
            <span className="pointer-events-none absolute right-4 top-1/2 -translate-y-1/2 text-[15px] text-ink-3">g</span>
          </div>
        </Field>
        <Field label="Purity">
          <Select value={fineness} onChange={setFineness} options={purities[metal]} />
        </Field>
      </div>
      <div className="grid grid-cols-2 gap-3">
        <Field label="Bought on">
          <DateInput value={boughtOn} onChange={setBoughtOn} />
        </Field>
        <Field label="Paid, with making">
          <MoneyInput value={cost} onChange={setCost} />
        </Field>
      </div>
      <Field label="Note">
        <TextInput value={note} onChange={(e) => setNote(e.target.value)} placeholder="Jeweller, bill number…" maxLength={280} />
      </Field>
      {editing && (
        <div className="flex items-center justify-between gap-3 rounded-2xl bg-surface-2 px-4 py-3">
          <div>
            <p className="text-[15px] font-medium">Sold or given away</p>
            <p className="text-[12px] text-ink-3">It stops counting for zakat.</p>
          </div>
          <Toggle checked={sold} onChange={setSold} label="Sold" />
        </div>
      )}
      <Button size="lg" className="w-full" loading={save.isPending} onClick={submit}>
        {editing ? 'Save' : 'Add'}
      </Button>
      {editing && (
        <DeleteButton
          label="Delete"
          pending={del.isPending}
          onConfirm={() => del.mutate(editing.id, { onSuccess: () => { toast.success('Deleted'); closeInvestSheet() } })}
        />
      )}
    </div>
  )
}

function RateForm({ metal }: { metal: Metal }) {
  const current = useInvest().data?.rates[metal]
  const [perGram, setPerGram] = useState(current?.perGram ?? 0)
  const [source, setSource] = useState(current?.source ?? '')
  const save = useSaveRate()
  return (
    <div className="space-y-4">
      <p className="text-[14px] leading-relaxed text-ink-2">
        The price of <b>1 gram of 24K (999) {metal}</b> today, not 22K and not per 10 grams. Kosh works out the rest from each piece’s purity. Or ask your AI agent to look it up.
      </p>
      <Field label="1 gram of 999" hint={current ? `Last saved ${money(current.perGram)} on ${current.onDate}` : undefined}>
        <MoneyInput value={perGram} onChange={setPerGram} />
      </Field>
      <Field label="From">
        <TextInput value={source} onChange={(e) => setSource(e.target.value)} placeholder="IBJA, your jeweller, a bank…" maxLength={200} />
      </Field>
      <Button
        size="lg"
        className="w-full"
        loading={save.isPending}
        onClick={() =>
          save.mutate(
            { metal, perGram, source },
            {
              onSuccess: () => {
                haptic(12)
                toast.success('Rate saved')
                closeInvestSheet()
              },
              onError: (e) => toast.error(errorMessage(e)),
            },
          )
        }
      >
        Save rate
      </Button>
    </div>
  )
}

// ---- Goals ----

function GoalForm({ goal }: { goal?: InvestGoal }) {
  const [name, setName] = useState(goal?.name ?? '')
  const [target, setTarget] = useState(goal?.target ?? 0)
  const [targetOn, setTargetOn] = useState(goal?.targetOn ?? '')
  const [saved, setSaved] = useState(goal?.saved ?? 0)
  const save = useSaveGoal()
  const del = useDeleteInvest('goals')
  const submit = (extra: Record<string, unknown> = {}) =>
    save.mutate(
      { id: goal?.id, body: { name, target, targetOn, saved, ...extra } },
      {
        onSuccess: () => {
          haptic(12)
          toast.success(goal ? 'Saved' : 'Goal added')
          closeInvestSheet()
        },
        onError: (e) => toast.error(errorMessage(e)),
      },
    )
  return (
    <div className="space-y-4">
      <Field label="Name">
        <TextInput value={name} onChange={(e) => setName(e.target.value)} placeholder="Hajj, bike, wedding…" maxLength={60} />
      </Field>
      <div className="grid grid-cols-2 gap-3">
        <Field label="You need">
          <MoneyInput value={target} onChange={setTarget} />
        </Field>
        <Field label="By">
          <DateInput value={targetOn} onChange={setTargetOn} />
        </Field>
      </div>
      <Field label="Saved so far">
        <MoneyInput value={saved} onChange={setSaved} />
      </Field>
      <Button size="lg" className="w-full" loading={save.isPending} onClick={() => submit()}>
        {goal ? 'Save' : 'Add goal'}
      </Button>
      {goal && (
        <>
          <Button variant="secondary" className="w-full" onClick={() => submit({ archived: !goal.archived })}>
            {goal.archived ? 'Bring it back' : 'Done or dropped'}
          </Button>
          <DeleteButton label="Delete" pending={del.isPending} onConfirm={() => del.mutate(goal.id, { onSuccess: () => { toast.success('Deleted'); closeInvestSheet() } })} />
        </>
      )}
    </div>
  )
}

// ---- The plan ----

function PlanForm() {
  const d = useData()
  const inv = useInvest().data
  const [months, setMonths] = useState(inv?.plan.emergencyMonths ?? 6)
  const [account, setAccount] = useState(inv?.plan.emergencyAccountId ?? 0)
  const [buckets, setBuckets] = useState<InvestBucket[]>(inv?.plan.buckets ?? [])
  const save = useSavePlan()
  const sum = buckets.reduce((s, b) => s + (b.percent || 0), 0)
  const setBucket = (i: number, b: Partial<InvestBucket>) => setBuckets((list) => list.map((x, j) => (j === i ? { ...x, ...b } : x)))

  return (
    <div className="space-y-5">
      <div>
        <p className="mb-2 px-1 text-[13px] font-medium text-ink-2">Emergency fund</p>
        <div className="grid grid-cols-[auto_1fr] gap-3">
          <div className="flex h-12 items-center gap-1 rounded-2xl bg-surface-2 px-1.5">
            <button aria-label="Fewer months" onClick={() => setMonths((m) => Math.max(0, m - 1))} className="press grid size-9 place-items-center rounded-xl bg-surface">
              <Minus className="size-4" />
            </button>
            <span className="w-16 text-center text-[15px] font-semibold tnum">{months} mo</span>
            <button aria-label="More months" onClick={() => setMonths((m) => Math.min(24, m + 1))} className="press grid size-9 place-items-center rounded-xl bg-surface">
              <Plus className="size-4" />
            </button>
          </div>
          <Select value={account} onChange={setAccount} options={[{ value: 0, label: 'Kept in…' }, ...d.activeAccounts.map((a) => ({ value: a.id, label: `${a.icon} ${a.name}` }))]} />
        </div>
        <p className="mt-1.5 px-1 text-[12px] text-ink-3">
          {inv?.average ? `${months} months of your spending is ${money(inv.average.spent * months)}.` : 'Months of spending to keep aside.'} Kosh fills it first, then splits the rest.
        </p>
      </div>

      <div>
        <div className="mb-2 flex items-baseline justify-between px-1">
          <p className="text-[13px] font-medium text-ink-2">Then split what’s left</p>
          <p className={cn('text-[13px] font-semibold tnum', sum === 100 ? 'text-pos' : 'text-neg')}>{sum}%</p>
        </div>
        <div className="space-y-2">
          {buckets.map((b, i) => (
            <div key={i} className="grid grid-cols-[1fr_88px_auto] gap-2">
              <TextInput value={b.name} onChange={(e) => setBucket(i, { name: e.target.value })} maxLength={30} />
              <div className="relative">
                <TextInput inputMode="numeric" value={b.percent ? String(b.percent) : ''} onChange={(e) => setBucket(i, { percent: Number(e.target.value.replace(/\D/g, '')) || 0 })} placeholder="0" className="pr-8 text-right" />
                <span className="pointer-events-none absolute right-3.5 top-1/2 -translate-y-1/2 text-[15px] text-ink-3">%</span>
              </div>
              <button aria-label={`Remove ${b.name}`} onClick={() => setBuckets((list) => list.filter((_, j) => j !== i))} className="press grid size-12 place-items-center rounded-2xl bg-surface-2 text-ink-3">
                <Minus className="size-4" />
              </button>
            </div>
          ))}
        </div>
        {buckets.length < 8 && (
          <button onClick={() => setBuckets((list) => [...list, { key: '', name: '', percent: 0 }])} className="press mt-2 flex items-center gap-1.5 px-1 text-[14px] font-semibold text-accent">
            <Plus className="size-4" strokeWidth={2.6} /> Add a part
          </button>
        )}
      </div>

      <Button
        size="lg"
        className="w-full"
        loading={save.isPending}
        onClick={() =>
          save.mutate(
            { emergencyMonths: months, emergencyAccountId: account || null, buckets: buckets.map((b) => ({ ...b, key: b.key || '' })) },
            {
              onSuccess: () => {
                haptic(12)
                toast.success('Plan saved')
                closeInvestSheet()
              },
              onError: (e) => toast.error(errorMessage(e)),
            },
          )
        }
      >
        Save plan
      </Button>
    </div>
  )
}

// ---- Zakat ----

function ZakatSettingsForm() {
  const inv = useInvest().data
  const [zakatOn, setZakatOn] = useState(inv?.plan.zakatOn ?? '')
  const [nisab, setNisab] = useState(inv?.plan.nisab ?? 'silver')
  const [stocks, setStocks] = useState(inv?.plan.stockZakat ?? 'market')
  const save = useSavePlan()
  return (
    <div className="space-y-5">
      <Field label="Your zakat day" hint="The day your zakat year completes. Kosh reminds you a month and a week before, then moves it on a lunar year (354 days) when you record it.">
        <DateInput value={zakatOn} onChange={setZakatOn} />
      </Field>
      <div>
        <p className="mb-2 px-1 text-[13px] font-medium text-ink-2">Nisab by</p>
        <Segmented
          id="nisab"
          value={nisab}
          onChange={setNisab}
          options={[
            { value: 'silver', label: 'Silver · 612.36 g' },
            { value: 'gold', label: 'Gold · 87.48 g' },
          ]}
        />
        <p className="mt-1.5 px-1 text-[12px] text-ink-3">Silver is lower, so more people pay; many scholars in India advise it as the cautious choice.</p>
      </div>
      <div>
        <p className="mb-2 px-1 text-[13px] font-medium text-ink-2">Shares and funds count at</p>
        <Segmented
          id="stock-zakat"
          value={stocks}
          onChange={setStocks}
          options={[
            { value: 'market', label: 'Full value' },
            { value: 'zakatable', label: 'Zakatable share' },
          ]}
        />
        <p className="mt-1.5 px-1 text-[12px] text-ink-3">Full value is simpler and more cautious. Used once your holdings are in Kosh.</p>
      </div>
      <Button
        size="lg"
        className="w-full"
        loading={save.isPending}
        onClick={() =>
          save.mutate(
            { zakatOn: zakatOn || null, nisab, stockZakat: stocks },
            {
              onSuccess: () => {
                haptic(12)
                toast.success('Saved')
                closeInvestSheet()
              },
              onError: (e) => toast.error(errorMessage(e)),
            },
          )
        }
      >
        Save
      </Button>
    </div>
  )
}

function PayZakatForm({ amount: suggested }: { amount: number }) {
  const d = useData()
  const [amount, setAmount] = useState(suggested)
  const [account, setAccount] = useState(d.activeAccounts[0]?.id ?? 0)
  const [at, setAt] = useState(localNow())
  const [note, setNote] = useState('')
  const pay = usePayZakat()
  return (
    <div className="space-y-4">
      <Field label="Given">
        <MoneyInput value={amount} onChange={setAmount} />
      </Field>
      <Field label="From">
        <Select value={account} onChange={setAccount} options={d.activeAccounts.map((a) => ({ value: a.id, label: `${a.icon} ${a.name}` }))} />
      </Field>
      <Field label="When">
        <TextInput type="datetime-local" value={at} onChange={(e) => setAt(e.target.value)} className="appearance-none text-left" />
      </Field>
      <Field label="Note">
        <TextInput value={note} onChange={(e) => setNote(e.target.value)} placeholder="To whom, or how" maxLength={280} />
      </Field>
      <p className="px-1 text-[12px] text-ink-3">Saved in Money as an expense under Zakat, with what Kosh worked it out from.</p>
      <Button
        size="lg"
        className="w-full"
        loading={pay.isPending}
        onClick={() =>
          pay.mutate(
            { amount, accountId: account, occurredAt: at, note },
            {
              onSuccess: () => {
                haptic(15)
                toast.success('Zakat recorded. May Allah accept it.')
                closeInvestSheet()
              },
              onError: (e) => toast.error(errorMessage(e)),
            },
          )
        }
      >
        Record
      </Button>
    </div>
  )
}
