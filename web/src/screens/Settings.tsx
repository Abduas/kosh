import { useMutation, useQuery } from '@tanstack/react-query'
import { BookOpenCheck, Bot, Check, Download, FlaskConical, HandCoins, LineChart, ShieldCheck, SlidersHorizontal, Eraser, FileSearch, FileUp, HandHeart, KeyRound, LogOut, MessageSquareText, Monitor, Moon, Smartphone, Sun, Tag, Target, UserPlus, Wallet } from 'lucide-react'
import { useEffect, useState, type ReactNode } from 'react'
import { toast } from 'sonner'
import { Sheet } from '../components/Sheet'
import { Avatar, Button, Field, ListRow, ScreenHeader, SectionTitle, Segmented, TextArea, TextInput, Toggle, cn } from '../components/ui'
import { api, type AuthStatus, type Bootstrap, type MergeOffer, type Prefs, type User } from '../lib/api'
import { ordinal } from '../lib/format'
import { hasFinance, hasVehicles, lastSpace, modulesOf, rememberSpace } from '../lib/vehicles'
import { PAY_APPS, adoptFavourite } from '../lib/payapps'
import type { Module } from '../lib/api'
import { hasWork } from '../lib/work'
import { accents } from '../lib/look'
import { invalidateMoney, queryClient, useData, useUpdateMe } from '../lib/queries'
import { clearParam, navigate } from '../lib/router'
import { privacy, togglePrivacy } from '../lib/store'
import { payableAccounts } from '../lib/pay'
import { launchScanEnabled, platform, preferredApp, rememberApp, setLaunchScan, upiApps } from '../lib/upi'
import { GoogleMark } from './Auth'
import { RemindersSettings } from '../components/Reminders'
import { openInvestSheet } from '../lib/store'
import { ago, useCaptureSetup } from './Capture'

const currencies = [
  { code: 'INR', label: '₹ Indian Rupee' },
  { code: 'USD', label: '$ US Dollar' },
  { code: 'EUR', label: '€ Euro' },
  { code: 'GBP', label: '£ British Pound' },
  { code: 'AED', label: 'د.إ UAE Dirham' },
  { code: 'SAR', label: '﷼ Saudi Riyal' },
  { code: 'SGD', label: 'S$ Singapore Dollar' },
  { code: 'CAD', label: 'C$ Canadian Dollar' },
  { code: 'AUD', label: 'A$ Australian Dollar' },
]

type InstallEvent = Event & { prompt: () => Promise<void> }

