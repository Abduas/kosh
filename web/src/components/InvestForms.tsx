import { ChevronRight, ExternalLink, FileText, FileUp, Minus, Plus, Trash2, X } from 'lucide-react'
import { useRef, useState } from 'react'
import { toast } from 'sonner'
import { errorMessage } from '../lib/api'
import { localNow, money, shortDate, ymd } from '../lib/format'
import {
  assetKinds,
  assetLabel,
  purities,
  units,
  useAddTrade,
  useDeleteInvest,
  useDeleteTrade,
  useImportTradebook,
  useInvest,
  usePayZakat,
  useSaveGoal,
  useSaveMetal,
  useSavePlan,
  useSaveRate,
  useTrades,
  useIndexLists,
  useCancelTask,
  useRequestResearch,
  useResearch,
  useStock,
  useMarkGolden,
  useZakatAs,
  type ZakatAs,
  useAddDividend,
  useDeleteDividend,
  useDividends,
  useHoldings,
  usePurify,
  figureLabels,
  taskKinds,
  type Dividend,
  type DividendSuggestion,
  type ResearchNote,
  type ResearchTask,
  useUnwatch,
  useUploadIndexList,
  useWatch,
  verdicts,
  type AssetKind,
  type ScreenResult,
  type StockView,
  type Verdict,
  type Holding,
  type InvestBucket,
  type InvestGoal,
  type InvestMetal,
  type Metal,
} from '../lib/invest'
import { haptic } from '../lib/look'
import { useData } from '../lib/queries'
import { navigate } from '../lib/router'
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
    trade: s?.kind === 'trade' && s.preset?.side === 'sell' ? `Sold ${s.preset.symbol || s.preset.name || ''}` : 'Shares or a fund',
    holding: s?.kind === 'holding' ? assetLabel(s.holding) : '',
    tradebook: 'Zerodha tradebook',
    watch: 'Watch a stock or fund',
    stock: s?.kind === 'stock' ? s.label : '',
    'shariah-list': 'Nifty500 Shariah list',
    research: 'Research',
    dividends: 'Dividends',
    dividend: 'A dividend',
    purify: 'Record purification given',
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
      {s?.kind === 'trade' && <TradeForm key={key} preset={s.preset} />}
      {s?.kind === 'holding' && <HoldingDetail key={key} holding={s.holding} />}
      {s?.kind === 'tradebook' && <TradebookForm key={key} />}
      {s?.kind === 'watch' && <WatchForm key={key} />}
      {s?.kind === 'stock' && <StockPanel key={key} assetId={s.assetId} />}
      {s?.kind === 'shariah-list' && <ShariahListForm key={key} />}
      {s?.kind === 'research' && <ResearchPanel key={key} />}
      {s?.kind === 'dividends' && <DividendsPanel key={key} />}
      {s?.kind === 'dividend' && <DividendForm key={key} assetId={s.assetId} suggestion={s.suggestion} />}
      {s?.kind === 'purify' && <PurifyForm key={key} amount={s.amount} />}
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
      {item('📊', '#3B82F6', 'Shares or a fund', 'Held outside Zerodha, or from before', { kind: 'trade' })}
      {item('🧾', '#6366F1', 'Zerodha tradebook', 'Your past trades, from Console', { kind: 'tradebook' })}
      {item('👀', '#0EA5E9', 'Watch a stock', 'Something you’re thinking of buying', { kind: 'watch' })}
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
        <p className="mt-1.5 px-1 text-[12px] text-ink-3">
          {stocks === 'market'
            ? 'Full value is simpler and more cautious.'
            : 'For shares held long term: each counts at its company’s cash, receivables, inventories and deposits per share, from the figures your agent sends. Stocks without them, and funds, stay at full value.'}
        </p>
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

// ---- Shares and funds ----

function AssetFields({ symbol, setSymbol, name, setName, kind, setKind }: { symbol: string; setSymbol: (v: string) => void; name: string; setName: (v: string) => void; kind: AssetKind; setKind: (k: AssetKind) => void }) {
  return (
    <>
      <Segmented
        id="asset-kind"
        value={kind}
        onChange={setKind}
        options={(Object.keys(assetKinds) as AssetKind[]).map((k) => ({ value: k, label: assetKinds[k] }))}
      />
      {kind !== 'fund' && (
        <Field label="Symbol" hint="As on NSE, like TCS or NIFTYBEES">
          <TextInput value={symbol} onChange={(e) => setSymbol(e.target.value.toUpperCase().replace(/\s/g, ''))} placeholder="TCS" maxLength={30} autoCapitalize="characters" />
        </Field>
      )}
      <Field label={kind === 'fund' ? 'Fund name' : 'Company name'}>
        <TextInput value={name} onChange={(e) => setName(e.target.value)} placeholder={kind === 'fund' ? 'Tata Ethical Fund, Direct Growth' : 'Optional'} maxLength={120} />
      </Field>
    </>
  )
}

function TradeForm({ preset }: { preset?: { symbol?: string; name?: string; isin?: string; kind?: string; side?: 'buy' | 'sell' } }) {
  const [kind, setKind] = useState<AssetKind>((preset?.kind as AssetKind) ?? 'stock')
  const [symbol, setSymbol] = useState(preset?.symbol ?? '')
  const [name, setName] = useState(preset?.name ?? '')
  const side = preset?.side ?? 'buy'
  const [qtyText, setQty] = useState('')
  const [amount, setAmount] = useState(0)
  const [on, setOn] = useState(ymd(new Date()))
  const [note, setNote] = useState('')
  const add = useAddTrade()
  const qty = Number(qtyText.replace(',', '.'))
  const fixed = !!preset?.symbol || !!preset?.isin

  const submit = () => {
    if (!symbol && !name) return toast.error(kind === 'fund' ? 'Which fund?' : 'Which stock?')
    if (!(qty > 0)) return toast.error('How many units?')
    if (!(amount > 0)) return toast.error(side === 'sell' ? 'What did you get for it?' : 'What did it cost?')
    add.mutate(
      { symbol: kind === 'fund' ? '' : symbol, name, isin: preset?.isin ?? '', kind, side, qty, amount, tradedOn: on, note },
      {
        onSuccess: () => {
          haptic(12)
          toast.success(side === 'sell' ? 'Sale noted' : 'Added to your holdings')
          closeInvestSheet()
        },
        onError: (e) => toast.error(errorMessage(e)),
      },
    )
  }

  return (
    <div className="space-y-4">
      {!fixed && <AssetFields symbol={symbol} setSymbol={setSymbol} name={name} setName={setName} kind={kind} setKind={setKind} />}
      <div className="grid grid-cols-2 gap-3">
        <Field label="Units">
          <TextInput inputMode="decimal" value={qtyText} onChange={(e) => setQty(e.target.value)} placeholder="0" />
        </Field>
        <Field label={side === 'sell' ? 'Sold for, in all' : 'Cost, in all'} hint={qty > 0 && amount > 0 ? `${money(Math.round(amount / qty))} each` : undefined}>
          <MoneyInput value={amount} onChange={setAmount} />
        </Field>
      </div>
      <Field label={side === 'sell' ? 'Sold on' : 'Bought on'}>
        <DateInput value={on} onChange={setOn} />
      </Field>
      <Field label="Note">
        <TextInput value={note} onChange={(e) => setNote(e.target.value)} placeholder="Broker, folio…" maxLength={280} />
      </Field>
      {side === 'buy' && <p className="px-1 text-[12px] text-ink-3">For what you hold in Zerodha, sync instead: it stays up to date by itself.</p>}
      <Button size="lg" className="w-full" loading={add.isPending} onClick={submit}>
        {side === 'sell' ? 'Note the sale' : 'Add'}
      </Button>
    </div>
  )
}

