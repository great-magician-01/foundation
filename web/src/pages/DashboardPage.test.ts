import { describe, expect, it } from 'vitest'
import { buildFollowSummarySection } from './DashboardPage'
import type { RunSectionView } from '../types'

function section(partial: Partial<RunSectionView>): RunSectionView {
  return {
    section_key: partial.section_key ?? 'follow_x',
    kind: 'follow_up',
    follow_run_id: 'fr-1',
    status: 'ready',
    item_count: 0,
    source_count: 0,
    items: [],
    ...partial,
  }
}

describe('buildFollowSummarySection', () => {
  it('returns undefined when there are no follow_up sections', () => {
    expect(buildFollowSummarySection([])).toBeUndefined()
    expect(buildFollowSummarySection([section({ kind: 'ai', item_count: 5 })])).toBeUndefined()
  })

  it('marks partial and sums counts when the first task fails and the rest succeed', () => {
    const agg = buildFollowSummarySection([
      section({ follow_run_id: 'fr-1', status: 'failed', item_count: 1, source_count: 2, error_summary: '搜索超时' }),
      section({ follow_run_id: 'fr-2', status: 'ready', item_count: 4, source_count: 6, brief_markdown: '发现了模型发布新进展' }),
    ])
    expect(agg).toBeDefined()
    expect(agg?.section_key).toBe('follow_aggregate')
    expect(agg?.kind).toBe('follow_up')
    expect(agg?.follow_run_id).toBeUndefined()
    expect(agg?.status).toBe('partial')
    expect(agg?.item_count).toBe(5)
    expect(agg?.source_count).toBe(8)
    expect(agg?.items).toEqual([])
  })

  it('marks failed when all follow_up sections failed', () => {
    const agg = buildFollowSummarySection([
      section({ status: 'failed', item_count: 2, source_count: 1, error_summary: '错误 A' }),
      section({ status: 'failed', item_count: 3, source_count: 4, error_summary: '错误 B' }),
    ])
    expect(agg?.status).toBe('failed')
    expect(agg?.item_count).toBe(5)
    expect(agg?.source_count).toBe(5)
  })

  it('combines no_update brief with progress brief so neither is the sole conclusion', () => {
    const agg = buildFollowSummarySection([
      section({ status: 'ready', brief_markdown: '本次追踪没有发现新的可靠进展。' }),
      section({ status: 'ready', item_count: 2, brief_markdown: '该公司发布了新一代推理模型。' }),
    ])
    expect(agg?.status).toBe('ready')
    expect(agg?.brief_markdown).toContain('本次追踪没有发现新的可靠进展。')
    expect(agg?.brief_markdown).toContain('该公司发布了新一代推理模型。')
  })

  it('treats non-empty error_summary or partial status as partial and falls back to count summary', () => {
    const withError = buildFollowSummarySection([
      section({ status: 'ready', item_count: 3, source_count: 2, error_summary: '部分来源抓取失败' }),
      section({ status: 'completed', item_count: 1 }),
    ])
    expect(withError?.status).toBe('partial')
    expect(withError?.brief_markdown).toContain('4')

    const withPartial = buildFollowSummarySection([
      section({ status: 'partial', item_count: 1 }),
      section({ status: 'ready', item_count: 1 }),
    ])
    expect(withPartial?.status).toBe('partial')
  })
})
