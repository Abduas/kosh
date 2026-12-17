import { ChevronRight, Plus, RefreshCw, Settings as SettingsIcon, SlidersHorizontal } from 'lucide-react'
import { format, parseISO } from 'date-fns'
import { useEffect, type ReactNode } from 'react'
import { toast } from 'sonner'
import { UnwatchButton, VerdictBadge } from '../components/InvestForms'
import { BigAmount } from '../components/Money'
import { Button, Card, EmptyState, Glyph, IconButton, ProgressBar, SectionTitle, Skeleton, cn } from '../components/ui'
import { money, shortDate } from '../lib/format'
import { assetKinds, assetLabel, daysWords, grams, metalIcon, purityLabel, units, useDividends, useHoldings, useIndexLists, useInvest, useResearch, type Invest, type Metal } from '../lib/invest'
import { haptic } from '../lib/look'
import { clearParam, navigate, useLocation } from '../lib/router'
import { openInvestSheet } from '../lib/store'
import { SpaceSwitch } from './Garage'

// Invest: what to put away each month and where, goals, gold and silver,
// and zakat. Worked out from your own records; nothing here is advice from
// a market.

function Header() {
  return (
    <header className="flex items-center justify-between pt-1">
      <span className="size-10" />
      <SpaceSwitch space="invest" />
      <IconButton label="Settings" onClick={() => navigate('/settings')} className="md:invisible">
        <SettingsIcon className="size-[21px]" />
      </IconButton>
    </header>
  )
}

function Hero({ label, value, sub }: { label: string; value: ReactNode; sub?: ReactNode }) {
  return (
    <section className="flex flex-col items-center pb-7 pt-3 text-center">
      <p className="rounded-full bg-surface px-3 py-1 text-[13px] font-medium text-ink-2">{label}</p>
      <div className="mt-3 font-rounded text-[54px] font-medium leading-none tracking-[-0.02em]">{value}</div>
      {sub && <p className="mt-3 max-w-[320px] text-[14px] font-medium text-ink-3">{sub}</p>}
    </section>
  )
}

function Rows({ children }: { children: ReactNode[] }) {
  const list = children.filter(Boolean)
  if (!list.length) return null
  return (
    <div className="overflow-hidden rounded-[22px] bg-surface shadow-card">
      {list.map((c, i) => (
        <div key={i}>
          {i > 0 && <div className="ml-4 h-px bg-line" />}
          {c}
        </div>
      ))}
    </div>
  )
}

function Row({ left, sub, right, rightSub, onClick, icon }: { left: ReactNode; sub?: ReactNode; right?: ReactNode; rightSub?: ReactNode; onClick?: () => void; icon?: ReactNode }) {
  const body = (
    <>
      {icon}
      <span className="min-w-0 flex-1">
        <span className="block truncate text-[15px] font-medium">{left}</span>
        {sub && <span className="block truncate text-[12px] text-ink-3">{sub}</span>}
      </span>
      {(right || rightSub) && (
        <span className="shrink-0 text-right">
          {right && <span className="block text-[15px] font-semibold tnum">{right}</span>}
          {rightSub && <span className="block text-[12px] text-ink-3">{rightSub}</span>}
        </span>
      )}
      {onClick && <ChevronRight className="size-4 shrink-0 text-ink-3" />}
    </>
  )
  const cls = 'flex w-full items-center gap-3 px-4 py-3 text-left'
  return onClick ? (
    <button onClick={() => { haptic(5); onClick() }} className={cn(cls, 'press')}>
      {body}
    </button>
  ) : (
    <div className={cls}>{body}</div>
  )
}

function AddRow({ label, onClick }: { label: string; onClick: () => void }) {
  return (
    <button onClick={onClick} className="press flex w-full items-center justify-center gap-1.5 rounded-[20px] py-3 text-[14px] font-semibold text-accent">
      <Plus className="size-4" strokeWidth={2.6} /> {label}
    </button>
  )
}