function HoldingDetail({ holding: h }: { holding: Holding }) {
  return (
    <div className="space-y-4">
      <HoldingBlock holding={h} />
      <StockPanel assetId={h.id} />
    </div>
  )
}

/** A holding's numbers, its trades, and buying or selling more. */
export function HoldingBlock({ holding: h, bare }: { holding: Holding; bare?: boolean }) {
  const trades = useTrades(h.id).data
  const del = useDeleteTrade()
  const gain = h.value != null ? h.value - h.cost : null
  const stat = (label: string, value: string, tone?: string) => (
    <div className="rounded-2xl bg-surface-2 px-3 py-2.5">
      <p className="text-[12px] text-ink-3">{label}</p>
      <p className={cn('text-[16px] font-semibold tnum', tone)}>{value}</p>
    </div>
  )
  return (
    <div className="space-y-4">
      <p className="text-[14px] text-ink-2">
        {bare
          ? h.broker === 'zerodha'
            ? 'Held at Zerodha'
            : 'Noted in Kosh'
          : [h.name && h.name !== h.symbol ? h.name : '', assetKinds[h.kind], h.isin ?? '', h.broker === 'zerodha' ? 'Zerodha' : 'Noted in Kosh'].filter(Boolean).join(' · ')}
      </p>
      <div className="grid grid-cols-2 gap-2">
        {stat('Units', units(h.qty))}
        {stat('Cost', money(h.cost))}
        {stat(h.pricedOn ? `Value · ${shortDate(h.pricedOn)}` : 'Value', h.value != null ? money(h.value) : 'No price yet')}
        {stat('Gain', gain != null ? `${money(gain, { sign: true })} · ${h.cost ? Math.round((gain / h.cost) * 1000) / 10 : 0}%` : '—', gain == null ? undefined : gain >= 0 ? 'text-pos' : 'text-neg')}
      </div>
      {h.broker === 'zerodha' && <p className="px-1 text-[12px] text-ink-3">As Zerodha showed it at the last sync. Sync again to refresh.</p>}

      {trades && trades.length > 0 && (
        <div>
          <p className="mb-2 px-1 text-[13px] font-medium text-ink-2">Trades</p>
          <div className="overflow-hidden rounded-2xl bg-surface-2">
            {trades.map((t, i) => (
              <div key={t.id} className={cn('flex items-center gap-3 px-3.5 py-2.5', i > 0 && 'border-t border-line')}>
                <span className="min-w-0 flex-1">
                  <span className="block text-[14px] font-medium">
                    {t.side === 'buy' ? 'Bought' : 'Sold'} {units(t.qty)}
                  </span>
                  <span className="block text-[12px] text-ink-3">
                    {shortDate(t.tradedOn)} · {t.source === 'tradebook' ? 'Tradebook' : t.broker === 'zerodha' ? 'Zerodha' : 'By hand'}
                  </span>
                </span>
                <span className="text-[14px] font-semibold tnum">{money(t.amount)}</span>
                {t.source === 'manual' && (
                  <button aria-label="Delete this trade" onClick={() => del.mutate(t.id, { onSuccess: () => toast.success('Trade deleted') })} className="press grid size-8 place-items-center rounded-full text-ink-3">
                    <Trash2 className="size-4" />
                  </button>
                )}
              </div>
            ))}
          </div>
        </div>
      )}

      {h.broker === 'own' && (
        <div className="grid grid-cols-2 gap-2">
          <Button variant="secondary" onClick={() => openInvestSheet({ kind: 'trade', preset: { symbol: h.symbol, name: h.name, isin: h.isin ?? undefined, kind: h.kind } })}>
            Bought more
          </Button>
          <Button variant="secondary" onClick={() => openInvestSheet({ kind: 'trade', preset: { symbol: h.symbol, name: h.name, isin: h.isin ?? undefined, kind: h.kind, side: 'sell' } })}>
            Sold some
          </Button>
        </div>
      )}
    </div>
  )
}

/** A small rounded badge with the Shariah verdict. */
export function VerdictBadge({ verdict, className }: { verdict: Verdict; className?: string }) {
  const v = verdicts[verdict]
  return <span className={cn('inline-flex shrink-0 items-center rounded-full px-2 py-0.5 text-[11px] font-semibold', v.tone, className)}>{v.label}</span>
}

const pct = (n: number | null | undefined, digits = 1) => (n == null ? '—' : `${n.toLocaleString('en-IN', { maximumFractionDigits: digits })}%`)
const rupee = (n: number | null | undefined) => (n == null ? '—' : `₹${n.toLocaleString('en-IN', { maximumFractionDigits: 2 })}`)

function Sparkline({ points }: { points: { p: number }[] }) {
  if (points.length < 2) return null
  const w = 300, h = 64
  const ps = points.map((x) => x.p)
  const lo = Math.min(...ps), hi = Math.max(...ps), span = hi - lo || 1
  const d = ps.map((p, i) => `${((i / (ps.length - 1)) * w).toFixed(1)},${(h - 4 - ((p - lo) / span) * (h - 8)).toFixed(1)}`).join(' ')
  const up = ps[ps.length - 1] >= ps[0]
  return (
    <svg viewBox={`0 0 ${w} ${h}`} preserveAspectRatio="none" className="h-16 w-full" aria-hidden>
      <polyline points={d} fill="none" strokeWidth={2} vectorEffect="non-scaling-stroke" className={up ? 'stroke-pos' : 'stroke-neg'} />
    </svg>
  )
}

