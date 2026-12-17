import { useMutation, useQuery } from '@tanstack/react-query'
import { api } from './api'
import { invalidateMoney, queryClient } from './queries'

// Invest, part one: the money plan, goals, gold and silver, and zakat.
// Amounts are paise; metal weights milligrams; fineness parts per thousand.

export type InvestBucket = { key: string; name: string; percent: number }

export type InvestPlan = {
  emergencyMonths: number
  emergencyAccountId: number | null
  buckets: InvestBucket[]
  zakatOn: string | null
  nisab: 'silver' | 'gold'
  stockZakat: 'market' | 'zakatable'
}

export type InvestGoal = { id: number; name: string; target: number; targetOn: string | null; saved: number; archived: boolean; monthly: number | null }

export type Metal = 'gold' | 'silver'

export type InvestMetal = {
  id: number
  metal: Metal
  name: string
  weightMg: number
  fineness: number
  boughtOn: string | null
  cost: number
  soldOn: string | null
  note: string
  createdAt: string
  value: number | null
}

export type MetalRate = { metal: Metal; perGram: number; onDate: string; source: string; daysOld: number }

export type ZakatLine = { label: string; amount: number; kind: 'asset' | 'debt'; note?: string }

export type ZakatPaid = { id: number; dueOn: string; amount: number; paidOn: string; transactionId: number | null; net: number; nisab: number | null; lines: ZakatLine[] }

export type Zakat = {
  dueOn: string | null
  daysLeft: number | null
  nisabBasis: Metal
  nisab: number | null
  rateMissing: Metal[]
  lines: ZakatLine[]
  assets: number
  debts: number
  net: number
  aboveNisab: boolean | null
  zakat: number
  paid: ZakatPaid[]
  note: string
}

export type InvestMonth = { from: string; to: string; complete: boolean; income: number; spent: number; saved: number }

export type Invest = {
  today: string
  plan: InvestPlan
  months: InvestMonth[]
  average: { months: number; income: number; spent: number; saved: number } | null
  canInvest: number
  emergency: { months: number; target: number; have: number | null; short: number | null; account: { id: number; name: string } | null }
  split: { key: string; name: string; percent: number; amount: number }[]
  goals: InvestGoal[]
  metals: InvestMetal[]
  rates: { gold: MetalRate | null; silver: MetalRate | null }
  holdings: HoldingTotals
  zakat: Zakat
  purify: PurifySummary
}

export type PurifySummary = { toPurify: number; owed: number; given: number; unknownCount: number; thisYear: number; count: number }

// ---- Shares and funds ----

export type AssetKind = 'stock' | 'etf' | 'fund'

export type Asset = { id: number; isin: string | null; symbol: string; exchange: string; name: string; kind: AssetKind }

export type Verdict = 'halal' | 'not_halal' | 'doubtful' | 'unknown'

export type ShariahBrief = { verdict: Verdict; reason: string }

export type Holding = Asset & { broker: 'own' | 'zerodha'; qty: number; cost: number; value: number | null; pricedOn: string | null; shariah?: ShariahBrief }

export type HoldingTotals = { count: number; cost: number; value: number; unpriced: number; halal?: number; flagged?: number }

export type Holdings = {
  holdings: Holding[]
  totals: HoldingTotals
  zerodha: { configured: boolean; sync: { syncedAt: string; holdings: number; note: string } | null }
  watch: (Asset & { note: string; addedAt: string; price: number | null; priceOn: string | null; shariah?: ShariahBrief })[]
}

export type Trade = { id: number; asset: Asset; broker: string; side: 'buy' | 'sell'; qty: number; amount: number; charges: number; tradedOn: string; source: string; note: string }

export type TradebookResult = { added: number; duplicates: number; ignored: number; problems: string[] }

export function useHoldings(enabled = true) {
  return useQuery({ queryKey: ['invest', 'holdings'], queryFn: () => api<Holdings>('GET', '/api/invest/holdings'), enabled })
}

export function useTrades(assetId: number) {
  return useQuery({ queryKey: ['invest', 'trades', assetId], queryFn: () => api<Trade[]>('GET', `/api/invest/trades?asset=${assetId}`) })
}

export function useAddTrade() {
  return useMutation({ mutationFn: (body: Record<string, unknown>) => api<{ id: number; assetId: number }>('POST', '/api/invest/trades', body), onSuccess: refresh })
}

