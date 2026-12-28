import { useEffect, useState, type FormEvent } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { AlertTriangle, Cloud, Eye, EyeOff, Info, Save } from 'lucide-react'
import { api, errorMessage } from '../api'
import { Badge, ErrorState, LoadingState, Spinner } from '../components/ui'
import { useToast } from '../components/Toast'
import { formatDateTime } from '../lib/format'
import { queryKeys, useIntegrations } from '../lib/queries'
import type { IntegrationUpdatePayload, IntegrationView } from '../types'

interface SecretFieldProps {
  id: string
  label: string
  value: string
  onChange: (value: string) => void
  configured: boolean
  masked: string
  placeholder: string
  show: boolean
  onToggleShow: () => void
  clearChecked: boolean
  onClearChange: (checked: boolean) => void
  clearLabel: string
  saving: boolean
}

function SecretField({ id, label, value, onChange, configured, masked, placeholder, show, onToggleShow, clearChecked, onClearChange, clearLabel, saving }: SecretFieldProps) {
  return (
    <div>
      <div className="mb-1.5 flex flex-wrap items-center justify-between gap-2">
        <label htmlFor={id} className="text-xs font-medium text-muted">{label}</label>
        {configured && <span className="text-[10px] text-teal-700">已保存：{masked}</span>}
      </div>
      <div className="relative">
        <input
          id={id}
          type={show ? 'text' : 'password'}
          autoComplete="off"
          spellCheck={false}
          className="input pr-10 font-mono text-xs"
          value={value}
          disabled={clearChecked || saving}
          placeholder={clearChecked ? '保存后将清除已保存的凭据' : configured ? '留空保持当前值，输入新值则替换' : placeholder}
          onChange={(e) => onChange(e.target.value)}
        />
        <button
          type="button"
          onClick={onToggleShow}
          disabled={clearChecked || saving}
          className="absolute right-2 top-1/2 grid h-7 w-7 -translate-y-1/2 place-items-center rounded-md text-muted transition hover:bg-slate-100 hover:text-ink disabled:opacity-40"
          aria-label={show ? '隐藏输入内容' : '显示输入内容'}
        >
          {show ? <EyeOff size={15} /> : <Eye size={15} />}
        </button>
      </div>
      {configured && (
        <label className="mt-2 inline-flex cursor-pointer items-center gap-2 text-[11px] text-muted">
          <input type="checkbox" className="h-3.5 w-3.5 accent-rose-600" checked={clearChecked} disabled={saving} onChange={(e) => onClearChange(e.target.checked)} />
          <span>{clearLabel}</span>
        </label>
      )}
    </div>
  )
}

function ReadOnlyRow({ label, value }: { label: string; value: string }) {
  return (
    <div className="flex flex-col gap-0.5 rounded-lg bg-canvas px-3 py-2 sm:flex-row sm:items-baseline sm:justify-between sm:gap-4">
      <span className="shrink-0 text-[10px] text-subtle">{label}</span>
      <span className="break-all font-mono text-[11px] text-slate-600">{value || '—'}</span>
    </div>
  )
}

