import { useEffect, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { isAxiosError } from 'axios'
import { listResourcePage } from '@/api/resources'
import type { Favorite, ResourceVisit } from '@/lib/resourceView'
import { useAuth } from '@/store/auth'

type Filter = { name: string; labels: string }
const empty = { name: '', labels: '' }

export function useResourcePages(
  resource: string, clusterId: string, namespace: string, favorites: Favorite[], visit?: ResourceVisit,
) {
  const { user } = useAuth()
  const [filter, setFilter] = useState<Filter>(visit?.filter ?? empty)
  const [limit, setLimit] = useState(visit?.limit ?? 100)
  const [history, setHistory] = useState<string[]>(visit?.history ?? [])
  const [expired, setExpired] = useState(false)
  const [live, setLive] = useState(visit?.live ?? false)
  const [favoritesOnly, setFavoritesOnly] = useState(visit?.favoritesOnly ?? false)
  const cursor = favoritesOnly ? undefined : history.at(-1)
  const wanted = favoritesOnly ? favorites : undefined
  const query = useQuery({
    queryKey: [resource, clusterId, namespace, 'page', user?.id ?? user?.username, filter, limit, cursor, wanted],
    queryFn: ({ signal }) => listResourcePage({
      clusterId, resource, namespace, ...filter, limit, cursor, favorites: wanted,
    }, signal),
    enabled: Boolean(clusterId),
    retry: false,
    // Keep tokens, not every Pod spec. Returning to page one starts a fresh snapshot.
    gcTime: 0,
    refetchInterval: live && !cursor && !favoritesOnly ? 30_000 : false,
    refetchOnWindowFocus: true,
  })
  const gone = isAxiosError(query.error) && query.error.response?.status === 410
  useEffect(() => {
    if (gone && cursor) {
      setHistory([])
      setExpired(true)
    }
  }, [gone, cursor])

  const reset = () => {
    setHistory([])
    setExpired(false)
  }
  const refresh = () => {
    if (!favoritesOnly) reset()
    if (!cursor) void query.refetch()
  }
  const next = query.data?.metadata?.continue
  return {
    query, filter, limit, expired, live, setLive, refresh,
    view: { filter, limit, history, live, favoritesOnly },
    toggleFavorites: () => { setExpired(false); setFavoritesOnly(!favoritesOnly) },
    page: favoritesOnly ? 1 : history.length + 1,
    apply: (value: Filter) => {
      reset()
      setFilter(value)
      if (filter.name === value.name && filter.labels === value.labels && !cursor) void query.refetch()
    },
    resize: (size: number) => { reset(); setLimit(size) },
    back: () => { setExpired(false); setHistory(history.slice(0, -1)) },
    forward: next && !history.includes(next) ? () => { setExpired(false); setHistory([...history, next]) } : null,
  }
}
