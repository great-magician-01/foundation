import { describe, expect, it } from 'vitest'
import { ackStatusLabel, cronDescription, formatClock, formatDateShort, formatDateTime, formatDuration, formatDurationParts, formatTime, nextRunLabel, runStatusMeta, syncStatusMeta } from './format'

describe('format helpers', () => {
  it('formats dates and durations', () => {
    expect(formatDateShort('2026-12-26')).toBe('12月26日')
    expect(formatDuration(0)).toBe('0s')
    expect(formatDuration(382)).toBe('6m 22s')
    expect(formatDurationParts(90)).toEqual({ value: '1', unit: 'min 30s' })
  })

  it('describes standard daily cron and falls back for custom plans', () => {
    expect(cronDescription('0 7 * * *')).toBe('每天 07:00')
    expect(cronDescription('30 8 * * *')).toBe('每天 08:30')
    expect(cronDescription('*/15 * * * *')).toContain('自定义计划')
  })

  it('maps status labels consistently', () => {
    expect(runStatusMeta.succeeded.label).toBe('已发布')
    expect(syncStatusMeta('failed').tone).toBe('danger')
    expect(ackStatusLabel('local')).toContain('云端未配置')
  })

  it('formats date-time helpers in the requested timeZone', () => {
    const iso = '2026-12-26T16:30:00Z'
    expect(formatDateTime(iso, 'Asia/Shanghai')).toMatch(/00:30/)
    expect(formatDateTime(iso, 'UTC')).toMatch(/16:30/)
    expect(formatTime(iso, 'Asia/Shanghai')).toMatch(/00:30/)
    expect(formatTime(iso, 'UTC')).toMatch(/16:30/)
    expect(formatClock(iso, 'Asia/Shanghai')).toMatch(/00:30/)
    expect(formatClock(iso, 'UTC')).toMatch(/16:30/)
  })

  it('formats nextRunLabel cross-day dates in the requested timeZone', () => {
    const iso = '2026-12-26T16:30:00Z'
    expect(nextRunLabel(iso, 'Asia/Shanghai')).toMatch(/12月27日/)
    expect(nextRunLabel(iso, 'Asia/Shanghai')).toMatch(/00:30/)
    expect(nextRunLabel(iso, 'UTC')).toMatch(/12月26日/)
    expect(nextRunLabel(iso, 'UTC')).toMatch(/16:30/)
    expect(nextRunLabel(iso)).not.toBe('—')
  })
})
