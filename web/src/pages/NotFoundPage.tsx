import { Link } from 'react-router-dom'

export function NotFoundPage() {
  return (
    <div className="card flex min-h-[320px] flex-col items-center justify-center gap-3 p-8 text-center">
      <div className="eyebrow">404</div>
      <h1 className="text-xl font-bold text-ink">页面不存在</h1>
      <p className="text-xs text-muted">这个地址没有对应的 Foundation 控制台页面。</p>
      <Link to="/" className="btn btn-primary">返回今日概览</Link>
    </div>
  )
}
