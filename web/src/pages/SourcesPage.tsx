import { useEffect, useState } from 'react'
import { ExternalLink, RefreshCw, Search } from 'lucide-react'
import { errorMessage } from '../api'
import { SourceDialog } from '../components/SourceDialog'
import { Badge, EmptyState, ErrorState, LoadingState } from '../components/ui'
import { formatBytes, formatDateTime, providerLabel, sourceStatusLabel } from '../lib/format'
import { useSources } from '../lib/queries'

export function SourcesPage() {
  const [query, setQuery] = useState('')
  const [debounced, setDebounced] = useState('')
  const [selectedId, setSelectedId] = useState('')

  useEffect(() => {
    const timer = window.setTimeout(() => setDebounced(query.trim()), 300)
    return () => window.clearTimeout(timer)
  }, [query])

  const sources = useSources(debounced)
  const items = sources.data?.items ?? []

  return (
    <div>
      <div className="mb-5 flex flex-col justify-between gap-4 sm:flex-row sm:items-start">
        <div>
          <div className="eyebrow">SOURCE ARCHIVE</div>
          <h1 className="m-0 text-[27px] font-bold leading-tight tracking-tight">来源归档</h1>
          <p className="mt-1.5 text-[13px] leading-6 text-muted">抓取正文仅保存在本地 NAS，用于核查、去重和重新生成</p>
        </div>
        <button type="button" className="btn btn-sm shrink-0" onClick={() => sources.refetch()} disabled={sources.isFetching}><RefreshCw size={13} className={sources.isFetching ? 'animate-spin' : ''} />刷新</button>
      </div>

      <div className="mb-4 flex flex-wrap items-center gap-3">
        <div className="relative min-w-[220px] flex-1 sm:max-w-md">
          <Search size={15} className="absolute left-3 top-1/2 -translate-y-1/2 text-subtle" />
          <input value={query} onChange={(e) => setQuery(e.target.value)} placeholder="搜索标题、站点或 URL" className="input h-9 pl-9 text-xs" aria-label="搜索来源" />
        </div>
        <span className="text-[11px] text-muted">{sources.isFetching ? '正在搜索…' : `共 ${items.length} 个来源${debounced ? `匹配“${debounced}”` : ''}`}</span>
      </div>

      {sources.isLoading && <LoadingState label="正在读取来源归档…" />}
      {sources.isError && <ErrorState message={errorMessage(sources.error)} onRetry={() => sources.refetch()} />}
      {!sources.isLoading && !sources.isError && items.length === 0 && (
        <EmptyState title={debounced ? '没有匹配的来源' : '还没有来源归档'} description={debounced ? '可以尝试更短的关键词，或清空搜索条件查看全部来源。' : '每日任务抓取正文后，来源会按最近抓取时间出现在这里。'} action={debounced ? <button className="btn btn-sm" onClick={() => setQuery('')}>清空搜索</button> : undefined} />
      )}
      {!sources.isLoading && !sources.isError && items.length > 0 && (
        <section className="card overflow-hidden">
          <div className="overflow-x-auto">
            <table className="w-full min-w-[860px] border-collapse text-[11px]">
              <thead>
                <tr className="bg-[#fafbfc] text-left text-muted">
                  <th className="px-4 py-2.5 font-medium">来源标题</th>
                  <th className="px-4 py-2.5 font-medium">站点</th>
                  <th className="px-4 py-2.5 font-medium">提供方</th>
                  <th className="px-4 py-2.5 font-medium">抓取时间</th>
                  <th className="px-4 py-2.5 font-medium">正文</th>
                  <th className="px-4 py-2.5 font-medium">引用状态</th>
                  <th className="px-4 py-2.5" />
                </tr>
              </thead>
              <tbody>
                {items.map((source) => (
                  <tr key={source.id} className="border-t border-line/70 align-middle hover:bg-slate-50/70">
                    <td className="max-w-[360px] px-4 py-3">
                      <button type="button" className="block w-full text-left" onClick={() => setSelectedId(source.id)}>
                        <div className="truncate text-xs font-semibold text-ink hover:text-brand-600">{source.title || source.url}</div>
                        <div className="mt-0.5 truncate text-[10px] text-subtle">{source.url}</div>
                      </button>
                    </td>
                    <td className="px-4 py-3 text-slate-600">{source.site_name || '—'}</td>
                    <td className="px-4 py-3"><Badge tone={source.provider === 'tavily' ? 'info' : 'neutral'}>{providerLabel(source.provider)}</Badge></td>
                    <td className="whitespace-nowrap px-4 py-3 tabular-nums text-slate-600">{formatDateTime(source.fetched_at)}</td>
                    <td className="whitespace-nowrap px-4 py-3"><span className={source.content_size > 0 ? 'text-slate-600' : 'text-amber-600'}>{formatBytes(source.content_size)}</span><div className="mt-0.5 text-[9px] text-subtle">{sourceStatusLabel(source.fetch_status)}</div></td>
                    <td className="px-4 py-3"><Badge tone={source.cited ? 'success' : 'neutral'}>{source.cited ? `已引用 ${source.citation_count}` : '未引用'}</Badge></td>
                    <td className="px-4 py-3 text-right"><button type="button" className="inline-flex items-center gap-1 text-[11px] font-semibold text-brand-600 hover:underline" onClick={() => setSelectedId(source.id)}>查看 <ExternalLink size={11} /></button></td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </section>
      )}

      {selectedId && <SourceDialog sourceId={selectedId} onOpenChange={(open) => { if (!open) setSelectedId('') }} />}
    </div>
  )
}
