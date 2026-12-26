// Share a bounded number of slots across reads. A canceled operation is
// removed from the queue even when all active calls are still pending.
export function createReadQueue(limit: number) {
  const pending = new Set<() => void>()
  let active = 0
  return async function read<T>(signal: AbortSignal, run: () => Promise<T>) {
    if (active >= limit) {
      await new Promise<void>((resolve, reject) => {
        const cancel = () => {
          pending.delete(start)
          reject(signal.reason)
        }
        const start = () => {
          pending.delete(start)
          signal.removeEventListener('abort', cancel)
          resolve()
        }
        signal.throwIfAborted()
        pending.add(start)
        signal.addEventListener('abort', cancel, { once: true })
      })
    } else active++
    try {
      signal.throwIfAborted()
      return await run()
    } finally {
      const next = pending.values().next().value
      if (next) next()
      else active--
    }
  }
}
