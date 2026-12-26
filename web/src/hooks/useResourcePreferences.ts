import { useEffect, useState } from 'react'
import { favoriteLimit, parseFavorites, parseHiddenColumns, type Favorite } from '@/lib/resourceView'

// ResourceTable remounts whenever the account, resource or scope changes.
function usePreference<T>(key: string, parse: (value: string | null) => T) {
  function read() {
    try { return parse(localStorage.getItem(key)) } catch { return parse(null) }
  }
  const [value, setValue] = useState(read)
  const [failed, setFailed] = useState(false)
  useEffect(() => {
    function sync(event: StorageEvent) {
      if (event.storageArea !== localStorage || (event.key !== key && event.key !== null)) return
      setValue(parse(event.newValue))
      setFailed(false)
    }
    window.addEventListener('storage', sync)
    return () => window.removeEventListener('storage', sync)
  }, [key, parse])

  function save(next: T) {
    setValue(next)
    try {
      localStorage.setItem(key, JSON.stringify(next))
      setFailed(false)
    } catch {
      setFailed(true)
    }
  }
  return { value, failed, save }
}

export function useResourcePreferences(account: string, resource: string, cluster: string, namespace: string) {
  const columns = usePreference('cilikube_columns:' + JSON.stringify([account, resource]), parseHiddenColumns)
  const stars = usePreference('cilikube_favorites:' + JSON.stringify([account, resource, cluster]), parseFavorites)
  const all = stars.value
  const favorites = all.filter(item => !namespace || item.namespace === namespace)
  const index = new Map(favorites.map(item => [item.uid, item.namespace]))
  function includes(fav: Favorite) {
    return index.get(fav.uid) === fav.namespace
  }
  const full = all.length >= favoriteLimit
  function toggle(fav: Favorite) {
    if (includes(fav)) stars.save(all.filter(item => item.uid !== fav.uid))
    else if (!full && !all.some(item => item.uid === fav.uid)) stars.save([...all, fav])
  }
  return {
    hidden: columns.value, setHidden: columns.save,
    favorites, includes, toggle, full,
    clear: () => stars.save(all.filter(item => !includes(item))),
    failed: columns.failed || stars.failed,
  }
}
