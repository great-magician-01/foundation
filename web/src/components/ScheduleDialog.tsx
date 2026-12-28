import { useEffect, useState, type FormEvent } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Save } from 'lucide-react'
import { api, errorMessage } from '../api'
import type { Settings } from '../types'
import { cronDescription } from '../lib/format'
import { queryKeys } from '../lib/queries'
import { Modal, Spinner } from './ui'
import { useToast } from './Toast'

export function ScheduleDialog({ settings, open, onOpenChange }: { settings?: Settings; open: boolean; onOpenChange: (open: boolean) => void }) {
  const [cron, setCron] = useState('')
  const [lookback, setLookback] = useState(72)
  const [pullLimit, setPullLimit] = useState(50)
  const [error, setError] = useState('')
  const queryClient = useQueryClient()
  const { notify } = useToast()

  useEffect(() => {
    if (open && settings) {
      setCron(settings.schedule_cron)
      setLookback(settings.lookback_hours)
      setPullLimit(settings.follow_pull_limit)
      setError('')
    }
  }, [open, settings])

  const mutation = useMutation({
    mutationFn: () => api.updateSettings({ schedule_cron: cron.trim(), lookback_hours: lookback, follow_pull_limit: pullLimit }),
    onSuccess: () => {
      notify('调度设置已保存，新的计划会在下一次检查时生效', 'success')
      onOpenChange(false)
      queryClient.invalidateQueries({ queryKey: queryKeys.dashboard })
      queryClient.invalidateQueries({ queryKey: ['settings'] })
    },
    onError: (err) => setError(errorMessage(err)),
  })

  function submit(event: FormEvent) {
    event.preventDefault()
    setError('')
    if (!cron.trim()) { setError('请输入 cron 表达式'); return }
    if (lookback < 1 || lookback > 720) { setError('最大回看小时数需在 1-720 之间'); return }
    if (pullLimit < 1 || pullLimit > 200) { setError('关注任务拉取上限需在 1-200 之间'); return }
    mutation.mutate()
  }

  return (
    <Modal open={open} onOpenChange={onOpenChange} title="编辑调度规则" description="调度时区由服务端 TZ 环境变量决定，修改 cron 后会自动重载定时任务。">
      <form onSubmit={submit} className="space-y-4">
        <div>
          <label htmlFor="schedule-cron" className="field-label">Cron 表达式（5 段）</label>
          <input id="schedule-cron" className="input font-mono text-xs" value={cron} onChange={(e) => setCron(e.target.value)} placeholder="0 7 * * *" />
          <div className="mt-1.5 flex flex-wrap items-center gap-2 text-[11px] text-muted">
            <span>当前解释：{cronDescription(cron)}</span>
            <button type="button" className="rounded bg-slate-100 px-2 py-0.5 text-[10px] hover:bg-slate-200" onClick={() => setCron('0 7 * * *')}>每天 07:00</button>
            <button type="button" className="rounded bg-slate-100 px-2 py-0.5 text-[10px] hover:bg-slate-200" onClick={() => setCron('30 8 * * *')}>每天 08:30</button>
          </div>
        </div>
        <div className="grid grid-cols-2 gap-3">
          <div><label htmlFor="schedule-lookback" className="field-label">最大回看小时数</label><input id="schedule-lookback" type="number" min={1} max={720} className="input" value={lookback} onChange={(e) => setLookback(Number(e.target.value))} /></div>
          <div><label htmlFor="schedule-limit" className="field-label">关注任务拉取上限</label><input id="schedule-limit" type="number" min={1} max={200} className="input" value={pullLimit} onChange={(e) => setPullLimit(Number(e.target.value))} /></div>
        </div>
        <p className="rounded-lg bg-canvas px-3 py-2.5 text-[11px] leading-5 text-muted">时区：{settings?.timezone ?? '—'}。最大回看小时数用于限制搜索时效范围；关注拉取上限用于单次从云端拉取的执行条数。</p>
        {error && <div className="rounded-lg border border-danger-100 bg-danger-50 px-3 py-2 text-xs text-danger-700">{error}</div>}
        <div className="flex justify-end gap-2 pt-1">
          <button type="button" className="btn" onClick={() => onOpenChange(false)} disabled={mutation.isPending}>取消</button>
          <button type="submit" className="btn btn-primary" disabled={mutation.isPending}>{mutation.isPending ? <Spinner size={14} /> : <Save size={14} />}保存设置</button>
        </div>
      </form>
    </Modal>
  )
}