function Ratios({ s, title }: { s: ScreenResult; title: string }) {
  return (
    <div>
      <p className="mb-1.5 flex items-center gap-2 px-1 text-[13px] font-medium text-ink-2">
        {title}
        {s.pass != null && <VerdictBadge verdict={s.pass ? 'halal' : 'not_halal'} className="!text-[10px]" />}
      </p>
      {s.ratios.length > 0 ? (
        <div className="overflow-hidden rounded-2xl bg-surface-2">
          {s.ratios.map((r, i) => (
            <div key={r.key} className={cn('flex items-center gap-3 px-3.5 py-2.5', i > 0 && 'border-t border-line')}>
              <span className="min-w-0 flex-1 text-[13px] text-ink-2">{r.label}</span>
              <span className={cn('text-[14px] font-semibold tnum', r.pass ? 'text-pos' : 'text-neg')}>{pct(r.value, 2)}</span>
              <span className="w-16 whitespace-nowrap text-right text-[12px] text-ink-3 tnum">max {r.limit}%</span>
            </div>
          ))}
        </div>
      ) : null}
      {s.note && <p className="mt-1 px-1 text-[12px] text-ink-3">{s.note}</p>}
    </div>
  )
}

/** What Kosh knows about one stock: the Shariah verdict and why, and its price. */
export function StockPanel({ assetId, full }: { assetId: number; full?: boolean }) {
  const q = useStock(assetId)
  const v: StockView | undefined = q.data
  if (!v) return <div className="h-24 animate-pulse rounded-2xl bg-surface-2" />
  const sh = v.shariah
  const ind = v.indicators
  const stat = (label: string, value: string, tone?: string) => (
    <div className="rounded-2xl bg-surface-2 px-3 py-2.5">
      <p className="text-[12px] text-ink-3">{label}</p>
      <p className={cn('text-[15px] font-semibold tnum', tone)}>{value}</p>
    </div>
  )
  return (
    <div className="space-y-4">
      {sh && (
        <div className="rounded-2xl bg-surface-2 px-3.5 py-3">
          <div className="flex items-center gap-2">
            <p className="text-[13px] font-medium text-ink-2">Shariah · TASIS</p>
            <VerdictBadge verdict={sh.verdict} />
          </div>
          <p className="mt-1.5 text-[14px] leading-snug">{sh.reason}</p>
          {sh.disagreement && <p className="mt-1.5 text-[13px] leading-snug text-warn">{sh.disagreement}</p>}
          {sh.purify != null && (
            <p className="mt-1.5 text-[13px] text-ink-2">
              Purify: give away {pct(sh.purify, 2)} of its dividends.
            </p>
          )}
          <p className="mt-1.5 text-[12px] text-ink-3">
            {[
              sh.figures &&
                `Figures for the year to ${shortDate(sh.figures.periodEnd)} (${sh.figures.basis}), from ${sh.figures.by}${sh.figures.golden ? ', checked by you' : sh.figures.checked === 'agreed' ? ', checked twice' : ''}`,
              sh.business && `Business reviewed by ${sh.business.by}`,
              sh.index && `Nifty500 Shariah list of ${shortDate(sh.index.asOf)}`,
            ]
              .filter(Boolean)
              .join(' · ') || 'Not a fatwa: Kosh shows the method and numbers behind it.'}
          </p>
        </div>
      )}
      {sh?.tasis && <Ratios s={sh.tasis} title="TASIS ratios" />}
      {sh?.aaoifi && <Ratios s={sh.aaoifi} title="AAOIFI ratios" />}
      {sh?.business && !full && (
        <div className="px-1 text-[13px] leading-snug text-ink-2">
          <span className="font-medium">Business: </span>
          {sh.business.summary}
        </div>
      )}
      {full && sh?.business && <BusinessCard b={sh.business} />}
      {full && sh?.figures && <FiguresCard assetId={v.asset.id} f={sh.figures} versions={v.versions} />}
      {v.asset.kind === 'stock' && v.asset.id > 0 && <StockResearch assetId={v.asset.id} notes={v.notes} tasks={v.tasks} />}

      {ind ? (
        <div>
          <p className="mb-1.5 px-1 text-[13px] font-medium text-ink-2">
            Price · {shortDate(ind.onDate)}
          </p>
          <div className="rounded-2xl bg-surface-2 px-3.5 py-3">
            <div className="flex items-baseline gap-2">
              <span className="text-[22px] font-bold tnum">{rupee(ind.price)}</span>
              {ind.change != null && <span className={cn('text-[13px] font-semibold tnum', ind.change >= 0 ? 'text-pos' : 'text-neg')}>{ind.change >= 0 ? '+' : ''}{pct(ind.change, 2)}</span>}
            </div>
            <Sparkline points={v.chart} />
          </div>
          <div className="mt-2 grid grid-cols-2 gap-2">
            {stat('52-week range', ind.low52 != null ? `${rupee(ind.low52)} – ${rupee(ind.high52)}` : '—')}
            {stat('Below the high', pct(ind.fromHigh))}
            {stat('50-day average', rupee(ind.sma50))}
            {stat('200-day average', rupee(ind.sma200))}
            {stat('RSI (14)', ind.rsi14 == null ? '—' : ind.rsi14.toFixed(0), ind.rsi14 == null ? undefined : ind.rsi14 >= 70 ? 'text-warn' : ind.rsi14 <= 30 ? 'text-accent' : undefined)}
            {stat('Over a year', pct(ind.return1y), ind.return1y == null ? undefined : ind.return1y >= 0 ? 'text-pos' : 'text-neg')}
          </div>
          {ind.sessions < 200 && <p className="mt-1 px-1 text-[12px] text-ink-3">Kosh has {ind.sessions} days of prices so far; the longer averages fill in as more come.</p>}
        </div>
      ) : (
        v.asset.kind !== 'fund' && <p className="px-1 text-[13px] text-ink-3">No prices yet. Kosh fetches them every weekday evening.</p>
      )}
      {full && v.asset.kind === 'stock' && v.asset.id > 0 && <StockDividends assetId={v.asset.id} list={v.dividends} />}
      {!full && v.asset.id > 0 && (
        <Button
          variant="secondary"
          className="w-full"
          onClick={() => {
            closeInvestSheet()
            navigate(`/invest/holdings/${v.asset.id}`)
          }}
        >
          Everything about it <ChevronRight className="size-4" />
        </Button>
      )}
    </div>
  )
}

