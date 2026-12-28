import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { RefreshCw, RotateCcw } from 'lucide-react'
import { api, errorMessage } from '../api'
import { formatDateTime, syncKindLabel, syncStatusMeta } from '../lib/format'
import { queryKeys } from '../lib/queries'
import { Badge, EmptyState, ErrorState, LoadingState, Modal, Spinner } from './ui'
import { useToast } from './Toast'

export function SyncDialog({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  const queryClient = useQueryClient()
  const { notify } = useToast()
  const [retryError, setRetryError] = useState('')
  const query = useQuery({ queryKey: queryKeys.sync, queryFn: api.sync, enabled: open, refetchInterval: open ? 5000 : false })
  const retry = useMutation({
    mutationFn: api.retrySync,
    onSuccess: (res) => {
      setRetryError('')
      notify(res.reset > 0 ? `已重置 ${res.reset} 条失败消息，稍后自动重试` : '没有需要重试的失败消息', 'success')
      queryClient.invalidateQueries({ queryKey: queryKeys.sync })
      queryClient.invalidateQueries({ queryKey: queryKeys.dashboard })
    },
    onError: (err) => setRetryError(errorMessage(err)),
  })

  return (
    <Modal open={open} onOpenChange={onOpenChange} title="云端同步队列" description="使用 outbox 顺序执行上传草稿、发布版本与关注结果确认。失败消息会按退避策略重试。" wide>
      {query.isLoading && <LoadingState label="正在读取同步队列…" />}
      {query.isError && <ErrorState message={errorMessage(query.error)} onRetry={() => query.refetch()} />}
      {query.data && (
        <div className="space-y-4">
          {!query.data.configured && (
            <div className="rounded-lg border border-amber-100 bg-amber-50 px-3 py-2.5 text-xs leading-5 text-amber-600">
              尚未配置云端地址与内部令牌，新版本只会保存在本地。请前往「服务配置」填写并保存：已在队列中的同步消息会在保存配置后自动继续发送，无需重启；配置云端前生成且从未入队的本地旧版本不会自动补传。
            </div>
          )}
          <div className="grid grid-cols-3 gap-3">
            <div className="rounded-lg border border-line bg-canvas px-4 py-3"><div className="text-[11px] text-muted">等待发送</div><div className="mt-1 text-2xl font-bold tabular-nums">{query.data.stats.pending}</div></div>
            <div className="rounded-lg border border-line bg-canvas px-4 py-3"><div className="text-[11px] text-muted">已发送</div><div className="mt-1 text-2xl font-bold tabular-nums text-teal-700">{query.data.stats.sent}</div></div>
            <div className="rounded-lg border border-line bg-canvas px-4 py-3"><div className="text-[11px] text-muted">失败</div><div className="mt-1 text-2xl font-bold tabular-nums text-danger-600">{query.data.stats.failed}</div></div>
          </div>
          {(retryError || retry.error) && <div className="rounded-lg border border-danger-100 bg-danger-50 px-3 py-2 text-xs text-danger-700">{retryError || errorMessage(retry.error)}</div>}
          <div className="flex items-center justify-between">
            <div className="text-xs text-muted">最近 50 条同步消息</div>
            <div className="flex gap-2">
              <button className="btn btn-sm" onClick={() => query.refetch()} disabled={query.isFetching}><RefreshCw size={13} className={query.isFetching ? 'animate-spin' : ''} />刷新</button>
              <button className="btn btn-sm" onClick={() => retry.mutate()} disabled={query.data.stats.failed === 0 || retry.isPending}>
                {retry.isPending ? <Spinner size={13} /> : <RotateCcw size={13} />}重试失败项
              </button>
            </div>
          </div>
          {query.data.items.length === 0 ? (
            <EmptyState title="同步队列为空" description="生成新闻包后，上传与发布任务会出现在这里。" />
          ) : (
            <div className="max-h-[45vh] space-y-2 overflow-y-auto pr-1 scrollbar-thin">
              {query.data.items.map((item) => {
                const meta = syncStatusMeta(item.status === 'sending' ? 'pending' : item.status)
                return (
                  <div key={item.id} className="rounded-lg border border-line bg-white px-3.5 py-3 text-xs">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <div className="flex items-center gap-2">
                        <span className="font-semibold text-ink">{syncKindLabel(item.kind)}</span>
                        <Badge tone={meta.tone}>{item.status === 'sending' ? '发送中' : meta.label}</Badge>
                        <span className="text-[10px] text-subtle">尝试 {item.attempts} 次</span>
                      </div>
                      <span className="text-[10px] text-subtle">{formatDateTime(item.created_at)}</span>
                    </div>
                    {item.last_error && <p className="mt-2 break-words rounded bg-danger-50 px-2 py-1.5 text-[11px] leading-5 text-danger-700">{item.last_error}</p>}
                    {item.sent_at && <p className="mt-1.5 text-[10px] text-teal-700">发送成功：{formatDateTime(item.sent_at)}</p>}
                  </div>
                )
              })}
            </div>
          )}
        </div>
      )}
    </Modal>
  )
}