function Loading() {
  return <Skeleton className="mt-16 h-64 w-full rounded-[22px]" />
}

// ---- Plan: the first screen ----

export function InvestHome() {
  const inv = useInvest().data
  return (
    <div>
      <Header />
      {!inv ? (
        <Loading />
      ) : (
        <>
          <Hero
            label="You can invest"
            value={<BigAmount value={inv.canInvest} />}
            sub={
              inv.average
                ? `a month · what you saved on average over the last ${inv.average.months === 1 ? 'month' : `${inv.average.months} months`}`
                : 'Once a month of income and spending is in Money, Kosh works out what you can put away.'
            }
          />
          {inv.average && inv.canInvest === 0 && (
            <Card className="mb-4 px-4 py-3.5 text-[14px] leading-relaxed text-ink-2">
              Lately you’ve spent about what you earn ({money(inv.average.spent)} of {money(inv.average.income)} a month). Start with the emergency fund, even a little.
            </Card>
          )}

          <SectionTitle
            title="Put it here"
            action={
              <button onClick={() => openInvestSheet({ kind: 'plan' })} className="press flex items-center gap-1 text-[14px] font-semibold text-accent">
                <SlidersHorizontal className="size-4" /> Plan
              </button>
            }
          />
          <Rows>
            {inv.split.map((s) => (
              <Row key={s.key} left={s.name} sub={s.key === 'emergency' ? 'First, until it’s full' : `${s.percent}%`} right={money(s.amount)} />
            ))}
          </Rows>

          <SectionTitle title="Emergency fund" />
          <EmergencyCard inv={inv} />

          <div className="mt-4 grid grid-cols-2 gap-2.5">
            <Tile
              icon="📊"
              color="#3B82F6"
              title="Shares & funds"
              value={inv.holdings.count ? money(inv.holdings.value) : 'None yet'}
              sub={
                inv.holdings.count
                  ? [`${inv.holdings.count} ${inv.holdings.count === 1 ? 'holding' : 'holdings'}`, inv.holdings.flagged ? `${inv.holdings.flagged} to look at` : inv.holdings.halal ? `${inv.holdings.halal} halal` : '']
                      .filter(Boolean)
                      .join(' · ')
                  : 'Sync Zerodha or add'
              }
              to="/invest/holdings"
            />
            <Tile
              icon="🎯"
              color="#7C5CFF"
              title="Goals"
              value={goalsMonthly(inv) ? money(goalsMonthly(inv)) : `${inv.goals.filter((g) => !g.archived).length || 'No'} goals`}
              sub={goalsMonthly(inv) ? 'a month to stay on track' : 'Hajj, a bike, a home'}
              to="/invest/goals"
            />
            <Tile
              icon="🌙"
              color="#059669"
              title="Zakat"
              value={inv.zakat.zakat > 0 ? money(inv.zakat.zakat) : inv.zakat.rateMissing.length ? 'Add rates' : 'Below nisab'}
              sub={inv.zakat.daysLeft != null ? `Due ${daysWords(inv.zakat.daysLeft)}` : 'Set your zakat day'}
              to="/invest/zakat"
            />
            <Tile icon="🪙" color="#EAB308" title="Gold & silver" value={metalTotal(inv) != null ? money(metalTotal(inv)!) : `${inv.metals.filter((m) => !m.soldOn).length} pieces`} sub={rateAge(inv)} to="/invest/gold" />
          </div>

          {inv.purify.toPurify > 0 && (
            <Card className="mt-2.5">
              <button onClick={() => openInvestSheet({ kind: 'dividends' })} className="press flex w-full items-center gap-3 px-4 py-3.5 text-left">
                <Glyph icon="🤲" color="#0EA5E9" size={36} />
                <span className="min-w-0 flex-1">
                  <span className="block text-[15px] font-semibold">{money(inv.purify.toPurify)} to purify</span>
                  <span className="block truncate text-[12px] text-ink-3">The share of your dividends from income that isn’t permissible</span>
                </span>
                <ChevronRight className="size-4 text-ink-3" />
              </button>
            </Card>
          )}

          <SectionTitle title="Month by month" />
          <Rows>
            {inv.months.map((m) => (
              <Row
                key={m.from}
                left={format(parseISO(m.from), 'MMMM') + (m.complete ? '' : ' so far')}
                sub={`${money(m.income)} in · ${money(m.spent)} out`}
                right={<span className={m.saved < 0 ? 'text-neg' : m.saved > 0 ? 'text-pos' : ''}>{money(m.saved, { sign: m.saved !== 0 })}</span>}
              />
            ))}
          </Rows>
          <p className="px-4 pt-2 text-[12px] leading-relaxed text-ink-3">Spending here is expenses only: moving money between your own accounts, and lending, aren’t counted.</p>
        </>
      )}
    </div>
  )
}

