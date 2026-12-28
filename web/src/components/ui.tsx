import * as Dialog from '@radix-ui/react-dialog'
import { AlertTriangle, Inbox, LoaderCircle, RefreshCw, X } from 'lucide-react'
import type { ReactNode } from 'react'
import type { Tone } from '../lib/format'

export function Badge({ tone = 'neutral', children, className = '' }: { tone?: Tone; children: ReactNode; className?: string }) {
  const styles: Record<Tone, string> = {
    success: 'bg-teal-50 text-teal-700',
    info: 'bg-brand-50 text-brand-700',
    warning: 'bg-amber-50 text-amber-600',
    danger: 'bg-danger-50 text-danger-600',
    neutral: 'bg-slate-100 text-slate-600',
  }
  return <span className={`inline-flex items-center gap-1 whitespace-nowrap rounded-full px-2 py-0.5 text-[10px] font-semibold leading-5 ${styles[tone]} ${className}`}>{children}</span>
}

export function Spinner({ size = 16, className = '' }: { size?: number; className?: string }) {
  return <LoaderCircle size={size} className={`animate-spin ${className}`} />
}

export function LoadingState({ label = '正在加载…' }: { label?: string }) {
  return (
    <div className="card flex min-h-[180px] flex-col items-center justify-center gap-3 p-8 text-muted">
      <Spinner size={22} className="text-brand-500" />
      <span className="text-xs">{label}</span>
    </div>
  )
}

export function ErrorState({ message, onRetry }: { message: string; onRetry?: () => void }) {
  return (
    <div className="card flex flex-col items-center justify-center gap-3 p-8 text-center">
      <div className="grid h-10 w-10 place-items-center rounded-full bg-danger-50 text-danger-600"><AlertTriangle size={18} /></div>
      <div>
        <div className="text-sm font-semibold text-ink">加载失败</div>
        <p className="mt-1 max-w-md text-xs leading-6 text-muted">{message}</p>
      </div>
      {onRetry && <button className="btn btn-sm" onClick={onRetry}><RefreshCw size={13} />重试</button>}
    </div>
  )
}

export function EmptyState({ title, description, action }: { title: string; description?: string; action?: ReactNode }) {
  return (
    <div className="flex flex-col items-center justify-center gap-3 rounded-xl border border-dashed border-line bg-white/60 px-6 py-12 text-center">
      <div className="grid h-10 w-10 place-items-center rounded-full bg-slate-100 text-muted"><Inbox size={18} /></div>
      <div>
        <div className="text-sm font-semibold text-ink">{title}</div>
        {description && <p className="mx-auto mt-1 max-w-md text-xs leading-6 text-muted">{description}</p>}
      </div>
      {action}
    </div>
  )
}

export function Modal({ open, onOpenChange, title, description, children, wide = false }: { open: boolean; onOpenChange: (open: boolean) => void; title: string; description?: string; children: ReactNode; wide?: boolean }) {
  return (
    <Dialog.Root open={open} onOpenChange={onOpenChange}>
      <Dialog.Portal>
        <Dialog.Overlay className="fixed inset-0 z-40 bg-navy/50 backdrop-blur-[2px] data-[state=open]:animate-[fadeIn_.15s_ease-out]" />
        <Dialog.Content className={`fixed left-1/2 top-1/2 z-50 max-h-[88vh] w-[calc(100vw-2rem)] -translate-x-1/2 -translate-y-1/2 overflow-y-auto rounded-2xl border border-line bg-white p-6 shadow-dialog focus:outline-none ${wide ? 'max-w-4xl' : 'max-w-lg'}`}>
          <div className="mb-5 flex items-start justify-between gap-4 pr-7">
            <div>
              <Dialog.Title className="text-base font-bold text-ink">{title}</Dialog.Title>
              {description && <Dialog.Description className="mt-1 text-xs leading-5 text-muted">{description}</Dialog.Description>}
            </div>
            <Dialog.Close className="absolute right-4 top-4 rounded-lg p-1.5 text-muted hover:bg-slate-100 hover:text-ink" aria-label="关闭">
              <X size={16} />
            </Dialog.Close>
          </div>
          {children}
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  )
}

export function Switch({ checked, onChange, label }: { checked: boolean; onChange: (checked: boolean) => void; label: string }) {
  return (
    <button type="button" role="switch" aria-checked={checked} aria-label={label} onClick={() => onChange(!checked)} className={`relative h-5 w-9 rounded-full border transition ${checked ? 'border-brand-500 bg-brand-500' : 'border-line bg-slate-200'}`}>
      <span className={`absolute top-0.5 h-3.5 w-3.5 rounded-full bg-white shadow-sm transition ${checked ? 'left-[18px]' : 'left-0.5'}`} />
    </button>
  )
}
