import { useEffect, useState, type FormEvent } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Save } from 'lucide-react'
import { api, errorMessage } from '../api'
import type { Category } from '../types'
import { queryKeys } from '../lib/queries'
import { Modal, Spinner, Switch } from './ui'
import { useToast } from './Toast'

interface Props {
  category: Category | null
  open: boolean
  onOpenChange: (open: boolean) => void
}

export function CategoryEditDialog({ category, open, onOpenChange }: Props) {
  const [name, setName] = useState('')
  const [description, setDescription] = useState('')
  const [enabled, setEnabled] = useState(true)
  const [areas, setAreas] = useState('')
  const [maxQueries, setMaxQueries] = useState(5)
  const [maxResults, setMaxResults] = useState(10)
  const [maxItems, setMaxItems] = useState(12)
  const [maxFetches, setMaxFetches] = useState(20)
  const [error, setError] = useState('')
  const queryClient = useQueryClient()
  const { notify } = useToast()

  useEffect(() => {
    if (open && category) {
      setName(category.name)
      setDescription(category.description)
      setEnabled(category.enabled)
      setAreas(category.focus_areas.join('\n'))
      setMaxQueries(category.max_queries)
      setMaxResults(category.max_results_per_query)
      setMaxItems(category.max_items)
      setMaxFetches(category.max_fetches)
      setError('')
    }
  }, [open, category])

  const mutation = useMutation({
    mutationFn: (payload: Parameters<typeof api.updateCategory>[0]) => api.updateCategory(payload),
    onSuccess: () => {
      notify('分类配置已保存', 'success')
      onOpenChange(false)
      queryClient.invalidateQueries({ queryKey: queryKeys.categories })
      queryClient.invalidateQueries({ queryKey: queryKeys.dashboard })
    },
    onError: (err) => setError(errorMessage(err)),
  })

  if (!category) return null
  const categoryId = category.id

  function submit(event: FormEvent) {
    event.preventDefault()
    setError('')
    const focusAreas = areas.split(/\n|,/).map((s) => s.trim()).filter(Boolean)
    if (!name.trim()) { setError('请填写分类名称'); return }
    if (focusAreas.length === 0) { setError('至少填写一个关注方向'); return }
    if (maxQueries < 1 || maxQueries > 20) { setError('查询数上限需在 1-20 之间'); return }
    if (maxResults < 1 || maxResults > 50) { setError('每次查询结果数需在 1-50 之间'); return }
    if (maxItems < 1 || maxItems > 50) { setError('入选事件数需在 1-50 之间'); return }
    if (maxFetches < 0 || maxFetches > 100) { setError('正文抓取数需在 0-100 之间'); return }
    mutation.mutate({
      id: categoryId, name: name.trim(), description: description.trim(), enabled, focus_areas: focusAreas,
      max_queries: maxQueries, max_results_per_query: maxResults, max_items: maxItems, max_fetches: maxFetches,
    })
  }

  return (
    <Modal open={open} onOpenChange={onOpenChange} title={`编辑 ${category.id === 'ai' ? 'AI 新闻' : 'ACG 动态'} 配置`} description="修改会在下一次每日任务生成搜索计划时生效。">
      <form onSubmit={submit} className="space-y-4">
        <div className="flex items-center justify-between rounded-lg border border-line bg-canvas px-3 py-2.5">
          <div><div className="text-xs font-semibold">启用该分类</div><div className="mt-0.5 text-[11px] text-muted">停用后每日任务会跳过该分类</div></div>
          <Switch checked={enabled} onChange={setEnabled} label="启用分类" />
        </div>
        <div><label htmlFor="cat-name" className="field-label">分类名称</label><input id="cat-name" className="input" value={name} maxLength={60} onChange={(e) => setName(e.target.value)} /></div>
        <div><label htmlFor="cat-desc" className="field-label">分类说明</label><textarea id="cat-desc" className="input min-h-[72px] resize-y" maxLength={500} value={description} onChange={(e) => setDescription(e.target.value)} /></div>
        <div><label htmlFor="cat-areas" className="field-label">关注方向（每行一个，最多 20 个）</label><textarea id="cat-areas" className="input min-h-[130px] resize-y font-mono text-xs leading-6" value={areas} onChange={(e) => setAreas(e.target.value)} /></div>
        <div className="grid grid-cols-2 gap-3">
          <div><label htmlFor="cat-q" className="field-label">每次查询上限</label><input id="cat-q" type="number" min={1} max={20} className="input" value={maxQueries} onChange={(e) => setMaxQueries(Number(e.target.value))} /></div>
          <div><label htmlFor="cat-r" className="field-label">每次查询结果数</label><input id="cat-r" type="number" min={1} max={50} className="input" value={maxResults} onChange={(e) => setMaxResults(Number(e.target.value))} /></div>
          <div><label htmlFor="cat-i" className="field-label">入选事件上限</label><input id="cat-i" type="number" min={1} max={50} className="input" value={maxItems} onChange={(e) => setMaxItems(Number(e.target.value))} /></div>
          <div><label htmlFor="cat-f" className="field-label">正文抓取上限</label><input id="cat-f" type="number" min={0} max={100} className="input" value={maxFetches} onChange={(e) => setMaxFetches(Number(e.target.value))} /></div>
        </div>
        {error && <div className="rounded-lg border border-danger-100 bg-danger-50 px-3 py-2 text-xs text-danger-700">{error}</div>}
        <div className="flex justify-end gap-2 pt-1">
          <button type="button" className="btn" onClick={() => onOpenChange(false)} disabled={mutation.isPending}>取消</button>
          <button type="submit" className="btn btn-primary" disabled={mutation.isPending}>{mutation.isPending ? <Spinner size={14} /> : <Save size={14} />}保存配置</button>
        </div>
      </form>
    </Modal>
  )
}