function goalsMonthly(inv: Invest): number {
  return inv.goals.filter((g) => !g.archived).reduce((s, g) => s + (g.monthly ?? 0), 0)
}

function metalTotal(inv: Invest): number | null {
  const held = inv.metals.filter((m) => !m.soldOn)
  if (!held.length || held.some((m) => m.value == null)) return null
  return held.reduce((s, m) => s + (m.value ?? 0), 0)
}

function rateAge(inv: Invest): string {
  const r = inv.rates.gold
  if (!r) return 'No rate yet'
  return r.daysOld === 0 ? 'Rate from today' : `Rate ${r.daysOld} ${r.daysOld === 1 ? 'day' : 'days'} old`
}

function Tile({ icon, color, title, value, sub, to }: { icon: string; color: string; title: string; value: string; sub: string; to: string }) {
  return (
    <button onClick={() => { haptic(6); navigate(to) }} className="press flex flex-col items-start gap-2 rounded-[22px] bg-surface p-3.5 text-left shadow-card">
      <Glyph icon={icon} color={color} size={36} />
      <span className="min-w-0">
        <span className="block text-[12px] font-medium text-ink-3">{title}</span>
        <span className="block truncate text-[17px] font-semibold tracking-tight tnum">{value}</span>
        <span className="block truncate text-[12px] text-ink-3">{sub}</span>
      </span>
    </button>
  )
}

function EmergencyCard({ inv }: { inv: Invest }) {
  const e = inv.emergency
  if (!e.account) {
    return (
      <Card className="flex items-center gap-3 px-4 py-3.5">
        <Glyph icon="🛟" color="#0EA5E9" />
        <div className="min-w-0 flex-1">
          <p className="text-[15px] font-semibold">Where is your emergency fund?</p>
          <p className="text-[13px] text-ink-3">{e.target ? `${e.months} months of spending is ${money(e.target)}.` : `Keep ${e.months} months of spending aside.`} Pick the account it’s in.</p>
        </div>
        <Button size="sm" variant="secondary" onClick={() => openInvestSheet({ kind: 'plan' })}>
          Pick
        </Button>
      </Card>
    )
  }
  const have = e.have ?? 0
  return (
    <Card className="px-4 py-3.5">
      <div className="flex items-baseline justify-between gap-3">
        <p className="text-[15px] font-semibold">{e.account.name}</p>
        <p className="text-[13px] text-ink-3 tnum">
          {money(have)} of {money(e.target)}
        </p>
      </div>
      <ProgressBar value={have} max={Math.max(e.target, 1)} color={e.short ? '#0EA5E9' : '#22C55E'} className="mt-2.5" />
      <p className="mt-2 text-[13px] text-ink-3">{e.short ? `${money(e.short)} to go for ${e.months} months of spending` : `Full: ${e.months} months of spending is covered`}</p>
    </Card>
  )
}

// ---- Goals ----

