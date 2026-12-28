import { useMemo, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import {
  AlertTriangle, ArrowRight, Bookmark, Check, Clock, Cloud, Database, Info,
  LoaderCircle, Newspaper, Play, RefreshCw, X,
} from 'lucide-react'
import { errorMessage } from '../api'
import { RunStartDialog } from '../components/RunStartDialog'
import { SyncDialog } from '../components/SyncDialog'
import { Badge, EmptyState, ErrorState, LoadingState } from '../components/ui'
import {
  cronDescription, editionKindLabel, formatClock, formatDateTime, formatDuration, formatDurationParts,
  formatTime, nextRunLabel, providerLabel, runStatusMeta, shortId, stageLabel, stageStatusLabel,
  syncStatusMeta, triggerLabel,
} from '../lib/format'
import { useDashboard, useRunDetail } from '../lib/queries'
import type { Tone } from '../lib/format'
import type { RunSectionView, RunStage, RunSummary } from '../types'

type WorkflowState = 'completed' | 'running' | 'failed' | 'pending'

interface MacroStep {
  name: string
  state: WorkflowState
  detail: string
}

function stepState(stages: RunStage[], names: string[]): { state: WorkflowState; finishedAt?: string; failedAt?: string; any: boolean } {
  const relevant = names.map((name) => stages.find((s) => s.stage === name)).filter(Boolean) as RunStage[]
  if (relevant.length === 0) return { state: 'pending', any: false }
  const failed = relevant.find((s) => s.status === 'failed')
  if (failed) return { state: 'failed', failedAt: failed.finished_at, any: true }
  const running = relevant.find((s) => s.status === 'running')
  if (running) return { state: 'running', any: true }
  if (relevant.every((s) => s.status === 'completed' || s.status === 'skipped')) {
    const sorted = [...relevant].sort((a, b) => (a.finished_at ?? '').localeCompare(b.finished_at ?? ''))
    return { state: 'completed', finishedAt: sorted[sorted.length - 1]?.finished_at, any: true }
  }
  return { state: 'pending', any: true }
}

function stepIcon(state: WorkflowState) {
  if (state === 'completed') return <Check size={14} />
  if (state === 'running') return <LoaderCircle size={14} className="animate-spin" />
  if (state === 'failed') return <X size={14} />
  return <Clock size={14} />
}

function dotClass(state: WorkflowState): string {
  switch (state) {
    case 'completed': return 'border-teal-600/50 bg-teal-50 text-teal-700'
    case 'running': return 'border-brand-500 bg-brand-50 text-brand-600'
    case 'failed': return 'border-danger-600/50 bg-danger-50 text-danger-600'
    default: return 'border-line bg-slate-50 text-subtle'
  }
}

function SectionMini({ kind, section, count, active }: { kind: string; section?: RunSectionView; count: number; active: boolean }) {
  const label = editionKindLabel(kind)
  let badge: { text: string; tone: Tone } = { text: '未生成', tone: 'neutral' }
  if (section) {
    if (section.status === 'failed') badge = { text: '失败', tone: 'danger' }
    else if (section.status === 'partial') badge = { text: '部分完成', tone: 'warning' }
    else badge = { text: `${section.item_count} 条`, tone: kind === 'follow_up' ? 'info' : 'success' }
  } else if (active) {
    badge = { text: '处理中', tone: 'neutral' }
  } else if (count > 0) {
    badge = { text: `${count} 条`, tone: 'success' }
  }
  const description = section?.error_summary
    ? section.error_summary
    : section?.brief_markdown
      ? section.brief_markdown.replace(/[#*_`>\[\]()-]/g, ' ').replace(/\s+/g, ' ').trim().slice(0, 70)
      : kind === 'follow_up'
        ? '来自云端划词的关注意图与本次追踪结果。'
        : kind === 'ai'
          ? '模型、研究、产品与行业动态已完成筛选整理。'
          : '动画、漫画、游戏作品与官方动态。'
  return (
    <div className="rounded-lg border border-line bg-[#fbfcfd] p-3">
      <div className="mb-1.5 flex items-center justify-between gap-2">
        <span className="text-[11px] font-semibold text-ink">{label}</span>
        <Badge tone={badge.tone}>{badge.text}</Badge>
      </div>
      <p className="line-clamp-3 text-[10px] leading-[1.65] text-muted">{description || '暂无内容摘要'}</p>
    </div>
  )
}

export function buildFollowSummarySection(sections: RunSectionView[]): RunSectionView | undefined {
  const followSections = sections.filter((s) => s.kind === 'follow_up')
  if (followSections.length === 0) return undefined

  const itemCount = followSections.reduce((sum, s) => sum + (s.item_count || 0), 0)
  const sourceCount = followSections.reduce((sum, s) => sum + (s.source_count || 0), 0)

  let status = 'ready'
  if (followSections.every((s) => s.status === 'failed')) {
    status = 'failed'
  } else if (followSections.some((s) => s.status === 'failed' || s.status === 'partial' || Boolean(s.error_summary?.trim()))) {
    status = 'partial'
  }

  const briefs = followSections.map((s) => (s.brief_markdown ?? '').trim()).filter(Boolean)
  let briefMarkdown = briefs.join('\n')
  if (status !== 'failed' && !briefMarkdown && itemCount > 0) {
    briefMarkdown = `本次关注追踪共生成 ${itemCount} 条事件，详情见运行记录。`
  }
  if (briefMarkdown.length > 300) {
    briefMarkdown = `${briefMarkdown.slice(0, 300)}…`
  }

  const errorSummary = followSections
    .map((s) => (s.error_summary ?? '').trim())
    .filter(Boolean)
    .join('\n')
    .slice(0, 500)

  return {
    section_key: 'follow_aggregate',
    kind: 'follow_up',
    status,
    item_count: itemCount,
    source_count: sourceCount,
    brief_markdown: briefMarkdown || undefined,
    error_summary: errorSummary || undefined,
    items: [],
  }
}

export function DashboardPage() {
  const navigate = useNavigate()
  const dashboard = useDashboard()
  const [runDialogOpen, setRunDialogOpen] = useState(false)
  const [syncOpen, setSyncOpen] = useState(false)
  const data = dashboard.data
  const today = data?.today ?? ''
  const active = data?.active_run ?? undefined
  const latest = data?.latest_run ?? undefined
  const todayRun = data ? (data.today_run ?? (data.recent_runs ?? []).find((r) => r.edition_date === today)) : undefined
  const detail = useRunDetail(todayRun?.id)
  const edition = data?.edition ?? null
  const isToday = Boolean(todayRun)
  const runStages = detail.data?.stages ?? []
  const runSections = detail.data?.sections ?? []
  const followSummarySection = buildFollowSummarySection(runSections)
  const cloud = data?.providers.cloud
  const cloudConfigured = Boolean(cloud?.configured)
  const sync = data?.sync_stats

  const headline = useMemo(() => {
    if (!data) return { eyebrow: 'DAILY INTELLIGENCE', title: '今日概览', subtitle: '', cta: '手动运行' as const }
    const timeZone = data.settings.timezone
    if (active) {
      const stageText = active.current_stage ? stageLabel(active.current_stage) : '准备中'
      if (active.edition_date !== today) {
        return { eyebrow: 'RUNNING NOW', title: `正在执行 ${active.edition_date} 的任务`, subtitle: `正在运行的任务日期为 ${active.edition_date}（非今日）：${stageText} · ${triggerLabel(active.trigger)}`, cta: '查看运行' as const }
      }
      return { eyebrow: 'RUNNING NOW', title: '正在生成今日情报', subtitle: `任务正在执行：${stageText} · ${triggerLabel(active.trigger)}`, cta: '查看运行' as const }
    }
    if (!todayRun) {
      if (latest) {
        return { eyebrow: 'DAILY INTELLIGENCE', title: '今日情报尚未生成', subtitle: `最近一次运行属于 ${latest.edition_date}，下一次自动运行：${nextRunLabel(data.next_run_at, timeZone)}。`, cta: '手动运行' as const }
      }
      return { eyebrow: 'DAILY INTELLIGENCE', title: '今日情报尚未生成', subtitle: `下一次自动运行：${nextRunLabel(data.next_run_at, timeZone)}。也可以立即手动运行一次。`, cta: '手动运行' as const }
    }
    if (todayRun.status === 'succeeded') {
      return { eyebrow: 'DAILY INTELLIGENCE', title: '今日情报已就绪', subtitle: `每日任务于 ${formatClock(todayRun.finished_at, timeZone)} 完成，下一次自动运行：${nextRunLabel(data.next_run_at, timeZone)}。`, cta: '手动运行' as const }
    }
    if (todayRun.status === 'partial') {
      return { eyebrow: 'DAILY INTELLIGENCE', title: '今日情报已生成（部分完成）', subtitle: todayRun.failure_summary || '部分环节未完成，可查看运行详情后补跑。', cta: '手动运行' as const }
    }
    if (todayRun.status === 'failed') {
      return { eyebrow: 'DAILY INTELLIGENCE', title: '今日情报生成失败', subtitle: todayRun.failure_summary || '可查看运行日志，确认配置后补跑。', cta: '手动运行' as const }
    }
    return { eyebrow: 'DAILY INTELLIGENCE', title: '今日任务等待执行', subtitle: `下一次自动运行：${nextRunLabel(data.next_run_at, timeZone)}。`, cta: '查看运行' as const }
  }, [data, active, latest, todayRun, today])

  if (dashboard.isLoading) return <LoadingState label="正在读取 Foundation 状态…" />
  if (dashboard.isError || !data) return <ErrorState message={errorMessage(dashboard.error)} onRetry={() => dashboard.refetch()} />

  const follow = data.follow_stats
  const itemCount = (isToday ? edition?.item_count : undefined) ?? (isToday ? todayRun?.item_count : 0) ?? 0
  const sourceCount = (isToday ? edition?.source_count : undefined) ?? (isToday ? todayRun?.source_count : 0) ?? 0
  const duration = formatDurationParts(todayRun?.duration_seconds ?? 0)
  const syncMeta = syncStatusMeta(todayRun?.sync_status)

  const steps: MacroStep[] = (() => {
    if (!todayRun) return []
    const pull = stepState(runStages, ['pull_followups'])
    const search = stepState(runStages, ['search', 'fetch'])
    const ai = stepState(runStages, ['plan', 'generate'])
    const save = stepState(runStages, ['save'])
    let cloudState: WorkflowState = save.state
    if (save.state === 'completed') {
      if (todayRun.sync_status === 'failed') cloudState = 'failed'
      else if (todayRun.sync_status === 'pending') cloudState = 'running'
      else cloudState = 'completed'
    }
    const syncLabel = !cloudConfigured
      ? '本地保存'
      : todayRun.sync_status === 'failed'
        ? '同步失败'
        : todayRun.sync_status === 'pending'
          ? '等待同步'
          : todayRun.sync_status === 'sent'
            ? '已同步'
            : '已入队'
    return [
      { name: '拉取关注', state: pull.state, detail: pull.state === 'completed' ? (pull.finishedAt ? `完成于 ${formatClock(pull.finishedAt, data.settings.timezone)}` : stageStatusLabel('completed')) : pull.state === 'running' ? '进行中' : '等待' },
      { name: '搜索与抓取', state: search.state, detail: search.state === 'completed' ? (search.finishedAt ? `完成于 ${formatClock(search.finishedAt, data.settings.timezone)}` : '已完成') : search.state === 'running' ? '进行中' : '等待' },
      { name: 'AI 整理', state: ai.state, detail: ai.state === 'completed' ? (ai.finishedAt ? `完成于 ${formatClock(ai.finishedAt, data.settings.timezone)}` : '已完成') : ai.state === 'running' ? '进行中' : '等待' },
      { name: '云端发布', state: cloudState, detail: save.state === 'completed' ? syncLabel : '等待' },
    ]
  })()

  const banner = (() => {
    if (active) {
      const stageText = active.current_stage ? stageLabel(active.current_stage) : '准备中'
      if (active.edition_date !== today) {
        return { tone: 'info' as Tone, icon: <LoaderCircle size={16} className="animate-spin" />, title: `正在执行 ${active.edition_date} 的任务`, text: `正在运行 ${active.edition_date} 的任务（非今日），当前阶段：${stageText}。下方今日流程与卡片仍只展示今日运行。`, action: '查看运行详情', onClick: () => navigate(`/runs?run=${encodeURIComponent(active.id)}`) }
      }
      return { tone: 'info' as Tone, icon: <LoaderCircle size={16} className="animate-spin" />, title: '正在执行每日任务', text: `当前阶段：${stageText}。生成结果会先保存到本地，再进入云端同步队列。`, action: '查看运行详情', onClick: () => navigate(`/runs?run=${encodeURIComponent(active.id)}`) }
    }
    if (!todayRun) {
      return { tone: 'neutral' as Tone, icon: <Info size={16} />, title: '今日尚未生成新闻包', text: `下一次自动运行计划为 ${nextRunLabel(data.next_run_at, data.settings.timezone)}。历史日期可在每日任务中查看或补跑。`, action: '查看历史运行', onClick: () => navigate('/runs') }
    }
    if (todayRun.status === 'partial' || todayRun.status === 'failed') {
      return { tone: todayRun.status === 'failed' ? 'danger' as Tone : 'warning' as Tone, icon: <AlertTriangle size={16} />, title: todayRun.status === 'failed' ? '今日任务执行失败' : '今日任务部分完成', text: todayRun.failure_summary || '部分分类或关注任务未完成，详情见运行日志。', action: '查看运行详情', onClick: () => navigate(`/runs?run=${encodeURIComponent(todayRun.id)}`) }
    }
    if (todayRun.status === 'pending' || todayRun.status === 'running') {
      return { tone: 'info' as Tone, icon: <LoaderCircle size={16} className="animate-spin" />, title: '任务已创建，等待工作器接手', text: `运行 #${shortId(todayRun.id)} 已进入队列。`, action: '查看运行详情', onClick: () => navigate(`/runs?run=${encodeURIComponent(todayRun.id)}`) }
    }
    if (!cloudConfigured) {
      return { tone: 'neutral' as Tone, icon: <Database size={16} />, title: '今日版本已保存到本地', text: '云端同步尚未配置，内容不会发送到 Front-line。在「服务配置」保存云端地址与令牌后立即生效、无需重启，后续新版本会自动加入同步队列。', action: '查看运行详情', onClick: () => navigate(`/runs?run=${encodeURIComponent(todayRun.id)}`) }
    }
    if (todayRun.sync_status === 'failed') {
      return { tone: 'danger' as Tone, icon: <AlertTriangle size={16} />, title: '今日版本云端同步失败', text: '内容已保留在本地，不需要重新搜索或生成。可以重试失败的同步消息。', action: '处理同步', onClick: () => setSyncOpen(true) }
    }
    if (todayRun.sync_status === 'pending' || todayRun.sync_status === 'draft') {
      return { tone: 'warning' as Tone, icon: <RefreshCw size={16} />, title: '今日版本等待同步到 Front-line', text: '内容已保存在本地并进入上传队列，后台会按退避策略继续发送。', action: '查看同步队列', onClick: () => setSyncOpen(true) }
    }
    return { tone: 'success' as Tone, icon: <Cloud size={16} />, title: '今日新闻包已同步至 Front-line', text: `版本 ${todayRun.edition_date} · ${formatClock(todayRun.finished_at, data.settings.timezone)} 发布，${itemCount} 个事件、${sourceCount} 个来源已保存到云端。`, action: '查看运行详情', onClick: () => navigate(`/runs?run=${encodeURIComponent(todayRun.id)}`) }
  })()

  const bannerStyles: Record<Tone, string> = {
    success: 'border-teal-100 bg-teal-50 text-teal-700',
    info: 'border-brand-100 bg-brand-50 text-brand-700',
    warning: 'border-amber-100 bg-amber-50 text-amber-600',
    danger: 'border-danger-100 bg-danger-50 text-danger-700',
    neutral: 'border-line bg-white text-slate-600',
  }
  const bannerIconStyles: Record<Tone, string> = {
    success: 'bg-teal-100 text-teal-700', info: 'bg-brand-100 text-brand-600', warning: 'bg-amber-100 text-amber-600', danger: 'bg-danger-100 text-danger-600', neutral: 'bg-slate-100 text-muted',
  }
  const sectionFor = (kind: string, followId?: string) => runSections.find((s) => s.kind === kind && (followId ? s.follow_run_id === followId : !s.follow_run_id || kind === 'follow_up'))
  const tavily = data.providers.tavily
  const deepseek = data.providers.deepseek
  const tavilyUsage = tavily?.usage
  const tavilyPercent = tavilyUsage && tavilyUsage.limit > 0 ? Math.min(100, Math.round((tavilyUsage.used / tavilyUsage.limit) * 100)) : 0
  const aiCount = isToday ? edition?.ai_count ?? 0 : 0
  const acgCount = isToday ? edition?.acg_count ?? 0 : 0
  const followItemCount = isToday ? edition?.follow_count ?? 0 : 0

  return (
    <div>
      <section className="mb-5 flex flex-col justify-between gap-4 sm:flex-row sm:items-start">
        <div>
          <div className="eyebrow">{headline.eyebrow}</div>
          <h1 className="m-0 text-[27px] font-bold leading-tight tracking-tight text-ink">{headline.title}</h1>
          <p className="mt-1.5 max-w-3xl text-[13px] leading-6 text-muted">{headline.subtitle}</p>
        </div>
        <div className="flex shrink-0 items-center gap-2">
          {active ? (
            <button className="btn btn-primary" onClick={() => navigate(`/runs?run=${encodeURIComponent(active.id)}`)}><Play size={14} />查看当前运行</button>
          ) : (
            <button className="btn btn-primary" onClick={() => setRunDialogOpen(true)}><Play size={14} />手动运行</button>
          )}
        </div>
      </section>

      <div className={`mb-4 flex flex-col gap-3 rounded-xl border px-4 py-3.5 sm:flex-row sm:items-center ${bannerStyles[banner.tone]}`}>
        <div className={`grid h-8 w-8 shrink-0 place-items-center rounded-full ${bannerIconStyles[banner.tone]}`}>{banner.icon}</div>
        <div className="min-w-0 flex-1 text-xs leading-5">
          <div className="text-[13px] font-semibold">{banner.title}</div>
          <div className="opacity-80">{banner.text}</div>
        </div>
        <button type="button" className="inline-flex shrink-0 items-center gap-1 self-start text-xs font-semibold sm:self-center" onClick={banner.onClick}>{banner.action} <ArrowRight size={13} /></button>
      </div>

      <div className="mb-4 grid grid-cols-2 gap-3 xl:grid-cols-4">
        <div className="card p-4">
          <div className="flex items-center justify-between text-xs text-muted"><span>今日收录事件</span><span className="grid h-8 w-8 place-items-center rounded-lg bg-slate-100 text-muted"><Newspaper size={16} /></span></div>
          <div className="mt-2.5 text-[27px] font-bold leading-none tabular-nums">{itemCount}</div>
          <div className="mt-2 text-[11px] text-muted"><span className="font-semibold text-teal-700">AI {aiCount}</span> · ACG {acgCount}</div>
        </div>
        <div className="card p-4">
          <div className="flex items-center justify-between text-xs text-muted"><span>已核验来源</span><span className="grid h-8 w-8 place-items-center rounded-lg bg-slate-100 text-muted"><Database size={16} /></span></div>
          <div className="mt-2.5 text-[27px] font-bold leading-none tabular-nums">{sourceCount}</div>
          <div className="mt-2 text-[11px] text-muted">正文留存本地 · 引用完整</div>
        </div>
        <div className="card p-4">
          <div className="flex items-center justify-between text-xs text-muted"><span>关注新进展</span><span className="grid h-8 w-8 place-items-center rounded-lg bg-slate-100 text-muted"><Bookmark size={16} /></span></div>
          <div className="mt-2.5 text-[27px] font-bold leading-none tabular-nums">{follow.new_today}</div>
          <div className="mt-2 text-[11px] text-muted">待执行 {follow.pending} · 持续关注 {follow.continuous}</div>
        </div>
        <div className="card p-4">
          <div className="flex items-center justify-between text-xs text-muted"><span>本次运行耗时</span><span className="grid h-8 w-8 place-items-center rounded-lg bg-slate-100 text-muted"><Clock size={16} /></span></div>
          <div className="mt-2.5 flex items-baseline gap-1 text-[27px] font-bold leading-none tabular-nums">{duration.value}<span className="text-[14px] font-semibold">{duration.unit}</span></div>
          <div className="mt-2 text-[11px] text-muted">{todayRun ? `事件 ${todayRun.item_count} · 来源 ${todayRun.source_count}` : '尚无可统计的运行'}</div>
        </div>
      </div>

      <div className="mb-4 grid grid-cols-1 gap-4 xl:grid-cols-[minmax(0,1.65fr)_minmax(300px,0.85fr)]">
        <section className="card min-w-0">
          <div className="flex items-center justify-between gap-3 border-b border-line px-4 py-3.5">
            <h2 className="text-base font-semibold">今日生产流程</h2>
            {todayRun ? <Badge tone={runStatusMeta[todayRun.status].tone}>{runStatusMeta[todayRun.status].label}</Badge> : <Badge tone="neutral">未开始</Badge>}
          </div>
          <div className="p-4">
            {todayRun ? (
              <>
                <div className="mb-4 flex flex-wrap items-center gap-2 text-[11px] text-muted">
                  <span>运行 #{shortId(todayRun.id, 12)}</span><span>·</span><span>{triggerLabel(todayRun.trigger)}</span><span>·</span><span>{data.settings.timezone}</span>
                  {todayRun.started_at && <><span>·</span><span>开始于 {formatClock(todayRun.started_at, data.settings.timezone)}</span></>}
                </div>
                <div className="relative mb-5 grid grid-cols-2 gap-x-2 gap-y-5 sm:grid-cols-4">
                  <div className="absolute left-[12%] right-[12%] top-[15px] hidden h-[2px] bg-line sm:block" />
                  {steps.map((step) => (
                    <div key={step.name} className="relative z-10 text-center">
                      <div className={`mx-auto mb-2 grid h-8 w-8 place-items-center rounded-full border-2 ${dotClass(step.state)}`}>{stepIcon(step.state)}</div>
                      <div className="text-xs font-semibold text-ink">{step.name}</div>
                      <div className="mt-0.5 text-[10px] text-muted">{step.detail}</div>
                    </div>
                  ))}
                </div>
                {detail.isLoading && <div className="mb-3 text-[11px] text-muted">正在读取流程明细…</div>}
                <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-3">
                  <SectionMini kind="ai" section={sectionFor('ai')} count={aiCount} active={todayRun.status === 'pending' || todayRun.status === 'running'} />
                  <SectionMini kind="acg" section={sectionFor('acg')} count={acgCount} active={todayRun.status === 'pending' || todayRun.status === 'running'} />
                  <SectionMini kind="follow_up" section={followSummarySection} count={followItemCount} active={todayRun.status === 'pending' || todayRun.status === 'running'} />
                </div>
              </>
            ) : (
              <EmptyState title="今天还没有生产记录" description={`下一次自动运行：${nextRunLabel(data.next_run_at, data.settings.timezone)}。也可以先手动运行一次。`} action={<button className="btn btn-primary btn-sm" onClick={() => setRunDialogOpen(true)}><Play size={13} />手动运行</button>} />
            )}
          </div>
        </section>

        <section className="card min-w-0">
          <div className="flex items-center justify-between gap-3 border-b border-line px-4 py-3.5">
            <h2 className="text-base font-semibold">搜索服务与额度</h2>
            <div className="flex items-center gap-2">
              <Badge tone={tavily?.configured || deepseek?.configured ? 'success' : 'danger'}>{tavily?.configured || deepseek?.configured ? '路由可配置' : '缺少搜索提供方'}</Badge>
              <button type="button" onClick={() => navigate('/settings')} className="text-[11px] font-semibold text-brand-600 hover:underline">配置</button>
            </div>
          </div>
          <div className="divide-y divide-line p-4">
            <div className="pb-4">
              <div className="mb-2 flex items-center justify-between gap-2">
                <div className="flex items-center gap-2 text-[13px] font-semibold"><span className="grid h-7 w-7 place-items-center rounded-lg bg-slate-100 text-[11px] font-extrabold text-slate-600">T</span>Tavily</div>
                <Badge tone={tavily?.configured ? 'info' : 'neutral'}>{tavily?.configured ? '优先使用' : '未配置'}</Badge>
              </div>
              {tavily?.configured ? (
                <>
                  <div className="mb-1.5 flex justify-between text-[10px] text-muted">
                    <span>{tavilyUsage ? `${tavilyUsage.plan || '当前计划'} · 已用 ${tavilyUsage.used}` : '尚未查询用量'}</span>
                    <span>{tavilyUsage && tavilyUsage.limit > 0 ? `剩余 ${tavilyUsage.remaining} / ${tavilyUsage.limit}` : '等待任务开始时检查'}</span>
                  </div>
                  <div className="h-1.5 overflow-hidden rounded-full bg-slate-100"><div className="h-full rounded-full bg-brand-500" style={{ width: `${tavilyPercent}%` }} /></div>
                  <div className="mt-2 flex items-center gap-1.5 text-[10px] text-muted"><Info size={12} />{tavilyUsage ? `用量检查于 ${formatDateTime(tavilyUsage.checked_at, data.settings.timezone)}` : '下次每日任务开始时会调用 Usage API'}</div>
                </>
              ) : <div className="text-[11px] leading-5 text-muted">配置 TAVILY_API_KEY 后，会优先使用免费额度进行搜索与正文提取。</div>}
            </div>
            <div className="py-4">
              <div className="mb-2 flex items-center justify-between gap-2">
                <div className="flex items-center gap-2 text-[13px] font-semibold"><span className="grid h-7 w-7 place-items-center rounded-lg bg-slate-100 text-[10px] font-extrabold text-slate-600">DS</span>DeepSeek</div>
                <Badge tone={deepseek?.configured ? 'success' : 'neutral'}>{deepseek?.configured ? '已就绪' : '未配置'}</Badge>
              </div>
              <div className="h-1.5 overflow-hidden rounded-full bg-slate-100"><div className={`h-full rounded-full ${deepseek?.configured ? 'w-full bg-teal-600' : 'w-0'}`} /></div>
              <div className="mt-2 flex items-start gap-1.5 text-[10px] leading-5 text-muted"><Info size={12} className="mt-0.5 shrink-0" /><span>{deepseek?.configured ? `模型 ${deepseek.model || '—'} · Search/Fetch 负责降级` : '配置 DEEPSEEK_API_KEY 后启用模型整理与 Search/Fetch 降级。'}</span></div>
            </div>
            <div className="pt-4">
              <div className="mb-2 flex items-center justify-between gap-2">
                <div className="flex items-center gap-2 text-[13px] font-semibold"><span className="grid h-7 w-7 place-items-center rounded-lg bg-slate-100 text-slate-600"><Cloud size={14} /></span>Front-line 同步</div>
                <Badge tone={cloudConfigured ? (sync && sync.failed > 0 ? 'danger' : sync && sync.pending > 0 ? 'warning' : 'success') : 'neutral'}>{cloudConfigured ? (sync && sync.failed > 0 ? `失败 ${sync.failed}` : sync && sync.pending > 0 ? `待同步 ${sync.pending}` : '正常') : '未配置'}</Badge>
              </div>
              <div className="text-[10px] leading-5 text-muted">{cloudConfigured ? `已发送 ${sync?.sent ?? 0} 条同步消息${sync && sync.failed > 0 ? '，存在失败项需要处理' : sync && sync.pending > 0 ? '，等待队列继续发送' : ''}。` : '未配置云端地址与内部令牌，新闻包只保存在本地。'}</div>
              <button type="button" className="btn btn-sm mt-2.5" onClick={() => setSyncOpen(true)}><RefreshCw size={12} />查看同步队列</button>
            </div>
          </div>
        </section>
      </div>

      <section className="card overflow-hidden">
        <div className="flex items-center justify-between gap-3 border-b border-line px-4 py-3.5">
          <h2 className="text-base font-semibold">最近运行</h2>
          <button type="button" className="text-[11px] text-brand-600 hover:underline" onClick={() => navigate('/runs')}>查看全部记录 →</button>
        </div>
        {data.recent_runs.length === 0 ? (
          <div className="p-4"><EmptyState title="还没有运行记录" description="手动运行一次后，运行状态与同步结果会出现在这里。" /></div>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full min-w-[700px] border-collapse text-[11px]">
              <thead>
                <tr className="bg-[#fafbfc] text-left text-muted">
                  <th className="px-4 py-2.5 font-medium">新闻包</th>
                  <th className="px-4 py-2.5 font-medium">触发方式</th>
                  <th className="px-4 py-2.5 font-medium">事件 / 来源</th>
                  <th className="px-4 py-2.5 font-medium">耗时</th>
                  <th className="px-4 py-2.5 font-medium">同步</th>
                  <th className="px-4 py-2.5 font-medium">状态</th>
                  <th className="px-4 py-2.5" />
                </tr>
              </thead>
              <tbody>
                {data.recent_runs.map((run: RunSummary) => {
                  const meta = runStatusMeta[run.status]
                  const syncMetaRow = syncStatusMeta(run.sync_status)
                  const durationText = run.started_at ? formatDuration(run.duration_seconds) : '—'
                  return (
                    <tr key={run.id} className="border-t border-line/70 align-middle hover:bg-slate-50/70">
                      <td className="px-4 py-3"><button type="button" className="text-left" onClick={() => navigate(`/runs?run=${encodeURIComponent(run.id)}`)}><div className="text-xs font-semibold text-ink">{run.edition_date}</div><div className="mt-0.5 text-[10px] text-muted">{run.started_at ? formatClock(run.started_at, data.settings.timezone) : formatClock(run.created_at, data.settings.timezone)} · #{shortId(run.id, 6)}</div></button></td>
                      <td className="px-4 py-3 text-slate-600">{triggerLabel(run.trigger)}</td>
                      <td className="px-4 py-3 tabular-nums text-slate-600">{run.item_count} / {run.source_count}</td>
                      <td className="px-4 py-3 tabular-nums text-slate-600">{durationText}</td>
                      <td className="px-4 py-3"><Badge tone={syncMetaRow.tone}>{syncMetaRow.label}</Badge></td>
                      <td className="px-4 py-3"><Badge tone={meta.tone}>{meta.label}</Badge></td>
                      <td className="px-4 py-3 text-right"><button type="button" className="text-muted transition hover:text-brand-600" aria-label="查看运行详情" onClick={() => navigate(`/runs?run=${encodeURIComponent(run.id)}`)}><ArrowRight size={15} /></button></td>
                    </tr>
                  )
                })}
              </tbody>
            </table>
          </div>
        )}
      </section>

      <p className="mt-5 text-center text-[10px] text-subtle">今日新闻包按计划日期：{today || '—'} · cron：{cronDescription(data.settings.schedule_cron)} · {providerLabel('tavily')} 与 {providerLabel('deepseek')} 按配置状态自动路由</p>

      <RunStartDialog open={runDialogOpen} onOpenChange={setRunDialogOpen} today={today} />
      <SyncDialog open={syncOpen} onOpenChange={setSyncOpen} />
    </div>
  )
}
