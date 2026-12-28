import type { RunStatus } from '../types'

export type Tone = 'success' | 'info' | 'warning' | 'danger' | 'neutral'

export const runStatusMeta: Record<RunStatus, { label: string; tone: Tone }> = {
  pending: { label: '等待执行', tone: 'neutral' },
  running: { label: '执行中', tone: 'info' },
  succeeded: { label: '已发布', tone: 'success' },
  partial: { label: '部分完成', tone: 'warning' },
  failed: { label: '执行失败', tone: 'danger' },
}

export function triggerLabel(trigger: string): string {
  switch (trigger) {
    case 'scheduled': return '自动任务'
    case 'manual': return '手动运行'
    case 'catch_up': return '漏跑补执行'
    default: return trigger
  }
}

export function stageLabel(stage: string): string {
  switch (stage) {
    case 'pull_followups': return '拉取关注'
    case 'plan': return '搜索计划'
    case 'search': return '搜索'
    case 'fetch': return '正文抓取'
    case 'generate': return 'AI 整理'
    case 'save': return '本地保存与入队'
    default: return stage
  }
}

export function stageStatusLabel(status: string): string {
  switch (status) {
    case 'completed': return '已完成'
    case 'running': return '进行中'
    case 'failed': return '失败'
    case 'skipped': return '已跳过'
    case 'pending': return '等待中'
    default: return status
  }
}

export function stageStatusTone(status: string): Tone {
  switch (status) {
    case 'completed': return 'success'
    case 'running': return 'info'
    case 'failed': return 'danger'
    case 'skipped': return 'neutral'
    default: return 'neutral'
  }
}

export function syncStatusMeta(status?: string): { label: string; tone: Tone } {
  switch (status) {
    case 'sent': return { label: '已同步', tone: 'success' }
    case 'pending': return { label: '待同步', tone: 'warning' }
    case 'failed': return { label: '同步失败', tone: 'danger' }
    case 'draft': return { label: '仅本地', tone: 'neutral' }
    default: return { label: '未同步', tone: 'neutral' }
  }
}

export function syncKindLabel(kind: string): string {
  switch (kind) {
    case 'edition_upload': return '上传草稿'
    case 'edition_publish': return '发布版本'
    case 'follow_ack': return '确认关注结果'
    default: return kind
  }
}

export function followStatusMeta(status: string): { label: string; tone: Tone } {
  switch (status) {
    case 'completed': return { label: '已发现进展', tone: 'success' }
    case 'no_update': return { label: '无新进展', tone: 'neutral' }
    case 'failed': return { label: '执行失败', tone: 'danger' }
    default: return { label: '等待执行', tone: 'warning' }
  }
}

export function ackStatusLabel(status: string): string {
  switch (status) {
    case 'acked': return '云端已确认'
    case 'queued': return '等待发布后确认'
    case 'sending': return '正在确认'
    case 'failed': return '云端确认失败'
    case 'local': return '本地完成（云端未配置）'
    default: return '待确认'
  }
}

export function sourceStatusLabel(status: string): string {
  switch (status) {
    case 'fetched': return '已抓取正文'
    case 'summary_only': return '仅摘要'
    case 'failed': return '抓取失败'
    default: return status
  }
}

export function providerLabel(provider: string): string {
  switch (provider) {
    case 'tavily': return 'Tavily'
    case 'deepseek': return 'DeepSeek'
    default: return provider || '未知'
  }
}

export function shortId(id: string, length = 8): string {
  return id ? id.slice(0, length) : '—'
}

export function formatDateCN(date: string): string {
  const [y, m, d] = date.split('-').map(Number)
  if (!y || !m || !d) return date
  const dt = new Date(y, m - 1, d)
  return `${y}年${m}月${d}日 · ${new Intl.DateTimeFormat('zh-CN', { weekday: 'short' }).format(dt)}`
}

export function formatDateLong(date: string): string {
  const [y, m, d] = date.split('-').map(Number)
  if (!y || !m || !d) return date
  const dt = new Date(y, m - 1, d)
  return `${m}月${d}日，${new Intl.DateTimeFormat('zh-CN', { weekday: 'long' }).format(dt)}`
}

export function formatDateShort(date: string): string {
  const parts = date.split('-').map(Number)
  if (parts.length !== 3) return date
  return `${parts[1]}月${parts[2]}日`
}