export function Settings() {
  const d = useData()
  const update = useUpdateMe()
  const prefs = d.user.prefs
  const hidden = privacy.use((s) => s.hidden)
  const [name, setName] = useState(d.user.name)
  const [upi, setUpi] = useState(prefs.upiId ?? '')
  const [launchScan, setLaunchScanState] = useState(launchScanEnabled)
  const [upiApp, setUpiApp] = useState(preferredApp)
  const payFrom = payableAccounts(d.accounts)
  const [pwOpen, setPwOpen] = useState(false)
  const [eraseOpen, setEraseOpen] = useState(false)
  const [install, setInstall] = useState<InstallEvent | null>(null)
  const standalone = matchMedia('(display-mode: standalone)').matches
  const googleAvailable = queryClient.getQueryData<AuthStatus>(['auth'])?.google ?? false
  const capture = useCaptureSetup().data
  // Connecting a Google account that has its own Kosh account offers to merge it.
  const [mergeToken, setMergeToken] = useState(() => new URLSearchParams(location.search).get('merge'))

  // Back from connecting Google.
  useEffect(() => {
    const q = new URLSearchParams(location.search)
    if (q.get('google') === 'linked') toast.success('Google connected. You can sign in with it now.')
    const err = q.get('authError')
    if (err) toast.error(err)
    if (q.get('reminders')) setTimeout(() => document.getElementById('reminders')?.scrollIntoView({ behavior: 'smooth' }), 300)
    clearParam('google')
    clearParam('authError')
    clearParam('merge')
    clearParam('reminders')
  }, [])

  const unlinkGoogle = useMutation({
    mutationFn: () => api<User>('DELETE', '/api/me/google'),
    onSuccess: (user) => {
      queryClient.setQueryData<Bootstrap>(['bootstrap'], (b) => (b ? { ...b, user } : b))
      toast.success('Google disconnected')
    },
  })

  useEffect(() => {
    const onPrompt = (e: Event) => {
      e.preventDefault()
      setInstall(e as InstallEvent)
    }
    window.addEventListener('beforeinstallprompt', onPrompt)
    return () => window.removeEventListener('beforeinstallprompt', onPrompt)
  }, [])

  const setPref = (p: Prefs) => update.mutate({ prefs: p })
  const finance = hasFinance(prefs)
  const vehicles = hasVehicles(prefs)
  const work = hasWork(prefs)
  const invest = modulesOf(prefs).includes('invest')
  const setModule = (m: Module, on: boolean) => {
    const now: Record<Module, boolean> = { finance, vehicles, work, invest }
    const next = (['finance', 'vehicles', 'work', 'invest'] as Module[]).filter((x) => (x === m ? on : now[x]))
    if (!next.length) return toast('Keep at least one part of Kosh on')
    if (!on) rememberSpace(next[0])
    const names: Record<Module, string> = { finance: 'Money', vehicles: 'Vehicles', work: 'Work', invest: 'Invest' }
    update.mutate({ prefs: { modules: next } }, { onSuccess: () => toast.success(on ? `${names[m]} is on. Switch from the title on the first screen.` : 'Hidden. Nothing was deleted.') })
  }

  // Opening the CSV URL directly would replace the installed app with the file
  // and no way back. Fetch it instead, then share it (phones) or download it.
  const exportCsv = async () => {
    try {
      const res = await fetch('/api/export.csv', { credentials: 'same-origin' })
      if (!res.ok) throw new Error()
      const name = `kosh-${new Date().toISOString().slice(0, 10)}.csv`
      const file = new File([await res.blob()], name, { type: 'text/csv' })
      if (matchMedia('(pointer: coarse)').matches && navigator.canShare?.({ files: [file] })) {
        await navigator.share({ files: [file], title: name }).catch(() => {})
        return
      }
      const url = URL.createObjectURL(file)
      const a = document.createElement('a')
      a.href = url
      a.download = name
      a.click()
      setTimeout(() => URL.revokeObjectURL(url), 10_000)
    } catch {
      toast.error("Couldn't export. Check your connection and try again.")
    }
  }

  const signOut = async () => {
    await api('POST', '/api/auth/logout').catch(() => {})
    // The app swaps to the sign-in screen, then clears the data (App.tsx).
    // Clearing it here first would crash this screen mid-way: a blank page.
    navigate('/', { replace: true })
    queryClient.setQueryData<AuthStatus>(['auth'], { needsSetup: false, signedIn: false, google: googleAvailable })
  }

  return (
    <div>
      <ScreenHeader title="Settings" back={lastSpace() === 'vehicles' && vehicles ? '/garage' : '/'} />

      <div className="flex items-center gap-4 rounded-[24px] bg-surface p-4 shadow-card">
        <Avatar name={d.user.name} color={accents[prefs.accent ?? 'violet'] ?? '#7C5CFF'} size={56} />
        <div className="min-w-0 flex-1">
          <input
            value={name}
            onChange={(e) => setName(e.target.value)}
            onBlur={() => name.trim() && name !== d.user.name && update.mutate({ name })}
            className="w-full rounded-lg bg-transparent text-[19px] font-bold tracking-tight outline-none focus:bg-surface-2"
            aria-label="Your name"
          />
          <p className="text-[13px] text-ink-3">@{d.user.username}</p>
        </div>
      </div>

      <SectionTitle title="Sections" />
      <div className="overflow-hidden rounded-[22px] bg-surface shadow-card">
        <div className="flex items-center justify-between gap-3 px-4 py-3">
          <div className="min-w-0">
            <p className="text-[15px] font-medium">💰 Money</p>
            <p className="text-[12px] text-ink-3">Accounts, spending, budgets and people</p>
          </div>
          <Toggle checked={finance} onChange={(v) => setModule('finance', v)} label="Money" />
        </div>
        <div className="flex items-center justify-between gap-3 border-t border-line px-4 py-3">
          <div className="min-w-0">
            <p className="text-[15px] font-medium">🚗 Vehicles</p>
            <p className="text-[12px] text-ink-3">Papers and renewals, fuel, mileage and service</p>
          </div>
          <Toggle checked={vehicles} onChange={(v) => setModule('vehicles', v)} label="Vehicles" />
        </div>
        <div className="flex items-center justify-between gap-3 border-t border-line px-4 py-3">
          <div className="min-w-0">
            <p className="text-[15px] font-medium">💼 Client work</p>
            <p className="text-[12px] text-ink-3">Clients, domains and hosting, AMCs and bills</p>
          </div>
          <Toggle checked={work} onChange={(v) => setModule('work', v)} label="Client work" />
        </div>
        <div className="flex items-center justify-between gap-3 border-t border-line px-4 py-3">
          <div className="min-w-0">
            <p className="text-[15px] font-medium">🌱 Invest</p>
            <p className="text-[12px] text-ink-3">What to put away each month, goals, gold and zakat</p>
          </div>
          <Toggle checked={invest} onChange={(v) => setModule('invest', v)} label="Invest" />
        </div>
      </div>

      {work && <WorkSettings />}
      {invest && <InvestSettings />}

      <SectionTitle title="AI agents" />
      <div className="overflow-hidden rounded-[22px] bg-surface shadow-card">
        <ListRow
          onClick={() => navigate('/settings/agents')}
          left={<RowIcon className="bg-accent/12 text-accent"><Bot className="size-[18px]" /></RowIcon>}
          title="Connect an AI agent"
          subtitle="Instinct on WhatsApp, Grok, ChatGPT, Claude…"
          chevron
        />
      </div>

      {vehicles && (
        <div id="reminders" className="scroll-mt-4">
          <SectionTitle title="Vehicle reminders" />
          <RemindersSettings />
        </div>
      )}

      <SectionTitle title="Appearance" />
      <div className="space-y-4 rounded-[22px] bg-surface p-4 shadow-card">
        <Segmented
          id="theme"
          value={prefs.theme ?? 'system'}
          onChange={(theme) => setPref({ theme })}
          options={[
            { value: 'system', label: <><Monitor className="size-4" /> Auto</> },
            { value: 'light', label: <><Sun className="size-4" /> Light</> },
            { value: 'dark', label: <><Moon className="size-4" /> Dark</> },
          ]}
        />
        <div>
          <p className="mb-2.5 text-[13px] font-medium text-ink-2">Accent</p>
          <div className="flex flex-wrap gap-2.5">
            {Object.entries(accents).map(([key, hex]) => {
              const on = (prefs.accent ?? 'violet') === key
              return (
                <button
                  key={key}
                  aria-label={key}
                  onClick={() => setPref({ accent: key })}
                  className="press grid size-9 place-items-center rounded-full"
                  style={{ background: hex, boxShadow: on ? `0 0 0 3px var(--surface), 0 0 0 5px ${hex}` : undefined }}
                >
                  {on && <Check className="size-4 text-white" strokeWidth={3} />}
                </button>
              )
            })}
          </div>
        </div>
      </div>

      {finance && (<>
      <SectionTitle title="Money" />
      <div className="overflow-hidden rounded-[22px] bg-surface shadow-card">
        <div className="flex items-center justify-between gap-3 px-4 py-3">
          <span className="text-[15px] font-medium">Currency</span>
          <select
            value={prefs.currency ?? 'INR'}
            onChange={(e) => setPref({ currency: e.target.value })}
            className="h-9 rounded-xl bg-surface-2 px-3 text-[14px] font-semibold outline-none"
          >
            {currencies.map((c) => (
              <option key={c.code} value={c.code}>
                {c.label}
              </option>
            ))}
          </select>
        </div>
        <div className="flex items-center justify-between gap-3 border-t border-line px-4 py-3">
          <div className="min-w-0">
            <p className="text-[15px] font-medium">Month starts on</p>
            <p className="text-[12px] text-ink-3">Like your payday. "This month", budgets and insights count from this day.</p>
          </div>
          <select
            value={prefs.monthStart ?? 1}
            onChange={(e) => setPref({ monthStart: Number(e.target.value) })}
            className="h-9 shrink-0 rounded-xl bg-surface-2 px-3 text-[14px] font-semibold outline-none"
            aria-label="Month starts on"
          >
            {Array.from({ length: 28 }, (_, i) => i + 1).map((n) => (
              <option key={n} value={n}>
                {n === 1 ? '1st (calendar)' : ordinal(n)}
              </option>
            ))}
          </select>
        </div>
        <div className="border-t border-line px-4 py-3">
          <Field label="Your UPI ID" hint="Added to payment reminders so people can pay you back quickly.">
            <TextInput
              value={upi}
              onChange={(e) => setUpi(e.target.value.trim())}
              onBlur={() => upi !== (prefs.upiId ?? '') && setPref({ upiId: upi })}
              placeholder="yourname@okaxis"
              autoCapitalize="none"
              spellCheck={false}
            />
          </Field>
        </div>
        <div className="flex items-center justify-between gap-3 border-t border-line px-4 py-3">
          <div>
            <p className="text-[15px] font-medium">Hide amounts</p>
            <p className="text-[12px] text-ink-3">Blur balances on this device. Tap the eye on Home to toggle.</p>
          </div>
          <Toggle checked={hidden} onChange={togglePrivacy} label="Hide amounts" />
        </div>
      </div>

      <SectionTitle title="Scan & pay" />
      <div className="overflow-hidden rounded-[22px] bg-surface shadow-card">
        <div className="px-4 py-3">
          <p className="text-[15px] font-medium">Apps you use</p>
          <p className="mb-2.5 text-[12px] text-ink-3">The first is your favourite. Your AI agents know these too.</p>
          <div className="flex flex-wrap gap-1.5">
            {PAY_APPS.map((app) => {
              const list = prefs.payApps ?? []
              const on = list.includes(app.id)
              return (
                <button
                  key={app.id}
                  onClick={() => {
                    const next = on ? list.filter((x) => x !== app.id) : [...list, app.id]
                    adoptFavourite(next)
                    if (next[0]) setUpiApp(preferredApp())
                    setPref({ payApps: next })
                  }}
                  className={cn('press flex h-8 items-center gap-1.5 rounded-full pl-1 pr-3 text-[13px] font-semibold', on ? 'bg-ink text-bg' : 'bg-surface-2 text-ink-2')}
                >
                  <span className="grid size-6 place-items-center rounded-full text-[11px] font-bold text-white" style={{ background: app.color }}>
                    {app.letter}
                  </span>
                  {app.name}
                  {on && list[0] === app.id && <span className="text-[10px] font-bold uppercase text-accent">Fav</span>}
                </button>
              )
            })}
          </div>
        </div>
        <div className="border-t border-line" />
        <div className="flex items-center justify-between gap-3 px-4 py-3">
          <div className="min-w-0">
            <p className="text-[15px] font-medium">Pay from</p>
            <p className="text-[12px] text-ink-3">The bank account scans use. Never cash.</p>
          </div>
          <select
            value={payFrom.some((a) => a.id === prefs.upiAccountId) ? prefs.upiAccountId : 0}
            onChange={(e) => setPref({ upiAccountId: Number(e.target.value) })}
            className="h-9 max-w-[180px] rounded-xl bg-surface-2 px-3 text-[14px] font-semibold outline-none"
            aria-label="Pay from"
          >
            <option value={0}>Automatic</option>
            {payFrom.map((a) => (
              <option key={a.id} value={a.id}>
                {a.name}
              </option>
            ))}
          </select>
        </div>
        {platform === 'ios' && (
          <div className="flex items-center justify-between gap-3 border-t border-line px-4 py-3">
            <div className="min-w-0">
              <p className="text-[15px] font-medium">Payment app</p>
              <p className="text-[12px] text-ink-3">Opened when you tap Pay. You can switch per payment.</p>
            </div>
            <select
              value={upiApp.id}
              onChange={(e) => {
                const a = upiApps.find((x) => x.id === e.target.value)!
                rememberApp(a)
                setUpiApp(a)
              }}
              className="h-9 rounded-xl bg-surface-2 px-3 text-[14px] font-semibold outline-none"
              aria-label="Payment app"
            >
              {upiApps.map((a) => (
                <option key={a.id} value={a.id}>
                  {a.name}
                </option>
              ))}
            </select>
          </div>
        )}
        <div className="flex items-center justify-between gap-3 border-t border-line px-4 py-3">
          <div>
            <p className="text-[15px] font-medium">Open straight to the scanner</p>
            <p className="text-[12px] text-ink-3">When you open Kosh on this phone, it's ready to scan a UPI QR.</p>
          </div>
          <Toggle checked={launchScan} onChange={(v) => { setLaunchScan(v); setLaunchScanState(v) }} label="Open straight to the scanner" />
        </div>
      </div>

      <SectionTitle title="Auto-capture" />
      <div className="overflow-hidden rounded-[22px] bg-surface shadow-card">
        <ListRow
          onClick={() => navigate('/settings/capture')}
          left={<RowIcon className="bg-pos/12 text-pos"><MessageSquareText className="size-[18px]" /></RowIcon>}
          title="Capture from bank SMS"
          subtitle={
            !capture?.enabled
              ? 'Record UPI and card payments without typing'
              : capture.lastUsedAt
                ? `On · last message ${ago(capture.lastUsedAt)}`
                : 'Waiting for your first message'
          }
          chevron
        />
      </div>

      </>)}

      {(finance || d.user.isOwner) && (
        <>
          <SectionTitle title="Manage" />
          <div className="overflow-hidden rounded-[22px] bg-surface shadow-card">
            {finance && (
              <>
                <ListRow onClick={() => navigate('/accounts')} left={<RowIcon className="bg-accent/12 text-accent"><Wallet className="size-[18px]" /></RowIcon>} title="Accounts" chevron />
                <div className="border-t border-line" />
                <ListRow onClick={() => navigate('/categories')} left={<RowIcon className="bg-warn/12 text-warn"><Tag className="size-[18px]" /></RowIcon>} title="Categories" chevron />
                <div className="border-t border-line" />
                <ListRow onClick={() => navigate('/budgets')} left={<RowIcon className="bg-pos/12 text-pos"><Target className="size-[18px]" /></RowIcon>} title="Budgets" chevron />
              </>
            )}
            {d.user.isOwner && (
              <>
                {finance && <div className="border-t border-line" />}
                <ListRow onClick={() => navigate('/members')} left={<RowIcon className="bg-accent/12 text-accent"><UserPlus className="size-[18px]" /></RowIcon>} title="Members" subtitle="Everyone who has signed up" chevron />
              </>
            )}
            {finance && (
              <>
                <div className="border-t border-line" />
                <ListRow onClick={() => navigate('/statement')} left={<RowIcon className="bg-accent/12 text-accent"><FileSearch className="size-[18px]" /></RowIcon>} title="Check a bank statement" subtitle="Interest, bank charges, and what Kosh is missing" chevron />
                <div className="border-t border-line" />
                <ListRow onClick={() => navigate('/interest')} left={<RowIcon className="bg-pos/12 text-pos"><HandHeart className="size-[18px]" /></RowIcon>} title="Interest" subtitle="What your banks paid, to give away" chevron />
                <div className="border-t border-line" />
                <ListRow onClick={() => navigate('/settings/import')} left={<RowIcon className="bg-accent/12 text-accent"><FileUp className="size-[18px]" /></RowIcon>} title="Import" subtitle="From Dime, Cashew, Money Manager, a bank statement…" chevron />
                <div className="border-t border-line" />
                <ListRow onClick={exportCsv} left={<RowIcon className="bg-lend/12 text-lend"><Download className="size-[18px]" /></RowIcon>} title="Export to CSV" subtitle="Every transaction, for Excel or Sheets" />
              </>
            )}
          </div>
        </>
      )}

      {!standalone && (
        <>
          <SectionTitle title="App" />
          <div className="flex items-center gap-3 rounded-[22px] bg-surface p-4 shadow-card">
            <RowIcon className="bg-accent/12 text-accent">
              <Smartphone className="size-[18px]" />
            </RowIcon>
            <div className="min-w-0 flex-1">
              <p className="text-[15px] font-medium">Install Kosh</p>
              <p className="text-[12px] text-ink-3">{install ? 'Add it to your home screen. Opens full screen, works offline.' : 'In your browser menu, choose "Add to Home Screen".'}</p>
            </div>
            {install && (
              <Button size="sm" onClick={() => install.prompt().then(() => setInstall(null))}>
                Install
              </Button>
            )}
          </div>
        </>
      )}

      <SectionTitle title="Security" />
      <div className="overflow-hidden rounded-[22px] bg-surface shadow-card">
        <ListRow onClick={() => setPwOpen(true)} left={<RowIcon className="bg-surface-3 text-ink-2"><KeyRound className="size-[18px]" /></RowIcon>} title={d.user.hasPassword ? 'Change password' : 'Set a password'} chevron />
        {d.user.googleEmail ? (
          <>
            <div className="border-t border-line" />
            <ListRow
              left={<RowIcon className="bg-surface-2"><GoogleMark className="size-[18px]" /></RowIcon>}
              title="Google"
              subtitle={d.user.googleEmail || 'Connected'}
              right={
                d.user.hasPassword ? (
                  <Button size="sm" variant="secondary" loading={unlinkGoogle.isPending} onClick={() => unlinkGoogle.mutate()}>
                    Disconnect
                  </Button>
                ) : undefined
              }
            />
          </>
        ) : (
          googleAvailable && (
            <>
              <div className="border-t border-line" />
              <a href="/auth/google?intent=link" className="block">
                <ListRow left={<RowIcon className="bg-surface-2"><GoogleMark className="size-[18px]" /></RowIcon>} title="Connect Google" subtitle="Sign in with your Google account" className="hover:bg-surface-2/60 active:bg-surface-2" chevron />
              </a>
            </>
          )
        )}
        <div className="border-t border-line" />
        <ListRow onClick={signOut} left={<RowIcon className="bg-neg/10 text-neg"><LogOut className="size-[18px]" /></RowIcon>} title={<span className="text-neg">Sign out</span>} />
      </div>

      <SectionTitle title="Start over" />
      <div className="overflow-hidden rounded-[22px] bg-surface shadow-card">
        <ListRow onClick={() => setEraseOpen(true)} left={<RowIcon className="bg-neg/10 text-neg"><Eraser className="size-[18px]" /></RowIcon>} title={<span className="text-neg">Erase all my data</span>} subtitle="Every transaction, account and category" />
      </div>

      <p className="mt-8 text-center text-[12px] text-ink-3">Kosh 0.1 · Open source · Your data lives on your server</p>

      <Sheet open={!!mergeToken} onOpenChange={(o) => !o && setMergeToken(null)} title="Merge accounts?">
        {mergeToken && <MergeForm token={mergeToken} into={d.user} onDone={() => setMergeToken(null)} />}
      </Sheet>

      <Sheet open={eraseOpen} onOpenChange={setEraseOpen} title="Erase all your data?">
        {eraseOpen && <EraseForm user={d.user} onExport={exportCsv} />}
      </Sheet>

      <Sheet
        open={pwOpen}
        onOpenChange={setPwOpen}
        title={d.user.hasPassword ? 'Change password' : 'Set a password'}
        description={d.user.hasPassword ? 'Other devices will be signed out.' : `Sign in with @${d.user.username} and this password, as well as with Google.`}
      >
        {pwOpen && <PasswordForm hasPassword={d.user.hasPassword} onDone={() => setPwOpen(false)} />}
      </Sheet>
    </div>
  )
}

