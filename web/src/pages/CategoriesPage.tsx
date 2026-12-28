import { useState } from 'react'
import { CalendarClock, Edit3, Sparkles } from 'lucide-react'
import { errorMessage } from '../api'
import { CategoryEditDialog } from '../components/CategoryEditDialog'
import { ScheduleDialog } from '../components/ScheduleDialog'
import { Badge, ErrorState, LoadingState } from '../components/ui'
import { cronDescription, formatDateCN, nextRunLabel, searchTopicLabel } from '../lib/format'
import { useCategories, useDashboard } from '../lib/queries'
import type { Category } from '../types'

export function CategoriesPage() {
  const categories = useCategories()
  const dashboard = useDashboard()
  const [editing, setEditing] = useState<Category | null>(null)
  const [scheduleOpen, setScheduleOpen] = useState(false)

  if (categories.isLoading) return <LoadingState label="正在读取分类配置…" />
  if (categories.isError) return <ErrorState message={errorMessage(categories.error)} onRetry={() => categories.refetch()} />
  const items = categories.data?.items ?? []
  const settings = dashboard.data?.settings

  return (
    <div>
      <div className="mb-5 flex flex-col justify-between gap-4 sm:flex-row sm:items-start">
        <div>
          <div className="eyebrow">TOPIC PROFILES</div>
          <h1 className="m-0 text-[27px] font-bold leading-tight tracking-tight">新闻分类</h1>
          <p className="mt-1.5 text-[13px] leading-6 text-muted">管理检索范围、来源偏好和每一类内容的搜索预算</p>
        </div>
      </div>

      <div className="mb-4 grid grid-cols-1 gap-4 lg:grid-cols-2">
        {items.map((category) => {
          const isAI = category.id === 'ai'
          return (
            <section key={category.id} className="card min-w-0 p-4 sm:p-5">
              <div className="flex items-start gap-3">
                <div className={`grid h-11 w-11 shrink-0 place-items-center rounded-xl text-sm font-bold ${isAI ? 'bg-brand-50 text-brand-600' : 'bg-violet-50 text-violet-700'}`}>{isAI ? 'AI' : 'ACG'}</div>
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <h2 className="text-base font-bold text-ink">{category.name}</h2>
                    <Badge tone={category.enabled ? 'success' : 'neutral'}>{category.enabled ? '已启用' : '已停用'}</Badge>
                  </div>
                  <p className="mt-1 text-[11px] leading-5 text-muted">{category.description || '暂无分类说明'}</p>
                </div>
                <button type="button" className="btn btn-sm shrink-0" onClick={() => setEditing(category)}><Edit3 size={12} />编辑</button>
              </div>
              	              <p className="mt-4 text-xs leading-6 text-slate-600">普通分类由 AI 通过搜索与试读工具多轮自主检索、补漏，再按事件聚类去重并分两阶段生成简报与详情。</p>
	              <div className="mt-3 flex flex-wrap gap-1.5">
	                {category.focus_areas.map((area) => <span key={area} className="rounded-md border border-slate-200 bg-slate-50 px-2 py-1 text-[10px] text-slate-600">{area}</span>)}
	              </div>
	              <div className="mt-4 border-t border-line">
	                <div className="flex items-center justify-between border-b border-line py-2 text-[11px]"><span className="text-muted">检索模式</span><strong className="font-semibold text-slate-700">{searchTopicLabel(category.search_topic)}</strong></div>
	                <div className="flex items-center justify-between border-b border-line py-2 text-[11px]"><span className="text-muted">目标检索语言</span><strong className="font-semibold text-slate-700">{(category.languages ?? []).join(' / ') || '默认'}</strong></div>
	                <div className="flex items-center justify-between border-b border-line py-2 text-[11px]"><span className="text-muted">优先一手域名</span><strong className="font-semibold text-slate-700">{(category.preferred_domains ?? []).length} 个</strong></div>
	                {(category.exclude_domains ?? []).length > 0 && <div className="flex items-center justify-between border-b border-line py-2 text-[11px]"><span className="text-muted">排除域名</span><strong className="font-semibold text-slate-700">{(category.exclude_domains ?? []).length} 个</strong></div>}
	                <div className="flex items-center justify-between border-b border-line py-2 text-[11px]"><span className="text-muted">搜索查询预算</span><strong className="font-semibold text-slate-700">{category.max_queries} 次</strong></div>
	                <div className="flex items-center justify-between border-b border-line py-2 text-[11px]"><span className="text-muted">单次查询结果数</span><strong className="font-semibold text-slate-700">{category.max_results_per_query} 条</strong></div>
	                <div className="flex items-center justify-between border-b border-line py-2 text-[11px]"><span className="text-muted">入选事件上限</span><strong className="font-semibold text-slate-700">{category.max_items} 条</strong></div>
	                <div className="flex items-center justify-between py-2 text-[11px]"><span className="text-muted">正文抓取上限</span><strong className="font-semibold text-slate-700">{category.max_fetches} 篇</strong></div>
	              </div>
	            </section>
          )
        })}
      </div>

      <section className="card">
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-line px-4 py-3.5">
          <div className="flex items-center gap-2"><CalendarClock size={16} className="text-brand-600" /><h2 className="text-base font-semibold">公共调度规则</h2></div>
          <button type="button" className="btn btn-sm" onClick={() => setScheduleOpen(true)} disabled={!settings}><Edit3 size={12} />编辑调度</button>
        </div>
        <div className="p-4">
          {dashboard.isLoading && <div className="text-xs text-muted">正在读取调度配置…</div>}
          {dashboard.isError && <div className="text-xs text-danger-600">{errorMessage(dashboard.error)}</div>}
          {settings && (
            <>
              <div className="grid grid-cols-2 gap-4 lg:grid-cols-4">
                <div><div className="text-[10px] text-subtle">定时计划</div><div className="mt-1 text-sm font-semibold text-ink">{cronDescription(settings.schedule_cron)}</div><div className="mt-0.5 font-mono text-[10px] text-subtle">{settings.schedule_cron}</div></div>
                <div><div className="text-[10px] text-subtle">时区</div><div className="mt-1 text-sm font-semibold text-ink">{settings.timezone}</div><div className="mt-0.5 text-[10px] text-subtle">服务端配置</div></div>
                <div><div className="text-[10px] text-subtle">最大回看</div><div className="mt-1 text-sm font-semibold text-ink">{settings.lookback_hours} 小时</div><div className="mt-0.5 text-[10px] text-subtle">限制搜索时效范围</div></div>
                <div><div className="text-[10px] text-subtle">关注拉取上限</div><div className="mt-1 text-sm font-semibold text-ink">{settings.follow_pull_limit} 项</div><div className="mt-0.5 text-[10px] text-subtle">单次从云端拉取</div></div>
              </div>
              <div className="mt-4 flex flex-wrap items-center gap-x-5 gap-y-1.5 rounded-lg border border-line bg-[#fbfcfd] px-3.5 py-3 text-[11px] text-muted">
                <span className="inline-flex items-center gap-1.5"><Sparkles size={12} className="text-brand-500" />下一次自动运行：<strong className="font-semibold text-slate-700">{nextRunLabel(dashboard.data?.next_run_at, settings.timezone)}</strong></span>
                <span>今天：{dashboard.data?.today ? formatDateCN(dashboard.data.today) : '—'}</span>
                <span>服务启动与周期检查会自动补执行漏跑日期</span>
              </div>
            </>
          )}
        </div>
      </section>

      <CategoryEditDialog category={editing} open={Boolean(editing)} onOpenChange={(open) => { if (!open) setEditing(null) }} />
      <ScheduleDialog settings={settings} open={scheduleOpen} onOpenChange={setScheduleOpen} />
    </div>
  )
}
