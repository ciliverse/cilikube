import { useEffect, useId, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { Input } from '@/components/ui'

const selectClass = 'rounded border border-line bg-panel-solid px-3 py-2.5 text-sm text-text'
const field = 'flex flex-col gap-1 text-xs text-text-dim'
const CUSTOM = '__custom__'

/** A select with common values, and optionally a custom entry. Bump resetKey after loading new values into the form. */
export function ChoiceField({
  label,
  value,
  options,
  onChange,
  placeholder,
  resetKey,
  suggestions,
  allowCustom = true,
}: {
  label: string
  value: string
  options: { value: string; label: string }[]
  onChange: (value: string) => void
  placeholder?: string
  resetKey: number
  /** Offered as completions while typing a custom value. */
  suggestions?: string[]
  /** When false, only the listed options can be chosen (auth, topology, CNI, …). */
  allowCustom?: boolean
}) {
  const { t } = useTranslation()
  const listId = useId()
  const known = options.some((item) => item.value === value)
  const latest = useRef({ value, options })
  latest.current = { value, options }
  const [custom, setCustom] = useState(allowCustom && !known)
  const optionKey = options.map((item) => item.value).join('\n')
  useEffect(() => {
    const current = latest.current
    setCustom(allowCustom && !current.options.some((item) => item.value === current.value))
  }, [resetKey, optionKey, allowCustom])
  // An unknown value with allowCustom still needs the text box; without it, fall back to the first option visually.
  const showCustom = allowCustom && (custom || !known)
  const selectValue = showCustom ? CUSTOM : known ? value : options[0]?.value || ''
  return (
    <label className={field}>
      {label}
      {options.length ? (
        <select
          className={selectClass}
          value={selectValue}
          onChange={(event) => {
            if (event.target.value === CUSTOM) {
              setCustom(true)
              return
            }
            setCustom(false)
            onChange(event.target.value)
          }}
        >
          {options.map((item) => (
            <option key={item.value || 'empty'} value={item.value}>
              {item.label}
            </option>
          ))}
          {allowCustom ? <option value={CUSTOM}>{t('provision.custom')}</option> : null}
        </select>
      ) : null}
      {showCustom || !options.length ? (
        <>
          <Input
            value={value}
            placeholder={placeholder}
            list={suggestions?.length ? listId : undefined}
            onChange={(event) => onChange(event.target.value)}
          />
          {suggestions?.length ? (
            <datalist id={listId}>
              {suggestions.map((item) => (
                <option key={item} value={item} />
              ))}
            </datalist>
          ) : null}
        </>
      ) : null}
    </label>
  )
}