function RowIcon({ className, children }: { className?: string; children: ReactNode }) {
  return <span className={cn('grid size-9 shrink-0 place-items-center rounded-xl', className)}>{children}</span>
}

function PasswordForm({ hasPassword, onDone }: { hasPassword: boolean; onDone: () => void }) {
  const update = useUpdateMe()
  const [current, setCurrent] = useState('')
  const [next, setNext] = useState('')
  return (
    <div className="space-y-4">
      {hasPassword && (
        <Field label="Current password">
          <TextInput type="password" value={current} onChange={(e) => setCurrent(e.target.value)} autoComplete="current-password" />
        </Field>
      )}
      <Field label="New password" hint="At least 8 characters">
        <TextInput type="password" value={next} onChange={(e) => setNext(e.target.value)} autoComplete="new-password" />
      </Field>
      <Button
        size="lg"
        className="w-full"
        loading={update.isPending}
        onClick={() =>
          update.mutate(
            { currentPassword: current, newPassword: next },
            {
              onSuccess: () => {
                toast.success(hasPassword ? 'Password changed' : 'Password set')
                onDone()
              },
            },
          )
        }
      >
        {hasPassword ? 'Change password' : 'Set password'}
      </Button>
    </div>
  )
}

function MergeForm({ token, into, onDone }: { token: string; into: User; onDone: () => void }) {
  const offer = useQuery({ queryKey: ['merge', token], queryFn: () => api<MergeOffer>('GET', `/api/merge/${token}`), retry: false, gcTime: 0 })
  const merge = useMutation({
    mutationFn: () => api<User>('POST', `/api/merge/${token}`),
    onSuccess: (user) => {
      queryClient.setQueryData<Bootstrap>(['bootstrap'], (b) => (b ? { ...b, user } : b))
      invalidateMoney()
      toast.success('Merged. Google signs you in to this account now.')
      onDone()
    },
  })
  if (offer.isError) {
    return (
      <div className="space-y-4">
        <p className="text-[15px] text-ink-2">{offer.error.message}</p>
        <Button size="lg" variant="secondary" className="w-full" onClick={onDone}>
          Close
        </Button>
      </div>
    )
  }
  const o = offer.data
  const parts = o ? [`${o.transactions} transaction${o.transactions === 1 ? '' : 's'}`, `${o.accounts} account${o.accounts === 1 ? '' : 's'}`, o.people ? `${o.people} ${o.people === 1 ? 'person' : 'people'}` : ''].filter(Boolean) : []
  return (
    <div className="space-y-4">
      <div className="flex items-center gap-3 rounded-[20px] bg-surface-2 p-3">
        <span className="grid size-10 shrink-0 place-items-center rounded-xl bg-surface">
          <GoogleMark className="size-5" />
        </span>
        <div className="min-w-0">
          <p className="truncate text-[15px] font-semibold">{o ? o.googleEmail || `@${o.username}` : 'Loading…'}</p>
          <p className="truncate text-[13px] text-ink-3">{o ? `@${o.username} · ${parts.join(', ')}` : ' '}</p>
        </div>
      </div>
      <p className="text-[15px] text-ink-2">
        This Google account already has its own Kosh account. Merging moves everything in it to <b className="text-ink">@{into.username}</b>, and Google signs you in here from then on.
      </p>
      <p className="text-[13px] text-ink-3">Accounts, categories and people with the same name become one. This account’s balances and settings stay. @{o?.username ?? '…'} is then removed.</p>
      <div className="flex gap-2">
        <Button size="lg" variant="secondary" onClick={onDone}>
          Not now
        </Button>
        <Button size="lg" className="flex-1" disabled={!o} loading={merge.isPending} onClick={() => merge.mutate()}>
          Merge
        </Button>
      </div>
    </div>
  )
}

