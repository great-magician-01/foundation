import { useQuery } from '@tanstack/react-query'
import { ExternalLink } from 'lucide-react'
import { api, errorMessage } from '../api'
import { formatBytes, formatDateTime, providerLabel, sourceStatusLabel } from '../lib/format'
import { Badge, ErrorState, LoadingState, Modal } from './ui'

export function SourceDialog({ sourceId, onOpenChange }: { sourceId: string; onOpenChange: (open: boolean) => void }) {
  const query = useQuery({ queryKey: ['source', sourceId], queryFn: () => api.source(sourceId), enabled: Boolean(sourceId) })
  const item = query.data?.item
  return (
    <Modal open={Boolean(sourceId)} onOpenChange={onOpenChange} title={item?.title || '来源正文'} description="抓取到的原始内容仅保存在本地 NAS，用于核查与重新生成。" wide>
      {query.isLoading && <LoadingState label="正在读取来源正文…" />}
      {query.isError && <ErrorState message={errorMessage(query.error)} onRetry={() => query.refetch()} />}
      {item && (
        <div className="space-y-4">
          <div className="flex flex-wrap items-center gap-x-4 gap-y-2 rounded-lg border border-line bg-canvas px-3.5 py-3 text-[11px] text-muted">
            <Badge tone={item.fetch_status === 'fetched' ? 'success' : 'warning'}>{sourceStatusLabel(item.fetch_status)}</Badge>
            <span>{item.site_name || '未知站点'}</span>
            <span>{providerLabel(item.provider)}</span>
            <span>抓取：{formatDateTime(item.created_at)}</span>
            <span>{formatBytes(new TextEncoder().encode(item.content_markdown ?? '').length)}</span>
            <a href={item.url} target="_blank" rel="noreferrer noopener" className="ml-auto inline-flex items-center gap-1 font-semibold text-brand-600 hover:underline">原链接 <ExternalLink size={11} /></a>
          </div>
          {item.summary && (
            <div>
              <div className="mb-1 text-[11px] font-semibold text-muted">搜索摘要</div>
              <p className="rounded-lg bg-slate-50 px-3 py-2.5 text-xs leading-6 text-slate-700">{item.summary}</p>
            </div>
          )}
          <div>
            <div className="mb-1 text-[11px] font-semibold text-muted">本地留存正文</div>
            {item.content_markdown ? (
              <pre className="max-h-[48vh] overflow-auto whitespace-pre-wrap break-words rounded-lg border border-line bg-white p-4 font-mono text-[11px] leading-6 text-slate-700 scrollbar-thin">{item.content_markdown}</pre>
            ) : (
              <div className="rounded-lg border border-dashed border-line px-4 py-8 text-center text-xs text-muted">该来源只保留了摘要，没有抓取到可用正文。</div>
            )}
          </div>
          {item.published_at && <div className="text-[11px] text-subtle">来源发布时间：{formatDateTime(item.published_at)}</div>}
        </div>
      )}
    </Modal>
  )
}
