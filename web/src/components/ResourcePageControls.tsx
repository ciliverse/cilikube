import { useId, useState, type KeyboardEventHandler, type Ref } from 'react'
import { ChevronLeft, ChevronRight, Search, Star, Tags, X } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { Button, HudSelect } from '@/components/ui'
import type { useResourcePages } from '@/hooks/useResourcePages'

type Pages = ReturnType<typeof useResourcePages>

export function ResourceFilters({ pages, search, onKeyDown }: {
  pages: Pages; search: Ref<HTMLInputElement>; onKeyDown: KeyboardEventHandler
}) {
  const { t } = useTranslation()
  const [name, setName] = useState(pages.filter.name)
  const [labels, setLabels] = useState(pages.filter.labels)
  const [showLabels, setShowLabels] = useState(!!labels)
  const labelId = useId()
  const favoritesOnly = pages.view.favoritesOnly
  return (
    <form role="search" aria-label={t('resourceList.searchScope')} onKeyDown={onKeyDown}
      className="resource-filters mb-3 flex shrink-0 flex-wrap items-center gap-2" onSubmit={e => {
      e.preventDefault()
      const filter = { name: name.trim(), labels: labels.trim() }
      setName(filter.name)
      setLabels(filter.labels)
      pages.apply(filter)
    }}>
      <div role="group" aria-label={t('resourceList.range')} className="resource-switch">
        <button type="button" aria-pressed={!favoritesOnly} onClick={() => favoritesOnly && pages.toggleFavorites()}>
          {t('resourceList.all')}
        </button>
        <button type="button" aria-pressed={favoritesOnly} onClick={() => !favoritesOnly && pages.toggleFavorites()}>
          <Star size={13} fill={favoritesOnly ? 'currentColor' : 'none'} />{t('resourceList.favorites')}
        </button>
      </div>
      <label className="resource-search relative min-w-0 flex-[1_1_9rem] sm:max-w-72">
        <Search size={15} className="absolute top-1/2 left-3 -translate-y-1/2 text-text-dim" />
        <input type="search" ref={search} value={name} onChange={e => setName(e.target.value)}
          title={t('resourceList.shortcuts')} aria-keyshortcuts="Alt+/" autoComplete="off"
          aria-label={t('resourceList.name')} placeholder={t('resourceList.name')} className="hud-field h-9 w-full pl-9! text-sm!" />
      </label>
      <Button type="button" variant="outline" className="resource-tags hidden h-10 w-10 p-0"
        aria-label={t('resourceList.toggleLabels')} title={t('resourceList.toggleLabels')}
        aria-expanded={showLabels} aria-controls={labelId} onClick={() => setShowLabels(!showLabels)}>
        <Tags size={16} />
        {(labels || pages.filter.labels) && <span className="size-1.5 rounded-full bg-cyan" />}
      </Button>
      <label id={labelId} data-expanded={showLabels} className="resource-labels relative min-w-0 flex-[1_1_9rem] sm:max-w-72">
        <Tags size={15} className="absolute top-1/2 left-3 -translate-y-1/2 text-text-dim" />
        <input value={labels} onChange={e => setLabels(e.target.value)} spellCheck={false} autoComplete="off"
          aria-label={t('resourceList.labels')} placeholder={t('resourceList.labels')} className="hud-field h-9 w-full pl-9! text-sm!" />
      </label>
      <Button type="submit" variant="outline" aria-label={t('common.search')} className="resource-submit h-9 px-3">
        <Search size={15} className="sm:hidden" /><span className="hidden sm:inline">{t('common.search')}</span>
      </Button>
      {(name || labels || pages.filter.name || pages.filter.labels) && (
        <Button type="button" variant="ghost" aria-label={t('resourceList.clear')} className="resource-clear h-9 px-2" onClick={() => {
          setName(''); setLabels(''); pages.apply({ name: '', labels: '' })
        }}><X size={14} /><span className="hidden sm:inline">{t('resourceList.clear')}</span></Button>
      )}
      {!favoritesOnly && <label className="resource-live ml-auto flex cursor-pointer items-center gap-2 text-xs text-text-dim">
        <input className="accent-cyan" type="checkbox" checked={pages.live}
          onChange={e => pages.setLive(e.target.checked)} />
        {t(pages.live && pages.page > 1 ? 'resourceList.paused' : 'resourceList.live')}
      </label>}
    </form>
  )
}

export function ResourcePager({ pages }: { pages: Pages }) {
  const { t } = useTranslation()
  const { query, page } = pages
  return (
    <nav aria-label={t('resourceList.pagination')} className="resource-pager flex shrink-0 flex-wrap items-center gap-1.5 pt-2 pr-24 sm:gap-2 text-xs text-text-dim">
      <span role="status" className="hidden tabular-nums sm:mr-auto sm:block">
        {t('resourceList.page', { page, size: query.data?.items.length ?? 0 })}
      </span>
      <span className="hidden text-xs tabular-nums min-[360px]:block sm:hidden">{page}</span>
      <HudSelect className="w-28 sm:w-32 max-sm:[&>button]:text-xs! max-sm:[&>button]:px-1.5!" aria-label={t('resourceList.size')} value={String(pages.limit)}
        onChange={v => pages.resize(Number(v))}
        options={[25, 50, 100].map(size => ({ value: String(size), label: t('resourceList.perPage', { size }) }))} />
      <Button type="button" variant="outline" className="size-8 p-0" aria-label={t('resourceList.prev')}
        disabled={page === 1 || query.isFetching} onClick={pages.back}><ChevronLeft size={16} /></Button>
      <Button type="button" variant="outline" className="size-8 p-0" aria-label={t('resourceList.next')}
        disabled={!pages.forward || query.isFetching || query.isError} onClick={pages.forward ?? undefined}><ChevronRight size={16} /></Button>
    </nav>
  )
}