function EraseForm({ user, onExport }: { user: User; onExport: () => void }) {
  const [typed, setTyped] = useState('')
  const erase = useMutation({
    mutationFn: () => api<User>('POST', '/api/me/erase', { username: typed }),
    onSuccess: (u) => {
      // Back to Home, which becomes first-run setup once the fresh data loads.
      navigate('/', { replace: true })
      queryClient.setQueryData<Bootstrap>(['bootstrap'], (b) => (b ? { ...b, user: u } : b))
      invalidateMoney()
      toast.success('Erased. Kosh is fresh again.')
    },
  })
  const ok = typed.trim().replace(/^@/, '').toLowerCase() === user.username.toLowerCase()
  return (
    <div className="space-y-4">
      <p className="text-[15px] text-ink-2">
        Deletes every transaction, account, category, person, budget and bank message in <b className="text-ink">@{user.username}</b>. You start again with a Cash account and the starter categories.
      </p>
      <p className="text-[13px] text-ink-3">
        Your sign-in, Google and auto-capture link stay. This can’t be undone, so{' '}
        <button type="button" onClick={onExport} className="font-semibold text-accent">
          export a CSV
        </button>{' '}
        first if you might want it back.
      </p>
      <Field label={`Type ${user.username} to confirm`}>
        <TextInput value={typed} onChange={(e) => setTyped(e.target.value)} autoCapitalize="none" autoCorrect="off" spellCheck={false} placeholder={user.username} />
      </Field>
      <Button size="lg" variant="danger" className="w-full" disabled={!ok} loading={erase.isPending} onClick={() => erase.mutate()}>
        Erase everything
      </Button>
    </div>
  )
}

