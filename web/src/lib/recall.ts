import type { RunDetailResponse } from '../types'

export interface DiscoveredEventView {
  title: string
  importance?: number
}

export interface RecallCategoryRow {
  key: string
  label: string
  plannerMode: string
  rawResults?: number
  candidates: number
  outOfWindow?: number
  excludedDomain?: number
  fetchedTotal: number
  summaryOnlyTotal: number
  eventsFound?: number
  overflowEvents?: number
  publishedItems: number
  sectionStatus?: string
  discovered: DiscoveredEventView[]
}

export interface RecallFunnelModel {
  hasData: boolean
  totals: {
    rawResults: number
    candidates: number
    fetchedTotal: number
    summaryOnlyTotal: number
    eventsFound?: number
    publishedItems: number
  }
  categories: RecallCategoryRow[]
}

function asRecord(v: unknown): Record<string, unknown> | undefined {
  return v !== null && typeof v === 'object' && !Array.isArray(v) ? (v as Record<string, unknown>) : undefined
}

function asNum(v: unknown): number | undefined {
  return typeof v === 'number' && Number.isFinite(v) ? v : undefined
}

function parseDiscovered(v: unknown): DiscoveredEventView[] {
  if (!Array.isArray(v)) return []
  const out: DiscoveredEventView[] = []
  for (const item of v) {
    if (typeof item === 'string' && item.trim()) {
      out.push({ title: item })
      continue
    }
    const r = asRecord(item)
    if (r && typeof r.title === 'string' && r.title.trim()) {
      out.push({ title: r.title, importance: asNum(r.importance) })
    }
  }
  return out
}

export function buildRecallFunnelModel(detail: RunDetailResponse): RecallFunnelModel {
  const stageMap = new Map(detail.stages.map((s) => [s.stage, s]))
  const searchSum = stageMap.get('search')?.summary
  const fetchSum = stageMap.get('fetch')?.summary
  const genSum = stageMap.get('generate')?.summary
  const searchByCat = asRecord(searchSum?.by_category)
  const fetchByCat = asRecord(fetchSum?.by_category)
  const genByCat = asRecord(genSum?.by_category)

  const keys = new Set<string>()
  for (const m of [searchByCat, fetchByCat, genByCat]) {
    if (m) Object.keys(m).forEach((k) => keys.add(k))
  }
  for (const s of detail.sections) {
    if (!s.follow_run_id && s.kind !== 'follow_up') keys.add(s.kind)
  }

  const orderOf = (k: string) => (k === 'ai' ? 0 : k === 'acg' ? 1 : k === 'follow_up' ? 3 : 2)
  const orderedKeys = Array.from(keys).sort((a, b) => orderOf(a) - orderOf(b) || a.localeCompare(b))

  const hasFunnelSummary = Object.keys(searchByCat ?? {}).length > 0 || Object.keys(fetchByCat ?? {}).length > 0 || Object.keys(genByCat ?? {}).length > 0 || asNum(searchSum?.raw_results) !== undefined

  const categories: RecallCategoryRow[] = orderedKeys.map((key) => {
    const sr = asRecord(searchByCat?.[key]) ?? {}
    const fr = asRecord(fetchByCat?.[key]) ?? {}
    const gr = asRecord(genByCat?.[key]) ?? {}
    const sec = detail.sections.find((s) => (key === 'follow_up' ? (s.follow_run_id || s.kind === 'follow_up') : s.section_key === key || s.kind === key))
    const label = (typeof sr.label === 'string' && sr.label) || (typeof gr.label === 'string' && gr.label) || (key === 'ai' ? 'AI 新闻' : key === 'acg' ? 'ACG 动态' : key === 'follow_up' ? '关注追踪' : key)
    return {
      key,
      label,
      plannerMode: (typeof sr.planner_mode === 'string' && sr.planner_mode) || 'static',
      rawResults: asNum(sr.raw_results),
      candidates: asNum(sr.candidates) ?? asNum(fr.candidates) ?? 0,
      outOfWindow: asNum(sr.out_of_window_skipped),
      excludedDomain: asNum(sr.excluded_domain_skipped),
      fetchedTotal: asNum(fr.fetched_total) ?? 0,
      summaryOnlyTotal: asNum(fr.summary_only_total) ?? 0,
      eventsFound: asNum(gr.events_found),
      overflowEvents: asNum(gr.overflow_events),
      publishedItems: asNum(gr.published_items) ?? sec?.item_count ?? 0,
      sectionStatus: (typeof gr.section_status === 'string' && gr.section_status) || sec?.status,
      discovered: parseDiscovered(gr.discovered),
    }
  })

  const sumOpt = (vals: Array<number | undefined>): number | undefined => {
    const present = vals.filter((v): v is number => v !== undefined)
    return present.length > 0 ? present.reduce((a, b) => a + b, 0) : undefined
  }

  const totalsRaw = asNum(searchSum?.raw_results)
  const totalsCand = asNum(searchSum?.candidates)
  const totalsPublished = detail.sections.length > 0
    ? detail.sections.reduce((acc, s) => acc + ((s.follow_run_id || s.kind === 'follow_up' || s.section_key === 'follow_up') ? 0 : s.item_count), 0)
    : categories.reduce((a, c) => a + c.publishedItems, 0)

  return {
    hasData: hasFunnelSummary,
    totals: {
      rawResults: totalsRaw ?? categories.reduce((a, c) => a + (c.rawResults ?? 0), 0),
      candidates: totalsCand ?? categories.reduce((a, c) => a + c.candidates, 0),
      fetchedTotal: categories.reduce((a, c) => a + c.fetchedTotal, 0),
      summaryOnlyTotal: categories.reduce((a, c) => a + c.summaryOnlyTotal, 0),
      eventsFound: sumOpt(categories.map((c) => c.eventsFound)),
      publishedItems: totalsPublished,
    },
    categories,
  }
}