export function useDeleteTrade() {
  return useMutation({ mutationFn: (id: number) => api('DELETE', `/api/invest/trades/${id}`), onSuccess: refresh })
}

export function useImportTradebook() {
  return useMutation({ mutationFn: (csv: string) => api<TradebookResult>('POST', '/api/invest/tradebook', { csv }), onSuccess: refresh })
}

export function useWatch() {
  return useMutation({ mutationFn: (body: Record<string, unknown>) => api('POST', '/api/invest/watch', body), onSuccess: refresh })
}

export function useUnwatch() {
  return useMutation({ mutationFn: (assetId: number) => api('DELETE', `/api/invest/watch/${assetId}`), onSuccess: refresh })
}

export type ScreenRatio = { key: string; label: string; value: number; limit: number; pass: boolean }
export type ScreenResult = { method: 'tasis' | 'aaoifi'; pass: boolean | null; ratios: ScreenRatio[]; note?: string }
export type Figure = { value: number; source: string; location?: string; quote?: string }

export type ShariahStatus = ShariahBrief & {
  index: { name: string; asOf: string; member: boolean; industry?: string } | null
  tasis: ScreenResult | null
  aaoifi: ScreenResult | null
  figures: {
    id: number
    periodEnd: string
    basis: string
    figures: Record<string, Figure>
    by: string
    note: string
    at: string
    checked?: 'pending' | 'agreed' | 'disagreed'
    checkNote?: string
    fileCheck?: string
    golden?: boolean
  } | null
  business: {
    id: number
    verdict: string
    summary: string
    segments: { name: string; share: number | null; permissible: boolean | null }[]
    sources: string[]
    by: string
    at: string
  } | null
  purify: number | null
  disagreement?: string
}

export type Indicators = {
  price: number
  onDate: string
  sessions: number
  change: number | null
  sma50: number | null
  sma200: number | null
  rsi14: number | null
  high52: number | null
  low52: number | null
  fromHigh: number | null
  volatility: number | null
  return1y: number | null
}

export type StockView = {
  asset: Asset
  listing: { symbol: string; name: string; series: string; exchange: string; lastOn: string } | null
  indicators: Indicators | null
  shariah: ShariahStatus | null
  versions: { id: number; periodEnd: string; basis: string; by: string; at: string; checked?: string }[]
  held: Holding | null
  watched: boolean
  chart: { d: string; p: number }[]
  notes: ResearchNote[]
  tasks: ResearchTask[]
  dividends: Dividend[]
  zakatAs: ZakatAs
}

/** The figures Kosh takes from a company's accounts, as people say them. */
export const figureLabels: Record<string, string> = {
  total_assets: 'Total assets',
  interest_bearing_debt: 'Interest-bearing debt',
  interest_income: 'Interest income',
  total_income: 'Total income',
  receivables: 'Receivables',
  cash_and_bank: 'Cash and bank',
  inventories: 'Inventories',
  interest_bearing_investments: 'Interest-bearing investments',
  other_non_permissible_income: 'Other income that isn’t permissible',
  shares_outstanding: 'Shares outstanding',
}

// ---- Dividends and purification ----

export type Dividend = {
  id: number
  asset: Asset
  receivedOn: string
  amount: number
  tds: number
  txId: number | null
  purifyPct: number | null
  purify: number | null
  by: string
  note: string
}

export type DividendSuggestion = { txId: number; occurredAt: string; amount: number; text: string; assetId: number | null; symbol?: string }

export type Dividends = {
  dividends: Dividend[]
  owed: number
  given: number
  toPurify: number
  unknownCount: number
  unknownAmount: number
  thisYear: number
  suggested: DividendSuggestion[]
}

export function useDividends(enabled = true) {
  return useQuery({ queryKey: ['invest', 'dividends'], queryFn: () => api<Dividends>('GET', '/api/invest/dividends'), enabled })
}

export function useAddDividend() {
  return useMutation({
    mutationFn: (body: Record<string, unknown>) => api<Dividends>('POST', '/api/invest/dividends', body),
    onSuccess: () => {
      refresh()
      invalidateMoney()
    },
  })
}

export function useDeleteDividend() {
  return useMutation({ mutationFn: (id: number) => api<Dividends>('DELETE', `/api/invest/dividends/${id}`), onSuccess: refresh })
}