/** Crores, as Indian accounts are read; share counts stay counts. */
function figureValue(key: string, paise: number) {
  if (key === 'shares_outstanding') return `${(paise / 1e7).toLocaleString('en-IN', { maximumFractionDigits: 2 })} cr shares`
  return `₹${(paise / 1e9).toLocaleString('en-IN', { maximumFractionDigits: 2 })} cr`
}

const checkedWords = { pending: 'waiting for a second reading', agreed: 'a second reading agreed', disagreed: 'two readings disagree' } as const

function FiguresCard({ assetId, f, versions }: { assetId: number; f: NonNullable<NonNullable<StockView['shariah']>['figures']>; versions: StockView['versions'] }) {
  const keys = Object.keys(figureLabels).filter((k) => f.figures[k])
  const older = versions.filter((x) => x.id !== f.id)
  const golden = useMarkGolden(assetId)
  const mark = (on: boolean) =>
    golden.mutate(
      { id: f.id, golden: on },
      {
        onSuccess: () => toast.success(on ? 'Marked as checked by you: agents are tested on it' : 'No longer one of your checked readings'),
        onError: (e) => toast.error(errorMessage(e)),
      },
    )
  return (
    <div>
      <p className="mb-1.5 px-1 text-[13px] font-medium text-ink-2">
        Figures · year to {shortDate(f.periodEnd)} · {f.basis}
      </p>
      <div className="overflow-hidden rounded-2xl bg-surface-2">
        {keys.map((k, i) => {
          const x = f.figures[k]
          return (
            <div key={k} className={cn('px-3.5 py-2.5', i > 0 && 'border-t border-line')}>
              <div className="flex items-baseline gap-3">
                <span className="min-w-0 flex-1 text-[13px] text-ink-2">{figureLabels[k]}</span>
                <span className="text-[14px] font-semibold tnum">{figureValue(k, x.value)}</span>
              </div>
              <p className="mt-0.5 truncate text-[11px] text-ink-3">
                <SourceLink href={x.source} />
                {x.location && ` · ${x.location}`}
              </p>
            </div>
          )
        })}
      </div>
      <p className="mt-1 px-1 text-[12px] text-ink-3">
        From {f.by}, {ago(f.at)}
        {f.golden ? ' · checked by you against the accounts' : f.checked && ` · ${checkedWords[f.checked]}${f.checkNote ? `: ${f.checkNote}` : ''}`}
        {older.length > 0 && ` · ${older.length} earlier ${older.length === 1 ? 'reading' : 'readings'} (${older.map((x) => `${shortDate(x.periodEnd)} by ${x.by}`).join(', ')})`}
      </p>
      {f.fileCheck && (
        <p className={cn('mt-1 px-1 text-[12px] leading-snug', f.fileCheck.startsWith('differs') ? 'text-warn' : 'text-ink-3')}>
          {f.fileCheck.charAt(0).toUpperCase() + f.fileCheck.slice(1)}.
        </p>
      )}
      <button onClick={() => mark(!f.golden)} disabled={golden.isPending} className="press mt-1.5 px-1 text-left text-[13px] font-semibold text-accent">
        {f.golden ? 'Not checked by me after all' : 'I checked these against the annual report'}
      </button>
      {!f.golden && <p className="px-1 text-[12px] leading-snug text-ink-3">Checked readings become tests: a new agent reads one, without seeing your numbers, before Kosh takes figures from it.</p>}
    </div>
  )
}

/** Whether a stock counts at its zakatable share or in full. */
export function ZakatChoice({ assetId, value }: { assetId: number; value: ZakatAs }) {
  const set = useZakatAs(assetId)
  const plan = useInvest().data?.plan.stockZakat
  return (
    <div>
      <p className="mb-2 px-1 text-[13px] font-medium text-ink-2">For zakat</p>
      <Segmented
        id={`zakat-as-${assetId}`}
        value={value}
        onChange={(v: ZakatAs) => set.mutate(v, { onError: (e) => toast.error(errorMessage(e)) })}
        options={[
          { value: '', label: 'Your plan' },
          { value: 'long', label: 'Held long' },
          { value: 'trade', label: 'Trading' },
        ]}
      />
      <p className="mt-1.5 px-1 text-[12px] leading-snug text-ink-3">
        {value === 'long'
          ? 'Counts at the company’s zakatable assets per share, once Kosh has its figures.'
          : value === 'trade'
            ? 'Bought to sell: counts at its full market value.'
            : `As your zakat settings say: ${plan === 'zakatable' ? 'its zakatable share' : 'full market value'}.`}
      </p>
    </div>
  )
}

function BusinessCard({ b }: { b: NonNullable<NonNullable<StockView['shariah']>['business']> }) {
  return (
    <div>
      <p className="mb-1.5 px-1 text-[13px] font-medium text-ink-2">What it does</p>
      <div className="rounded-2xl bg-surface-2 px-3.5 py-3">
        <p className="text-[14px] leading-snug">{b.summary}</p>
        {b.segments.length > 0 && (
          <div className="mt-2 space-y-1">
            {b.segments.map((s) => (
              <div key={s.name} className="flex items-center gap-2 text-[13px]">
                <span className={cn('size-1.5 shrink-0 rounded-full', s.permissible === false ? 'bg-neg' : s.permissible ? 'bg-pos' : 'bg-ink-3')} />
                <span className="min-w-0 flex-1 truncate text-ink-2">{s.name}</span>
                {s.share != null && <span className="text-ink-3 tnum">{pct(s.share)}</span>}
              </div>
            ))}
          </div>
        )}
        <p className="mt-2 flex flex-wrap gap-x-2 text-[12px] text-ink-3">
          <span>From {b.by}, {ago(b.at)}</span>
          {b.sources.slice(0, 4).map((u) => (
            <SourceLink key={u} href={u} />
          ))}
        </p>
      </div>
    </div>
  )
}