export function InvestGoals() {
  const inv = useInvest().data
  const goals = inv?.goals ?? []
  const active = goals.filter((g) => !g.archived)
  const done = goals.filter((g) => g.archived)
  return (
    <div>
      <Header />
      {!inv ? (
        <Loading />
      ) : (
        <>
          <Hero
            label="Goals need"
            value={<BigAmount value={active.reduce((s, g) => s + (g.monthly ?? 0), 0)} />}
            sub={active.length ? 'a month to reach them on time' : undefined}
          />
          {active.length === 0 ? (
            <Card>
              <EmptyState icon={<span className="text-[28px]">🎯</span>} title="Saving for something?" body="Hajj, a bike, a home. Add how much and by when, and Kosh works out what to put aside each month." action={<Button onClick={() => openInvestSheet({ kind: 'goal' })}>Add a goal</Button>} />
            </Card>
          ) : (
            <div className="space-y-2.5">
              {active.map((g) => (
                <button key={g.id} onClick={() => openInvestSheet({ kind: 'goal', editing: g })} className="press block w-full rounded-[22px] bg-surface px-4 py-3.5 text-left shadow-card">
                  <div className="flex items-baseline justify-between gap-3">
                    <p className="truncate text-[16px] font-semibold">{g.name}</p>
                    <p className="shrink-0 text-[13px] text-ink-3 tnum">
                      {money(g.saved)} of {money(g.target)}
                    </p>
                  </div>
                  <ProgressBar value={g.saved} max={g.target} color="#7C5CFF" className="mt-2.5" />
                  <p className="mt-2 text-[13px] text-ink-3">
                    {g.saved >= g.target ? 'Reached' : g.monthly != null ? `${money(g.monthly)} a month${g.targetOn ? ` until ${shortDate(g.targetOn)}` : ''}` : `${money(g.target - g.saved)} to go`}
                  </p>
                </button>
              ))}
              <AddRow label="Add a goal" onClick={() => openInvestSheet({ kind: 'goal' })} />
            </div>
          )}
          {done.length > 0 && (
            <>
              <SectionTitle title="Done or dropped" />
              <Rows>
                {done.map((g) => (
                  <Row key={g.id} left={g.name} right={money(g.target)} onClick={() => openInvestSheet({ kind: 'goal', editing: g })} />
                ))}
              </Rows>
            </>
          )}
        </>
      )}
    </div>
  )
}

// ---- Gold and silver ----

