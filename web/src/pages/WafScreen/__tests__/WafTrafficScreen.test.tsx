import { describe, it, expect, vi, beforeEach, beforeAll } from 'vitest'
import { render, screen, waitFor, fireEvent } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import WafTrafficScreen from '../WafTrafficScreen'
import { screenApi } from '../../../services/api'
import i18n from '../../../i18n'

vi.mock('../../../services/api', () => ({
  screenApi: {
    getOverview: vi.fn(),
    getBigScreen: vi.fn(),
    getRealtime: vi.fn(),
  },
}))

vi.mock('../../../components/charts/BaseChart', () => ({
  default: () => <div data-testid="mock-chart" />,
}))

const mockGetOverview = vi.mocked(screenApi.getOverview)

const overviewData = {
  range: { key: 'today', start: '2026-12-31 00:00:00', end: '2026-12-31 12:00:00' },
  summary: {
    requests: { total: 12345, prevTotal: 10000, prevFullTotal: 20000, deltaPercent: 23.45 },
    malicious: { total: 34, prevTotal: 30, prevFullTotal: 50, deltaPercent: 13.33 },
  },
  trafficSeries: [
    { time: '10:00', timestamp: 1, total: 100, filtered: 90, blocked: 10, bytes: 2048, ips: 5 },
    { time: '11:00', timestamp: 2, total: 200, filtered: 190, blocked: 10, bytes: 4096, ips: 8 },
  ],
  realtime: {
    qps: { current: 3, points: [{ timestamp: 1, time: '12:00:00', qps: 3, bytes: 100, requests: 3, blocked: 0 }] },
    bandwidth: { current: 2048, points: [{ timestamp: 1, time: '12:00:00', qps: 3, bytes: 2048, requests: 3, blocked: 0 }] },
  },
  access: { pv: 12345, uv: 120, ip: 110, pvDiff: 12.5, uvDiff: -3.2, ipDiff: 0 },
  map: {
    worldRequests: [{ name: 'China', value: 100, code: 'CN' }],
    worldAttacks: [{ name: 'Russia', value: 5, code: 'RU' }],
    chinaRequests: [{ name: '江苏', value: 40 }],
    chinaAttacks: [{ name: '北京', value: 3 }],
  },
  generatedAt: '2026-12-31 12:00:00',
}

beforeAll(async () => {
  vi.stubGlobal('fetch', vi.fn(() => new Promise(() => {})))
  await i18n.changeLanguage('zh')
})

