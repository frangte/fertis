import { useQuery } from '@tanstack/react-query'
import { api } from '../api/client'

export const meQuery = { queryKey: ['me'], queryFn: api.me, retry: false, staleTime: Infinity } as const

/** The logged-in user and what the UI may offer them (the server enforces the same rules). */
export function useMe() {
  const me = useQuery(meQuery).data
  return { me, isSuper: me?.role === 'superadmin', canWrite: me?.role === 'superadmin' || me?.role === 'admin' }
}
