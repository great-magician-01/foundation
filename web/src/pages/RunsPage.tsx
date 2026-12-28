import { useEffect, useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import { Play } from 'lucide-react'
import { errorMessage } from '../api'
import { RunDetailPanel } from '../components/RunDetail'
import { RunStartDialog } from '../components/RunStartDialog'
import { Badge, EmptyState, ErrorState, LoadingState } from '../components/ui'
import {
  formatClock, formatDateShort, formatDuration, parseDate, runStatusMeta, shortId, syncStatusMeta, triggerLabel,
} from '../lib/format'
import { useDashboard, useRunDetail, useRuns } from '../lib/queries'

function DateTile({ date }: { date: string }) {
  const dt = parseDate(date)
  const month = new Intl.DateTimeFormat('en-US', { month: 'short' }).format(dt).toUpperCase()
  return (
    <div className="grid h-11 w-11 shrink-0 place-items-center rounded-lg bg-slate-100 leading-none">
      <div className="text-center"><div className="text-[15px] font-bold text-ink">{String(dt.getDate()).padStart(2, '0')}</div><div className="mt-1 text-[8px] font-semibold tracking-wide text-muted">{month}</div></div>
    </div>
  )
}

export function RunsPage() {
  const [searchParams, setSearchParams] = useSearchParams()
  const selectedId = searchParams.get('run') ?? undefined
  const runs = useRuns(30)
  const dashboard = useDashboard()
  const detail = useRunDetail(selectedId)
  const [startOpen, setStartOpen] = useState(false)
  const [rerun, setRerun] = useState<{ date: string } | null>(null)
  const today = dashboard.data?.today ?? ''
  const items = runs.data?.items ?? []

  useEffect(() => {
    if (!selectedId && items.length > 0) {
      setSearchParams({ run: items[0].id }, { replace: true })
    }
  }, [selectedId, items, setSearchParams])

  function selectRun(id: string) {
    setSearchParams({ run: id })
  }

  return (
    <div>
      <div className="mb-5 flex flex-col justify-between gap-4 sm:flex-row sm:items-start">
        <div>
          <div className="eyebrow">RUN HISTORY</div>
          <h1 className="m-0 text-[27px] font-bold leading-tight tracking-tight">每日任务</h1>
          <p className="mt-1.5 text-[13px] leading-6 text-muted">查看每一次生成、降级、重试与云端发布记录</p>
        </div>
        <button className="btn btn-primary shrink-0" onClick={() => setStartOpen(true)}><Play size={14} />手动运行</button>
      </div>

      <div className="grid grid-cols-1 gap-4 xl:grid-cols-[minmax(300px,0.82fr)_minmax(0,1.42fr)]">
        <section className="card h-fit min-w-0">
          <div className="flex items-center justify-between gap-2 border-b border-line px-4 py-3.5">
            <h2 className="text-base font-semibold">运行记录</h2>
            <div className="flex items-center gap-2"><Badge tone="neutral">{items.length} 条</Badge><button type="button" className="text-[11px] text-brand-600 hover:underline" onClick={() => runs.refetch()}>刷新</button></div>
          </div>
          {runs.isLoading && <div className="p-4"><LoadingState label="正在读取运行记录…" /></div>}
          {runs.isError && <div className="p-4"><ErrorState message={errorMessage(runs.error)} onRetry={() => runs.refetch()} /></div>}
          {!runs.isLoading && !runs.isError && items.length === 0 && <div className="p-4"><EmptyState title="还没有运行记录" description="点击右上角「手动运行」创建第一个新闻包。" /></div>}
          <div className="divide-y divide-line/70">
            {items.map((run) => {
              const meta = runStatusMeta[run.status]
              const sm = syncStatusMeta(run.sync_status)
              const selected = run.id === selectedId
              return (
                <button key={run.id} type="button" onClick={() => selectRun(run.id)} className={`flex w-full items-start gap-3 px-4 py-3.5 text-left transition ${selected ? 'bg-brand-50/60' : 'hover:bg-slate-50'}`}>
                  <DateTile date={run.edition_date} />
                  <div className="min-w-0 flex-1">
                    <div className="flex flex-wrap items-center gap-1.5">
                      <span className="text-xs font-semibold text-ink">{run.edition_date}</span>
                      <Badge tone={meta.tone}>{meta.label}</Badge>
                      <Badge tone={sm.tone}>{sm.label}</Badge>
                    </div>
                    <div className="mt-1 text-[10px] leading-5 text-muted">{triggerLabel(run.trigger)} · {run.started_at ? formatClock(run.started_at) : '等待执行'} · {run.started_at ? formatDuration(run.duration_seconds) : '—'}</div>
                    <div className="mt-1 truncate text-[10px] text-subtle">{run.item_count} 条事件 · {run.source_count} 个来源 · #{shortId(run.id, 6)}</div>
                  </div>
                </button>
              )
            })}
          </div>
        </section>

        <section className="min-w-0">
          {!selectedId && !runs.isLoading && items.length > 0 && <div className="text-xs text-muted">请选择左侧的一次运行查看详情。</div>}
          {selectedId && detail.isLoading && <LoadingState label="正在读取运行详情…" />}
          {selectedId && detail.isError && <ErrorState message={errorMessage(detail.error)} onRetry={() => detail.refetch()} />}
          {selectedId && detail.data && <RunDetailPanel detail={detail.data} onRerun={(date) => setRerun({ date })} />}
        </section>
      </div>

      <RunStartDialog open={startOpen} onOpenChange={setStartOpen} today={today} />
      <RunStartDialog open={Boolean(rerun)} onOpenChange={(open) => { if (!open) setRerun(null) }} today={today} initialDate={rerun?.date} rerun />
    </div>
  )
}
