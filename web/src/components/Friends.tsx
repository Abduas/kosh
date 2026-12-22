import { useMutation } from '@tanstack/react-query'
import { Check, Copy, Link2, Mail, MessageCircle, QrCode as QrIcon, RefreshCw, Share2, Unlink } from 'lucide-react'
import { useEffect, useState } from 'react'
import { toast } from 'sonner'
import { api, type FriendItem, type LoanEntry, type LoanKind, type Person } from '../lib/api'
import { money, shortDate } from '../lib/format'
import { haptic } from '../lib/look'
import { invalidateMoney, queryClient, useData, useResolveFriend } from '../lib/queries'
import { Amount } from './Money'
import { QrCode } from './QrCode'
import { Sheet } from './Sheet'
import { Button, Chip, Glyph, TextInput, cn } from './ui'

const firstName = (name: string) => name.split(' ')[0]

/** What an entry means for you: "You borrowed", "Rahul let you off". */
export function loanPhrase(kind: LoanKind, other: string): string {
  switch (kind) {
    case 'lend':
      return 'You lent'
    case 'borrow':
      return 'You borrowed'
    case 'collect':
      return 'You got back'
    case 'repay':
      return 'You paid back'
    case 'forgiven':
      return `${other} let you off`
    case 'wrote-off':
      return `You let ${other} off`
  }
}

/** Money coming to you is green; money you hand over is plain. */
const loanIn = (k: LoanKind) => k === 'borrow' || k === 'collect' || k === 'forgiven'

/** Opens WhatsApp to this person's number, or the share sheet, with text. */
function sendText(text: string, phone: string) {
  const digits = phone.replace(/\D/g, '')
  if (digits.length >= 10) {
    const intl = digits.length === 10 ? '91' + digits : digits
    window.open(`https://wa.me/${intl}?text=${encodeURIComponent(text)}`, '_blank', 'noopener')
  } else if (navigator.share) {
    navigator.share({ text }).catch(() => {})
  } else {
    navigator.clipboard.writeText(text).then(() => toast.success('Copied. Paste it in any chat.'))
  }
}

// ---- Sharing a person ----

/**
 * Share what's between you and a person: a read-only link (WhatsApp, email,
 * QR), and whether their own Kosh is linked.
 */
export function ShareSheet({ person, open, onOpenChange }: { person: Person; open: boolean; onOpenChange: (open: boolean) => void }) {
  return (
    <Sheet open={open} onOpenChange={onOpenChange} title={`Share with ${firstName(person.name)}`}>
      {open && <ShareBody person={person} />}
    </Sheet>
  )
}