export function usePurify() {
  return useMutation({
    mutationFn: (body: { amount: number; accountId: number; occurredAt: string; note?: string }) => api<Dividends>('POST', '/api/invest/purify', body),
    onSuccess: () => {
      refresh()
      invalidateMoney()
    },
  })
}

// ---- Research: tasks for agents, their notes, and how each agent does ----

export type TaskKind = 'fundamentals' | 'business_activity' | 'verify' | 'results_review' | 'news_scan' | 'thesis' | 'trial'

export const taskKinds: Record<TaskKind, string> = {
  fundamentals: 'Figures',
  business_activity: 'Business review',
  verify: 'Second reading',
  results_review: 'Results review',
  news_scan: 'News scan',
  thesis: 'Thesis',
  trial: 'Trial reading',
}

export type ResearchTask = {
  id: number
  asset: Asset
  kind: TaskKind
  why: string
  priority: number
  status: 'open' | 'claimed' | 'accepted' | 'cancelled'
  needs: string
  periodEnd?: string
  claimedBy?: string
  leaseUntil?: string
  attempts: number
  result?: string
  createdBy: string
  createdAt: string
  doneAt?: string
}

export type NewsEvent = { date: string; headline: string; source: string; impact: 'positive' | 'negative' | 'neutral'; shariah: boolean }
export type ThesisCheck = { condition: string; hit: boolean; why: string }

export type ResearchNote = {
  id: number
  kind: TaskKind
  summary: string
  body: { sell_if?: string[]; risks?: string[]; events?: NewsEvent[]; changes?: string[]; thesis_check?: ThesisCheck[]; period_end?: string }
  sources: string[]
  by: string
  playbook: string
  at: string
}

export type AgentQuality = {
  agent: string
  claimed: number
  accepted: number
  rejected: number
  released: number
  expired: number
  reasons: Record<string, number>
  listDisagree: number
  lastAt: string
}

export type TaskEvent = { taskId: number; kind: TaskKind; symbol: string; agent: string; event: string; reason: string; detail: string; at: string }

export type ResearchUpload = { id: number; taskId: number | null; agent: string; about: string; name: string; type: string; size: number; at: string }

export type Trial = { agent: string; symbol: string; playbook: string; passed: boolean | null; stopped: boolean; detail: string; at: string; doneAt: string | null }

export type Research = {
  open: ResearchTask[]
  done: ResearchTask[]
  events: TaskEvent[]
  agents: AgentQuality[]
  uploads: ResearchUpload[]
  trials: Trial[]
  golden: number
  playbook: string
}

export function useMarkGolden(assetId: number) {
  return useMutation({
    mutationFn: (body: { id: number; golden: boolean }) => api<StockView>('POST', `/api/invest/fundamentals/${body.id}/golden`, { golden: body.golden }),
    onSuccess: (data) => {
      queryClient.setQueryData(['invest', 'stock', assetId], data)
      refresh()
    },
  })
}

export type ZakatAs = '' | 'long' | 'trade'

export function useZakatAs(assetId: number) {
  return useMutation({ mutationFn: (zakat: ZakatAs) => api('PUT', `/api/invest/assets/${assetId}/zakat`, { zakat }), onSuccess: refresh })
}

export function useResearch(enabled = true) {
  return useQuery({ queryKey: ['invest', 'research'], queryFn: () => api<Research>('GET', '/api/invest/research'), enabled })
}

export function useRequestResearch() {
  return useMutation({
    mutationFn: (body: { symbol?: string; assetId?: number; kinds?: TaskKind[] }) =>
      api<{ assetId: number; stock: string; tasks: number[]; added: TaskKind[] }>('POST', '/api/invest/research', body),
    onSuccess: refresh,
  })
}

export function useCancelTask() {
  return useMutation({ mutationFn: (id: number) => api('POST', `/api/invest/research/tasks/${id}/cancel`), onSuccess: refresh })
}

export type IndexLists = {
  nifty500: { asOf: string; members: number } | null
  shariah: { asOf: string; members: number; source: string; by: string } | null
  pricesOn: string
}

export function useStock(id: number) {
  return useQuery({ queryKey: ['invest', 'stock', id], queryFn: () => api<StockView>('GET', `/api/invest/assets/${id}`) })
}

export function useIndexLists() {
  return useQuery({ queryKey: ['invest', 'index-lists'], queryFn: () => api<IndexLists>('GET', '/api/invest/index-lists') })
}

