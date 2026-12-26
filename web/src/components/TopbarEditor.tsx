import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import {
  Check, ChevronDown, ChevronUp, GripVertical, Maximize, Moon, Pin, Plus, Search, SlidersHorizontal, X,
} from 'lucide-react'
import { HEIGHTS, LABELS, STYLES, TOOLS, pinnedItems, type Destination, type TopbarPrefs } from '@/nav/topbar'

const icons = { search: Search, theme: Moon, fullscreen: Maximize, customize: SlidersHorizontal }

export function TopbarEditor({ prefs, items, update }: {
  prefs: TopbarPrefs
  items: Map<string, Destination>
  update: (patch: Partial<TopbarPrefs>) => void
}) {
  const { t } = useTranslation()
  const [filter, setFilter] = useState('')
  const [drag, setDrag] = useState<string>()
  const [over, setOver] = useState<string>()
  const pins = pinnedItems(prefs.paths, items)
  const label = (item: Destination) => item.label || t(item.labelKey)
  const matches = [...items.values()].filter(item =>
    !prefs.paths.includes(item.to) &&
    [label(item), item.to, item.group && t(item.group)].some(v => v?.toLowerCase().includes(filter.trim().toLowerCase())),
  )

  function move(from: string, to: string) {
    if (from === to || !items.has(from) || !items.has(to)) return
    const paths = [...prefs.paths]
    const start = paths.indexOf(from)
    const end = paths.indexOf(to)
    if (start < 0 || end < 0) return
    paths.splice(start, 1)
    paths.splice(end, 0, from)
    update({ paths })
  }

  function choices<T extends string>(title: string, options: readonly T[], selected: T, choose: (v: T) => void) {
    return (
      <div className="bar-choice">
        <span>{title}</span>
        <div role="group" aria-label={title}>
          {options.map(option => (
            <button key={option} type="button" aria-pressed={option === selected} onClick={() => choose(option)}>
              {t('topbar.' + option)}
            </button>
          ))}
        </div>
      </div>
    )
  }

  return (
    <div className="bar-editor">
      <div className="bar-style-list" role="group" aria-label={t('topbar.style')}>
        {STYLES.map(style => (
          <button key={style} type="button" data-look={style} aria-pressed={prefs.style === style}
            onClick={() => update({ style })}>
            <span className="bar-sample" aria-hidden><i /><i /><i /><i /></span>
            <span>{t('topbar.' + style)}{prefs.style === style && <Check size={15} />}</span>
          </button>
        ))}
      </div>
      <div className="bar-choice-list">
        {choices(t('topbar.height'), HEIGHTS, prefs.height, height => update({ height }))}
        {choices(t('topbar.labels'), LABELS, prefs.labels, labels => update({ labels }))}
        {choices(t('topbar.align'), ['start', 'center'] as const, prefs.align, align => update({ align }))}
      </div>
      <div className="bar-tools" role="group" aria-label={t('topbar.tools')}>
        <h3>{t('topbar.tools')}<small className="min-[680px]:hidden text-text-dim font-normal">{t('topbar.narrow')}</small></h3>
        {TOOLS.map(tool => {
          const Icon = icons[tool]
          const shown = prefs.tools.includes(tool)
          return (
            <button key={tool} type="button" aria-pressed={shown}
              onClick={() => update({ tools: shown ? prefs.tools.filter(v => v !== tool) : [...prefs.tools, tool] })}>
              <Icon size={15} /> {t('topbar.' + tool)}
              <span>{shown && <Check size={12} />}</span>
            </button>
          )
        })}
      </div>
      <div className="bar-lists">
        <section>
          <h3><Pin size={15} />{t('topbar.pinned')} <span>{pins.length}</span></h3>
          <p>{t('topbar.dragHint')}</p>
          <div className="bar-list">
            {!pins.length && <p>{t('topbar.empty')}</p>}
            {pins.map((item, index) => (
              <div key={item.to} draggable className="bar-pin" data-path={item.to}
                data-over={over === item.to && drag !== item.to}
                onDragStart={e => {
                  e.dataTransfer.setData('text/plain', item.to)
                  e.dataTransfer.effectAllowed = 'move'
                  setDrag(item.to)
                }}
                onDragOver={e => {
                  if (!drag) return
                  e.preventDefault()
                  setOver(item.to)
                }}
                onDrop={e => {
                  e.preventDefault()
                  if (drag) move(drag, item.to)
                  setDrag(undefined)
                  setOver(undefined)
                }}
                onDragEnd={() => { setDrag(undefined); setOver(undefined) }}
              >
                <GripVertical className="bar-grip" size={15} />
                <item.icon size={16} /><span title={label(item)}>{label(item)}</span>
                {[-1, 1].map(delta => {
                  const target = pins[index + delta]
                  const name = t(delta < 0 ? 'navCustomizer.moveUp' : 'navCustomizer.moveDown')
                  return (
                    <button key={delta} type="button" className="nav-customizer-icon" disabled={!target}
                      title={name} aria-label={name + ' ' + label(item)} onClick={() => move(item.to, target.to)}>
                      {delta < 0 ? <ChevronUp size={15} /> : <ChevronDown size={15} />}
                    </button>
                  )
                })}
                <button type="button" className="nav-customizer-icon" title={t('topbar.remove')}
                  aria-label={t('topbar.remove') + ' ' + label(item)}
                  onClick={() => update({ paths: prefs.paths.filter(path => path !== item.to) })}>
                  <X size={15} />
                </button>
              </div>
            ))}
          </div>
        </section>
        <section>
          <h3>{t('topbar.available')}</h3>
          <label className="bar-filter">
            <Search size={15} />
            <input value={filter} onChange={e => setFilter(e.target.value)}
              placeholder={t('nav.filter')} aria-label={t('nav.filter')} />
          </label>
          <div className="bar-list">
            {!matches.length && <p>{t('nav.noMatches')}</p>}
            {matches.map(item => (
              <button key={item.to} type="button" className="bar-add" data-path={item.to}
                aria-label={t('topbar.add') + ' ' + label(item)}
                onClick={() => update({ paths: [...prefs.paths, item.to] })}>
                <item.icon size={16} /><span title={label(item)}>{label(item)}</span>
                <small>{item.group && t(item.group)}</small><Plus size={16} />
              </button>
            ))}
          </div>
        </section>
      </div>
    </div>
  )
}
