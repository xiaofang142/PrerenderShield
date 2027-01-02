import { describe, expect, it } from 'vitest'
import {
  normalizeWorldName,
  localizeCountry,
  formatNumber,
  formatSigned,
  formatBytes,
  formatRate,
  formatDurationRate,
  localizeCity,
  escapeHtml,
} from '../mapUtils'

describe('WafScreen mapUtils', () => {
  it('normalizes country names to ECharts world map names', () => {
    expect(normalizeWorldName('South Korea')).toBe('Korea')
    expect(normalizeWorldName('Korea, Republic of')).toBe('Korea')
    expect(normalizeWorldName('Czech Republic')).toBe('Czech Rep.')
    expect(normalizeWorldName('Congo, Democratic Republic of the')).toBe('Dem. Rep. Congo')
    expect(normalizeWorldName('Bulgaria')).toBe('Bulgaria')
    expect(normalizeWorldName('Any', 'KR')).toBe('Korea')
    expect(normalizeWorldName('Any', 'CZ')).toBe('Czech Rep.')
    expect(normalizeWorldName('Any', 'XX')).toBe('Any')
    expect(normalizeWorldName('')).toBe('')
  })

  it('localizes countries for display', () => {
    expect(localizeCountry('China', 'CN', 'zh')).toBe('中国')
    expect(localizeCountry('Hong Kong', 'HK', 'zh')).toBe('中国香港')
    expect(localizeCountry('Taiwan', 'TW', 'zh')).toBe('中国台湾')
    expect(localizeCountry('Bulgaria', 'BG', 'zh')).toContain('保加利')
    expect(localizeCountry('Bulgaria', 'BG', 'en')).toContain('Bulgaria')
    expect(localizeCountry('Local', 'Local', 'zh')).toBe('Local')
    expect(localizeCountry('Unknown', '', 'zh')).toBe('Unknown')
  })

  it('localizes Chinese cities for zh UI', () => {
    expect(localizeCity('Jiangsu', 'zh')).toBe('江苏')
    expect(localizeCity('Beijing', 'zh-CN')).toBe('北京')
    expect(localizeCity('Jiangsu', 'en')).toBe('Jiangsu')
    expect(localizeCity('', 'zh')).toBe('')
    expect(localizeCity('SomeCity', 'zh')).toBe('SomeCity')
  })

  it('escapes HTML for ECharts tooltips', () => {
    expect(escapeHtml('<img src=x onerror=alert(1)>')).toBe('&lt;img src=x onerror=alert(1)&gt;')
    expect(escapeHtml(`a&b"c'd`)).toBe('a&amp;b&quot;c&#39;d')
    expect(escapeHtml(12)).toBe('12')
    expect(escapeHtml(null)).toBe('')
    expect(escapeHtml(undefined)).toBe('')
  })

  it('formats numbers and deltas', () => {
    expect(formatNumber(1234567)).toBe('1,234,567')
    expect(formatNumber(0)).toBe('0')
    expect(formatNumber(undefined)).toBe('0')
    expect(formatSigned(12)).toBe('+12')
    expect(formatSigned(-3)).toBe('-3')
  })

  it('formats bytes and rates adaptively', () => {
    expect(formatBytes(0)).toEqual({ value: '0', unit: 'B' })
    expect(formatBytes(2048)).toEqual({ value: '2.0', unit: 'KB' })
    expect(formatBytes(5 * 1024 * 1024)).toEqual({ value: '5.0', unit: 'MB' })
    expect(formatRate(1536)).toEqual({ value: '1.5', unit: 'KB/s' })
    expect(formatDurationRate(0)).toBe('0')
    expect(formatDurationRate(2)).toBe('2')
    expect(formatDurationRate(2.345)).toBe('2.3')
  })
})
