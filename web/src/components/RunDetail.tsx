import { useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { AlertTriangle, Check, Clock, LoaderCircle, RefreshCw, RotateCcw, X } from 'lucide-react'
import { api, errorMessage } from '../api'
import {
  editionKindLabel, followStatusMeta, formatClock, formatDateTime, formatDuration, formatTime,
  logLevelLabel, runStatusMeta, shortId, stageLabel, stageStatusLabel, stageStatusTone, syncKindLabel,
  syncStatusMeta, triggerLabel,
} from '../lib/format'
import { queryKeys, useSettings } from '../lib/queries'
import type { RunDetailResponse, RunStage } from '../types'
import { useToast } from './Toast'
import { Markdown } from './Markdown'
import { Badge, Spinner } from './ui'
import { buildRecallFunnelModel } from '../lib/recall'
import { plannerModeLabel } from '../lib/format'

const stageOrder = ['pull_followups', 'plan', 'search', 'fetch', 'generate', 'save']

function summaryText(stage: RunStage): string {
  const s = stage.summary
  if (!s) return ''
  const parts: string[] = []
  const add = (key: string, label: string) => {
    const v = s[key]
    if (v === undefined || v === null || v === '') return
    if (typeof v === 'object') {
      parts.push(`${label} ${Object.entries(v as Record<string, number>).map(([k, n]) => `${k}:${n}`).join('/')}`)
    } else {
      parts.push(`${label} ${String(v)}`)
    }
  }
  if (stage.stage === 'pull_followups') add('pulled', '拉取')
  if (stage.stage === 'plan') { add('queries', '计划项'); add('agent_scopes', 'AI 自主分类') }
  if (stage.stage === 'search') { add('completed', '成功'); add('failed', '失败'); add('candidates', '去重候选'); add('raw_results', '原始返回'); add('out_of_window_skipped', '超窗剔除'); add('fallback_scopes', '兜底分类'); add('providers', '路由') }
  if (stage.stage === 'fetch') { add('selected', '入选'); add('fetched', '正文'); add('summary_only', '仅摘要') }
  if (stage.stage === 'generate') { add('succeeded', '成功'); add('failed', '失败') }
  if (stage.stage === 'save') { add('items', '事件'); add('sources', '来源'); if (s.cloud_queued === true) parts.push('已入云端队列'); else if (s.cloud_queued === false) parts.push('仅本地保存'); add('sections', '分区') }
  return parts.join(' · ')
}

function StageIcon({ status }: { status: string }) {
  if (status === 'completed') return <Check size={13} />
  if (status === 'running') return <LoaderCircle size={13} className="animate-spin" />
  if (status === 'failed') return <X size={13} />
  return <Clock size={13} />
}

function stageCircle(status: string): string {
  switch (status) {
    case 'completed': return 'border-teal-600/50 bg-teal-50 text-teal-700'
    case 'running': return 'border-brand-500 bg-brand-50 text-brand-600'
    case 'failed': return 'border-danger-600/50 bg-danger-50 text-danger-600'
    default: return 'border-line bg-slate-50 text-subtle'
  }
}

export function RunDetailPanel({ detail, onRerun, timeZone }: { detail: RunDetailResponse; onRerun: (date: string) => void; timeZone?: string }) {
  const { run, stages, logs, sections, sync, version } = detail
  const settings = useSettings()
  const tz = timeZone ?? settings.data?.timezone
  const meta = runStatusMeta[run.status]
  const active = run.status === 'pending' || run.status === 'running'
  const queryClient = useQueryClient()
  const { notify } = useToast()
  const [retryError, setRetryError] = useState('')
  const failedSync = detail.sync_summary?.failed ?? sync.filter((m) => m.status === 'failed').length
  const retry = useMutation({
    mutationFn: api.retrySync,
    onSuccess: (res) => {
      setRetryError('')
      notify(res.reset > 0 ? `已重置 ${res.reset} 条失败消息，稍后自动重试` : '没有需要重试的同步消息', 'success')
      queryClient.invalidateQueries({ queryKey: queryKeys.run(run.id) })
      queryClient.invalidateQueries({ queryKey: queryKeys.dashboard })
      queryClient.invalidateQueries({ queryKey: ['runs'] })
      queryClient.invalidateQueries({ queryKey: queryKeys.sync })
    },
    onError: (err) => setRetryError(errorMessage(err)),
  })
  const stageBy = new Map(stages.map((s) => [s.stage, s]))
  const orderedStages = stageOrder.map((name) => stageBy.get(name) ?? { run_id: run.id, stage: name, status: run.status === 'pending' ? 'pending' : 'pending' })
  const generatedItems = sections.reduce((n, s) => n + s.item_count, 0)
  const generatedSources = sections.reduce((n, s) => n + s.source_count, 0)
  const funnel = buildRecallFunnelModel(detail)
  const durationSeconds = run.started_at ? Math.max(0, ((run.finished_at ? new Date(run.finished_at).getTime() : Date.now()) - new Date(run.started_at).getTime()) / 1000) : 0

  return (
    <div className="space-y-4">
      <div className="card p-4 sm:p-5">
        <div className="flex flex-col justify-between gap-3 sm:flex-row sm:items-start">
          <div className="min-w-0">
            <div className="flex flex-wrap items-center gap-2">
              <h2 className="text-lg font-bold text-ink">{run.edition_date} 新闻包</h2>
              <Badge tone={meta.tone}>{meta.label}</Badge>
              {version && <Badge tone={version.status === 'published' ? 'success' : version.status === 'partial' ? 'warning' : 'neutral'}>{version.status === 'published' ? '云端已发布' : version.status === 'partial' ? '部分版本' : '本地草稿'}</Badge>}
            </div>
            <div className="mt-1.5 text-[11px] leading-5 text-muted">运行 #{shortId(run.id, 12)} · {triggerLabel(run.trigger)} · 生成 ID {shortId(run.generation_id, 12)}</div>
          </div>
          <div className="flex shrink-0 gap-2">
            <button type="button" className="btn btn-sm" disabled={active} onClick={() => onRerun(run.edition_date)}><RotateCcw size={13} />补跑此日期</button>
          </div>
        </div>
        {run.failure_summary && (
          <div className="mt-3 flex items-start gap-2 rounded-lg border border-amber-100 bg-amber-50 px-3 py-2.5 text-xs leading-5 text-amber-600">
            <AlertTriangle size={14} className="mt-0.5 shrink-0" />
            <span className="break-words">{run.failure_summary}</span>
          </div>
        )}
        <div className="mt-4 grid grid-cols-2 gap-3 border-t border-line pt-3 text-[11px] sm:grid-cols-4">
          <div><div className="text-subtle">开始时间</div><div className="mt-0.5 font-medium text-slate-700">{formatDateTime(run.started_at || run.created_at, tz)}</div></div>
          <div><div className="text-subtle">结束时间</div><div className="mt-0.5 font-medium text-slate-700">{run.finished_at ? formatDateTime(run.finished_at, tz) : active ? '执行中' : '—'}</div></div>
          <div><div className="text-subtle">耗时</div><div className="mt-0.5 font-medium text-slate-700">{run.started_at ? formatDuration(durationSeconds) : '—'}</div></div>
          <div><div className="text-subtle">事件 / 来源</div><div className="mt-0.5 font-medium text-slate-700">{sections.length > 0 ? `${generatedItems} / ${generatedSources}` : '—'}</div></div>
        </div>
      </div>

      <div className="card">
        <div className="flex items-center justify-between border-b border-line px-4 py-3"><h3 className="text-sm font-semibold">执行阶段</h3><span className="text-[10px] text-subtle">按顺序执行，可在中断后从阶段边界恢复</span></div>
        <div className="divide-y divide-line/70">
          {orderedStages.map((stage) => (
            <div key={stage.stage} className="flex items-start gap-3 px-4 py-3">
              <div className={`mt-0.5 grid h-6 w-6 shrink-0 place-items-center rounded-full border-2 ${stageCircle(stage.status)}`}><StageIcon status={stage.status} /></div>
              <div className="min-w-0 flex-1">
                <div className="flex flex-wrap items-center gap-2">
                  <span className="text-xs font-semibold text-ink">{stageLabel(stage.stage)}</span>
                  <Badge tone={stageStatusTone(stage.status)}>{stageStatusLabel(stage.status)}</Badge>
                  {stage.started_at && <span className="text-[10px] text-subtle">{formatTime(stage.started_at, tz)}{stage.finished_at ? ` – ${formatTime(stage.finished_at, tz)}` : ''}</span>}
                </div>
                {summaryText(stage) && <div className="mt-1 text-[11px] text-muted">{summaryText(stage)}</div>}
                {stage.error_summary && <div className="mt-1 break-words text-[11px] leading-5 text-danger-600">{stage.error_summary}</div>}
              </div>
            </div>
          ))}
        </div>
      </div>

      {funnel.hasData && (
        <div className="card">
          <div className="flex flex-wrap items-center justify-between gap-2 border-b border-line px-4 py-3">
            <h3 className="text-sm font-semibold">召回漏斗与发现事件池</h3>
            <span className="text-[10px] text-subtle">原始返回 → 时间/域名过滤与 URL 去重 → 事件簇抓取 → 事件归并 → 简报条目</span>
          </div>
          <div className="p-4">
            <div className="grid grid-cols-2 gap-2.5 sm:grid-cols-5">
              <div className="rounded-lg border border-line bg-slate-50 px-3 py-2.5"><div className="text-[10px] text-subtle">原始搜索返回</div><div className="mt-0.5 text-base font-bold text-ink">{funnel.totals.rawResults}</div></div>
              <div className="rounded-lg border border-line bg-slate-50 px-3 py-2.5"><div className="text-[10px] text-subtle">去重入库候选</div><div className="mt-0.5 text-base font-bold text-ink">{funnel.totals.candidates}</div></div>
              <div className="rounded-lg border border-line bg-slate-50 px-3 py-2.5"><div className="text-[10px] text-subtle">正文 / 仅摘要</div><div className="mt-0.5 text-base font-bold text-ink">{funnel.totals.fetchedTotal} / {funnel.totals.summaryOnlyTotal}</div></div>
              <div className="rounded-lg border border-line bg-slate-50 px-3 py-2.5"><div className="text-[10px] text-subtle">归并发现独立事件</div><div className="mt-0.5 text-base font-bold text-ink">{funnel.totals.eventsFound ?? '—'}</div></div>
              <div className="rounded-lg border border-line bg-slate-50 px-3 py-2.5"><div className="text-[10px] text-subtle">简报发布条目</div><div className="mt-0.5 text-base font-bold text-brand-600">{funnel.totals.publishedItems}</div></div>
            </div>

            <div className="mt-3">
              <table className="w-full table-fixed border-collapse text-left text-[11px]">
                <thead><tr className="border-b border-line text-[10px] text-subtle"><th className="w-[27%] py-2 pr-1.5 font-medium">分类 / 检索方式</th><th className="w-[16%] px-1 py-2 text-right font-medium">原始/候选</th><th className="w-[15%] px-1 py-2 text-right font-medium">正文/摘要</th><th className="w-[13%] px-1 py-2 text-right font-medium">超窗剔除</th><th className="w-[17%] px-1 py-2 text-right font-medium">发现事件</th><th className="w-[12%] py-2 pl-1 text-right font-medium">发布</th></tr></thead>
                <tbody className="divide-y divide-line/60">
                  {funnel.categories.map((row) => (
                    <tr key={row.key} className="text-slate-700">
                      <td className="py-2 pr-1.5 align-top">
                        <div className="font-semibold text-ink">{row.label}</div>
                        <div className={`mt-0.5 text-[10px] leading-4 ${row.plannerMode === 'agent' ? 'text-brand-600' : row.plannerMode.startsWith('fallback') ? 'text-amber-600' : 'text-subtle'}`}>{plannerModeLabel(row.plannerMode)}</div>
                      </td>
                      <td className="px-1 py-2 text-right align-top tabular-nums"><span className="text-slate-500">{row.rawResults ?? '—'}</span><span className="text-subtle"> / </span><span className="font-medium text-ink">{row.candidates}</span></td>
                      <td className="px-1 py-2 text-right align-top tabular-nums"><span className="font-medium text-ink">{row.fetchedTotal}</span><span className="text-subtle"> / {row.summaryOnlyTotal}</span></td>
                      <td className="px-1 py-2 text-right align-top tabular-nums text-slate-500">{row.outOfWindow ?? '—'}</td>
                      <td className="px-1 py-2 text-right align-top tabular-nums">
                        <span className="font-medium text-ink">{row.eventsFound ?? '—'}</span>
                        {row.overflowEvents ? <span className="block text-[10px] text-subtle" title={`另有 ${row.overflowEvents} 个已发现事件超出入选上限，未展开详情`}>+{row.overflowEvents} 未展开</span> : null}
                      </td>
                      <td className="py-2 pl-1 text-right align-top tabular-nums">
                        <span className="font-semibold text-ink">{row.publishedItems}</span>
                        {row.sectionStatus === 'failed' ? <span className="block text-[10px] text-danger-600">失败</span> : row.sectionStatus === 'partial' ? <span className="block text-[10px] text-amber-600">部分</span> : null}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>

            {funnel.categories.some((c) => c.discovered.length > 0) && (
              <div className="mt-3 space-y-2">
                {funnel.categories.filter((c) => c.discovered.length > 0).map((row) => (
                  <details key={row.key} className="rounded-lg border border-line bg-white px-3 py-2 text-xs">
                    <summary className="cursor-pointer select-none text-[11px] font-semibold text-brand-600">{row.label} · 查看第一阶段发现的全部独立事件（{row.discovered.length}）</summary>
                    <div className="mt-2 space-y-1">
                      {row.discovered.map((ev, i) => (
                        <div key={`${row.key}-d-${i}`} className="flex items-center justify-between gap-2 rounded bg-slate-50 px-2.5 py-1.5 text-[11px] text-slate-700">
                          <span className="break-words">{ev.title}</span>
                          {ev.importance ? <Badge tone={ev.importance >= 4 ? 'info' : 'neutral'}>{ev.importance}/5</Badge> : null}
                        </div>
                      ))}
                    </div>
                  </details>
                ))}
              </div>
            )}
          </div>
        </div>
      )}

      <div className="card">
        <div className="flex items-center justify-between border-b border-line px-4 py-3">
          <h3 className="text-sm font-semibold">生成内容</h3>
          <span className="text-[10px] text-subtle">{sections.length} 个分区</span>
        </div>
        <div className="space-y-3 p-4">
          {sections.length === 0 && <div className="rounded-lg border border-dashed border-line px-4 py-7 text-center text-xs text-muted">该运行尚未生成内容分区。</div>}
          {sections.map((section) => {
            const failed = section.status === 'failed'
            return (
              <div key={section.section_key} className="rounded-lg border border-line bg-[#fbfcfd] p-3.5">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex items-center gap-2">
                    <span className="text-xs font-semibold text-ink">{editionKindLabel(section.kind)}</span>
                    {section.follow_run_id && <span className="rounded bg-slate-100 px-1.5 py-0.5 font-mono text-[9px] text-muted">关注 {shortId(section.follow_run_id, 10)}</span>}
                  </div>
                  <div className="flex items-center gap-2">
                    <span className="text-[10px] text-muted">{section.item_count} 条事件 · {section.source_count} 个来源</span>
                    <Badge tone={failed ? 'danger' : section.status === 'partial' ? 'warning' : 'success'}>{failed ? '失败' : section.status === 'partial' ? '部分完成' : '已生成'}</Badge>
                  </div>
                </div>
                {section.error_summary && <div className="mt-2 rounded bg-amber-50 px-2.5 py-2 text-[11px] leading-5 text-amber-600">{section.error_summary}</div>}
                {section.brief_markdown && (
                  <div className="mt-2.5 rounded-lg border border-line/70 bg-white px-3 py-2.5"><Markdown content={section.brief_markdown} /></div>
                )}
                {section.items.length > 0 && (
                  <details className="mt-2.5 text-xs">
                    <summary className="cursor-pointer select-none text-[11px] font-semibold text-brand-600">查看 {section.items.length} 条事件</summary>
                    <div className="mt-2 space-y-2">
                      {section.items.map((item, index) => (
                        <div key={`${section.section_key}-${index}`} className="rounded-lg border border-line bg-white px-3 py-2.5">
                          <div className="text-xs font-semibold leading-5 text-ink">{item.title}</div>
                          {item.summary && <p className="mt-1 text-[11px] leading-5 text-muted">{item.summary}</p>}
                          <div className="mt-1.5 flex flex-wrap items-center gap-2 text-[10px] text-subtle">
                            <span>{item.source_count} 个来源</span>
                            {item.importance ? <span>重要度 {item.importance}/5</span> : null}
                            {item.follow_run_id && <span>关注任务 {shortId(item.follow_run_id, 10)}</span>}
                          </div>
                        </div>
                      ))}
                    </div>
                  </details>
                )}
              </div>
            )
          })}
        </div>
      </div>

      <div className="card">
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-line px-4 py-3">
          <div className="flex items-center gap-2"><h3 className="text-sm font-semibold">云端同步</h3><Badge tone="neutral">{detail.sync_summary?.total ?? sync.length} 条消息</Badge>{detail.sync_summary && detail.sync_summary.pending > 0 && <Badge tone="warning">待同步 {detail.sync_summary.pending}</Badge>}</div>
          {failedSync > 0 && <button type="button" className="btn btn-sm" onClick={() => retry.mutate()} disabled={retry.isPending}>{retry.isPending ? <Spinner size={12} /> : <RefreshCw size={12} />}重试失败项（{failedSync}）</button>}
        </div>
        <div className="space-y-2 p-4">
          {(retryError || retry.error) && <div className="rounded-lg border border-danger-100 bg-danger-50 px-3 py-2 text-[11px] text-danger-700">{retryError || errorMessage(retry.error)}</div>}
          {sync.length === 0 && <div className="text-[11px] leading-5 text-muted">该版本没有云端同步消息。可能尚未配置云端，或内容还没有进入保存阶段。</div>}
          {sync.map((message) => {
            const sm = syncStatusMeta(message.status === 'sending' ? 'pending' : message.status)
            return (
              <div key={message.id} className="rounded-lg border border-line bg-white px-3 py-2.5 text-[11px]">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex items-center gap-2"><span className="font-semibold text-ink">{syncKindLabel(message.kind)}</span><Badge tone={sm.tone}>{message.status === 'sending' ? '发送中' : sm.label}</Badge><span className="text-[10px] text-subtle">尝试 {message.attempts} 次</span></div>
                  <span className="text-[10px] text-subtle">{formatDateTime(message.created_at, tz)}</span>
                </div>
                {message.last_error && <p className="mt-2 break-words rounded bg-danger-50 px-2 py-1.5 leading-5 text-danger-700">{message.last_error}</p>}
                {message.sent_at && <p className="mt-1 text-[10px] text-teal-700">发送成功：{formatDateTime(message.sent_at, tz)}</p>}
              </div>
            )
          })}
        </div>
      </div>

      <div className="card overflow-hidden">
        <div className="flex items-center justify-between border-b border-line px-4 py-3"><h3 className="text-sm font-semibold">运行日志</h3><span className="text-[10px] text-subtle">最近 {logs.length} 条</span></div>
        <div className="max-h-[340px] overflow-y-auto bg-[#111c2b] p-4 font-mono text-[10px] leading-[1.9] text-slate-300 scrollbar-thin">
          {logs.length === 0 && <div className="text-slate-500">暂无日志</div>}
          {logs.map((log) => {
            const level = logLevelLabel(log.level)
            const levelClass = level === 'ERROR' ? 'text-rose-400' : level === 'WARN' ? 'text-amber-300' : level === 'DEBUG' ? 'text-slate-500' : 'text-emerald-300'
            return (
              <div key={log.id} className="break-words">
                <span className="mr-2 text-slate-500">{formatTime(log.created_at, tz)}</span>
                <span className={`mr-2 ${levelClass}`}>{level}</span>
                <span>{log.message}</span>
              </div>
            )
          })}
        </div>
      </div>
    </div>
  )
}