function DividendRows({ list, withStock }: { list: Dividend[]; withStock?: boolean }) {
  const del = useDeleteDividend()
  return (
    <div className="overflow-hidden rounded-2xl bg-surface-2">
      {list.map((d, i) => (
        <div key={d.id} className={cn('flex items-center gap-3 px-3.5 py-2.5', i > 0 && 'border-t border-line')}>
          <span className="min-w-0 flex-1">
            <span className="block truncate text-[14px] font-medium">{withStock ? assetLabel(d.asset) : shortDate(d.receivedOn)}</span>
            <span className="block truncate text-[12px] text-ink-3">
              {[withStock && shortDate(d.receivedOn), d.purify != null ? `give ${money(d.purify)} (${pct(d.purifyPct, 2)})` : 'share to give not known yet', d.tds > 0 && `${money(d.tds)} TDS`, d.by !== 'You' && `from ${d.by}`]
                .filter(Boolean)
                .join(' · ')}
            </span>
          </span>
          <span className="text-[14px] font-semibold tnum">{money(d.amount)}</span>
          <button aria-label="Delete this dividend" onClick={() => del.mutate(d.id, { onSuccess: () => toast.success('Dividend deleted; its income stays in Money') })} className="press grid size-8 place-items-center rounded-full text-ink-3">
            <Trash2 className="size-4" />
          </button>
        </div>
      ))}
    </div>
  )
}

function StockDividends({ assetId, list }: { assetId: number; list: Dividend[] }) {
  return (
    <div>
      <p className="mb-1.5 px-1 text-[13px] font-medium text-ink-2">Dividends</p>
      {list.length > 0 ? <DividendRows list={list} /> : <p className="px-1 text-[13px] text-ink-3">None recorded yet.</p>}
      <button onClick={() => openInvestSheet({ kind: 'dividend', assetId })} className="press mt-1.5 flex items-center gap-1 px-1 text-[14px] font-semibold text-accent">
        <Plus className="size-4" /> Record a dividend
      </button>
    </div>
  )
}

/** Every dividend, what's left to give away, and incomes that look like dividends. */
function DividendsPanel() {
  const d = useDividends().data
  if (!d) return <div className="h-24 animate-pulse rounded-2xl bg-surface-2" />
  return (
    <div className="space-y-4">
      <div className="rounded-2xl bg-surface-2 px-3.5 py-3">
        <p className="text-[12px] text-ink-3">To give away</p>
        <p className="text-[22px] font-bold tnum">{money(d.toPurify)}</p>
        <p className="mt-0.5 text-[12px] leading-snug text-ink-3">
          {d.dividends.length - d.unknownCount > 0 &&
            `${money(d.owed)} from ${d.dividends.length - d.unknownCount} ${d.dividends.length - d.unknownCount === 1 ? 'dividend' : 'dividends'}${d.given ? `, less ${money(d.given)} given` : ''}. `}
          {d.unknownCount > 0 && `${d.unknownCount} ${d.unknownCount === 1 ? 'dividend' : 'dividends'} (${money(d.unknownAmount)}) ${d.unknownCount === 1 ? 'waits' : 'wait'} for the company’s figures: ask your agent for them.`}
          {d.dividends.length === 0 && 'Record your dividends and Kosh works out the share to give away.'}
        </p>
        {d.toPurify > 0 && (
          <Button size="sm" className="mt-2.5" onClick={() => openInvestSheet({ kind: 'purify', amount: d.toPurify })}>
            I gave it
          </Button>
        )}
      </div>
      <p className="px-1 text-[12px] leading-snug text-ink-3">
        A company’s income that isn’t permissible, mostly interest, taints the same share of its dividends. Giving that share to charity, without counting it as sadaqah, purifies the rest.
      </p>

      {d.suggested.length > 0 && (
        <div>
          <p className="mb-1.5 px-1 text-[13px] font-medium text-ink-2">In Money, these look like dividends</p>
          <div className="overflow-hidden rounded-2xl bg-surface-2">
            {d.suggested.map((s, i) => (
              <button key={s.txId} onClick={() => openInvestSheet({ kind: 'dividend', assetId: s.assetId ?? undefined, suggestion: s })} className={cn('press flex w-full items-center gap-3 px-3.5 py-2.5 text-left', i > 0 && 'border-t border-line')}>
                <span className="min-w-0 flex-1">
                  <span className="block truncate text-[14px] font-medium">{s.symbol || s.text}</span>
                  <span className="block truncate text-[12px] text-ink-3">{[shortDate(s.occurredAt.slice(0, 10)), s.symbol && s.text].filter(Boolean).join(' · ')}</span>
                </span>
                <span className="text-[14px] font-semibold tnum">{money(s.amount)}</span>
                <Plus className="size-4 text-accent" />
              </button>
            ))}
          </div>
        </div>
      )}

      <div>
        <p className="mb-1.5 px-1 text-[13px] font-medium text-ink-2">Received{d.thisYear > 0 && ` · ${money(d.thisYear)} this financial year`}</p>
        {d.dividends.length > 0 ? <DividendRows list={d.dividends} withStock /> : <p className="px-1 text-[13px] text-ink-3">None yet. Add one by hand, or let your agent read them from bank messages.</p>}
      </div>
      <Button variant="secondary" className="w-full" onClick={() => openInvestSheet({ kind: 'dividend' })}>
        <Plus className="size-4" /> Record a dividend
      </Button>
    </div>
  )
}

