import { useState } from 'react'

/** Keep layout controls usable when the browser blocks preference storage. */
export function useStoredFlag(key: string, fallback: boolean) {
  const [value, setValue] = useState(() => {
    try {
      const saved = localStorage.getItem(key)
      if (saved === '0' || saved === '1') return saved === '1'
    } catch {
      // Use the default layout.
    }
    return fallback
  })

  const update = (next: boolean) => {
    setValue(next)
    try {
      localStorage.setItem(key, next ? '1' : '0')
    } catch {
      // Keep the in-memory choice for this session.
    }
  }
  return [value, update] as const
}