/** Invest: the plan, zakat, the Shariah method, and where data comes from. */
function InvestSettings() {
  return (
    <>
      <SectionTitle title="Invest" />
      <div className="overflow-hidden rounded-[22px] bg-surface shadow-card">
        <ListRow onClick={() => openInvestSheet({ kind: 'plan' })} left={<RowIcon className="bg-accent/12 text-accent"><SlidersHorizontal className="size-[18px]" /></RowIcon>} title="Your plan" subtitle="Emergency fund, and how to split what you put away" chevron />
        <ListRow onClick={() => openInvestSheet({ kind: 'zakat-settings' })} left={<RowIcon className="bg-pos/12 text-pos"><Moon className="size-[18px]" /></RowIcon>} title="Zakat" subtitle="Your zakat day, nisab, and how shares count" chevron />
        <ListRow
          left={<RowIcon className="bg-pos/12 text-pos"><ShieldCheck className="size-[18px]" /></RowIcon>}
          title="Shariah screening"
          subtitle={<span className="whitespace-normal">TASIS, as the Nifty500 Shariah index uses, with AAOIFI’s ratios shown alongside</span>}
        />
        <ListRow onClick={() => openInvestSheet({ kind: 'shariah-list' })} left={<RowIcon className="bg-warn/12 text-warn"><BookOpenCheck className="size-[18px]" /></RowIcon>} title="Nifty500 Shariah list" subtitle="The index’s members, from its factsheet" chevron />
        <ListRow onClick={() => openInvestSheet({ kind: 'dividends' })} left={<RowIcon className="bg-accent/12 text-accent"><HandCoins className="size-[18px]" /></RowIcon>} title="Dividends and purification" chevron />
        <ListRow onClick={() => openInvestSheet({ kind: 'research' })} left={<RowIcon className="bg-lend/12 text-lend"><FlaskConical className="size-[18px]" /></RowIcon>} title="Research by your agents" subtitle="What they’re on, what they sent, how well" chevron />
        <ListRow onClick={() => navigate('/invest/holdings')} left={<RowIcon className="bg-surface-3 text-ink-2"><LineChart className="size-[18px]" /></RowIcon>} title="Zerodha" subtitle="Sync holdings, read-only" chevron />
      </div>
    </>
  )
}

