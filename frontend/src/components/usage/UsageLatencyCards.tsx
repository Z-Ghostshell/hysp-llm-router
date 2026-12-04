import type { UsageLatency } from '../../api/client'
import { formatMs } from './usageFormat'

type Props = {
  latency: UsageLatency | null
}

function LatencyCard({
  title,
  p50,
  p95,
}: {
  title: string
  p50?: number | null
  p95?: number | null
}) {
  return (
    <div className="rounded-xl border border-cyan-500/15 bg-slate-900/50 p-4">
      <div className="text-xs font-medium uppercase tracking-wider text-slate-500">{title}</div>
      <div className="mt-2 grid grid-cols-2 gap-2 text-sm">
        <div>
          <div className="text-[10px] uppercase text-slate-600">p50</div>
          <div className="font-mono text-slate-200">{formatMs(p50)}</div>
        </div>
        <div>
          <div className="text-[10px] uppercase text-slate-600">p95</div>
          <div className="font-mono text-slate-200">{formatMs(p95)}</div>
        </div>
      </div>
    </div>
  )
}

export default function UsageLatencyCards({ latency }: Props) {
  if (!latency) {
    return (
      <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
        {['Queue wait', 'TTFB', 'Decode', 'Total'].map((t) => (
          <LatencyCard key={t} title={t} />
        ))}
      </div>
    )
  }
  return (
    <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
      <LatencyCard title="Queue wait" p50={latency.queue_wait_p50} p95={latency.queue_wait_p95} />
      <LatencyCard title="TTFB" p50={latency.ttfb_p50} p95={latency.ttfb_p95} />
      <LatencyCard title="Decode" p50={latency.decode_p50} p95={latency.decode_p95} />
      <LatencyCard title="Total" p50={latency.total_p50} p95={latency.total_p95} />
    </div>
  )
}