function ShareBody({ person }: { person: Person }) {
  const first = firstName(person.name)
  const [link, setLink] = useState<string | null>(null)
  const [qr, setQr] = useState(false)
  const [email, setEmail] = useState('')
  const [confirm, setConfirm] = useState<'' | 'reset' | 'off' | 'unlink'>('')

  const refresh = () => queryClient.invalidateQueries({ queryKey: ['bootstrap'] })
  const getLink = useMutation({
    mutationFn: (reset: boolean) => api<{ link: string }>('POST', `/api/people/${person.id}/share`, reset ? { reset } : undefined),
    onSuccess: (r, reset) => {
      setLink(r.link)
      setConfirm('')
      refresh()
      if (reset) toast.success('New link made. The old one no longer works.')
    },
  })
  const stop = useMutation({
    mutationFn: () => api('DELETE', `/api/people/${person.id}/share`),
    onSuccess: () => {
      setLink(null)
      setConfirm('')
      refresh()
      toast.success('Link turned off')
    },
  })
  const mail = useMutation({
    mutationFn: () => api('POST', `/api/people/${person.id}/share/email`, { email }),
    onSuccess: () => {
      setEmail('')
      toast.success(`Sent to ${email}`)
    },
  })
  const unlink = useMutation({
    mutationFn: () => api('DELETE', `/api/people/${person.id}/link`),
    onSuccess: () => {
      setConfirm('')
      invalidateMoney()
      toast.success(`Unlinked. You both keep your entries.`)
    },
  })

  // Opening the sheet on a shared person fetches its link (it isn't kept on the phone).
  const fetchLink = getLink.mutate
  useEffect(() => {
    if (person.shared) fetchLink(false)
  }, []) // eslint-disable-line react-hooks/exhaustive-deps

  const message = (l: string) => `Hi ${first}, here's what's between us in Kosh: ${l}`
  const twoTap = (what: typeof confirm, run: () => void) => {
    if (confirm !== what) {
      haptic(6)
      setConfirm(what)
      setTimeout(() => setConfirm((c) => (c === what ? '' : c)), 3000)
      return
    }
    haptic(12)
    run()
  }

  return (
    <div className="space-y-5">
      {person.linked && (
        <div className="flex items-center gap-3 rounded-2xl bg-surface-2 px-4 py-3">
          <Glyph icon="🔗" color="#10B981" size={36} />
          <div className="min-w-0 flex-1">
            <p className="truncate text-[15px] font-semibold tracking-tight">Linked with {person.linked.name}</p>
            <p className="truncate text-[12px] text-ink-3">@{person.linked.username} · entries show up on both sides to confirm</p>
          </div>
          <button
            onClick={() => twoTap('unlink', () => unlink.mutate())}
            className={cn('press h-8 shrink-0 rounded-full px-3 text-[13px] font-semibold', confirm === 'unlink' ? 'bg-neg text-white' : 'bg-surface text-ink-2')}
          >
            {confirm === 'unlink' ? 'Unlink?' : <Unlink className="size-4" />}
          </button>
        </div>
      )}

      {!person.shared && !link ? (
        <div className="space-y-4">
          <p className="px-1 text-[14px] leading-relaxed text-ink-2">
            {first} gets a link to see what's between you: the balance, and each entry with its date and note. Never your accounts or anyone else.
          </p>
          {!person.linked && (
            <p className="px-1 text-[14px] leading-relaxed text-ink-2">
              If {first} uses Kosh too, they can link it from there. Then each entry you add shows up for {first} to confirm, and the other way round.
            </p>
          )}
          <Button size="lg" className="w-full" icon={<Link2 className="size-5" />} loading={getLink.isPending} onClick={() => getLink.mutate(false)}>
            Make a link
          </Button>
        </div>
      ) : !link ? (
        <div className="h-40 animate-pulse rounded-2xl bg-surface-2" />
      ) : (
        <div className="space-y-4">
          <button
            onClick={() => navigator.clipboard.writeText(link).then(() => toast.success('Link copied'))}
            className="press flex w-full items-center gap-2 rounded-2xl bg-surface-2 px-4 py-3 text-left"
          >
            <span className="min-w-0 flex-1 truncate font-mono text-[13px] text-ink-2">{link}</span>
            <Copy className="size-4 shrink-0 text-ink-3" />
          </button>

          <div className="grid grid-cols-3 gap-2">
            <Button variant="secondary" icon={<MessageCircle className="size-[18px] text-pos" />} onClick={() => sendText(message(link), person.phone)}>
              {person.phone.replace(/\D/g, '').length >= 10 ? 'WhatsApp' : 'Send'}
            </Button>
            <Button
              variant="secondary"
              icon={<Share2 className="size-[18px]" />}
              onClick={() => (navigator.share ? navigator.share({ text: message(link) }).catch(() => {}) : navigator.clipboard.writeText(link).then(() => toast.success('Link copied')))}
            >
              Share
            </Button>
            <Button variant={qr ? 'contrast' : 'secondary'} icon={<QrIcon className="size-[18px]" />} onClick={() => setQr(!qr)}>
              QR
            </Button>
          </div>

          {qr && (
            <div className="flex flex-col items-center gap-2">
              <QrCode text={link} className="size-56" />
              <p className="text-[12px] text-ink-3">{first} scans this with their phone camera.</p>
            </div>
          )}

          <form
            className="flex gap-2"
            onSubmit={(e) => {
              e.preventDefault()
              if (email.trim()) mail.mutate()
            }}
          >
            <TextInput type="email" inputMode="email" autoComplete="off" value={email} onChange={(e) => setEmail(e.target.value)} placeholder={`${first}'s email`} className="flex-1" />
            <Button type="submit" variant="secondary" icon={<Mail className="size-[18px]" />} loading={mail.isPending} disabled={!email.trim()}>
              Email
            </Button>
          </form>

          <p className="px-1 text-[12px] leading-relaxed text-ink-3">
            Anyone with the link can see the entries between you and {first}. It works until you turn it off.
            {!person.linked && ` If ${first} uses Kosh, they can link it from the page.`}
          </p>

          <div className="flex gap-2">
            <Button
              variant={confirm === 'reset' ? 'danger' : 'ghost'}
              size="sm"
              className="flex-1"
              icon={<RefreshCw className="size-4" />}
              loading={getLink.isPending}
              onClick={() => twoTap('reset', () => getLink.mutate(true))}
            >
              {confirm === 'reset' ? 'Old link stops. Sure?' : 'New link'}
            </Button>
            <Button variant={confirm === 'off' ? 'danger' : 'ghost'} size="sm" className="flex-1" loading={stop.isPending} onClick={() => twoTap('off', () => stop.mutate())}>
              {confirm === 'off' ? 'Tap again to turn off' : 'Turn off link'}
            </Button>
          </div>
        </div>
      )}
    </div>
  )
}

