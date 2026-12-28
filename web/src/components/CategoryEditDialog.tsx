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

function splitListText(text: string, sep: RegExp = /[\n,]+/): string[] {
  return text.split(sep).map((s) => s.trim()).filter(Boolean)
}

export function CategoryEditDialog({ category, open, onOpenChange }: Props) {
  const [name, setName] = useState('')
  const [description, setDescription] = useState('')
  const [enabled, setEnabled] = useState(true)
  const [areas, setAreas] = useState('')
  const [maxQueries, setMaxQueries] = useState(10)
  const [maxResults, setMaxResults] = useState(15)
  const [maxItems, setMaxItems] = useState(12)
  const [maxFetches, setMaxFetches] = useState(30)
  const [prefDomains, setPrefDomains] = useState('')
  const [exclDomains, setExclDomains] = useState('')
  const [langs, setLangs] = useState('zh, en')
  const [searchTopic, setSearchTopic] = useState('mixed')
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
      setPrefDomains((category.preferred_domains ?? []).join('\n'))
      setExclDomains((category.exclude_domains ?? []).join('\n'))
      setLangs((category.languages ?? []).join(', '))
      setSearchTopic(category.search_topic || 'mixed')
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
    const focusAreas = splitListText(areas)
    if (!name.trim()) { setError('请填写分类名称'); return }
    if (focusAreas.length === 0 || focusAreas.length > 20) { setError('关注方向需为 1-20 个'); return }
    if (maxQueries < 1 || maxQueries > 20) { setError('搜索查询预算需在 1-20 次之间'); return }
    if (maxResults < 1 || maxResults > 50) { setError('每次查询结果数需在 1-50 之间'); return }
    if (maxItems < 1 || maxItems > 50) { setError('入选事件数需在 1-50 之间'); return }
    if (maxFetches < 0 || maxFetches > 100) { setError('正文抓取数需在 0-100 之间'); return }
    const prefList = splitListText(prefDomains)
    const exclList = splitListText(exclDomains)
    const langList = splitListText(langs).map((l) => l.toLowerCase())
    mutation.mutate({
      id: categoryId, name: name.trim(), description: description.trim(), enabled, focus_areas: focusAreas,
      max_queries: maxQueries, max_results_per_query: maxResults, max_items: maxItems, max_fetches: maxFetches,
      preferred_domains: prefList, exclude_domains: exclList, languages: langList, search_topic: searchTopic,
    })
  }

  return (
    <Modal wide open={open} onOpenChange={onOpenChange} title={`编辑 ${category.id === 'ai' ? 'AI 新闻' : 'ACG 动态'} 配置`} description="普通分类使用 AI 多轮调用 search_web / fetch_page 工具自主检索；修改会在下一次搜索计划生成时生效。">
      <form onSubmit={submit} className="space-y-4">
        <div className="flex items-center justify-between rounded-lg border border-line bg-canvas px-3 py-2.5">
          <div><div className="text-xs font-semibold">启用该分类</div><div className="mt-0.5 text-[11px] text-muted">停用后每日任务会跳过该分类</div></div>
          <Switch checked={enabled} onChange={setEnabled} label="启用分类" />
        </div>
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <div><label htmlFor="cat-name" className="field-label">分类名称</label><input id="cat-name" className="input" value={name} maxLength={60} onChange={(e) => setName(e.target.value)} /></div>
          <div>
            <label htmlFor="cat-topic" className="field-label">检索模式（topic 策略）</label>
            <select id="cat-topic" className="input" value={searchTopic} onChange={(e) => setSearchTopic(e.target.value)}>
              <option value="mixed">混合：快讯用 news、公告/作品用 general（推荐）</option>
              <option value="news">全部使用 news（主流媒体快讯，自动带发布时间）</option>
              <option value="general">全部使用 general（适合官方公告、作品、论文页）</option>
            </select>
          </div>
        </div>
        <div><label htmlFor="cat-desc" className="field-label">分类说明（同时提供给 AI 规划与筛选）</label><textarea id="cat-desc" className="input min-h-[60px] resize-y" maxLength={500} value={description} onChange={(e) => setDescription(e.target.value)} /></div>
        <div><label htmlFor="cat-areas" className="field-label">关注方向（每行一个，1-20 个）</label><textarea id="cat-areas" className="input min-h-[110px] resize-y font-mono text-xs leading-6" value={areas} onChange={(e) => setAreas(e.target.value)} /></div>
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <div><label htmlFor="cat-langs" className="field-label">目标检索语言（逗号分隔两位代码）</label><input id="cat-langs" className="input font-mono text-xs" placeholder="zh, en" value={langs} onChange={(e) => setLangs(e.target.value)} /><div className="mt-1 text-[10px] text-subtle">例如 AI 填 zh, en；ACG 建议填 ja, zh, en，日文源用日文检索</div></div>
          <div><label htmlFor="cat-pref" className="field-label">优先官方/一手域名（每行一个）</label><textarea id="cat-pref" className="input min-h-[60px] resize-y font-mono text-[11px]" placeholder="openai.com" value={prefDomains} onChange={(e) => setPrefDomains(e.target.value)} /></div>
        </div>
        <div><label htmlFor="cat-excl" className="field-label">排除低质/聚合域名（每行一个，可留空）</label><textarea id="cat-excl" className="input min-h-[48px] resize-y font-mono text-[11px]" value={exclDomains} onChange={(e) => setExclDomains(e.target.value)} /></div>
        <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
          <div><label htmlFor="cat-q" className="field-label">搜索查询预算（次）</label><input id="cat-q" type="number" min={1} max={20} className="input" value={maxQueries} onChange={(e) => setMaxQueries(Number(e.target.value))} /></div>
          <div><label htmlFor="cat-r" className="field-label">每次结果数（1-50）</label><input id="cat-r" type="number" min={1} max={50} className="input" value={maxResults} onChange={(e) => setMaxResults(Number(e.target.value))} /></div>
          <div><label htmlFor="cat-i" className="field-label">入选事件上限</label><input id="cat-i" type="number" min={1} max={50} className="input" value={maxItems} onChange={(e) => setMaxItems(Number(e.target.value))} /></div>
          <div><label htmlFor="cat-f" className="field-label">正文抓取上限</label><input id="cat-f" type="number" min={0} max={100} className="input" value={maxFetches} onChange={(e) => setMaxFetches(Number(e.target.value))} /></div>
        </div>
        <p className="rounded-lg bg-slate-50 px-3 py-2 text-[11px] leading-5 text-muted">Tavily 单次 max_results 官方上限为 20，设置更高时会自动按 20 请求、不会报 400 中断；DeepSeek Search 支持到 50。搜索查询预算限制 AI 在一个分类中最多发起的有效网页搜索次数（本地模板兜底也受它约束）；优先域名作为排序加权与 AI 定向参考，不会在 prefer 模式下把全网结果排除掉。</p>
        {error && <div className="rounded-lg border border-danger-100 bg-danger-50 px-3 py-2 text-xs text-danger-700">{error}</div>}
        <div className="flex justify-end gap-2 pt-1">
          <button type="button" className="btn" onClick={() => onOpenChange(false)} disabled={mutation.isPending}>取消</button>
          <button type="submit" className="btn btn-primary" disabled={mutation.isPending}>{mutation.isPending ? <Spinner size={14} /> : <Save size={14} />}保存配置</button>
        </div>
      </form>
    </Modal>
  )
}