export function SettingsPage() {
  const integrations = useIntegrations()
  const queryClient = useQueryClient()
  const { notify } = useToast()
  const view = integrations.data

  const [deepseekKey, setDeepseekKey] = useState('')
  const [tavilyKey, setTavilyKey] = useState('')
  const [cloudToken, setCloudToken] = useState('')
  const [cloudBaseUrl, setCloudBaseUrl] = useState('')
  const [showDeepSeek, setShowDeepSeek] = useState(false)
  const [showTavily, setShowTavily] = useState(false)
  const [showCloudToken, setShowCloudToken] = useState(false)
  const [clearDeepSeek, setClearDeepSeek] = useState(false)
  const [clearTavily, setClearTavily] = useState(false)
  const [clearCloudToken, setClearCloudToken] = useState(false)
  const [error, setError] = useState('')

  useEffect(() => {
    if (view) {
      setCloudBaseUrl(view.cloud.base_url)
    }
  }, [view?.updated_at, view?.cloud.base_url])

  const mutation = useMutation({
    mutationFn: (payload: IntegrationUpdatePayload) => api.updateIntegrations(payload),
    onSuccess: (next: IntegrationView) => {
      setDeepseekKey('')
      setTavilyKey('')
      setCloudToken('')
      setClearDeepSeek(false)
      setClearTavily(false)
      setClearCloudToken(false)
      setShowDeepSeek(false)
      setShowTavily(false)
      setShowCloudToken(false)
      setCloudBaseUrl(next.cloud.base_url)
      setError('')
      queryClient.setQueryData(queryKeys.integrations, next)
      queryClient.invalidateQueries({ queryKey: queryKeys.dashboard })
      notify('服务配置已保存并立即生效', 'success')
    },
    onError: (err) => setError(errorMessage(err)),
  })

  function submit(event: FormEvent) {
    event.preventDefault()
    setError('')
    const payload: IntegrationUpdatePayload = { cloud_base_url: cloudBaseUrl.trim() }
    if (clearDeepSeek) payload.clear_deepseek_api_key = true
    else if (deepseekKey.trim()) payload.deepseek_api_key = deepseekKey.trim()
    if (clearTavily) payload.clear_tavily_api_key = true
    else if (tavilyKey.trim()) payload.tavily_api_key = tavilyKey.trim()
    if (clearCloudToken) payload.clear_cloud_internal_token = true
    else if (cloudToken.trim()) payload.cloud_internal_token = cloudToken.trim()
    mutation.mutate(payload)
  }

  if (integrations.isLoading) return <LoadingState label="正在读取服务配置…" />
  if (integrations.isError || !view) return <ErrorState message={errorMessage(integrations.error)} onRetry={() => integrations.refetch()} />
  const saving = mutation.isPending

  return (
    <div>
      <div className="mb-5">
        <div className="eyebrow">SERVICE CONNECTIONS</div>
        <h1 className="m-0 text-[27px] font-bold leading-tight tracking-tight">服务配置</h1>
        <p className="mt-1.5 max-w-3xl text-[13px] leading-6 text-muted">在页面填写 DeepSeek、Tavily 和 Front-line 云端同步配置。配置保存在本地 NAS 的 PostgreSQL 中，保存后立即对后续搜索、AI 整理与云端同步生效，无需重启服务。</p>
      </div>

      <div className="mb-4 flex items-start gap-2.5 rounded-xl border border-brand-100 bg-brand-50/70 px-4 py-3 text-xs leading-5 text-brand-700">
        <Info size={15} className="mt-0.5 shrink-0" />
        <div>已保存的密钥和令牌不会回显到页面或接口，只显示掩码与是否已配置；输入框留空会保持当前值。如需移除，勾选对应的清除选项后保存。配置以明文保存在本地数据库，请限制 NAS 和数据库的访问范围。</div>
      </div>

      <form onSubmit={submit} className="space-y-4">
        <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
          <section className="card flex flex-col p-4 sm:p-5">
            <div className="flex items-start justify-between gap-3">
              <div className="flex items-center gap-3">
                <div className="grid h-11 w-11 shrink-0 place-items-center rounded-xl bg-slate-100 text-[12px] font-extrabold text-slate-700">DS</div>
                <div>
                  <h2 className="text-base font-bold text-ink">DeepSeek</h2>
                  <div className="mt-0.5 text-[11px] text-muted">模型整理 · 搜索降级</div>
                </div>
              </div>
              <Badge tone={view.deepseek.configured ? 'success' : 'warning'}>{view.deepseek.configured ? '已配置' : '未配置'}</Badge>
            </div>
            <p className="mt-3 text-xs leading-6 text-slate-600">用于生成搜索计划、分类简报和详细整理；当 Tavily 不可用或额度耗尽后，接管 DeepSeek Search / Fetch 搜索与正文抓取。</p>
            <div className="mt-4">
              <SecretField id="deepseek-api-key" label="DeepSeek API Key" value={deepseekKey} onChange={(v) => { setDeepseekKey(v); if (v) setClearDeepSeek(false) }} configured={view.deepseek.configured} masked={view.deepseek.api_key_masked} placeholder="例如 sk-..." show={showDeepSeek} onToggleShow={() => setShowDeepSeek((v) => !v)} clearChecked={clearDeepSeek} onClearChange={setClearDeepSeek} clearLabel="保存后清除已保存的 DeepSeek Key" saving={saving} />
            </div>
            <div className="mt-4 space-y-2">
              <ReadOnlyRow label="模型" value={view.deepseek.model || '—'} />
              <ReadOnlyRow label="接口地址" value={view.deepseek.base_url} />
            </div>
            {!view.deepseek.configured && !deepseekKey.trim() && <div className="mt-3 flex items-start gap-2 rounded-lg border border-amber-100 bg-amber-50 px-3 py-2.5 text-[11px] leading-5 text-amber-600"><AlertTriangle size={13} className="mt-0.5 shrink-0" />未配置 DeepSeek Key 时，AI 简报生成与降级搜索不可用。</div>}
          </section>

          <section className="card flex flex-col p-4 sm:p-5">
            <div className="flex items-start justify-between gap-3">
              <div className="flex items-center gap-3">
                <div className="grid h-11 w-11 shrink-0 place-items-center rounded-xl bg-brand-50 text-[14px] font-extrabold text-brand-600">T</div>
                <div>
                  <h2 className="text-base font-bold text-ink">Tavily</h2>
                  <div className="mt-0.5 text-[11px] text-muted">优先搜索 · 正文提取</div>
                </div>
              </div>
              <Badge tone={view.tavily.configured ? 'info' : 'neutral'}>{view.tavily.configured ? '已配置' : '未配置'}</Badge>
            </div>
            <p className="mt-3 text-xs leading-6 text-slate-600">配置后会在每日任务中优先使用 Tavily Search 与 Extract；额度耗尽或不可用时自动切换到 DeepSeek，无需手动干预。</p>
            <div className="mt-4">
              <SecretField id="tavily-api-key" label="Tavily API Key" value={tavilyKey} onChange={(v) => { setTavilyKey(v); if (v) setClearTavily(false) }} configured={view.tavily.configured} masked={view.tavily.api_key_masked} placeholder="例如 tvly-..." show={showTavily} onToggleShow={() => setShowTavily((v) => !v)} clearChecked={clearTavily} onClearChange={setClearTavily} clearLabel="保存后清除已保存的 Tavily Key" saving={saving} />
            </div>
            <div className="mt-4 space-y-2">
              <ReadOnlyRow label="接口地址" value={view.tavily.base_url} />
            </div>
            {!view.tavily.configured && !tavilyKey.trim() && <div className="mt-3 flex items-start gap-2 rounded-lg border border-line bg-canvas px-3 py-2.5 text-[11px] leading-5 text-muted"><Info size={13} className="mt-0.5 shrink-0" />未配置 Tavily 时会直接使用 DeepSeek 搜索与抓取。</div>}
          </section>
        </div>

        <section className="card p-4 sm:p-5">
          <div className="flex flex-wrap items-start justify-between gap-3">
            <div className="flex items-center gap-3">
              <div className="grid h-11 w-11 shrink-0 place-items-center rounded-xl bg-teal-50 text-teal-700"><Cloud size={19} /></div>
              <div>
                <h2 className="text-base font-bold text-ink">Front-line 云端同步</h2>
                <div className="mt-0.5 text-[11px] text-muted">上传草稿 · 发布版本 · 拉取与确认关注结果</div>
              </div>
            </div>
            <div className="flex items-center gap-2">
              <Badge tone={view.cloud.configured ? 'success' : 'neutral'}>{view.cloud.configured ? '已配置' : '未配置'}</Badge>
              <button type="button" disabled={saving} onClick={() => setCloudBaseUrl(view.cloud.base_url)} className="btn btn-sm">重置地址</button>
            </div>
          </div>
          <p className="mt-3 max-w-4xl text-xs leading-6 text-slate-600">填写可从本机访问的 Front-line 地址和内部服务令牌。配置完成后后台 outbox 工作器会自动开始或继续发送待同步消息，无需重启。保存配置前已经生成并标记为仅本地的旧版本不会自动补传，需要新的运行或手动补跑生成版本。</p>
          <div className="mt-4 grid grid-cols-1 gap-4 lg:grid-cols-2">
            <div>
              <label htmlFor="cloud-base-url" className="field-label">Cloud Base URL</label>
              <input id="cloud-base-url" type="url" inputMode="url" spellCheck={false} className="input font-mono text-xs" value={cloudBaseUrl} disabled={saving} placeholder="例如 http://192.168.1.20:3000" onChange={(e) => setCloudBaseUrl(e.target.value)} />
              <p className="mt-1.5 text-[11px] leading-5 text-muted">必须包含 <code className="rounded bg-slate-100 px-1 py-0.5 font-mono text-[10px]">http://</code> 或 <code className="rounded bg-slate-100 px-1 py-0.5 font-mono text-[10px]">https://</code>；末尾斜杠会自动去除。留空保存可断开云端同步。</p>
            </div>
            <div>
              <SecretField id="cloud-internal-token" label="Cloud Internal Token" value={cloudToken} onChange={(v) => { setCloudToken(v); if (v) setClearCloudToken(false) }} configured={view.cloud.token_masked !== ''} masked={view.cloud.token_masked} placeholder="与 Front-line 配置的令牌保持一致" show={showCloudToken} onToggleShow={() => setShowCloudToken((v) => !v)} clearChecked={clearCloudToken} onClearChange={setClearCloudToken} clearLabel="保存后清除已保存的云端内部令牌" saving={saving} />
            </div>
          </div>
          <p className="mt-3 text-[11px] leading-5 text-amber-600">更换云端地址时请同时重新填写内部令牌；仅改地址未填新令牌时旧令牌会被清空以防泄露。</p>
          <div className="mt-4 flex flex-wrap items-center gap-x-5 gap-y-2 border-t border-line pt-3 text-[11px] text-muted">
            <span>同步状态：{view.cloud.configured ? '已配置，后台工作器会自动处理队列' : '未配置，新闻包仅保存在本地'}</span>
            <span>最近保存：{formatDateTime(view.updated_at)}</span>
          </div>
        </section>

        <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
          <div className="min-h-[20px] flex-1">
            {error && <div className="flex items-start gap-2 rounded-lg border border-danger-100 bg-danger-50 px-3 py-2 text-xs leading-5 text-danger-700"><AlertTriangle size={14} className="mt-0.5 shrink-0" /><span>{error}</span></div>}
          </div>
          <div className="flex shrink-0 items-center justify-end gap-2">
            <button type="submit" className="btn btn-primary" disabled={saving}>{saving ? <Spinner size={14} /> : <Save size={14} />}保存服务配置</button>
          </div>
        </div>
      </form>
    </div>
  )
}