// ---- Their side ----

/** How your balance with a linked person compares with what their Kosh says. */
export function TheirSide({ person }: { person: Person }) {
  if (!person.linked || person.theirBalance === null) return null
  const first = firstName(person.name)
  // Just linked: their Kosh has nothing with you yet, so its "settled" means nothing.
  if (person.theirTxCount === 0 && person.txCount > 0) {
    return <p className="mt-2 text-[13px] font-medium text-ink-3">Waiting for {first} to add these in their Kosh</p>
  }
  if (person.theirBalance === person.balance) {
    return (
      <p className="mt-2 flex items-center justify-center gap-1 text-[13px] font-medium text-ink-3">
        <Check className="size-3.5 text-pos" strokeWidth={3} /> Same in {first}'s Kosh
      </p>
    )
  }
  const tb = person.theirBalance
  return (
    <p className="mt-2 text-[13px] font-medium text-warn">
      {first}'s Kosh says {tb === 0 ? 'you’re settled' : tb > 0 ? `${first} owes you ${money(tb)}` : `you owe ${money(-tb)}`}
    </p>
  )
}

// ---- Updates from linked friends ----

/** What linked friends have that you don't, with what to do about each. */
export function FriendUpdates({ items, person }: { items: FriendItem[]; person: Person }) {
  const [adding, setAdding] = useState<LoanEntry | null>(null)
  if (items.length === 0) return null
  const first = firstName(person.name)
  return (
    <div className="mt-6">
      <h2 className="mb-2.5 px-1 text-[13px] font-semibold uppercase tracking-[0.06em] text-ink-3">From {first}'s Kosh</h2>
      <div className="overflow-hidden rounded-[22px] bg-surface shadow-card">
        {items.map((it, i) => (
          <UpdateRow key={`${it.type}-${it.theirs?.id ?? it.mine?.id}`} item={it} first={first} className={i > 0 ? 'border-t border-line' : ''} onAdd={setAdding} />
        ))}
      </div>
      <Sheet open={!!adding} onOpenChange={(o) => !o && setAdding(null)} title="Add to your Kosh" description={adding ? `${loanPhrase(adding.kind, first)} ${money(adding.amount)}` : undefined}>
        {adding && <AddForm entry={adding} first={first} onDone={() => setAdding(null)} />}
      </Sheet>
    </div>
  )
}

