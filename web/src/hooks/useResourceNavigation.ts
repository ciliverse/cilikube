import { useEffect, useLayoutEffect, useRef, type KeyboardEvent, type MouseEvent } from 'react'
import { saveResourceVisit, type ResourceVisit } from '@/lib/resourceView'
import type { useResourcePages } from './useResourcePages'

function names(table: HTMLTableElement | null) {
  return Array.from(table?.querySelectorAll<HTMLAnchorElement>('a[data-resource-link]') ?? [])
}

function focusRow(link?: HTMLAnchorElement) {
  if (!link) return
  link.focus({ preventScroll: true })
  const row = link.closest('tr')
  const panel = link.closest('.hud-table-scroll')
  if (!row || !panel) return
  const bounds = panel.getBoundingClientRect()
  const position = row.getBoundingClientRect()
  const header = panel.querySelector('thead')?.offsetHeight ?? 0
  if (position.top < bounds.top + header) panel.scrollTop += position.top - bounds.top - header
  else if (position.bottom > bounds.bottom) panel.scrollTop += position.bottom - bounds.bottom
}

export function useResourceNavigation(key: string, pages: ReturnType<typeof useResourcePages>, visit?: ResourceVisit) {
  const search = useRef<HTMLInputElement>(null)
  const table = useRef<HTMLTableElement>(null)
  const pending = useRef(visit)
  const { isSuccess, isError } = pages.query

  useEffect(() => {
    function shortcut(event: globalThis.KeyboardEvent) {
      if (event.defaultPrevented || event.isComposing || !event.altKey || event.ctrlKey || event.metaKey ||
        event.shiftKey || (event.code !== 'Slash' && event.key !== '/')) return
      if (!search.current || search.current.closest('[inert]') ||
        document.querySelector('dialog[open], [aria-modal="true"]') ||
        document.activeElement?.closest('textarea, [contenteditable="true"], [role="listbox"]')) return
      event.preventDefault()
      search.current.focus()
      search.current.select()
    }
    document.addEventListener('keydown', shortcut)
    return () => document.removeEventListener('keydown', shortcut)
  }, [])

  useLayoutEffect(() => {
    const saved = pending.current
    if (!saved || (!isSuccess && !isError)) return
    pending.current = undefined
    // A slow response must not steal focus from an already active control.
    if (document.activeElement !== document.body) return
    const panel = table.current?.parentElement
    const link = names(table.current).find(el => el.closest('tr')?.dataset.uid === saved.uid)
    if (!panel || !link || !saved.uid || pages.expired || isError) {
      search.current?.focus({ preventScroll: true })
      return
    }
    panel.scrollTop = saved.top
    panel.scrollLeft = saved.left
    focusRow(link)
  }, [isSuccess, isError, pages.expired])

  function remember(event: MouseEvent<HTMLTableElement>) {
    if (event.button || event.ctrlKey || event.metaKey || event.altKey || event.shiftKey) return
    const anchor = (event.target as Element).closest('a')
    const panel = event.currentTarget.parentElement
    if (!anchor || anchor.target === '_blank' || !panel) return
    saveResourceVisit(key, {
      ...pages.view, uid: anchor.closest('tr')?.dataset.uid ?? '',
      top: panel.scrollTop, left: panel.scrollLeft,
    })
  }

  function navigate(event: KeyboardEvent) {
    if (event.defaultPrevented || event.nativeEvent.isComposing || event.altKey || event.metaKey || event.ctrlKey || event.shiftKey) return
    const target = event.target as HTMLElement
    if (target instanceof HTMLInputElement && event.key === 'ArrowDown' && target.type !== 'checkbox') {
      const first = names(table.current)[0]
      if (!first) return
      event.preventDefault()
      focusRow(first)
      return
    }
    if (!target.matches('a[data-resource-link]')) return
    if (event.key === 'Escape') {
      event.preventDefault()
      search.current?.focus()
      return
    }
    if (!['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(event.key)) return
    event.preventDefault()
    const links = names(table.current)
    const index = links.findIndex(link => link === target)
    const next = event.key === 'Home' ? 0 : event.key === 'End' ? links.length - 1 :
      index + (event.key === 'ArrowDown' ? 1 : -1)
    if (next < 0) search.current?.focus()
    else focusRow(links[next])
  }

  return { search, table, remember, navigate }
}
