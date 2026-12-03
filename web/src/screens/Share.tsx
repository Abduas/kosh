import { useMutation, useQuery } from '@tanstack/react-query'
import { motion } from 'motion/react'
import { Check, Link2, UserPlus } from 'lucide-react'
import { useState } from 'react'
import { toast } from 'sonner'
import { loanPhrase } from '../components/Friends'
import { Amount, BigAmount } from '../components/Money'
import { Avatar, Button, Skeleton, cn } from '../components/ui'
import { api, ApiError, type ShareView } from '../lib/api'
import { shortDate } from '../lib/format'
import { haptic } from '../lib/look'
import { invalidateMoney } from '../lib/queries'
import { navigate } from '../lib/router'

/** Where to come back to after signing in to link (App.tsx reads it). */
export const SHARE_RETURN_KEY = 'kosh:share'

const firstName = (name: string) => name.split(' ')[0]

/**
 * The page behind a share link: what's between the sender and you, from
 * your side. Anyone with the link sees it; signed in to Kosh, you can link
 * it to your own.
 */
export function SharePage({ token }: { token: string }) {
  const view = useQuery({
    queryKey: ['share', token],
    queryFn: () => api<ShareView>('GET', `/api/share/${token}`),
    retry: (n, e) => !(e instanceof ApiError && e.status === 404) && n < 2,
  })

  return (
    <div className="mx-auto min-h-dvh w-full max-w-[520px] px-4 pb-16 pt-[max(env(safe-area-inset-top),20px)]">
      <a href="/" className="mb-8 flex items-center justify-center gap-2">
        <img src="/icon.svg" alt="" className="size-7" />
        <span className="text-[17px] font-bold tracking-tight">Kosh</span>
      </a>
      {view.isPending ? (
        <div className="space-y-4">
          <Skeleton className="mx-auto h-24 w-48" />
          <Skeleton className="h-48 rounded-[22px]" />
        </div>
      ) : view.isError ? (
        <div className="py-16 text-center">
          <p className="text-[17px] font-semibold">{view.error instanceof ApiError && view.error.status === 404 ? 'This link was turned off' : "Can't open this link"}</p>
          <p className="mt-1 text-[14px] text-ink-2">{view.error instanceof ApiError && view.error.status === 404 ? 'Ask for a new one.' : 'Check your connection, then try again.'}</p>
        </div>
      ) : (
        <ShareContent token={token} v={view.data} />
      )}
    </div>
  )
}