function UpdateRow({ item, first, className, onAdd }: { item: FriendItem; first: string; className?: string; onAdd: (e: LoanEntry) => void }) {
  const resolve = useResolveFriend()
  const [busy, setBusy] = useState('')
  const act = (action: 'match' | 'update' | 'dismiss' | 'keep' | 'delete', done: string) => {
    haptic(8)
    setBusy(action)
    resolve.mutate(
      { action, theirId: item.theirs?.id, mineId: action === 'match' ? item.match?.id : item.mine?.id },
      { onSuccess: () => toast.success(done), onSettled: () => setBusy('') },
    )
  }
  const e = (item.theirs ?? item.mine)!
  const head = item.type === 'new' ? `${first} added` : item.type === 'changed' ? `${first} changed this` : `${first} deleted this`
  return (
    <div className={cn('px-4 py-3.5', className)}>
      <div className="flex items-start gap-3">
        <div className="min-w-0 flex-1">
          <p className="text-[12px] font-semibold uppercase tracking-wide text-ink-3">{head}</p>
          <p className="mt-0.5 truncate text-[15px] font-semibold tracking-tight">{loanPhrase(e.kind, first)}</p>
          <p className="truncate text-[13px] text-ink-3">
            {shortDate(e.occurredAt.slice(0, 10))}
            {e.note && ` · ${e.note}`}
          </p>
          {item.type === 'changed' && item.mine && (
            <p className="mt-0.5 text-[13px] text-warn">
              Yours: {loanPhrase(item.mine.kind, first).toLowerCase()} {money(item.mine.amount)}
            </p>
          )}
          {item.type === 'new' && item.match && (
            <div className="mt-2 text-[13px]">
              <p className="font-semibold text-ink">Is this the same as yours?</p>
              <p className="text-ink-2">
                {loanPhrase(item.match.kind, first)} {money(item.match.amount)} · {shortDate(item.match.occurredAt.slice(0, 10))}
                {item.match.note && ` · ${item.match.note}`}
              </p>
            </div>
          )}
        </div>
        <Amount value={e.amount} tone={loanIn(e.kind) ? 'pos' : 'none'} className="pt-4 text-[16px] font-semibold" />
      </div>
      <div className="mt-3 flex flex-wrap gap-2">
        {item.type === 'new' && (
          <>
            {item.match ? (
              <Button size="sm" loading={busy === 'match'} onClick={() => act('match', 'Linked with your entry')}>
                Yes, same
              </Button>
            ) : null}
            <Button size="sm" variant={item.match ? 'secondary' : 'primary'} onClick={() => onAdd(item.theirs!)}>
              {item.match ? 'No, add it' : 'Add'}
            </Button>
            <Button size="sm" variant="ghost" loading={busy === 'dismiss'} onClick={() => act('dismiss', 'Ignored')}>
              Not right
            </Button>
          </>
        )}
        {item.type === 'changed' && (
          <>
            <Button size="sm" loading={busy === 'update'} onClick={() => act('update', 'Updated yours')}>
              Update mine
            </Button>
            <Button size="sm" variant="ghost" loading={busy === 'dismiss'} onClick={() => act('dismiss', 'Kept yours')}>
              Keep mine
            </Button>
          </>
        )}
        {item.type === 'removed' && (
          <>
            <Button size="sm" variant="danger" loading={busy === 'delete'} onClick={() => act('delete', 'Deleted yours too')}>
              Delete mine
            </Button>
            <Button size="sm" variant="ghost" loading={busy === 'keep'} onClick={() => act('keep', 'Kept yours')}>
              Keep mine
            </Button>
          </>
        )}
      </div>
    </div>
  )
}

/** Adding a friend's entry: just which of your accounts the money moved in. */
function AddForm({ entry, first, onDone }: { entry: LoanEntry; first: string; onDone: () => void }) {
  const d = useData()
  const resolve = useResolveFriend()
  const accounts = d.activeAccounts
  const last = (() => {
    try {
      return Number(localStorage.getItem('kosh:lastAccount'))
    } catch {
      return 0
    }
  })()
  const [accountId, setAccountId] = useState(accounts.find((a) => a.id === last)?.id ?? accounts[0]?.id ?? 0)
  const letOff = entry.kind === 'forgiven' || entry.kind === 'wrote-off'
  return (
    <div className="space-y-5">
      <p className="px-1 text-[14px] leading-relaxed text-ink-2">
        {letOff
          ? `Pick the account the original loan went through. No money moves: what's owed just goes down.`
          : loanIn(entry.kind)
            ? `Which account did the money come into?`
            : `Which account did the money go out of?`}
      </p>
      <div className="flex flex-wrap gap-2">
        {accounts.map((a) => (
          <Chip key={a.id} active={a.id === accountId} color={a.color} onClick={() => setAccountId(a.id)}>
            <span>{a.icon}</span> {a.name}
          </Chip>
        ))}
      </div>
      <Button
        size="lg"
        className="w-full"
        disabled={!accountId}
        loading={resolve.isPending}
        onClick={() =>
          resolve.mutate(
            { action: 'add', theirId: entry.id, accountId },
            {
              onSuccess: () => {
                haptic()
                toast.success(`Added. Same as ${first}'s now.`)
                onDone()
              },
            },
          )
        }
      >
        Add {money(entry.amount)}
      </Button>
    </div>
  )
}
