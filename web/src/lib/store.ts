import { useSyncExternalStore } from 'react'
import type { DocType, ItemKind, LogKind, ServiceRule, Transaction, TxKind, Vehicle, VehicleDoc, VehicleLog, WorkBill, WorkClient, WorkItem, WorkLogin, WorkPlan, WorkProject } from './api'
import type { DividendSuggestion, Holding, InvestGoal, InvestMetal, Metal } from './invest'
import type { UpiTarget } from './upi'

/** A minimal global store for UI state shared across screens. */
export function createStore<T>(initial: T) {
  let state = initial
  const listeners = new Set<() => void>()
  const subscribe = (l: () => void) => {
    listeners.add(l)
    return () => {
      listeners.delete(l)
    }
  }
  return {
    get: () => state,
    set(next: Partial<T> | ((s: T) => T)) {
      state = typeof next === 'function' ? next(state) : { ...state, ...next }
      listeners.forEach((l) => l())
    },
    subscribe,
    use<S>(select: (s: T) => S): S {
      return useSyncExternalStore(subscribe, () => select(state))
    },
  }
}

// ---- Privacy mode: blur every amount on screen ----

function readHidden(): boolean {
  try {
    return localStorage.getItem('kosh:hidden') === '1'
  } catch {
    return false
  }
}

export const privacy = createStore({ hidden: readHidden() })

export function togglePrivacy() {
  const hidden = !privacy.get().hidden
  privacy.set({ hidden })
  try {
    localStorage.setItem('kosh:hidden', hidden ? '1' : '0')
  } catch {}
}

// ---- The add / edit transaction sheet ----

export type ComposerPreset = {
  kind?: TxKind
  accountId?: number
  personId?: number
  categoryId?: number
  amount?: number
  note?: string
  /** A scanned UPI QR: the sheet becomes "pay this" instead of "record this". */
  upi?: UpiTarget
  /** The last payment to this UPI ID, to warn before paying twice. */
  recent?: { amount: number; savedAt: string }
  /** Local 'YYYY-MM-DDTHH:MM'; defaults to now. */
  occurredAt?: string
  /** Saving records this captured bank message. */
  captureId?: number
}

type ComposerState = { open: boolean; editing: Transaction | null; preset: ComposerPreset; key: number }

export const composer = createStore<ComposerState>({ open: false, editing: null, preset: {}, key: 0 })

export function openComposer(preset: ComposerPreset = {}) {
  composer.set((s) => ({ open: true, editing: null, preset, key: s.key + 1 }))
}

export function editTransaction(tx: Transaction) {
  composer.set((s) => ({ open: true, editing: tx, preset: {}, key: s.key + 1 }))
}

export function closeComposer() {
  composer.set({ open: false })
}

// ---- The QR scanner ----

export const scanner = createStore({ open: false })

export function openScanner() {
  composer.set({ open: false })
  scanner.set({ open: true })
}

export function closeScanner() {
  scanner.set({ open: false })
}

// ---- Vehicle sheets: add menu, vehicle, log and document forms ----

export type GarageSheet =
  | { kind: 'menu'; vehicleId?: number }
  | { kind: 'vehicle'; editing?: Vehicle }
  | { kind: 'log'; editing?: VehicleLog; preset?: { vehicleId?: number; kind?: LogKind } }
  | { kind: 'doc'; editing?: VehicleDoc; preset?: { vehicleId?: number | null; type?: DocType; renew?: VehicleDoc; scan?: boolean } }
  | { kind: 'rule'; vehicleId: number; editing?: ServiceRule }

export const garageSheet = createStore<{ sheet: GarageSheet | null; key: number }>({ sheet: null, key: 0 })

export function openGarageSheet(sheet: GarageSheet) {
  garageSheet.set((s) => ({ sheet, key: s.key + 1 }))
}

export function closeGarageSheet() {
  garageSheet.set((s) => ({ ...s, sheet: null }))
}

// ---- Showing a paper full screen (works offline) ----

export const paperViewer = createStore<{ doc: VehicleDoc | null }>({ doc: null })

export function showPaper(doc: VehicleDoc) {
  paperViewer.set({ doc })
}

export function closePaper() {
  paperViewer.set({ doc: null })
}

// ---- Work sheets: add menu and the forms ----

export type WorkSheet =
  | { kind: 'menu'; clientId?: number }
  | { kind: 'client'; editing?: WorkClient }
  | { kind: 'project'; editing?: WorkProject; clientId?: number }
  | { kind: 'item'; editing?: WorkItem; preset?: { kind?: ItemKind; clientId?: number; projectId?: number } }
  | { kind: 'renew'; item: WorkItem }
  | { kind: 'login'; editing?: WorkLogin; clientId?: number; forItem?: number }
  | { kind: 'plan'; editing?: WorkPlan; clientId?: number; projectId?: number }
  | { kind: 'bill'; editing?: WorkBill; clientId?: number }
  | { kind: 'pay'; bill: WorkBill }

export const workSheet = createStore<{ sheet: WorkSheet | null; key: number }>({ sheet: null, key: 0 })

export function openWorkSheet(sheet: WorkSheet) {
  workSheet.set((s) => ({ sheet, key: s.key + 1 }))
}

export function closeWorkSheet() {
  workSheet.set((s) => ({ ...s, sheet: null }))
}

// ---- Invest sheets ----

export type InvestSheet =
  | { kind: 'menu' }
  | { kind: 'metal'; editing?: InvestMetal; metal?: Metal }
  | { kind: 'goal'; editing?: InvestGoal }
  | { kind: 'rate'; metal: Metal }
  | { kind: 'plan' }
  | { kind: 'zakat-settings' }
  | { kind: 'pay-zakat'; amount: number }
  | { kind: 'trade'; preset?: { symbol?: string; name?: string; isin?: string; kind?: string; side?: 'buy' | 'sell' } }
  | { kind: 'holding'; holding: Holding }
  | { kind: 'tradebook' }
  | { kind: 'watch' }
  | { kind: 'stock'; assetId: number; label: string }
  | { kind: 'shariah-list' }
  | { kind: 'research' }
  | { kind: 'dividends' }
  | { kind: 'dividend'; assetId?: number; suggestion?: DividendSuggestion }
  | { kind: 'purify'; amount: number }

export const investSheet = createStore<{ sheet: InvestSheet | null; key: number }>({ sheet: null, key: 0 })

export function openInvestSheet(sheet: InvestSheet) {
  investSheet.set((s) => ({ sheet, key: s.key + 1 }))
}

export function closeInvestSheet() {
  investSheet.set((s) => ({ ...s, sheet: null }))
}
