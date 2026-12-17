import { Eye, EyeOff } from 'lucide-react'
import { toast } from 'sonner'
import { HoldingBlock, StockPanel, VerdictBadge, ZakatChoice } from '../components/InvestForms'
import { EmptyState, IconButton, ScreenHeader } from '../components/ui'
import { errorMessage } from '../lib/api'
import { assetKinds, assetLabel, useStock, useUnwatch, useWatch } from '../lib/invest'
import { haptic } from '../lib/look'

/** Everything Kosh knows about one stock or fund, on its own page. */
export function InvestStock({ id }: { id: number }) {
  const q = useStock(id)
  const v = q.data
  const watch = useWatch()
  const unwatch = useUnwatch()
  if (q.isError) {
    return (
      <div>
        <ScreenHeader title="Not found" back="/invest/holdings" />
        <EmptyState icon={<span className="text-[28px]">📊</span>} title="This isn’t in Kosh" />
      </div>
    )
  }
  if (!v) {
    return (
      <div>
        <ScreenHeader title="" back="/invest/holdings" />
        <div className="h-40 animate-pulse rounded-[22px] bg-surface" />
      </div>
    )
  }
  const x = v.asset
  const toggleWatch = () => {
    haptic(8)
    if (v.watched) unwatch.mutate(x.id, { onSuccess: () => toast.success('Taken off your watchlist'), onError: (e) => toast.error(errorMessage(e)) })
    else
      watch.mutate(
        { isin: x.isin ?? '', symbol: x.symbol, name: x.name, kind: x.kind },
        { onSuccess: () => toast.success('Watching it'), onError: (e) => toast.error(errorMessage(e)) },
      )
  }
  return (
    <div>
      <ScreenHeader
        title={
          <span className="flex items-center gap-2">
            <span className="truncate">{assetLabel(x)}</span>
            {v.shariah && x.kind === 'stock' && <VerdictBadge verdict={v.shariah.verdict} />}
          </span>
        }
        subtitle={[x.name && x.name !== x.symbol ? x.name : '', assetKinds[x.kind], x.isin ?? ''].filter(Boolean).join(' · ')}
        back="/invest/holdings"
        actions={
          !v.held && (
            <IconButton label={v.watched ? 'Stop watching' : 'Watch it'} onClick={toggleWatch}>
              {v.watched ? <EyeOff className="size-5" /> : <Eye className="size-5" />}
            </IconButton>
          )
        }
      />
      <div className="space-y-5 rounded-[22px] bg-surface p-4 shadow-card">
        {v.held && <HoldingBlock holding={v.held} bare />}
        {v.held && x.kind === 'stock' && <ZakatChoice assetId={x.id} value={v.zakatAs ?? ''} />}
        <StockPanel assetId={id} full />
      </div>
    </div>
  )
}