export function InvestGold() {
  const inv = useInvest().data
  const held = inv?.metals.filter((m) => !m.soldOn) ?? []
  const sold = inv?.metals.filter((m) => m.soldOn) ?? []
  const total = inv ? metalTotal(inv) : null
  const rateRow = (metal: Metal) => {
    const r = inv?.rates[metal]
    return (
      <Row
        key={metal}
        icon={<Glyph icon={metalIcon[metal]} color={metal === 'gold' ? '#EAB308' : '#94A3B8'} size={36} />}
        left={`${metal === 'gold' ? 'Gold' : 'Silver'}, 1 g of 999`}
        sub={r ? `${r.daysOld === 0 ? 'Today' : shortDate(r.onDate)}${r.source ? ` · ${r.source}` : ''}` : 'Not added yet'}
        right={r ? money(r.perGram) : 'Add'}
        onClick={() => openInvestSheet({ kind: 'rate', metal })}
      />
    )
  }
  return (
    <div>
      <Header />
      {!inv ? (
        <Loading />
      ) : (
        <>
          <Hero
            label="Gold & silver"
            value={total != null ? <BigAmount value={total} /> : held.length ? '—' : <BigAmount value={0} />}
            sub={held.length ? (total != null ? 'worth today, by the metal in it' : 'Add today’s rate to see what it’s worth') : undefined}
          />
          <SectionTitle title="Today’s rates" />
          <Rows>{[rateRow('gold'), rateRow('silver')]}</Rows>
          <p className="px-4 pt-2 text-[12px] text-ink-3">Ask your AI agent “update today’s gold and silver rates in Kosh”, or add them here.</p>

          <SectionTitle title="What you own" />
          {held.length === 0 ? (
            <Card>
              <EmptyState icon={<span className="text-[28px]">🪙</span>} title="No gold or silver yet" body="Add jewellery, coins or bars with their weight and purity. They count toward zakat." action={<Button onClick={() => openInvestSheet({ kind: 'metal', metal: 'gold' })}>Add gold</Button>} />
            </Card>
          ) : (
            <>
              <Rows>
                {held.map((m) => (
                  <Row
                    key={m.id}
                    icon={<Glyph icon={metalIcon[m.metal]} color={m.metal === 'gold' ? '#EAB308' : '#94A3B8'} size={36} />}
                    left={m.name}
                    sub={`${grams(m.weightMg)} · ${purityLabel(m.metal, m.fineness)}${m.cost ? ` · paid ${money(m.cost)}` : ''}`}
                    right={m.value != null ? money(m.value) : undefined}
                    rightSub={m.value != null && m.cost ? <span className={m.value >= m.cost ? 'text-pos' : 'text-neg'}>{money(m.value - m.cost, { sign: true })}</span> : undefined}
                    onClick={() => openInvestSheet({ kind: 'metal', editing: m })}
                  />
                ))}
              </Rows>
              <AddRow label="Add gold or silver" onClick={() => openInvestSheet({ kind: 'menu' })} />
            </>
          )}
          {sold.length > 0 && (
            <>
              <SectionTitle title="Sold or given" />
              <Rows>
                {sold.map((m) => (
                  <Row key={m.id} left={m.name} sub={`${grams(m.weightMg)} · ${m.soldOn ? shortDate(m.soldOn) : ''}`} onClick={() => openInvestSheet({ kind: 'metal', editing: m })} />
                ))}
              </Rows>
            </>
          )}
        </>
      )}
    </div>
  )
}

// ---- Zakat ----

export function InvestZakat() {
  const inv = useInvest().data
  const z = inv?.zakat
  return (
    <div>
      <Header />
      {!inv || !z ? (
        <Loading />
      ) : (
        <>
          <Hero
            label={z.dueOn ? `Zakat · due ${shortDate(z.dueOn)}` : 'Zakat'}
            value={<BigAmount value={z.zakat} />}
            sub={
              z.rateMissing.length
                ? `Add today’s ${z.rateMissing.join(' and ')} rate to work it out.`
                : z.aboveNisab === false
                  ? `Your zakatable wealth (${money(z.net)}) is below nisab (${money(z.nisab ?? 0)}), so none is due.`
                  : `2.5% of ${money(z.net)}${z.daysLeft != null ? `, due ${daysWords(z.daysLeft)}` : ''}`
            }
          />

          <div className="mb-2 grid grid-cols-2 gap-2.5">
            {z.rateMissing.length ? (
              <Button size="lg" onClick={() => openInvestSheet({ kind: 'rate', metal: z.rateMissing[0] })}>
                Add {z.rateMissing[0]} rate
              </Button>
            ) : (
              <Button size="lg" onClick={() => openInvestSheet({ kind: 'pay-zakat', amount: z.zakat })}>
                I gave it
              </Button>
            )}
            <Button size="lg" variant="secondary" onClick={() => openInvestSheet({ kind: 'zakat-settings' })}>
              {z.dueOn ? 'Settings' : 'Set your day'}
            </Button>
          </div>

          <SectionTitle title="Counts toward it" />
          <Rows>
            {z.lines
              .filter((l) => l.kind === 'asset')
              .map((l) => (
                <Row key={l.label} left={l.label} sub={l.note} right={money(l.amount)} />
              ))}
          </Rows>
          {z.lines.some((l) => l.kind === 'debt') && (
            <>
              <SectionTitle title="Taken off" />
              <Rows>
                {z.lines
                  .filter((l) => l.kind === 'debt')
                  .map((l) => (
                    <Row key={l.label} left={l.label} sub={l.note} right={<span className="text-neg">−{money(l.amount)}</span>} />
                  ))}
              </Rows>
            </>
          )}
          <Rows>
            {[
              <Row key="net" left="Zakatable wealth" right={money(z.net)} />,
              <Row key="nisab" left={`Nisab · ${z.nisabBasis === 'silver' ? '612.36 g silver' : '87.48 g gold'}`} right={z.nisab != null ? money(z.nisab) : '—'} />,
            ]}
          </Rows>
          <p className="px-4 pt-3 text-[12px] leading-relaxed text-ink-3">{z.note}</p>

          {z.paid.length > 0 && (
            <>
              <SectionTitle title="Given before" />
              <Rows>
                {z.paid.map((p) => (
                  <Row key={p.id} left={`For ${shortDate(p.dueOn)}`} sub={`Given ${shortDate(p.paidOn)}`} right={money(p.amount)} />
                ))}
              </Rows>
            </>
          )}
        </>
      )}
    </div>
  )
}