function ShareContent({ token, v }: { token: string; v: ShareView }) {
  const from = firstName(v.from)
  const settled = v.balance === 0
  const youOwe = v.balance > 0

  return (
    <div>
      <motion.div initial={{ opacity: 0, y: 8 }} animate={{ opacity: 1, y: 0 }} className="flex flex-col items-center text-center">
        <Avatar name={v.from} color="#0EA5E9" size={72} />
        <p className="mt-3 text-[14px] text-ink-3">{v.viewer?.self ? 'Your share link, as they see it' : `${v.from} shared this with you`}</p>
        <p className={cn('mt-5 text-[14px] font-semibold', settled ? 'text-ink-3' : youOwe ? 'text-neg' : 'text-pos')}>
          {settled ? 'All settled' : youOwe ? `You owe ${from}` : `${from} owes you`}
        </p>
        <div className={cn('text-[46px] font-bold leading-tight tracking-[-0.04em]', settled ? 'text-ink-3' : youOwe ? 'text-neg' : 'text-pos')}>
          {settled ? <Check className="mx-auto my-2 size-12" strokeWidth={2.5} /> : <BigAmount value={Math.abs(v.balance)} />}
        </div>
      </motion.div>

      <LinkBox token={token} v={v} />

      <h2 className="mb-2.5 mt-8 px-1 text-[13px] font-semibold uppercase tracking-[0.06em] text-ink-3">Entries</h2>
      {v.entries.length === 0 ? (
        <p className="py-8 text-center text-[14px] text-ink-3">Nothing between you yet.</p>
      ) : (
        <div className="overflow-hidden rounded-[22px] bg-surface shadow-card">
          {v.entries.map((e, i) => {
            const isIn = e.kind === 'borrow' || e.kind === 'collect' || e.kind === 'forgiven'
            return (
              <div key={i} className={cn('flex items-center gap-3 px-4 py-3', i > 0 && 'border-t border-line')}>
                <div className="min-w-0 flex-1">
                  <p className="truncate text-[15px] font-medium tracking-tight">{loanPhrase(e.kind, from)}</p>
                  <p className="truncate text-[13px] text-ink-3">
                    {shortDate(e.occurredAt.slice(0, 10))}
                    {e.note && ` · ${e.note}`}
                  </p>
                </div>
                <Amount value={e.amount} tone={isIn ? 'pos' : 'none'} className="text-[15px] font-semibold" />
              </div>
            )
          })}
        </div>
      )}
      {v.more && <p className="mt-3 text-center text-[13px] text-ink-3">Older entries aren't shown.</p>}
      <p className="mt-8 text-center text-[12px] text-ink-3">From {v.from}'s records in Kosh. Only the money between you two is shared.</p>
    </div>
  )
}

/** Linking the link to your own Kosh, or how to. */
function LinkBox({ token, v }: { token: string; v: ShareView }) {
  const from = firstName(v.from)
  const viewer = v.viewer
  const box = 'mt-7 rounded-[22px] bg-surface p-4 shadow-card'

  if (!viewer) {
    return (
      <div className={box}>
        <p className="text-[15px] font-semibold tracking-tight">Use Kosh too?</p>
        <p className="mt-1 text-[14px] leading-relaxed text-ink-2">
          Link this to your Kosh. Then every entry {from} adds shows up on your side to confirm, and yours on theirs.
        </p>
        <Button
          className="mt-3 w-full"
          icon={<Link2 className="size-[18px]" />}
          onClick={() => {
            try {
              sessionStorage.setItem(SHARE_RETURN_KEY, location.pathname)
            } catch {}
            navigate('/')
          }}
        >
          Sign in to link
        </Button>
      </div>
    )
  }
  if (viewer.self) {
    return <p className="mt-7 text-center text-[13px] text-ink-3">This is your own link. Send it to the person it's for.</p>
  }
  if (viewer.linkedPersonId) {
    return (
      <div className={cn(box, 'flex items-center gap-3')}>
        <Check className="size-5 shrink-0 text-pos" strokeWidth={2.6} />
        <p className="min-w-0 flex-1 text-[14px] font-medium">Linked with your Kosh</p>
        <Button size="sm" onClick={() => navigate(`/people/${viewer.linkedPersonId}`)}>
          Open
        </Button>
      </div>
    )
  }
  if (v.linked) {
    return <p className="mt-7 text-center text-[13px] text-ink-3">This is already linked with someone's Kosh. Ask {from} for a new link if that's wrong.</p>
  }
  return <LinkPicker token={token} v={v} />
}

function LinkPicker({ token, v }: { token: string; v: ShareView }) {
  const from = firstName(v.from)
  const people = (v.viewer?.people ?? []).filter((p) => !p.linked)
  // Someone with the same first name is probably them.
  const guess = people.find((p) => firstName(p.name).toLowerCase() === from.toLowerCase())
  const [pick, setPick] = useState<number>(guess?.id ?? 0)
  const link = useMutation({
    mutationFn: () => api<{ personId: number }>('POST', `/api/share/${token}/link`, pick ? { personId: pick } : { name: v.from }),
    onSuccess: (r) => {
      haptic()
      invalidateMoney()
      toast.success(`Linked with ${from}`)
      navigate(`/people/${r.personId}`, { replace: true })
    },
  })
  return (
    <div className="mt-7 rounded-[22px] bg-surface p-4 shadow-card">
      <p className="text-[15px] font-semibold tracking-tight">Link to your Kosh</p>
      <p className="mt-1 text-[14px] leading-relaxed text-ink-2">
        Who is {from} in your People? Your entries stay yours: nothing is added until you confirm it.
      </p>
      <div className="mt-3 max-h-64 space-y-1 overflow-y-auto">
        <PickRow active={pick === 0} onClick={() => setPick(0)} icon={<span className="grid size-9 place-items-center rounded-full bg-accent/12 text-accent"><UserPlus className="size-[18px]" /></span>}>
          Add {v.from} as someone new
        </PickRow>
        {people.map((p) => (
          <PickRow key={p.id} active={pick === p.id} onClick={() => setPick(p.id)} icon={<Avatar name={p.name} color={p.color} size={36} />}>
            {p.name}
          </PickRow>
        ))}
      </div>
      <Button className="mt-3 w-full" icon={<Link2 className="size-[18px]" />} loading={link.isPending} onClick={() => link.mutate()}>
        Link with {from}
      </Button>
    </div>
  )
}

function PickRow({ active, onClick, icon, children }: { active: boolean; onClick: () => void; icon: React.ReactNode; children: React.ReactNode }) {
  return (
    <button onClick={onClick} className={cn('press flex w-full items-center gap-3 rounded-2xl px-2 py-1.5 text-left', active && 'bg-surface-2')}>
      {icon}
      <span className="min-w-0 flex-1 truncate text-[15px] font-medium">{children}</span>
      {active && <Check className="size-5 text-accent" strokeWidth={2.6} />}
    </button>
  )
}
