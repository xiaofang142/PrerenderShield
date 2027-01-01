import { describe, it, expect, vi, beforeEach, beforeAll } from 'vitest'
import { render, screen, waitFor, fireEvent } from '@testing-library/react'
import { MemoryRouter } from 'react-router-dom'
import WafBigScreen from '../WafBigScreen'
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

const mockGetBigScreen = vi.mocked(screenApi.getBigScreen)
const mockGetRealtime = vi.mocked(screenApi.getRealtime)

const bigScreenData = {
  stats: { todayRequests: 35620, maliciousRequests: 160, totalBlocked: 291, todayBlocked: 160 },
  trend7d: [
    { date: '12-25', requests: 3000, blocked: 120 },
    { date: '12-26', requests: 3100, blocked: 140 },
    { date: '12-27', requests: 3200, blocked: 130 },
    { date: '12-28', requests: 3300, blocked: 160 },
    { date: '12-29', requests: 3400, blocked: 150 },
    { date: '12-30', requests: 3500, blocked: 145 },
    { date: '12-31', requests: 35620, blocked: 160 },
  ],
  realtime: {
    qps: {
      current: 2,
      points: [
        { timestamp: 1, time: '12:00:00', qps: 2, bytes: 100, requests: 2, blocked: 0 },
        { timestamp: 2, time: '12:00:01', qps: 0, bytes: 0, requests: 0, blocked: 0 },
      ],
    },
    bandwidth: { current: 0, points: [] },
  },
  blockTypes: [
    { key: 'sql', value: 57, percent: 35.6 },
    { key: 'xss', value: 34, percent: 21.3 },
  ],
  attackMap: {
    countries: [{ name: 'Russia', value: 15, code: 'RU' }],
    arcs: [{ from: { name: 'Russia', lng: 105, lat: 61 }, to: { name: 'Tokyo', lng: 139, lat: 35 }, value: 15 }],
    target: { name: 'Tokyo', lng: 139.7, lat: 35.6 },
  },
  realtimeDefense: [
    { rank: 1, ip: '190.108.135.31', country: 'China', countryCode: 'CN', city: 'Jiangsu', count: 9, lastTime: '2026-12-31 12:59:00' },
    { rank: 2, ip: '92.203.202.62', country: 'Bulgaria', countryCode: 'BG', city: 'Sofia', count: 3, lastTime: '2026-12-31 12:58:00' },
  ],
  latestAttack: {
    ip: '190.108.135.31', country: 'China', countryCode: 'CN', city: 'Jiangsu',
    attackType: 'sql', domain: 'demo.example.com', siteId: 's1', time: '2026-12-31 12:59:00',
    path: '/', method: 'GET', ruleId: 'rule', reason: 'SQL Injection',
  },
  generatedAt: '2026-12-31 12:59:00',
}

beforeAll(async () => {
  vi.stubGlobal('fetch', vi.fn(() => new Promise(() => {})))
  await i18n.changeLanguage('zh')
})

describe('WafBigScreen', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    localStorage.clear()
    mockGetRealtime.mockResolvedValue({
      code: 200,
      message: 'success',
      data: {
        qps: 2,
        bandwidth: 1024,
        points: [{ timestamp: 1, time: '12:00:00', qps: 2, bytes: 1024, requests: 2, blocked: 0 }],
      },
    })
  })

  it('renders KPI stats, defense list and latest attack', async () => {
    mockGetBigScreen.mockResolvedValue({ code: 200, message: 'success', data: bigScreenData })

    render(<MemoryRouter><WafBigScreen /></MemoryRouter>)

    await waitFor(() => {
      expect(screen.getAllByText('35,620').length).toBeGreaterThan(0)
    })
    expect(screen.getByTestId('waf-big-screen')).toBeInTheDocument()
    expect(screen.getByText('WAF 态势大屏')).toBeInTheDocument()
    expect(screen.getAllByText('160').length).toBeGreaterThan(0)
    expect(screen.getByText('291')).toBeInTheDocument()
    expect(screen.getAllByText('190.108.135.31').length).toBeGreaterThan(0)
    expect(screen.getAllByText('中国-江苏').length).toBeGreaterThan(0)
    expect(screen.getByText(/保加利亚/)).toBeInTheDocument()
    expect(screen.getByText('demo.example.com')).toBeInTheDocument()
    expect(screen.getAllByText('SQL注入').length).toBeGreaterThan(0)
    expect(screen.getByText('7天拦截趋势图')).toBeInTheDocument()
    expect(screen.getByText('实时WEB防护')).toBeInTheDocument()
    expect(screen.getByText('拦截类型（今日）')).toBeInTheDocument()
  })

  it('updates live QPS from realtime polling', async () => {
    mockGetBigScreen.mockResolvedValue({ code: 200, message: 'success', data: bigScreenData })
    mockGetRealtime.mockResolvedValue({
      code: 200,
      message: 'success',
      data: {
        qps: 9,
        bandwidth: 2048,
        points: [{ timestamp: 1, time: '12:00:00', qps: 9, bytes: 2048, requests: 9, blocked: 0 }],
      },
    })
    render(<MemoryRouter><WafBigScreen /></MemoryRouter>)
    await waitFor(() => {
      expect(screen.getByText('9/s')).toBeInTheDocument()
    })
  })

  it('updates refresh interval via settings popover', async () => {
    mockGetBigScreen.mockResolvedValue({ code: 200, message: 'success', data: bigScreenData })
    render(<MemoryRouter><WafBigScreen /></MemoryRouter>)
    await waitFor(() => expect(screen.getAllByText('35,620').length).toBeGreaterThan(0))

    const settingsBtn = screen.getByTitle('大屏设置')
    fireEvent.click(settingsBtn)
    await waitFor(() => expect(screen.getByText('刷新间隔')).toBeInTheDocument())
    const select = document.querySelector('.wbs-setting-select') as HTMLSelectElement
    fireEvent.change(select, { target: { value: '10000' } })
    expect(localStorage.getItem('waf_bigscreen_refresh_ms')).toBe('10000')

    const animSwitch = screen.getByRole('switch')
    fireEvent.click(animSwitch)
    expect(localStorage.getItem('waf_bigscreen_animations')).toBe('0')
  })

  it('handles empty data without crashing', async () => {
    mockGetBigScreen.mockResolvedValue({
      code: 200,
      message: 'success',
      data: {
        ...bigScreenData,
        stats: { todayRequests: 0, maliciousRequests: 0, totalBlocked: 0, todayBlocked: 0 },
        blockTypes: [],
        attackMap: { countries: [], arcs: [], target: { name: 'Beijing', lng: 116.4, lat: 39.9 } },
        realtimeDefense: [],
        latestAttack: null,
      },
    })
    render(<MemoryRouter><WafBigScreen /></MemoryRouter>)
    await waitFor(() => expect(screen.getByText('暂无拦截记录')).toBeInTheDocument())
    expect(screen.getByText('暂无数据')).toBeInTheDocument()
  })
})