// ---- Shares and funds ----

export function InvestHoldings() {
  const q = useHoldings()
  const h = q.data
  const { search } = useLocation()

  // Back from Zerodha's login.
  const kite = search.get('kite')
  useEffect(() => {
    if (!kite) return
    const n = Number(search.get('n') ?? 0)
    if (kite === 'ok') toast.success(`Synced with Zerodha: ${n} ${n === 1 ? 'holding' : 'holdings'}`)
    else if (kite === 'error') toast.error(search.get('msg') || 'Couldn’t sync with Zerodha')
    else if (kite === 'setup') toast('Connect Zerodha first: the steps are below')
    for (const p of ['kite', 'n', 'msg']) clearParam(p)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [kite])

  const gain = h ? h.totals.value - h.totals.cost : 0
  const sync = () => {
    haptic(8)
    // A full page visit: Zerodha's login, then back here.
    location.href = '/api/invest/kite/start'
  }

  return (
    <div>
      <Header />
      {!h ? (
        <Loading />
      ) : (
        <>
          <Hero
            label="Shares & funds"
            value={<BigAmount value={h.totals.value} />}
            sub={
              h.totals.count ? (
                <>
                  <span className={gain >= 0 ? 'text-pos' : 'text-neg'}>{money(gain, { sign: true })}</span> on {money(h.totals.cost)} put in
                  {h.totals.unpriced > 0 && ` · ${h.totals.unpriced} at cost until prices come in`}
                </>
              ) : undefined
            }
          />

          <ZerodhaCard z={h.zerodha} onSync={sync} />
          {h.holdings.some((x) => x.kind === 'stock') && <DividendsCard />}

          {h.holdings.length === 0 ? (
            <Card className="mt-4">
              <EmptyState
                icon={<span className="text-[28px]">📊</span>}
                title="What do you hold?"
                body="Sync with Zerodha to bring in your shares and Coin funds, or add what you hold elsewhere."
                action={<Button onClick={() => openInvestSheet({ kind: 'trade' })}>Add by hand</Button>}
              />
            </Card>
          ) : (
            <>
              <SectionTitle title="Holdings" />
              <Rows>
                {h.holdings.map((x) => {
                  const g = x.value != null ? x.value - x.cost : null
                  return (
                    <Row
                      key={`${x.broker}-${x.id}`}
                      left={
                        <span className="flex items-center gap-2">
                          <span className="truncate">{assetLabel(x)}</span>
                          {x.shariah && x.kind === 'stock' && <VerdictBadge verdict={x.shariah.verdict} />}
                        </span>
                      }
                      sub={`${units(x.qty)} ${x.kind === 'fund' ? 'units' : x.qty === 1 ? 'share' : 'shares'} · ${x.broker === 'zerodha' ? 'Zerodha' : assetKinds[x.kind]}`}
                      right={money(x.value ?? x.cost)}
                      rightSub={g != null ? <span className={g >= 0 ? 'text-pos' : 'text-neg'}>{money(g, { sign: true })}</span> : 'at cost'}
                      onClick={() => navigate(`/invest/holdings/${x.id}`)}
                    />
                  )
                })}
              </Rows>
              <AddRow label="Add shares or a fund" onClick={() => openInvestSheet({ kind: 'trade' })} />
            </>
          )}

          <SectionTitle title="Watching" />
          {h.watch.length === 0 ? (
            <Card className="px-4 py-3.5 text-[14px] text-ink-2">Stocks and funds you’re thinking of buying. Your AI agent can research them for you.</Card>
          ) : (
            <Rows>
              {h.watch.map((w) => (
                <div key={w.id} className="flex items-center gap-3 px-4 py-3">
                  <button
                    className="press min-w-0 flex-1 text-left"
                    onClick={() => {
                      haptic(5)
                      navigate(`/invest/holdings/${w.id}`)
                    }}
                  >
                    <span className="flex items-center gap-2 text-[15px] font-medium">
                      <span className="truncate">{assetLabel(w)}</span>
                      {w.shariah && w.kind === 'stock' && <VerdictBadge verdict={w.shariah.verdict} />}
                    </span>
                    <span className="block truncate text-[12px] text-ink-3">
                      {[w.price != null ? `₹${w.price.toLocaleString('en-IN', { maximumFractionDigits: 2 })}` : '', w.note || assetKinds[w.kind]].filter(Boolean).join(' · ')}
                    </span>
                  </button>
                  <UnwatchButton assetId={w.id} />
                </div>
              ))}
            </Rows>
          )}
          <AddRow label="Watch a stock or fund" onClick={() => openInvestSheet({ kind: 'watch' })} />
          <ShariahListCard />
          <ResearchCard />
          <div className="mt-2 flex justify-center">
            <button onClick={() => openInvestSheet({ kind: 'tradebook' })} className="press text-[13px] font-medium text-ink-3 underline-offset-2 hover:underline">
              Import a Zerodha tradebook
            </button>
          </div>
        </>
      )}
    </div>
  )
}

function DividendsCard() {
  const d = useDividends().data
  if (!d) return null
  const line =
    d.dividends.length === 0
      ? d.suggested.length
        ? `${d.suggested.length} in Money ${d.suggested.length === 1 ? 'looks' : 'look'} like ${d.suggested.length === 1 ? 'a dividend' : 'dividends'}`
        : 'Record them to know what to give away'
      : [d.thisYear > 0 && `${money(d.thisYear)} this financial year`, d.suggested.length > 0 && `${d.suggested.length} to add from Money`, d.unknownCount > 0 && `${d.unknownCount} wait for figures`].filter(Boolean).join(' · ') ||
        `${d.dividends.length} recorded`
  return (
    <Card className="mt-4">
      <button onClick={() => openInvestSheet({ kind: 'dividends' })} className="press flex w-full items-center gap-3 px-4 py-3.5 text-left">
        <Glyph icon="🤲" color="#0EA5E9" size={36} />
        <span className="min-w-0 flex-1">
          <span className="block text-[15px] font-semibold">{d.toPurify > 0 ? `${money(d.toPurify)} to purify` : 'Dividends'}</span>
          <span className="block truncate text-[12px] text-ink-3">{line}</span>
        </span>
        <ChevronRight className="size-4 text-ink-3" />
      </button>
    </Card>
  )
}

function ResearchCard() {
  const r = useResearch().data
  if (!r) return null
  const working = r.open.filter((t) => t.status === 'claimed')
  const last = r.events.find((e) => e.event === 'accepted')
  const line = [
    r.open.length ? `${r.open.length} ${r.open.length === 1 ? 'task' : 'tasks'} waiting` : 'Nothing waiting',
    working.length > 0 && `${working[0].claimedBy} working`,
    !working.length && last && `${last.agent} last finished ${shortDate(last.at.slice(0, 10))}`,
  ]
    .filter(Boolean)
    .join(' · ')
  return (
    <Card className="mt-3 flex items-center gap-3 px-4 py-3.5">
      <Glyph icon="🔎" color="#6366F1" />
      <button className="press min-w-0 flex-1 text-left" onClick={() => openInvestSheet({ kind: 'research' })}>
        <p className="text-[15px] font-semibold">Research by your agents</p>
        <p className="truncate text-[13px] text-ink-3">{line}</p>
      </button>
      <ChevronRight className="size-4 text-ink-3" />
    </Card>
  )
}

function ShariahListCard() {
  const l = useIndexLists().data
  if (!l) return null
  const s = l.shariah
  const old = s ? Date.now() - parseISO(s.asOf).getTime() > 45 * 86400000 : true
  return (
    <Card className="mt-4 flex items-center gap-3 px-4 py-3.5">
      <Glyph icon="☪️" color="#10B981" />
      <button className="press min-w-0 flex-1 text-left" onClick={() => openInvestSheet({ kind: 'shariah-list' })}>
        <p className="text-[15px] font-semibold">Shariah screening · TASIS</p>
        <p className="truncate text-[13px] text-ink-3">
          {s ? `Nifty500 Shariah list of ${shortDate(s.asOf)} · ${s.members} stocks` : 'Add the Nifty500 Shariah list'}
          {l.pricesOn && ` · prices of ${shortDate(l.pricesOn)}`}
        </p>
      </button>
      {old && (
        <Button size="sm" variant="secondary" onClick={() => openInvestSheet({ kind: 'shariah-list' })}>
          {s ? 'Update' : 'Add'}
        </Button>
      )}
    </Card>
  )
}

function ZerodhaCard({ z, onSync }: { z: { configured: boolean; sync: { syncedAt: string; holdings: number; note: string } | null }; onSync: () => void }) {
  if (!z.configured) {
    return (
      <Card className="px-4 py-3.5">
        <div className="flex items-center gap-3">
          <Glyph icon="🪁" color="#387ED1" />
          <div className="min-w-0 flex-1">
            <p className="text-[15px] font-semibold">Connect Zerodha</p>
            <p className="text-[13px] text-ink-3">Read-only: Kosh reads holdings and never places orders.</p>
          </div>
        </div>
        <ol className="mt-3 list-decimal space-y-1 pl-5 text-[13px] leading-relaxed text-ink-2">
          <li>At developers.kite.trade, create a Personal app (free).</li>
          <li>
            Set its redirect URL to <span className="break-all font-mono text-[12px]">{location.origin}/api/invest/kite/callback</span>
          </li>
          <li>In CraftIt, set KITE_API_KEY and KITE_API_SECRET for Kosh, then come back here.</li>
        </ol>
      </Card>
    )
  }
  const when = z.sync ? new Date(z.sync.syncedAt) : null
  const age = when ? Math.floor((Date.now() - when.getTime()) / 86400000) : null
  return (
    <Card className="flex items-center gap-3 px-4 py-3.5">
      <Glyph icon="🪁" color="#387ED1" />
      <div className="min-w-0 flex-1">
        <p className="text-[15px] font-semibold">Zerodha</p>
        <p className="truncate text-[13px] text-ink-3">
          {when ? `Synced ${age === 0 ? 'today' : age === 1 ? 'yesterday' : `${age} days ago`} · ${z.sync!.holdings} holdings` : 'Not synced yet'}
          {z.sync?.note && ` · ${z.sync.note}`}
        </p>
      </div>
      <Button size="sm" variant={when && age === 0 ? 'secondary' : 'primary'} icon={<RefreshCw className="size-4" />} onClick={onSync}>
        Sync
      </Button>
    </Card>
  )
}