export function parseDate(date: string): Date {
  const [y, m, d] = date.split('-').map(Number)
  return new Date(y || 1970, (m || 1) - 1, d || 1)
}

export function formatDateTime(value?: string | null, timeZone?: string): string {
  if (!value) return '—'
  const dt = new Date(value)
  if (Number.isNaN(dt.getTime())) return '—'
  return new Intl.DateTimeFormat('zh-CN', { month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', hour12: false, ...(timeZone ? { timeZone } : {}) }).format(dt)
}

export function formatTime(value?: string | null, timeZone?: string): string {
  if (!value) return '—'
  const dt = new Date(value)
  if (Number.isNaN(dt.getTime())) return '—'
  return new Intl.DateTimeFormat('zh-CN', { hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false, ...(timeZone ? { timeZone } : {}) }).format(dt)
}

export function formatClock(value?: string | null, timeZone?: string): string {
  if (!value) return '—'
  const dt = new Date(value)
  if (Number.isNaN(dt.getTime())) return '—'
  return new Intl.DateTimeFormat('zh-CN', { hour: '2-digit', minute: '2-digit', hour12: false, ...(timeZone ? { timeZone } : {}) }).format(dt)
}

export function formatDuration(seconds: number): string {
  if (!Number.isFinite(seconds) || seconds <= 0) return '0s'
  const total = Math.round(seconds)
  if (total < 60) return `${total}s`
  const mins = Math.floor(total / 60)
  const secs = total % 60
  return `${mins}m ${secs}s`
}

export function formatDurationParts(seconds: number): { value: string; unit: string } {
  if (!Number.isFinite(seconds) || seconds <= 0) return { value: '0', unit: 's' }
  const total = Math.round(seconds)
  if (total < 60) return { value: String(total), unit: 's' }
  const mins = Math.floor(total / 60)
  const secs = total % 60
  if (mins >= 60) return { value: `${Math.floor(mins / 60)}h ${mins % 60}m`, unit: '' }
  return { value: String(mins), unit: `min ${secs}s` }
}

export function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '仅摘要'
  if (bytes < 1024) return `${bytes} B`
  return `${(bytes / 1024).toFixed(1)} KB`
}

export function cronDescription(spec: string): string {
  const parts = spec.trim().split(/\s+/)
  if (parts.length === 5 && /^\d+$/.test(parts[0]) && /^\d+$/.test(parts[1]) && parts[2] === '*' && parts[3] === '*' && parts[4] === '*') {
    const h = Number(parts[1])
    const m = Number(parts[0])
    if (h >= 0 && h <= 23 && m >= 0 && m <= 59) {
      return `每天 ${String(h).padStart(2, '0')}:${String(m).padStart(2, '0')}`
    }
  }
  return `自定义计划（${spec}）`
}

export function editionKindLabel(kind: string): string {
  switch (kind) {
    case 'ai': return 'AI 新闻'
    case 'acg': return 'ACG 动态'
    case 'follow_up': return '关注追踪'
    default: return kind
  }
}

export function logLevelLabel(level: string): string {
  switch (level.toLowerCase()) {
    case 'warn': case 'warning': return 'WARN'
    case 'error': return 'ERROR'
    case 'debug': return 'DEBUG'
    default: return 'INFO'
  }
}

export function nextRunLabel(nextRunAt?: string, timeZone?: string): string {
  if (!nextRunAt) return '—'
  const dt = new Date(nextRunAt)
  if (Number.isNaN(dt.getTime())) return '—'
  return new Intl.DateTimeFormat('zh-CN', { month: 'long', day: 'numeric', weekday: 'short', hour: '2-digit', minute: '2-digit', hour12: false, ...(timeZone ? { timeZone } : {}) }).format(dt)
}

export function plannerModeLabel(mode: string): string {
  switch (mode) {
    case 'agent': return 'AI 工具自主检索'
    case 'fallback': return '模板兜底（工具循环未成功）'
    case 'fallback_no_ai_key': return '模板兜底（未配模型 Key）'
    case 'static': return '静态计划查询'
    case 'follow_static': return '关注静态查询'
    default: return mode || '—'
  }
}

export function searchTopicLabel(topic: string): string {
  switch (topic) {
    case 'news': return '仅 news 快讯'
    case 'general': return '仅 general 全网'
    default: return '混合（news + general）'
  }
}
