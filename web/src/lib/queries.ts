import { useQuery } from '@tanstack/react-query'
import { api } from '../api'

export const queryKeys = {
  dashboard: ['dashboard'] as const,
  ready: ['ready'] as const,
  settings: ['settings'] as const,
  runs: (limit: number) => ['runs', limit] as const,
  run: (id: string) => ['run', id] as const,
  categories: ['categories'] as const,
  integrations: ['integrations'] as const,
  followUps: ['follow-ups'] as const,
  sources: (q: string) => ['sources', q] as const,
  sync: ['sync'] as const,
}

export function useDashboard() {
  return useQuery({
    queryKey: queryKeys.dashboard,
    queryFn: api.dashboard,
    refetchInterval: (query) => (query.state.data?.active_run ? 2500 : 15000),
  })
}

export function useReady() {
  return useQuery({
    queryKey: queryKeys.ready,
    queryFn: api.ready,
    retry: 0,
    refetchInterval: 30000,
  })
}

export function useRuns(limit = 30) {
  return useQuery({
    queryKey: queryKeys.runs(limit),
    queryFn: () => api.runs(limit),
    refetchInterval: (query) => (query.state.data?.items.some((r) => r.status === 'pending' || r.status === 'running') ? 2500 : 15000),
  })
}

export function useRunDetail(id?: string) {
  return useQuery({
    queryKey: queryKeys.run(id ?? ''),
    queryFn: () => api.run(id as string),
    enabled: Boolean(id),
    refetchInterval: (query) => {
      const data = query.state.data
      const status = data?.run.status
      if (status === 'pending' || status === 'running') return 2000
      const hasPendingSummary = Boolean(data?.sync_summary && data.sync_summary.pending > 0)
      const hasPendingItem = Boolean(data?.sync?.some((m) => m.status === 'pending' || m.status === 'sending'))
      return hasPendingSummary || hasPendingItem ? 3000 : false
    },
  })
}

export function useSettings() {
  return useQuery({ queryKey: queryKeys.settings, queryFn: api.settings, staleTime: 60000 })
}

export function useIntegrations() {
  return useQuery({ queryKey: queryKeys.integrations, queryFn: api.integrations })
}

export function useCategories() {
  return useQuery({ queryKey: queryKeys.categories, queryFn: api.categories })
}

export function useFollowUps() {
  return useQuery({ queryKey: queryKeys.followUps, queryFn: () => api.followUps(100), refetchInterval: 20000 })
}

export function useSources(q: string) {
  return useQuery({ queryKey: queryKeys.sources(q), queryFn: () => api.sources(q, 80), placeholderData: (prev) => prev })
}

export function useSync() {
  return useQuery({ queryKey: queryKeys.sync, queryFn: api.sync })
}
