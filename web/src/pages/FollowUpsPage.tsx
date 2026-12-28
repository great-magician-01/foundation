import { Bookmark, Info, Repeat2, Sparkles } from 'lucide-react'
import { errorMessage } from '../api'
import { Badge, EmptyState, ErrorState, LoadingState } from '../components/ui'
import { ackStatusLabel, followStatusMeta, formatDateTime, shortId } from '../lib/format'
import { useDashboard, useFollowUps } from '../lib/queries'

function modeMeta(mode: string) {
  return mode === 'continuous' ? { label: '持续关注', tone: 'info' as const } : { label: '次日一次', tone: 'neutral' as const }
}

export function FollowUpsPage() {
  const dashboard = useDashboard()
  const follows = useFollowUps()
  const stats = dashboard.data?.follow_stats
  const items = follows.data?.items ?? []
  const errorCount = (stats?.failed ?? 0) + (stats?.ack_failed ?? 0)

  return (
    <div>
      <div className="mb-5 flex flex-col justify-between gap-4 sm:flex-row sm:items-start">
        <div>
          <div className="eyebrow">FOLLOW-UP QUEUE</div>
          <h1 className="m-0 text-[27px] font-bold leading-tight tracking-tight">关注任务</h1>
          <p className="mt-1.5 text-[13px] leading-6 text-muted">从 Front-line 拉取的划词意图，以及每一次追踪结果</p>
        </div>
      </div>

      <div className="mb-4 grid grid-cols-2 gap-3 xl:grid-cols-4">
        <div className="card p-4"><div className="text-xs text-muted">今日待执行</div><div className="mt-2 text-[27px] font-bold leading-none tabular-nums">{stats?.pending ?? '—'}</div><div className="mt-2 text-[11px] text-muted">尚未被工作器处理的关注项</div></div>
        <div className="card p-4"><div className="text-xs text-muted">持续关注中</div><div className="mt-2 text-[27px] font-bold leading-none tabular-nums">{stats?.continuous ?? '—'}</div><div className="mt-2 text-[11px] text-muted">每天检查新进展直到取消</div></div>
        <div className="card p-4"><div className="text-xs text-muted">今日有新进展</div><div className="mt-2 text-[27px] font-bold leading-none tabular-nums text-teal-700">{stats?.new_today ?? '—'}</div><div className="mt-2 text-[11px] text-muted">已生成关注结果事件</div></div>
        <div className="card p-4"><div className="text-xs text-muted">需要处理异常</div><div className={`mt-2 text-[27px] font-bold leading-none tabular-nums ${errorCount > 0 ? 'text-amber-600' : ''}`}>{stats ? errorCount : '—'}</div><div className="mt-2 text-[11px] text-muted">执行失败或云端确认失败</div></div>
      </div>

      <section className="card overflow-hidden">
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-line px-4 py-3.5">
          <div className="flex items-center gap-2"><h2 className="text-base font-semibold">任务队列</h2><Badge tone="neutral">{items.length} 条</Badge></div>
          <span className="inline-flex items-center gap-1.5 text-[10px] text-muted"><Info size={12} />至少一次拉取 · 上传幂等确认</span>
        </div>
        {follows.isLoading && <div className="p-4"><LoadingState label="正在读取关注任务…" /></div>}
        {follows.isError && <div className="p-4"><ErrorState message={errorMessage(follows.error)} onRetry={() => follows.refetch()} /></div>}
        {!follows.isLoading && !follows.isError && items.length === 0 && (
          <div className="p-4"><EmptyState title="还没有关注任务" description="在 Front-line 中划词并选择“次日了解一次”或“持续关注”后，关注任务会在下一次每日任务开始时从云端拉取。若尚未配置云端同步，请前往「服务配置」页配置云端地址与令牌。" /></div>
        )}
        <div className="divide-y divide-line/70">
          {items.map((task) => {
            const status = followStatusMeta(task.status)
            const mode = modeMeta(task.mode)
            const isContinuous = task.mode === 'continuous'
            return (
              <article key={task.follow_run_id} className="px-4 py-4 sm:px-5">
                <div className="flex flex-col gap-3 lg:flex-row lg:items-start">
                  <div className="min-w-0 flex-1">
                    <div className="flex items-start gap-3">
                      <div className={`mt-0.5 grid h-8 w-8 shrink-0 place-items-center rounded-lg ${isContinuous ? 'bg-brand-50 text-brand-600' : 'bg-teal-50 text-teal-700'}`}>
                        {isContinuous ? <Repeat2 size={15} /> : <Bookmark size={15} />}
                      </div>
                      <div className="min-w-0 flex-1">
                        <div className="flex flex-wrap items-center gap-2">
                          <Badge tone={mode.tone}>{mode.label}</Badge>
                          <Badge tone={status.tone}>{status.label}</Badge>
                          {task.target_edition_date && <span className="text-[10px] text-subtle">目标日期 {task.target_edition_date}</span>}
                        </div>
                        <blockquote className="mt-2 border-l-2 border-brand-200 pl-3 text-[13px] font-medium leading-6 text-ink">“{task.selected_text}”</blockquote>
                        {task.note && <p className="mt-1.5 pl-3 text-[11px] leading-5 text-muted">你的备注：{task.note}</p>}
                      </div>
                    </div>
                    <div className="mt-3 flex flex-wrap items-center gap-x-4 gap-y-1.5 pl-11 text-[10px] text-muted">
                      <span>关注 ID {shortId(task.follow_up_id, 10)}</span>
                      <span>执行记录 {shortId(task.follow_run_id, 10)}</span>
                      <span>第 {task.attempt_number} 次执行</span>
                      <span>拉取于 {formatDateTime(task.pulled_at)}</span>
                      {task.source_edition_date && <span>来自 {task.source_edition_date}</span>}
                      {task.processed_at && <span>处理于 {formatDateTime(task.processed_at)}</span>}
                    </div>
                    {task.source_item_title && <div className="mt-2 pl-11 text-[10px] text-subtle">原新闻：{task.source_item_title}</div>}
                    {task.result_item_key && <div className="mt-1.5 pl-11 text-[10px] text-teal-700">结果事件 {task.result_item_key}</div>}
                    {task.error_summary && <div className="mt-2 ml-11 rounded-lg border border-amber-100 bg-amber-50 px-3 py-2 text-[11px] leading-5 text-amber-600">{task.error_summary}</div>}
                  </div>
                  <div className="flex shrink-0 flex-wrap items-center gap-2 pl-11 text-[10px] text-muted lg:flex-col lg:items-end lg:pl-0">
                    <span className="inline-flex items-center gap-1 rounded-md bg-slate-50 px-2 py-1"><Sparkles size={11} />{ackStatusLabel(task.ack_status)}</span>
                    {task.status === 'completed' && <span className="text-teal-700">已写入当日关注追踪</span>}
                    {task.status === 'no_update' && <span>不会重复发布旧内容</span>}
                  </div>
                </div>
              </article>
            )
          })}
        </div>
      </section>
      <p className="mt-4 text-center text-[10px] text-subtle">关注任务保存在本地用于追溯；权威划词与暂停/取消状态仍以云端 Front-line 为准。</p>
    </div>
  )
}
