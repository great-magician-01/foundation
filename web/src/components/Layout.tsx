import { Suspense, useState } from 'react'
import { NavLink, Outlet, useLocation } from 'react-router-dom'
import { Archive, Bell, Bookmark, LayoutDashboard, Newspaper, PlayCircle, RefreshCw, Settings2 } from 'lucide-react'
import { formatDateCN } from '../lib/format'
import { LoadingState } from './ui'
import { useDashboard, useReady } from '../lib/queries'
import { SyncDialog } from './SyncDialog'

const navItems = [
  { to: '/', label: '今日概览', icon: LayoutDashboard, end: true },
  { to: '/runs', label: '每日任务', icon: PlayCircle },
  { to: '/categories', label: '新闻分类', icon: Newspaper },
  { to: '/follow-ups', label: '关注任务', icon: Bookmark },
  { to: '/sources', label: '来源归档', icon: Archive },
  { to: '/settings', label: '服务配置', icon: Settings2 },
]

const pageTitles: Record<string, string> = {
  '/': '今日概览',
  '/runs': '每日任务',
  '/categories': '新闻分类',
  '/follow-ups': '关注任务',
  '/sources': '来源归档',
  '/settings': '服务配置',
}

export function Layout() {
  const location = useLocation()
  const dashboard = useDashboard()
  const ready = useReady()
  const [syncOpen, setSyncOpen] = useState(false)
  const title = pageTitles[location.pathname] ?? '今日概览'
  const today = dashboard.data?.today
  const dateText = today ? formatDateCN(today) : new Intl.DateTimeFormat('zh-CN', { year: 'numeric', month: 'long', day: 'numeric', weekday: 'short' }).format(new Date())
  const serviceOk = ready.isSuccess && ready.data.status === 'ready'
  const cloud = dashboard.data?.providers.cloud
  const sync = dashboard.data?.sync_stats
  const cloudLabel = cloud?.configured ? (sync && sync.failed > 0 ? `失败 ${sync.failed}` : sync && sync.pending > 0 ? `待同步 ${sync.pending}` : '正常') : '未配置'
  const syncAttention = Boolean(cloud?.configured && sync && (sync.failed > 0 || sync.pending > 0))
  const followCount = dashboard.data?.follow_stats.pending ?? 0

  return (
    <div className="min-h-screen bg-canvas">
      <aside className="fixed inset-y-0 left-0 z-30 hidden w-[224px] flex-col bg-navy px-4 pb-5 pt-6 text-slate-200 lg:flex">
        <div className="flex items-center gap-3 border-b border-navy-500/60 px-2 pb-5">
          <div className="grid h-9 w-9 place-items-center rounded-xl bg-brand-500 text-[17px] font-extrabold tracking-tight text-white">F</div>
          <div>
            <div className="text-[18px] font-bold leading-tight tracking-wide text-white">Foundation</div>
            <div className="mt-0.5 text-[10px] tracking-[0.14em] text-slate-400">私人情报生产中心</div>
          </div>
        </div>
        <div className="mx-1 mt-4 flex items-center gap-2 rounded-lg border border-navy-500 bg-navy-700 px-3 py-2.5 text-[11px] text-slate-300">
          <span className={`h-2 w-2 rounded-full ${serviceOk ? 'bg-emerald-400 shadow-[0_0_0_3px_rgba(52,211,153,0.16)]' : ready.isLoading ? 'bg-amber-400' : 'bg-rose-400'}`} />
          <span>{serviceOk ? 'NAS 服务运行正常' : ready.isLoading ? '正在连接 NAS 服务…' : 'NAS 服务连接异常'}</span>
        </div>
        <div className="px-3 pb-2 pt-5 text-[10px] font-bold tracking-[0.16em] text-slate-500">工作空间</div>
        <nav className="flex flex-col gap-1" aria-label="主导航">
          {navItems.map((item) => {
            const Icon = item.icon
            return (
              <NavLink key={item.to} to={item.to} end={item.end} className={({ isActive }) => `nav-item ${isActive ? 'nav-item-active' : ''}`}>
                <Icon size={17} strokeWidth={1.8} />
                <span className="flex-1">{item.label}</span>
                {item.to === '/follow-ups' && followCount > 0 && <span className="rounded-full bg-navy-500 px-1.5 text-[10px] text-slate-300">{followCount}</span>}
              </NavLink>
            )
          })}
        </nav>
        <div className="mt-auto space-y-2.5 border-t border-navy-500/60 px-2 pt-4 text-[11px]">
          <div className="flex justify-between gap-2 text-slate-400"><span>PostgreSQL</span><span className={serviceOk ? 'text-slate-200' : 'text-rose-300'}>{ready.isLoading ? '检查中' : serviceOk ? '已连接' : '异常'}</span></div>
          <div className="flex justify-between gap-2 text-slate-400"><span>云端同步</span><span className={syncAttention ? 'text-amber-300' : 'text-slate-200'}>{cloudLabel}</span></div>
          <div className="flex justify-between gap-2 text-slate-400"><span>当前时区</span><span className="text-slate-200">{dashboard.data?.settings.timezone ?? '—'}</span></div>
        </div>
      </aside>

      <div className="lg:pl-[224px]">
        <header className="sticky top-0 z-20 border-b border-line bg-canvas/95 backdrop-blur">
          <div className="flex h-[66px] items-center justify-between px-4 sm:px-6 lg:px-8">
            <div className="flex items-center gap-3">
              <div className="grid h-8 w-8 place-items-center rounded-lg bg-brand-500 text-sm font-extrabold text-white lg:hidden">F</div>
              <div className="text-xs text-muted">
                <span className="hidden sm:inline">工作空间&nbsp;&nbsp;/&nbsp;&nbsp;</span>
                <strong className="font-semibold text-ink">{title}</strong>
              </div>
            </div>
            <div className="flex items-center gap-3">
              <span className="hidden text-xs text-muted md:inline">{dateText}</span>
              <button type="button" onClick={() => setSyncOpen(true)} className="relative grid h-9 w-9 place-items-center rounded-lg border border-line bg-white text-muted transition hover:border-slate-300 hover:text-ink" aria-label="云端同步队列" title="云端同步队列">
                <Bell size={16} />
                {syncAttention && <span className={`absolute right-2 top-2 h-1.5 w-1.5 rounded-full border border-white ${sync?.failed ? 'bg-danger-600' : 'bg-brand-500'}`} />}
              </button>
              <button type="button" onClick={() => setSyncOpen(true)} className="hidden items-center gap-1.5 rounded-lg border border-line bg-white px-2.5 py-2 text-[11px] font-medium text-muted transition hover:border-slate-300 hover:text-ink sm:inline-flex" title="查看云端同步队列">
                <RefreshCw size={13} className={syncAttention ? 'text-amber-600' : ''} />
                {cloudLabel}
              </button>
              <div className="grid h-9 w-9 place-items-center rounded-xl bg-brand-100 text-[11px] font-bold text-brand-700">GM</div>
            </div>
          </div>
          <nav className="flex gap-1 overflow-x-auto border-t border-line px-3 py-1.5 lg:hidden" aria-label="移动端导航">
            {navItems.map((item) => (
              <NavLink key={item.to} to={item.to} end={item.end} className={({ isActive }) => `whitespace-nowrap rounded-lg px-3 py-1.5 text-xs ${isActive ? 'bg-brand-50 font-semibold text-brand-700' : 'text-muted'}`}>{item.label}</NavLink>
            ))}
          </nav>
        </header>
        <main className="mx-auto w-full max-w-[1560px] px-4 py-6 sm:px-6 lg:px-8 lg:py-7">
          <Suspense fallback={<LoadingState label="正在加载页面…" />}>
            <Outlet />
          </Suspense>
        </main>
      </div>
      <SyncDialog open={syncOpen} onOpenChange={setSyncOpen} />
    </div>
  )
}
