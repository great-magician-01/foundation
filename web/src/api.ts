import type {
  Category,
  DashboardResponse,
  FollowTask,
  IntegrationUpdatePayload,
  IntegrationView,
  ItemsResponse,
  ItemResponse,
  RunDetailResponse,
  RunSummary,
  Settings,
  SourceArtifact,
  SourceListRow,
  SyncResponse,
} from './types'

export class ApiError extends Error {
  status: number
  code: string
  requestId?: string
  details?: unknown

  constructor(message: string, status: number, code = 'api_error', requestId?: string, details?: unknown) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
    this.requestId = requestId
    this.details = details
  }
}

interface ErrorEnvelope {
  error?: {
    code?: string
    message?: string
    request_id?: string
    details?: unknown
  }
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  let response: Response
  try {
    response = await fetch(path, {
      ...init,
      credentials: 'same-origin',
      headers: {
        Accept: 'application/json',
        ...(init?.body ? { 'Content-Type': 'application/json' } : {}),
        ...(init?.headers ?? {}),
      },
    })
  } catch {
    throw new ApiError('无法连接到 Foundation 服务，请确认 NAS 服务正在运行。', 0, 'network_error')
  }
  const text = await response.text()
  let body: unknown = null
  if (text) {
    try {
      body = JSON.parse(text)
    } catch {
      body = null
    }
  }
  if (!response.ok) {
    const env = body as ErrorEnvelope | null
    const message = env?.error?.message || (typeof body === 'string' ? body : '') || `请求失败（HTTP ${response.status}）`
    throw new ApiError(message, response.status, env?.error?.code || 'http_error', env?.error?.request_id, env?.error?.details)
  }
  return body as T
}

function get<T>(path: string): Promise<T> {
  return request<T>(path, { method: 'GET' })
}

function post<T>(path: string, payload?: unknown): Promise<T> {
  return request<T>(path, { method: 'POST', body: JSON.stringify(payload ?? {}) })
}

export const api = {
  dashboard: () => get<DashboardResponse>('/api/dashboard'),
  ready: () => get<{ status: string }>('/api/ready'),
  runs: (limit = 30) => get<ItemsResponse<RunSummary>>(`/api/runs?limit=${limit}`),
  run: (id: string) => get<RunDetailResponse>(`/api/runs/${encodeURIComponent(id)}`),
  startRun: (editionDate?: string) => post<{ run: RunSummary }>('/api/runs/start', editionDate ? { edition_date: editionDate } : {}),
  categories: () => get<ItemsResponse<Category>>('/api/categories'),
  updateCategory: (payload: Omit<Category, 'sort_order' | 'updated_at'>) => post<ItemResponse<Category>>('/api/categories/update', payload),
  settings: () => get<Settings>('/api/settings'),
  updateSettings: (payload: { schedule_cron?: string; lookback_hours?: number; follow_pull_limit?: number }) => post<Settings>('/api/settings/update', payload),
  integrations: () => get<IntegrationView>('/api/integrations'),
  updateIntegrations: (payload: IntegrationUpdatePayload) => post<IntegrationView>('/api/integrations/update', payload),
  followUps: (limit = 100) => get<ItemsResponse<FollowTask>>(`/api/follow-ups?limit=${limit}`),
  sources: (q = '', limit = 80) => get<ItemsResponse<SourceListRow>>(`/api/sources?limit=${limit}&q=${encodeURIComponent(q)}`),
  source: (id: string) => get<ItemResponse<SourceArtifact>>(`/api/sources/${encodeURIComponent(id)}`),
  sync: () => get<SyncResponse>('/api/sync?limit=50'),
  retrySync: () => post<{ reset: number }>('/api/sync/retry'),
}

export function errorMessage(error: unknown): string {
  if (error instanceof ApiError) return error.message
  if (error instanceof Error) return error.message
  return '发生未知错误'
}
