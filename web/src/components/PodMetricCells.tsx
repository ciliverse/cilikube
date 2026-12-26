import { cn } from '@/lib/utils'

function toneForRatio(ratio?: number): string {
  if (ratio == null || !Number.isFinite(ratio) || ratio <= 0) return 'text-text-dim'
  if (ratio >= 1) return 'text-danger'
  if (ratio >= 0.8) return 'text-warn'
  return 'text-text'
}

export function MetricValue({
  value,
  title,
  ratio,
}: {
  value?: string
  title?: string
  ratio?: number
}) {
  const text = value && value !== '' ? value : '-'
  return (
    <span
      className={cn('font-mono text-[12px] tabular-nums', toneForRatio(ratio))}
      title={title}
    >
      {text}
    </span>
  )
}

/** Compact k9s-style percent cell (%CPU/R, %MEM/L, …). */
export function PercentCell({
  percent,
  ratio,
  hint,
}: {
  percent?: string
  ratio?: number
  hint?: string
}) {
  return <MetricValue value={percent} ratio={ratio} title={hint} />
}
