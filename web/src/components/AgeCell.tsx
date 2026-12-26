import { useSyncExternalStore } from 'react'
import { formatAbsoluteTime, formatAge, formatCreatedAt } from '@/lib/time'
import { cn } from '@/lib/utils'

// One clock for the whole table. React only re-renders a cell when its
// formatted age actually changes, e.g. once an hour for "12h".
const listeners = new Set<() => void>()
let observedAt = Date.now()
let timer: number
function subscribe(listener: () => void) {
  if (listeners.size === 0) {
    observedAt = Date.now()
    timer = window.setInterval(() => {
      observedAt = Date.now()
      for (const update of listeners) update()
    }, 30_000)
  }
  listeners.add(listener)
  return () => {
    listeners.delete(listener)
    if (listeners.size === 0) window.clearInterval(timer)
  }
}

/** Relative age — k9s/kubectl style (14h, 3d). */
export function AgeCell({
  value,
  className,
}: {
  value: unknown
  className?: string
}) {
  const age = useSyncExternalStore(subscribe, () => formatAge(value, observedAt))
  const abs = formatAbsoluteTime(value)
  const missing = age === '-'

  return (
    <span
      className={cn(
        'font-mono text-[12px] tabular-nums tracking-wide',
        missing ? 'text-text-dim' : 'text-text',
        className,
      )}
      title={abs || undefined}
    >
      {age}
    </span>
  )
}

/** Absolute creation time for table columns. */
export function CreatedCell({
  value,
  className,
}: {
  value: unknown
  className?: string
}) {
  const text = formatCreatedAt(value)
  const abs = formatAbsoluteTime(value)
  const missing = text === '-'

  return (
    <span
      className={cn(
        'font-mono text-[11px] tabular-nums',
        missing ? 'text-text-dim' : 'text-text',
        className,
      )}
      title={abs || undefined}
    >
      {missing ? '-' : text}
    </span>
  )
}

/**
 * k9s-inspired stacked time: Age on top, Created underneath.
 * Use when horizontal space is tight (optional alternative to two columns).
 */
export function AgeCreatedStack({ value }: { value: unknown }) {
  return (
    <div className="flex flex-col leading-tight">
      <AgeCell value={value} />
      <CreatedCell value={value} className="mt-0.5 opacity-90" />
    </div>
  )
}
