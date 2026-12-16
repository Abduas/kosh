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
  zakat: Zakat
}

export function useInvest(enabled = true) {
  return useQuery({ queryKey: ['invest'], queryFn: () => api<Invest>('GET', '/api/invest'), enabled })
}

function setInvest(data: Invest) {
  queryClient.setQueryData(['invest'], data)
}

export function useSavePlan() {
  return useMutation({ mutationFn: (body: Partial<InvestPlan>) => api<Invest>('PUT', '/api/invest/plan', body), onSuccess: setInvest })
}

export function useSaveRate() {
  return useMutation({ mutationFn: (body: { metal: Metal; perGram: number; source?: string }) => api<Invest>('PUT', '/api/invest/rates', body), onSuccess: setInvest })
}

const refresh = () => queryClient.invalidateQueries({ queryKey: ['invest'] })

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
