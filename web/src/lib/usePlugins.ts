import { useQuery } from '@tanstack/react-query'
import { listPlugins } from '@/api/plugins'
import { useAuth } from '@/store/auth'

export function usePlugins() {
  const { user, isAuthenticated } = useAuth()
  const query = useQuery({
    queryKey: ['plugins', user?.id],
    queryFn: listPlugins,
    enabled: isAuthenticated,
    retry: false,
    refetchInterval: 30_000,
    staleTime: 10_000,
  })
  return { ...query, items: query.isSuccess ? query.data : [] }
}