/** Work: the name and address on invoices and payment requests, and GST once registered. */
function WorkSettings() {
  const d = useData()
  const update = useUpdateMe()
  const prefs = d.user.prefs
  const [business, setBusiness] = useState(prefs.businessName ?? '')
  const [address, setAddress] = useState(prefs.businessAddress ?? '')
  const [gstin, setGstin] = useState(prefs.gstin ?? '')
  const [rate, setRate] = useState(String(prefs.gstRate ?? 18))
  const gstinOk = /^[0-9]{2}[A-Z]{5}[0-9]{4}[A-Z][1-9A-Z]Z[0-9A-Z]$/.test(gstin)
  return (
    <>
      <SectionTitle title="Work" />
      <div className="overflow-hidden rounded-[22px] bg-surface shadow-card">
        <div className="px-4 py-3">
          <Field label="Business name" hint="Heads your invoices and signs payment requests. Your UPI ID (below) is added to both.">
            <TextInput value={business} onChange={(e) => setBusiness(e.target.value)} onBlur={() => business !== (prefs.businessName ?? '') && update.mutate({ prefs: { businessName: business.trim() } })} placeholder="Abdullah Web Studio" maxLength={80} />
          </Field>
        </div>
        <div className="border-t border-line px-4 py-3">
          <Field label="On invoices, under the name" hint="Your address, phone and email, a line each.">
            <TextArea
              value={address}
              onChange={(e) => setAddress(e.target.value)}
              onBlur={() => address.trim() !== (prefs.businessAddress ?? '') && update.mutate({ prefs: { businessAddress: address.trim() } })}
              placeholder={'MG Road, Kochi 682016\n+91 98470 12345\nhello@example.com'}
              maxLength={300}
            />
          </Field>
        </div>
        <div className="flex items-center justify-between gap-3 border-t border-line px-4 py-3">
          <div className="min-w-0">
            <p className="text-[15px] font-medium">Charge GST</p>
            <p className="text-[12px] text-ink-3">{prefs.gstOn && !prefs.gstin ? 'Add your GSTIN: without it no GST is charged.' : 'Only once you’re GST-registered. New bills add it.'}</p>
          </div>
          <Toggle checked={!!prefs.gstOn} onChange={(v) => update.mutate({ prefs: { gstOn: v } })} label="Charge GST" />
        </div>
        {prefs.gstOn && (
          <div className="grid grid-cols-[1fr_96px] gap-3 border-t border-line px-4 py-3">
            <Field label="GSTIN" hint={gstin && !gstinOk ? <span className="text-warn">15 characters, like 32ABCDE1234F1Z5</span> : undefined}>
              <TextInput
                value={gstin}
                onChange={(e) => setGstin(e.target.value.toUpperCase().replace(/\s/g, '').slice(0, 15))}
                onBlur={() => gstin !== (prefs.gstin ?? '') && (gstin === '' || gstinOk) && update.mutate({ prefs: { gstin } })}
                placeholder="32ABCDE1234F1Z5"
                autoCapitalize="characters"
                spellCheck={false}
                className="font-semibold uppercase tracking-wide"
              />
            </Field>
            <Field label="Rate">
              <div className="relative">
                <TextInput
                  inputMode="decimal"
                  value={rate}
                  onChange={(e) => setRate(e.target.value.replace(/[^0-9.]/g, '').slice(0, 5))}
                  onBlur={() => {
                    const n = Number(rate)
                    if (Number.isFinite(n) && n >= 0 && n <= 40 && n !== prefs.gstRate) update.mutate({ prefs: { gstRate: Math.round(n * 100) / 100 } })
                  }}
                  className="pr-8 font-semibold tnum"
                />
                <span className="pointer-events-none absolute right-3 top-1/2 -translate-y-1/2 font-semibold text-ink-3">%</span>
              </div>
            </Field>
          </div>
        )}
      </div>
    </>
  )
}