function DividendForm({ assetId: preset, suggestion: s }: { assetId?: number; suggestion?: DividendSuggestion }) {
  const d = useData()
  const holdings = useHoldings().data
  const stocks = (holdings?.holdings ?? []).filter((h, i, all) => h.kind === 'stock' && all.findIndex((x) => x.id === h.id) === i)
  const [assetId, setAssetId] = useState(preset ?? 0)
  const [on, setOn] = useState(s ? s.occurredAt.slice(0, 10) : ymd(new Date()))
  const [amount, setAmount] = useState(s?.amount ?? 0)
  const [tds, setTds] = useState(0)
  const [account, setAccount] = useState(s ? -1 : 0)
  const add = useAddDividend()
  const options = stocks.map((h) => ({ value: h.id, label: assetLabel(h) }))
  if (preset && !options.some((o) => o.value === preset)) options.unshift({ value: preset, label: s?.symbol || 'This stock' })
  return (
    <div className="space-y-4">
      {s && <p className="rounded-2xl bg-surface-2 px-3.5 py-2.5 text-[13px] text-ink-2">From Money: “{s.text}”</p>}
      <Field label="Paid by">
        <Select value={assetId} onChange={setAssetId} options={[{ value: 0, label: stocks.length ? 'Pick a stock' : 'Add the stock to your holdings first' }, ...options]} />
      </Field>
      <div className="grid grid-cols-2 gap-3">
        <Field label="Reached your bank">
          <MoneyInput value={amount} onChange={setAmount} />
        </Field>
        <Field label="TDS held back">
          <MoneyInput value={tds} onChange={setTds} />
        </Field>
      </div>
      <Field label="Paid on">
        <DateInput value={on} onChange={setOn} />
      </Field>
      {!s && (
        <Field label="Add to Money">
          <Select value={account} onChange={setAccount} options={[{ value: 0, label: 'No, it’s already there or not needed' }, ...d.activeAccounts.map((a) => ({ value: a.id, label: `${a.icon} ${a.name}` }))]} />
        </Field>
      )}
      <Button
        size="lg"
        className="w-full"
        disabled={!assetId || amount <= 0}
        loading={add.isPending}
        onClick={() =>
          add.mutate(
            { assetId, receivedOn: on, amount, tds, accountId: account > 0 ? account : 0, transactionId: s?.txId ?? 0 },
            {
              onSuccess: () => {
                haptic(15)
                toast.success('Dividend recorded')
                openInvestSheet({ kind: 'dividends' })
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

function PurifyForm({ amount: suggested }: { amount: number }) {
  const d = useData()
  const [amount, setAmount] = useState(suggested)
  const [account, setAccount] = useState(d.activeAccounts[0]?.id ?? 0)
  const [at, setAt] = useState(localNow())
  const [note, setNote] = useState('')
  const pay = usePurify()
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
      <p className="px-1 text-[12px] text-ink-3">Saved in Money as an expense under Dividend purification.</p>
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
                toast.success('Recorded. May Allah accept it.')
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

const ago = (at: string) => {
  const mins = Math.round((Date.now() - new Date(at).getTime()) / 60000)
  if (mins < 1) return 'just now'
  if (mins < 60) return `${mins} min ago`
  if (mins < 48 * 60) return `${Math.round(mins / 60)} h ago`
  return shortDate(at.slice(0, 10))
}

const impactTone = { positive: 'text-pos', negative: 'text-neg', neutral: 'text-ink-3' } as const

function SourceLink({ href }: { href: string }) {
  let host = href
  try {
    host = new URL(href).hostname.replace(/^www\./, '')
  } catch {
    /* shown as it is */
  }
  return (
    <a href={href} target="_blank" rel="noopener noreferrer nofollow" className="inline-flex items-center gap-0.5 text-accent">
      {host}
      <ExternalLink className="size-3" />
    </a>
  )
}

/** What agents found about a stock: the thesis, the latest results and news. */
function StockResearch({ assetId, notes, tasks }: { assetId: number; notes: ResearchNote[]; tasks: ResearchTask[] }) {
  const ask = useRequestResearch()
  const note = (k: ResearchNote['kind']) => notes.find((n) => n.kind === k)
  const thesis = note('thesis')
  const results = note('results_review')
  const news = note('news_scan')
  const hits = results?.body.thesis_check?.filter((c) => c.hit) ?? []
  const byLine = (n: ResearchNote) => `${n.by} · ${ago(n.at)}`
  return (
    <div>
      <p className="mb-1.5 px-1 text-[13px] font-medium text-ink-2">Research</p>
      <div className="space-y-2">
        {thesis && (
          <div className="rounded-2xl bg-surface-2 px-3.5 py-3">
            <p className="text-[12px] text-ink-3">Thesis · {byLine(thesis)}</p>
            <p className="mt-1 text-[14px] leading-snug">{thesis.summary}</p>
            {!!thesis.body.sell_if?.length && (
              <>
                <p className="mt-2 text-[12px] font-medium text-ink-2">Sell if</p>
                <ul className="mt-0.5 list-disc space-y-0.5 pl-5 text-[13px] text-ink-2">
                  {thesis.body.sell_if.map((c) => (
                    <li key={c}>{c}</li>
                  ))}
                </ul>
              </>
            )}
          </div>
        )}
        {results && (
          <div className="rounded-2xl bg-surface-2 px-3.5 py-3">
            <p className="text-[12px] text-ink-3">
              Results{results.body.period_end ? ` to ${shortDate(results.body.period_end)}` : ''} · {byLine(results)}
            </p>
            <p className="mt-1 text-[14px] leading-snug">{results.summary}</p>
            {hits.map((c) => (
              <p key={c.condition} className="mt-1.5 text-[13px] font-medium leading-snug text-warn">
                Sell condition hit: {c.condition} ({c.why})
              </p>
            ))}
          </div>
        )}
        {news && (
          <div className="rounded-2xl bg-surface-2 px-3.5 py-3">
            <p className="text-[12px] text-ink-3">News · {byLine(news)}</p>
            <p className="mt-1 text-[14px] leading-snug">{news.summary}</p>
            {news.body.events?.slice(0, 5).map((e) => (
              <p key={e.headline} className="mt-1.5 text-[13px] leading-snug">
                <span className={cn('font-medium', impactTone[e.impact])}>{shortDate(e.date)}</span> {e.headline} <SourceLink href={e.source} />
              </p>
            ))}
          </div>
        )}
        {tasks.length > 0 ? (
          <p className="px-1 text-[12px] text-ink-3">
            Waiting for an agent: {tasks.map((t) => taskKinds[t.kind] + (t.status === 'claimed' && t.claimedBy ? ` (${t.claimedBy} on it)` : '')).join(', ')}.
          </p>
        ) : (
          <Button
            size="sm"
            variant="secondary"
            loading={ask.isPending}
            onClick={() =>
              ask.mutate(
                { assetId },
                {
                  onSuccess: (r) => {
                    haptic(10)
                    toast.success(r.added.length ? `Asked for ${r.added.map((k) => taskKinds[k].toLowerCase()).join(', ')}` : 'Already in the queue')
                  },
                  onError: (e) => toast.error(errorMessage(e)),
                },
              )
            }
          >
            Ask an agent to research it
          </Button>
        )}
      </div>
    </div>
  )
}

const eventWords: Record<string, string> = {
  created: 'asked for',
  claimed: 'took',
  renewed: 'kept',
  released: 'gave back',
  dropped: 'dropped',
  rejected: 'had rejected',
  accepted: 'finished',
  expired: 'ran out of time on',
  cancelled: 'cancelled',
}

/** The research queue, what each agent did, and the files they sent. */
function ResearchPanel() {
  const r = useResearch().data
  const ask = useRequestResearch()
  const cancel = useCancelTask()
  const [symbol, setSymbol] = useState('')
  if (!r) return <div className="h-24 animate-pulse rounded-2xl bg-surface-2" />
  const submit = () => {
    const s = symbol.trim().toUpperCase()
    if (!s) return
    ask.mutate(
      { symbol: s },
      {
        onSuccess: (res) => {
          haptic(10)
          setSymbol('')
          toast.success(res.added.length ? `${res.stock}: ${res.added.length} tasks added, first in line` : `${res.stock} is already in the queue`)
        },
        onError: (e) => toast.error(errorMessage(e)),
      },
    )
  }
  const section = (title: string) => <p className="mb-1.5 mt-5 px-1 text-[13px] font-medium text-ink-2">{title}</p>
  return (
    <div>
      <p className="text-[14px] leading-relaxed text-ink-2">
        Kosh writes down the research your stocks need. Ask your agent to “work through Kosh’s research queue”: it takes each task, follows Kosh’s playbook, and Kosh checks
        what it sends before keeping it.
      </p>
      <div className="mt-4 flex gap-2">
        <TextInput
          placeholder="NSE symbol, like TATAELXSI"
          value={symbol}
          autoCapitalize="characters"
          onChange={(e) => setSymbol(e.target.value)}
          onKeyDown={(e) => e.key === 'Enter' && submit()}
        />
        <Button loading={ask.isPending} onClick={submit}>
          Research
        </Button>
      </div>

      {section(r.open.length ? `Queue · ${r.open.length}` : 'Queue')}
      {r.open.length === 0 && <p className="px-1 text-[13px] text-ink-3">Nothing waiting. Kosh adds tasks each evening and when results are filed.</p>}
      <div className="space-y-1.5">
        {r.open.slice(0, 30).map((t) => (
          <div key={t.id} className="flex items-start gap-2 rounded-2xl bg-surface-2 px-3.5 py-2.5">
            <div className="min-w-0 flex-1">
              <p className="text-[14px] font-semibold">
                {assetLabel(t.asset)} <span className="font-normal text-ink-3">· {taskKinds[t.kind]}</span>
              </p>
              <p className="text-[13px] leading-snug text-ink-2">{t.why}</p>
              {t.status === 'claimed' && t.claimedBy && <p className="text-[12px] text-accent">{t.claimedBy} is on it</p>}
            </div>
            <button
              aria-label="Cancel this task"
              className="press -mr-1 rounded-full p-1.5 text-ink-3"
              onClick={() => cancel.mutate(t.id, { onError: (e) => toast.error(errorMessage(e)) })}
            >
              <X className="size-4" />
            </button>
          </div>
        ))}
      </div>

      {r.agents.length > 0 && section('Agents · last 90 days')}
      <div className="space-y-1.5">
        {r.agents.map((a) => {
          const reasons = Object.entries(a.reasons)
            .sort((x, y) => y[1] - x[1])
            .map(([k, n]) => `${n} ${k}`)
            .join(', ')
          return (
            <div key={a.agent} className="rounded-2xl bg-surface-2 px-3.5 py-2.5">
              <p className="text-[14px] font-semibold">{a.agent}</p>
              <p className="text-[13px] text-ink-2">
                {[
                  `${a.accepted} done`,
                  a.rejected > 0 && `${a.rejected} sent back${reasons ? ` (${reasons})` : ''}`,
                  a.released > 0 && `${a.released} given back`,
                  a.expired > 0 && `${a.expired} timed out`,
                ]
                  .filter(Boolean)
                  .join(' · ')}
              </p>
              {a.listDisagree > 0 && <p className="text-[12px] text-ink-3">{a.listDisagree} of its figures disagreed with the Nifty500 Shariah list</p>}
            </div>
          )
        })}
      </div>

      {(r.trials.length > 0 || r.golden > 0) && section('Trials')}
      {(r.trials.length > 0 || r.golden > 0) && (
        <div className="space-y-1.5">
          <p className="px-1 text-[12px] leading-snug text-ink-3">
            {r.golden} {r.golden === 1 ? 'reading' : 'readings'} checked by you. Before figures work, each agent reads one without seeing your numbers, once per playbook version ({r.playbook}).
          </p>
          {r.trials.map((x, i) => (
            <div key={i} className="rounded-2xl bg-surface-2 px-3.5 py-2.5">
              <p className="flex items-center gap-2 text-[14px] font-semibold">
                {x.agent} · {x.symbol}
                <span className={cn('rounded-full px-2 py-0.5 text-[11px]', x.passed == null || x.stopped ? 'bg-surface-3 text-ink-2' : x.passed ? 'bg-pos/12 text-pos' : 'bg-neg/10 text-neg')}>
                  {x.stopped ? 'Stopped' : x.passed == null ? 'Under way' : x.passed ? 'Passed' : 'Missed'}
                </span>
              </p>
              <p className="text-[12px] text-ink-3">
                {x.playbook} · {ago(x.doneAt ?? x.at)}
                {x.passed === false && ` · ${x.detail}`}
              </p>
            </div>
          ))}
        </div>
      )}

      {r.events.length > 0 && section('Lately')}
      <div className="space-y-1 px-1">
        {r.events
          .filter((e) => e.event !== 'renewed')
          .slice(0, 15)
          .map((e, i) => (
            <p key={i} className="text-[13px] leading-snug text-ink-2">
              <span className="text-ink-3">{ago(e.at)}</span> ·{' '}
              {e.event === 'rejected'
                ? `Kosh sent back ${e.agent}’s ${taskKinds[e.kind]?.toLowerCase()} for ${e.symbol}${e.reason ? ` (${e.reason})` : ''}`
                : e.kind === 'trial' && e.event === 'created'
                  ? `Kosh set a trial reading of ${e.symbol}`
                  : `${e.agent} ${eventWords[e.event] ?? e.event} ${taskKinds[e.kind]?.toLowerCase()} for ${e.symbol}`}
            </p>
          ))}
      </div>

      {r.uploads.length > 0 && section('Files agents sent')}
      <div className="space-y-1.5">
        {r.uploads.map((u) => (
          <a
            key={u.id}
            href={`/api/invest/uploads/${u.id}/file`}
            target="_blank"
            rel="noopener noreferrer"
            className="press flex items-center gap-3 rounded-2xl bg-surface-2 px-3.5 py-2.5"
          >
            <FileText className="size-5 shrink-0 text-ink-3" />
            <span className="min-w-0">
              <span className="block truncate text-[14px] font-medium">{u.about}</span>
              <span className="block truncate text-[12px] text-ink-3">
                {u.name} · {Math.max(1, Math.round(u.size / 1024))} KB · {u.agent}
              </span>
            </span>
          </a>
        ))}
      </div>
    </div>
  )
}

function ShariahListForm() {
  const file = useRef<HTMLInputElement>(null)
  const lists = useIndexLists().data
  const up = useUploadIndexList()
  const [asOf, setAsOf] = useState(ymd(new Date()))
  const pick = async (f: File | undefined) => {
    if (!f) return
    if (f.size > 1 << 20) return toast.error('That file is too big for an index list')
    up.mutate(
      { csv: await f.text(), asOf, source: 'Uploaded CSV' },
      {
        onSuccess: (r) => {
          haptic(12)
          toast.success(`${r.members} stocks ${r.changed ? 'saved' : 'confirmed, no change'}`, {
            description: r.unknown.length ? `Not known yet: ${r.unknown.slice(0, 5).join(', ')}` : undefined,
          })
          closeInvestSheet()
        },
        onError: (e) => toast.error(errorMessage(e)),
      },
    )
  }
  return (
    <div className="space-y-4">
      <p className="text-[14px] leading-relaxed text-ink-2">
        TASIS screens the Nifty 500 every month; the stocks that pass make the Nifty500 Shariah index. Kosh uses the list for stocks it has no figures for.
      </p>
      {lists?.shariah ? (
        <p className="rounded-2xl bg-surface-2 px-3.5 py-2.5 text-[13px] text-ink-2">
          Kosh has the list of {shortDate(lists.shariah.asOf)}: {lists.shariah.members} stocks, from {lists.shariah.by}.
        </p>
      ) : (
        <p className="rounded-2xl bg-surface-2 px-3.5 py-2.5 text-[13px] text-ink-2">Kosh doesn’t have the list yet.</p>
      )}
      <ol className="list-decimal space-y-1.5 pl-5 text-[14px] leading-relaxed text-ink-2">
        <li>On nseindia.com, open Indices → NIFTY500 SHARIAH.</li>
        <li>Tap Download (.csv) under the list of stocks.</li>
        <li>Choose the file here.</li>
      </ol>
      <p className="px-1 text-[12px] text-ink-3">Or ask your AI agent: it can fetch the list in its browser and send it to Kosh.</p>
      <Field label="List as of">
        <TextInput type="date" value={asOf} max={ymd(new Date())} onChange={(e) => setAsOf(e.target.value)} />
      </Field>
      <input ref={file} type="file" accept=".csv,text/csv" className="hidden" onChange={(e) => pick(e.target.files?.[0])} />
      <Button size="lg" className="w-full" loading={up.isPending} icon={<FileUp className="size-5" />} onClick={() => file.current?.click()}>
        Choose the CSV
      </Button>
    </div>
  )
}

function TradebookForm() {
  const file = useRef<HTMLInputElement>(null)
  const imp = useImportTradebook()
  const pick = async (f: File | undefined) => {
    if (!f) return
    if (f.size > 4 << 20) return toast.error('That file is over 4 MB: download one year at a time')
    imp.mutate(await f.text(), {
      onSuccess: (r) => {
        haptic(12)
        const parts = [`${r.added} ${r.added === 1 ? 'trade' : 'trades'} added`]
        if (r.duplicates) parts.push(`${r.duplicates} already here`)
        if (r.ignored) parts.push(`${r.ignored} F&O or other skipped`)
        toast.success(parts.join(', '), { description: r.problems[0] })
        closeInvestSheet()
      },
      onError: (e) => toast.error(errorMessage(e)),
    })
  }
  return (
    <div className="space-y-4">
      <ol className="list-decimal space-y-1.5 pl-5 text-[14px] leading-relaxed text-ink-2">
        <li>Open console.zerodha.com → Reports → Tradebook.</li>
        <li>Pick Equity (and Mutual funds, separately), a date range of up to a year, and download the CSV.</li>
        <li>Choose the file here. Importing the same file twice adds nothing.</li>
      </ol>
      <p className="px-1 text-[12px] text-ink-3">Trades are your history. What you hold now comes from syncing with Zerodha, which also covers bonuses and splits that a tradebook misses.</p>
      <input ref={file} type="file" accept=".csv,text/csv" className="hidden" onChange={(e) => pick(e.target.files?.[0])} />
      <Button size="lg" className="w-full" loading={imp.isPending} icon={<FileUp className="size-5" />} onClick={() => file.current?.click()}>
        Choose the CSV
      </Button>
    </div>
  )
}

function WatchForm() {
  const [kind, setKind] = useState<AssetKind>('stock')
  const [symbol, setSymbol] = useState('')
  const [name, setName] = useState('')
  const [note, setNote] = useState('')
  const watch = useWatch()
  return (
    <div className="space-y-4">
      <AssetFields symbol={symbol} setSymbol={setSymbol} name={name} setName={setName} kind={kind} setKind={setKind} />
      <Field label="Why">
        <TextInput value={note} onChange={(e) => setNote(e.target.value)} placeholder="Low debt, steady growth…" maxLength={280} />
      </Field>
      <p className="px-1 text-[12px] text-ink-3">Your AI agent can research what you watch: ask it to check whether each one is halal by TASIS.</p>
      <Button
        size="lg"
        className="w-full"
        loading={watch.isPending}
        onClick={() => {
          if (!symbol && !name) return toast.error('Which one?')
          watch.mutate(
            { symbol: kind === 'fund' ? '' : symbol, name, kind, note },
            {
              onSuccess: () => {
                haptic(12)
                toast.success('Watching it')
                closeInvestSheet()
              },
              onError: (e) => toast.error(errorMessage(e)),
            },
          )
        }}
      >
        Watch
      </Button>
    </div>
  )
}

export function UnwatchButton({ assetId }: { assetId: number }) {
  const un = useUnwatch()
  return (
    <button aria-label="Stop watching" onClick={() => un.mutate(assetId, { onSuccess: () => toast.success('Taken off') })} className="press grid size-8 place-items-center rounded-full text-ink-3">
      <Minus className="size-4" />
    </button>
  )
}