export function useUploadIndexList() {
  return useMutation({
    mutationFn: (body: { csv: string; asOf: string; source?: string }) =>
      api<{ members: number; changed: boolean; unknown: string[]; notInNifty500: string[] }>('POST', '/api/invest/index-lists', body),
    onSuccess: refresh,
  })
}

/** How a verdict looks: words and a tone. */
export const verdicts: Record<Verdict, { label: string; tone: string }> = {
  halal: { label: 'Halal', tone: 'bg-pos/12 text-pos' },
  not_halal: { label: 'Not halal', tone: 'bg-neg/12 text-neg' },
  doubtful: { label: 'Doubtful', tone: 'bg-warn/12 text-warn' },
  unknown: { label: 'Not checked', tone: 'bg-surface-2 text-ink-3' },
}

export const assetKinds: Record<AssetKind, string> = { stock: 'Stock', etf: 'ETF', fund: 'Mutual fund' }

export const assetLabel = (a: Pick<Asset, 'symbol' | 'name'>) => a.symbol || a.name

export const units = (n: number) => n.toLocaleString('en-IN', { maximumFractionDigits: 3 })

export function useInvest(enabled = true) {
  return useQuery({ queryKey: ['invest'], queryFn: () => api<Invest>('GET', '/api/invest'), enabled })
}

const refresh = () => queryClient.invalidateQueries({ queryKey: ['invest'] })

function setInvest(data: Invest) {
  queryClient.setQueryData(['invest'], data)
}

export function useSavePlan() {
  return useMutation({ mutationFn: (body: Partial<InvestPlan>) => api<Invest>('PUT', '/api/invest/plan', body), onSuccess: setInvest })
}

export function useSaveRate() {
  return useMutation({ mutationFn: (body: { metal: Metal; perGram: number; source?: string }) => api<Invest>('PUT', '/api/invest/rates', body), onSuccess: setInvest })
}


export function useSaveMetal() {
  return useMutation({
    mutationFn: ({ id, body }: { id?: number; body: Record<string, unknown> }) =>
      id ? api<InvestMetal>('PATCH', `/api/invest/metals/${id}`, body) : api<InvestMetal>('POST', '/api/invest/metals', body),
    onSuccess: refresh,
  })
}

export function useSaveGoal() {
  return useMutation({
    mutationFn: ({ id, body }: { id?: number; body: Record<string, unknown> }) =>
      id ? api<InvestGoal>('PATCH', `/api/invest/goals/${id}`, body) : api<InvestGoal>('POST', '/api/invest/goals', body),
    onSuccess: refresh,
  })
}

export function useDeleteInvest(what: 'metals' | 'goals') {
  return useMutation({ mutationFn: (id: number) => api('DELETE', `/api/invest/${what}/${id}`), onSuccess: refresh })
}

export function usePayZakat() {
  return useMutation({
    mutationFn: (body: { amount: number; accountId: number; occurredAt: string; note?: string }) => api<Invest>('POST', '/api/invest/zakat/pay', body),
    onSuccess: (data) => {
      setInvest(data)
      invalidateMoney()
    },
  })
}

// ---- Words and numbers ----

export const purities: Record<Metal, { value: number; label: string }[]> = {
  gold: [
    { value: 999, label: '24K (999)' },
    { value: 916, label: '22K (916)' },
    { value: 750, label: '18K (750)' },
    { value: 585, label: '14K (585)' },
  ],
  silver: [
    { value: 999, label: 'Fine (999)' },
    { value: 925, label: 'Sterling (925)' },
    { value: 800, label: '800' },
  ],
}

export function purityLabel(metal: Metal, fineness: number): string {
  return purities[metal].find((p) => p.value === fineness)?.label ?? String(fineness)
}

export const grams = (mg: number) => `${(mg / 1000).toLocaleString('en-IN', { maximumFractionDigits: 3 })} g`

export const metalIcon: Record<Metal, string> = { gold: '🪙', silver: '🥈' }

/** Days from today to a date, like "in 12 days", "today", "3 days ago". */
export function daysWords(n: number): string {
  if (n === 0) return 'today'
  if (n === 1) return 'tomorrow'
  if (n === -1) return 'yesterday'
  return n > 0 ? `in ${n} days` : `${-n} days ago`
}
