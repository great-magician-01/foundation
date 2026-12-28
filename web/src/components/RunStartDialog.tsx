import { useEffect, useState, type FormEvent } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useNavigate } from 'react-router-dom'
import { AlertTriangle, Play } from 'lucide-react'
import { api, ApiError, errorMessage } from '../api'
import { queryKeys } from '../lib/queries'
import { Modal, Spinner } from './ui'
import { useToast } from './Toast'

interface Props {
  open: boolean
  onOpenChange: (open: boolean) => void
  today: string
  initialDate?: string
  rerun?: boolean
}

export function RunStartDialog({ open, onOpenChange, today, initialDate, rerun = false }: Props) {
  const [date, setDate] = useState('')
  const [error, setError] = useState('')
  const [activeRunId, setActiveRunId] = useState('')
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const { notify } = useToast()

  useEffect(() => {
    if (open) {
      setDate(initialDate ?? '')
      setError('')
      setActiveRunId('')
    }
  }, [open, initialDate, today])

  const mutation = useMutation({
    mutationFn: () => api.startRun(date.trim() || undefined),
    onSuccess: (res) => {
      notify('已创建运行任务，正在后台执行', 'success')
      onOpenChange(false)
      queryClient.invalidateQueries({ queryKey: queryKeys.dashboard })
      queryClient.invalidateQueries({ queryKey: ['runs'] })
      navigate(`/runs?run=${encodeURIComponent(res.run.id)}`)
    },
    onError: (err) => {
      if (err instanceof ApiError && err.status === 409) {
        const details = err.details as { active_run?: { id?: string } } | undefined
        setActiveRunId(details?.active_run?.id ?? '')
      }
      setError(errorMessage(err))
    },
  })

  function submit(event: FormEvent) {
    event.preventDefault()
    setError('')
    setActiveRunId('')
    if (date && date > today) {
      setError('补跑日期不能晚于今天')
      return
    }
    mutation.mutate()
  }

  return (
    <Modal
      open={open}
      onOpenChange={onOpenChange}
      title={rerun ? `补跑 ${initialDate ?? ''} 新闻包` : '手动运行每日任务'}
      description={rerun ? '将按所选日期生成一个新的版本，不改动旧版本和已有划词。' : '立即在后台执行一次新闻采集与整理。同一时刻只允许一个每日任务运行。'}
    >
      <form onSubmit={submit} className="space-y-4">
        <div>
          <label htmlFor="run-date" className="field-label">新闻包日期（可选）</label>
          <input id="run-date" type="date" max={today} value={date} onChange={(e) => setDate(e.target.value)} className="input" />
          <p className="mt-1.5 text-[11px] leading-5 text-muted">留空则使用今天的日期；选择过去日期可用于补跑。</p>
        </div>
        {error && (
          <div className="flex items-start gap-2 rounded-lg border border-danger-100 bg-danger-50 px-3 py-2.5 text-xs leading-5 text-danger-700">
            <AlertTriangle size={14} className="mt-0.5 shrink-0" />
            <div className="flex-1">
              <div>{error}</div>
              {activeRunId && (
                <button type="button" className="mt-1 font-semibold underline underline-offset-2" onClick={() => { onOpenChange(false); navigate(`/runs?run=${encodeURIComponent(activeRunId)}`) }}>
                  查看当前正在执行的任务
                </button>
              )}
            </div>
          </div>
        )}
        <div className="flex items-center justify-end gap-2 pt-1">
          <button type="button" className="btn" onClick={() => onOpenChange(false)} disabled={mutation.isPending}>取消</button>
          <button type="submit" className="btn btn-primary" disabled={mutation.isPending}>
            {mutation.isPending ? <Spinner size={14} /> : <Play size={14} />}
            {rerun ? '开始补跑' : '开始运行'}
          </button>
        </div>
      </form>
    </Modal>
  )
}
