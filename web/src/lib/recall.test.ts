import { describe, expect, it } from 'vitest'
import { buildRecallFunnelModel } from './recall'
import type { RunDetailResponse } from '../types'

function detail(partial: Partial<RunDetailResponse>): RunDetailResponse {
  return {
    run: { id: 'r1', edition_date: '2026-12-28', trigger: 'manual', status: 'succeeded', current_stage: '', generation_id: 'g1', created_at: '', updated_at: '' },
    stages: [],
    logs: [],
    sections: [],
    sync: [],
    ...partial,
  }
}

describe('buildRecallFunnelModel', () => {
  it('merges search, fetch and generate summaries per category', () => {
    const m = buildRecallFunnelModel(detail({
      stages: [
        { run_id: 'r1', stage: 'search', status: 'completed', summary: { raw_results: 120, candidates: 60, by_category: { ai: { label: '人工智能', planner_mode: 'agent', raw_results: 100, candidates: 55 } } } },
        { run_id: 'r1', stage: 'fetch', status: 'completed', summary: { by_category: { ai: { candidates: 55, fetched_total: 28, summary_only_total: 2 } } } },
        { run_id: 'r1', stage: 'generate', status: 'completed', summary: { by_category: { ai: { events_found: 19, published_items: 12, overflow_events: 7, section_status: 'ready', discovered: [{ title: '事件A', importance: 5 }, '事件B'] } } } },
      ],
    }))
    expect(m.hasData).toBe(true)
    expect(m.totals.rawResults).toBe(120)
    expect(m.totals.candidates).toBe(60)
    expect(m.totals.eventsFound).toBe(19)
    expect(m.totals.publishedItems).toBe(12)
    expect(m.categories).toHaveLength(1)
    const row = m.categories[0]
    expect(row.fetchedTotal).toBe(28)
    expect(row.summaryOnlyTotal).toBe(2)
    expect(row.overflowEvents).toBe(7)
    expect(row.discovered).toEqual([{ title: '事件A', importance: 5 }, { title: '事件B' }])
  })

  it('falls back to sections when generate failed and summary is empty', () => {
    const m = buildRecallFunnelModel(detail({
      stages: [{ run_id: 'r1', stage: 'search', status: 'completed', summary: { raw_results: 20, candidates: 10, by_category: { acg: { planner_mode: 'fallback', candidates: 10 } } } }],
      sections: [{ section_key: 'acg', kind: 'acg', status: 'failed', item_count: 0, source_count: 0, items: [] }, { section_key: 'follow:fr1', kind: 'follow_up', follow_run_id: 'fr1', status: 'ready', item_count: 3, source_count: 3, items: [] }],
    }))
    expect(m.hasData).toBe(true)
    expect(m.totals.publishedItems).toBe(0)
    expect(m.totals.candidates).toBe(10)
    expect(m.categories[0].key).toBe('acg')
    expect(m.categories[0].sectionStatus).toBe('failed')
    expect(m.categories[0].plannerMode).toBe('fallback')
  })

  it('returns hasData=false for legacy summaries without funnel fields', () => {
    const m = buildRecallFunnelModel(detail({
      stages: [{ run_id: 'r1', stage: 'search', status: 'completed', summary: { completed: 5, candidates: 10 } }],
    }))
    expect(m.hasData).toBe(false)
  })
})