describe('WafTrafficScreen', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    localStorage.clear()
  })

  it('renders overview stats, charts and map controls', async () => {
    mockGetOverview.mockResolvedValue({ code: 200, message: 'success', data: overviewData })

    render(<MemoryRouter><WafTrafficScreen /></MemoryRouter>)

    await waitFor(() => {
      expect(screen.getAllByText('12,345').length).toBeGreaterThan(0)
    })
    expect(screen.getByTestId('waf-traffic-screen')).toBeInTheDocument()
    expect(screen.getByText('流量过滤请求图')).toBeInTheDocument()
    expect(screen.getByText('访问/拦截地图')).toBeInTheDocument()
    expect(screen.getByText('34')).toBeInTheDocument()
    expect(screen.getByText(/实时QPS/)).toBeInTheDocument()
    // 百分比 & 同比数据
    expect(screen.getByText(/23\.45%/)).toBeInTheDocument()
    expect(screen.getByText(/昨日此时: 10,000/)).toBeInTheDocument()
    expect(screen.getByText(/昨日总数: 50/)).toBeInTheDocument()
  })

  it('switches range, toggles map modes and opens AI summary', async () => {
    mockGetOverview.mockResolvedValue({ code: 200, message: 'success', data: overviewData })

    render(<MemoryRouter><WafTrafficScreen /></MemoryRouter>)
    await waitFor(() => expect(screen.getAllByText('12,345').length).toBeGreaterThan(0))

    // 昨天
    fireEvent.click(screen.getByRole('button', { name: '昨天' }))
    await waitFor(() => {
      expect(mockGetOverview).toHaveBeenCalledWith({ range: 'yesterday' })
    })

    // 3D / 中国 / 拦截数
    const sw = screen.getByRole('switch')
    fireEvent.click(sw)
    expect(sw.getAttribute('aria-checked')).toBe('true')
    fireEvent.click(screen.getByRole('button', { name: /^中国$/ }))
    fireEvent.click(screen.getByRole('button', { name: /^拦截数$/ }))
    expect(screen.getByRole('button', { name: /^中国$/ }).className).toContain('active')
    expect(screen.getByRole('button', { name: /^拦截数$/ }).className).toContain('active')

    // AI 总结
    fireEvent.click(screen.getByRole('button', { name: /AI总结/ }))
    await waitFor(() => {
      expect(screen.getByText('AI 流量总结')).toBeInTheDocument()
    })
    expect(screen.getByText(/共处理请求 12,345 次/)).toBeInTheDocument()
    expect(screen.getByText(/俄罗斯|Russia/)).toBeInTheDocument()
  })

  it('updates live QPS and bandwidth from 1s realtime polling', async () => {
    mockGetOverview.mockResolvedValue({ code: 200, message: 'success', data: overviewData })
    vi.mocked(screenApi.getRealtime).mockResolvedValue({
      code: 200,
      message: 'success',
      data: {
        qps: 5,
        bandwidth: 2048,
        points: [{ timestamp: 1, time: '12:00:00', qps: 5, bytes: 2048, requests: 5, blocked: 0 }],
      },
    } as never)
    render(<MemoryRouter><WafTrafficScreen /></MemoryRouter>)
    await waitFor(() => {
      expect(screen.getByText('5/s')).toBeInTheDocument()
    })
    expect(screen.getByText(/2\.0 KB\/s/)).toBeInTheDocument()
  })

  it('ignores stale response when range switches (race guard)', async () => {
    let resolveFirst: (v: unknown) => void = () => {}
    const firstPromise = new Promise((resolve) => { resolveFirst = resolve })
    const yesterdayData = {
      ...overviewData,
      summary: {
        requests: { total: 999, prevTotal: 0, prevFullTotal: 0, deltaPercent: 0 },
        malicious: { total: 9, prevTotal: 0, prevFullTotal: 0, deltaPercent: 0 },
      },
      access: { ...overviewData.access, pv: 999 },
    }
    mockGetOverview.mockImplementationOnce(() => firstPromise as never)
    mockGetOverview.mockResolvedValueOnce({ code: 200, message: 'success', data: yesterdayData })

    render(<MemoryRouter><WafTrafficScreen /></MemoryRouter>)
    fireEvent.click(screen.getByRole('button', { name: '昨天' }))
    await waitFor(() => {
      expect(screen.getAllByText('999').length).toBeGreaterThan(0)
    })

    // 首次（今天）的慢响应此时才返回，必须被丢弃，不能覆盖昨天的数据
    resolveFirst({ code: 200, message: 'success', data: overviewData })
    await new Promise((r) => setTimeout(r, 80))
    expect(screen.getAllByText('999').length).toBeGreaterThan(0)
    expect(screen.queryByText('12,345')).not.toBeInTheDocument()
  })

  it('opens custom time modal and applies custom range', async () => {
    mockGetOverview.mockResolvedValue({ code: 200, message: 'success', data: overviewData })
    render(<MemoryRouter><WafTrafficScreen /></MemoryRouter>)
    await waitFor(() => expect(screen.getAllByText('12,345').length).toBeGreaterThan(0))

    fireEvent.click(screen.getByRole('button', { name: /自定义时间/ }))
    await waitFor(() => expect(screen.getAllByText('自定义时间').length).toBeGreaterThan(1))
    // 点击确认按钮（弹窗 footer 主按钮）
    const okBtn = document.querySelector('.ant-modal-footer .ant-btn-primary') as HTMLElement
    fireEvent.click(okBtn)
    await waitFor(() => {
      const calls = mockGetOverview.mock.calls
      const last = calls[calls.length - 1][0]
      expect(last.range).toBe('custom')
      expect(last.start).toMatch(/^\d{4}-\d{2}-\d{2}$/)
    })
  })
})
