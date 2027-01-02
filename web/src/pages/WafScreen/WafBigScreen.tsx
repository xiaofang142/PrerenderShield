import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { Popover, Spin } from 'antd'
import {
  FullscreenOutlined,
  FullscreenExitOutlined,
  SettingOutlined,
  ArrowLeftOutlined,
} from '@ant-design/icons'
import { useNavigate } from 'react-router-dom'
import { useTranslation } from 'react-i18next'
import dayjs from 'dayjs'
import BaseChart from '../../components/charts/BaseChart'
import type { EChartsOption } from 'echarts'
import { screenApi } from '../../services/api'
import { usePolling } from '../../lib/prerender-utils'
import { useMapsReady, normalizeWorldName, localizeCountry, localizeCity, formatNumber, formatDurationRate, escapeHtml } from './mapUtils'
import type { BigScreenData, RealtimePoint } from './types'
import './wafScreen.css'

const REFRESH_STORAGE_KEY = 'waf_bigscreen_refresh_ms'
const ANIM_STORAGE_KEY = 'waf_bigscreen_animations'

const PIE_COLORS = ['#3dff9a', '#2fd1ff', '#ffc53d', '#ff6b6b', '#b785ff', '#ff9f43', '#6ee7b7', '#f472b6']

const WafBigScreen: React.FC = () => {
  const { t, i18n } = useTranslation()
  const navigate = useNavigate()
  const { ready: mapsReady } = useMapsReady()

  const [data, setData] = useState<BigScreenData | null>(null)
  const [loading, setLoading] = useState(true)
  const [clock, setClock] = useState(() => dayjs().format('YYYY-MM-DD HH:mm:ss'))
  const [isFullscreen, setIsFullscreen] = useState(false)
  const [settingsOpen, setSettingsOpen] = useState(false)
  const [refreshMs, setRefreshMs] = useState<number>(() => {
    const saved = Number(localStorage.getItem(REFRESH_STORAGE_KEY))
    return saved && saved >= 1000 ? saved : 5000
  })
  const [animations, setAnimations] = useState<boolean>(() => localStorage.getItem(ANIM_STORAGE_KEY) !== '0')
  const [live, setLive] = useState<{ qps: number; points: RealtimePoint[] }>({ qps: 0, points: [] })
  const liveRef = useRef(live)
  liveRef.current = live
  // 请求序号：防止慢响应乱序覆盖最新大屏/实时数据
  const bigSeqRef = useRef(0)
  const realtimeSeqRef = useRef(0)

  const fetchBigScreen = useCallback(async () => {
    const seq = ++bigSeqRef.current
    try {
      const res = await screenApi.getBigScreen()
      if (seq !== bigSeqRef.current) return
      if (res.code === 200) {
        const d = res.data as BigScreenData
        setData(d)
        if (!liveRef.current.points.length) {
          setLive({ qps: d.realtime?.qps?.current || 0, points: d.realtime?.qps?.points || [] })
        }
      }
    } catch (error) {
      if (seq !== bigSeqRef.current) return
      console.error('Failed to fetch WAF big screen data:', error)
    } finally {
      if (seq === bigSeqRef.current) setLoading(false)
    }
  }, [])

  const fetchRealtime = useCallback(async () => {
    const seq = ++realtimeSeqRef.current
    try {
      const res = await screenApi.getRealtime()
      if (seq !== realtimeSeqRef.current) return
      if (res.code === 200 && res.data) {
        setLive({ qps: Number(res.data.qps || 0), points: (res.data.points || []) as RealtimePoint[] })
      }
    } catch {
      // 实时接口失败时保留上一帧
    }
  }, [])

  usePolling(() => fetchBigScreen(), { interval: refreshMs, immediate: true })
  usePolling(() => fetchRealtime(), { interval: 1000, immediate: true })

  // 时钟
  useEffect(() => {
    const timer = setInterval(() => setClock(dayjs().format('YYYY-MM-DD HH:mm:ss')), 1000)
    return () => clearInterval(timer)
  }, [])

  // 全屏状态
  useEffect(() => {
    const onChange = () => setIsFullscreen(Boolean(document.fullscreenElement))
    document.addEventListener('fullscreenchange', onChange)
    return () => document.removeEventListener('fullscreenchange', onChange)
  }, [])

  const toggleFullscreen = () => {
    if (!document.fullscreenElement) {
      document.documentElement.requestFullscreen?.().catch(() => undefined)
    } else {
      document.exitFullscreen?.().catch(() => undefined)
    }
  }

  const updateRefreshMs = (v: number) => {
    setRefreshMs(v)
    localStorage.setItem(REFRESH_STORAGE_KEY, String(v))
  }
  const updateAnimations = (v: boolean) => {
    setAnimations(v)
    localStorage.setItem(ANIM_STORAGE_KEY, v ? '1' : '0')
  }

  const stats = data?.stats
  const trend7d = data?.trend7d || []
  const blockTypes = data?.blockTypes || []
  const defense = data?.realtimeDefense || []
  const latest = data?.latestAttack
  const attackMap = data?.attackMap

  const lang = i18n.language?.startsWith('en') ? 'en' : i18n.language?.startsWith('ja') ? 'ja' : i18n.language?.startsWith('ko') ? 'ko' : 'zh'

  const formatLoc = (country?: string, code?: string, city?: string) => {
    if (!country || country === 'Unknown') return t('wafScreen.unknown')
    if (country === 'Local' || code === 'Local') return t('wafScreen.local')
    const c = localizeCountry(country, code, lang)
    const cityName = city ? localizeCity(city, lang) : ''
    if (code === 'CN' && cityName) return `${c}-${cityName}`
    return cityName ? `${c} ${cityName}` : c
  }

  // ─── 7 天拦截趋势 ───
  const trendOption: EChartsOption = useMemo(() => ({
    animation: animations,
    grid: { left: 38, right: 14, top: 18, bottom: 24 },
    tooltip: {
      trigger: 'axis',
      backgroundColor: 'rgba(4,24,15,0.92)',
      borderColor: 'rgba(61,255,154,0.35)',
      textStyle: { color: '#d5ffee', fontSize: 12 },
      formatter: (params: any) => {
        const p = Array.isArray(params) ? params[0] : params
        const d = trend7d[p.dataIndex]
        if (!d) return ''
        return `${escapeHtml(d.date)}<br/>${t('wafScreen.blocked')}：<b style="color:#45ff9f">${formatNumber(d.blocked)}</b><br/>${t('wafScreen.requests')}：${formatNumber(d.requests)}`
      },
    },
    xAxis: {
      type: 'category',
      boundaryGap: false,
      data: trend7d.map((d) => d.date),
      axisLine: { lineStyle: { color: 'rgba(90,255,175,0.28)' } },
      axisTick: { show: false },
      axisLabel: { color: '#9fe6c6', fontSize: 11 },
    },
    yAxis: {
      type: 'value',
      minInterval: 1,
      axisLabel: { color: '#7fbfa3', fontSize: 10 },
      splitLine: { lineStyle: { color: 'rgba(60,200,130,0.12)', type: 'dashed' } },
    },
    series: [
      {
        type: 'line',
        smooth: true,
        symbol: 'circle',
        symbolSize: 7,
        data: trend7d.map((d) => d.blocked),
        itemStyle: { color: '#eafff4', borderColor: '#3dff9a', borderWidth: 2, shadowBlur: 10, shadowColor: '#3dff9a' },
        lineStyle: { color: '#3dff9a', width: 2, shadowBlur: 12, shadowColor: 'rgba(61,255,154,0.65)' },
        areaStyle: {
          color: {
            type: 'linear', x: 0, y: 0, x2: 0, y2: 1,
            colorStops: [
              { offset: 0, color: 'rgba(61,255,154,0.22)' },
              { offset: 1, color: 'rgba(61,255,154,0.01)' },
            ],
          },
        },
      },
    ],
  }), [trend7d, animations, t])

  // ─── 实时 QPS ───
  const qpsPoints = useMemo(() => live.points.slice(-20), [live.points])
  const qpsOption: EChartsOption = useMemo(() => {
    const vals = qpsPoints.map((p) => Number(p.qps || 0))
    const maxVal = Math.max(1, ...vals)
    return {
      animation: animations,
      grid: { left: 32, right: 12, top: 12, bottom: 22 },
      tooltip: {
        trigger: 'axis',
        backgroundColor: 'rgba(4,24,15,0.92)',
        borderColor: 'rgba(61,255,154,0.35)',
        textStyle: { color: '#d5ffee', fontSize: 12 },
        confine: true,
        formatter: (params: any) => {
          const p = Array.isArray(params) ? params[0] : params
          return `${escapeHtml(p.axisValue)}<br/>QPS：<b style="color:#45ff9f">${escapeHtml(p.value)}</b>`
        },
      },
      xAxis: {
        type: 'category',
        boundaryGap: false,
        data: qpsPoints.map((p) => p.time),
        axisLine: { lineStyle: { color: 'rgba(90,255,175,0.28)' } },
        axisTick: { show: false },
        axisLabel: { color: '#7fbfa3', fontSize: 10, interval: Math.max(0, Math.floor(qpsPoints.length / 2) - 1) },
      },
      yAxis: {
        type: 'value',
        min: 0,
        max: maxVal,
        splitNumber: 2,
        axisLabel: { color: '#7fbfa3', fontSize: 10 },
        splitLine: { lineStyle: { color: 'rgba(60,200,130,0.1)', type: 'dashed' } },
      },
      series: [
        {
          type: 'line',
          smooth: true,
          symbol: 'none',
          data: vals,
          lineStyle: { color: '#3dff9a', width: 1.8, shadowBlur: 8, shadowColor: 'rgba(61,255,154,0.5)' },
          areaStyle: {
            color: {
              type: 'linear', x: 0, y: 0, x2: 0, y2: 1,
              colorStops: [
                { offset: 0, color: 'rgba(61,255,154,0.22)' },
                { offset: 1, color: 'rgba(61,255,154,0.01)' },
              ],
            },
          },
        },
      ],
    }
  }, [qpsPoints, animations])

  // ─── 拦截类型（今日） ───
  const blockTypeData = useMemo(() => blockTypes.map((b, i) => ({
    name: t(`wafScreen.attackTypes.${b.key}`, { defaultValue: b.key }),
    value: b.value,
    key: b.key,
    percent: b.percent,
    itemStyle: { color: PIE_COLORS[i % PIE_COLORS.length] },
  })), [blockTypes, t])

  const typesOption: EChartsOption = useMemo(() => ({
    animation: animations,
    tooltip: {
      trigger: 'item',
      backgroundColor: 'rgba(4,24,15,0.92)',
      borderColor: 'rgba(61,255,154,0.35)',
      textStyle: { color: '#d5ffee', fontSize: 12 },
      formatter: (p: any) => `${p.marker}${p.name}：<b>${formatNumber(p.value)}</b> (${p.percent}%)`,
    },
    series: [
      {
        type: 'pie',
        radius: ['54%', '76%'],
        center: ['34%', '52%'],
        avoidLabelOverlap: true,
        label: { show: false },
        labelLine: { show: false },
        itemStyle: { borderColor: 'rgba(3,16,11,0.9)', borderWidth: 2 },
        data: blockTypeData,
      },
    ],
  }), [blockTypeData, animations])

  // ─── 攻击地图 ───
  const mapOption: EChartsOption = useMemo(() => {
    const countries = attackMap?.countries || []
    const arcs = attackMap?.arcs || []
    const target = attackMap?.target
    const regions = countries.map((c) => ({
      name: normalizeWorldName(c.name, c.code),
      itemStyle: { areaColor: 'rgba(28,140,82,0.48)', borderColor: 'rgba(100,255,180,0.72)', borderWidth: 0.8 },
    }))
    const linesData = arcs.map((a) => ({
      fromName: a.from.name,
      toName: a.to.name,
      coords: [[a.from.lng, a.from.lat], [a.to.lng, a.to.lat]],
      value: a.value,
    }))
    const scatterData = arcs.map((a) => ({
      name: a.from.name,
      value: [a.from.lng, a.from.lat, a.value],
    }))
    const targetData: any[] = []
    if (target && (arcs.length > 0 || countries.length > 0)) {
      targetData.push({ name: target.name || 'Target', value: [target.lng, target.lat] })
    }
    return {
      animation: animations,
      tooltip: {
        trigger: 'item',
        backgroundColor: 'rgba(4,24,15,0.92)',
        borderColor: 'rgba(255,140,80,0.45)',
        textStyle: { color: '#ffe7d5', fontSize: 12 },
        formatter: (p: any) => {
          if (p.seriesType === 'effectScatter' && p.seriesName === 'attackSource') {
            return `${t('wafScreen.attackSource')}：<b>${escapeHtml(p.name)}</b><br/>${t('wafScreen.blocked')}：<b style="color:#ffb36b">${formatNumber(p.value?.[2] || 0)}</b>`
          }
          if (p.seriesType === 'effectScatter') return escapeHtml(p.name)
          return ''
        },
      },
      geo: {
        map: 'world',
        roam: false,
        zoom: 1.22,
        center: [30, 22],
        silent: false,
        itemStyle: {
          areaColor: 'rgba(7,28,19,0.62)',
          borderColor: 'rgba(70,220,145,0.42)',
          borderWidth: 0.55,
        },
        emphasis: {
          disabled: true,
        },
        select: { disabled: true },
        regions,
      },
      series: [
        {
          name: 'attackLines',
          type: 'lines',
          coordinateSystem: 'geo',
          zlevel: 2,
          silent: true,
          effect: {
            show: animations,
            period: 4.2,
            trailLength: 0.32,
            symbol: 'circle',
            symbolSize: 4,
            color: '#ffd08a',
          },
          lineStyle: {
            color: '#ff8a4c',
            width: 1.15,
            opacity: 0.5,
            curveness: 0.26,
          },
          data: linesData,
        },
        {
          name: 'attackSource',
          type: 'effectScatter',
          coordinateSystem: 'geo',
          zlevel: 3,
          symbolSize: (val: any) => Math.min(16, 6 + Math.sqrt(Number(val?.[2] || 1)) * 2),
          showEffectOn: 'render',
          rippleEffect: {
            brushType: 'stroke',
            scale: animations ? 3.2 : 0,
            period: 3,
            number: 2,
          },
          itemStyle: {
            color: '#ff6b3d',
            shadowBlur: 14,
            shadowColor: 'rgba(255,106,61,0.9)',
          },
          data: scatterData,
        },
        {
          name: 'attackTarget',
          type: 'effectScatter',
          coordinateSystem: 'geo',
          zlevel: 3,
          symbolSize: 10,
          rippleEffect: { brushType: 'stroke', scale: animations ? 4 : 0, period: 3.5, number: 2 },
          itemStyle: { color: '#ffd166', shadowBlur: 18, shadowColor: 'rgba(255,209,102,0.9)' },
          data: targetData,
        },
      ],
    }
  }, [attackMap, animations, t])

  const settingsContent = (
    <div className="wbs-settings-pop">
      <div className="wbs-settings-row">
        <span>{t('wafScreen.refreshInterval')}</span>
        <select
          className="wbs-setting-select"
          value={refreshMs}
          onChange={(e) => updateRefreshMs(Number(e.target.value))}
        >
          <option value={3000}>3s</option>
          <option value={5000}>5s</option>
          <option value={10000}>10s</option>
          <option value={30000}>30s</option>
        </select>
      </div>
      <div className="wbs-settings-row">
        <span>{t('wafScreen.mapAnimation')}</span>
        <button
          type="button"
          role="switch"
          aria-checked={animations}
          onClick={() => updateAnimations(!animations)}
          style={{
            width: 38, height: 20, borderRadius: 10, border: 'none', cursor: 'pointer', position: 'relative',
            background: animations ? '#00b359' : '#274436', padding: 0,
          }}
        >
          <span style={{
            position: 'absolute', top: 2, left: animations ? 20 : 2, width: 16, height: 16,
            borderRadius: '50%', background: '#fff', transition: 'left .2s',
          }} />
        </button>
      </div>
      <div style={{ marginTop: 6, fontSize: 11, color: 'rgba(160,220,195,0.55)' }}>
        {t('wafScreen.generatedAt')}: {data?.generatedAt || '--'}
      </div>
    </div>
  )

  return (
    <div className="wbs-root" data-testid="waf-big-screen">
      <div className="wbs-bg" />
      <div className="wbs-layout">
        <header className="wbs-header">
          <div className="wbs-clock">
            <span className="wbs-live-dot" />
            LIVE · {clock}
          </div>
          <div className="wbs-header-line left" />
          <div className="wbs-title">{t('wafScreen.bigScreenTitle')}</div>
          <div className="wbs-header-line right" />
          <div className="wbs-header-actions">
            <button
              type="button"
              className="wbs-icon-btn"
              title={t('wafScreen.backToConsole')}
              onClick={() => navigate('/waf/screen/traffic')}
            >
              <ArrowLeftOutlined />
            </button>
            <button
              type="button"
              className="wbs-icon-btn"
              title={isFullscreen ? t('wafScreen.exitFullscreen') : t('wafScreen.fullscreen')}
              onClick={toggleFullscreen}
            >
              {isFullscreen ? <FullscreenExitOutlined /> : <FullscreenOutlined />}
            </button>
            <Popover
              content={settingsContent}
              trigger="click"
              open={settingsOpen}
              onOpenChange={setSettingsOpen}
              placement="bottomRight"
              overlayInnerStyle={{
                background: '#06180f',
                border: '1px solid rgba(61,255,154,0.32)',
                boxShadow: '0 8px 24px rgba(0,0,0,0.5)',
              }}
            >
              <button type="button" className="wbs-icon-btn" title={t('wafScreen.settings')}>
                <SettingOutlined />
              </button>
            </Popover>
          </div>
        </header>

        <div className="wbs-kpis">
          <div className="wbs-kpi">
            <div className="wbs-kpi-label">{t('wafScreen.todayRequests')}</div>
            <div className="wbs-kpi-value">{formatNumber(stats?.todayRequests || 0)}</div>
          </div>
          <div className="wbs-kpi">
            <div className="wbs-kpi-label">{t('wafScreen.maliciousRequests')}</div>
            <div className="wbs-kpi-value">{formatNumber(stats?.maliciousRequests || 0)}</div>
          </div>
          <div className="wbs-kpi">
            <div className="wbs-kpi-label">{t('wafScreen.totalBlocked')}</div>
            <div className="wbs-kpi-value blue">{formatNumber(stats?.totalBlocked || 0)}</div>
          </div>
          <div className="wbs-kpi">
            <div className="wbs-kpi-label">{t('wafScreen.todayBlocked')}</div>
            <div className="wbs-kpi-value">{formatNumber(stats?.todayBlocked || 0)}</div>
          </div>
        </div>

        <div className="wbs-main">
          {/* 左列 */}
          <div className="wbs-col">
            <div className="wbs-panel wbs-trend-panel">
              <div className="wbs-panel-head">
                <span className="wbs-panel-title">{t('wafScreen.trend7d')}</span>
                <span className="wbs-hatch" />
              </div>
              <div className="wbs-panel-body">
                <div className="wbs-chart">
                  {mapsReady || data ? <BaseChart option={trendOption} /> : null}
                </div>
              </div>
            </div>

            <div className="wbs-panel wbs-qps-panel">
              <div className="wbs-panel-head">
                <span className="wbs-panel-title">{t('wafScreen.realtimeQps')}</span>
                <span className="wbs-hatch" />
              </div>
              <div className="wbs-qps-value">
                <b>{formatDurationRate(live.qps)}/s</b>
              </div>
              <div className="wbs-panel-body">
                <div className="wbs-chart">
                  <BaseChart option={qpsOption} />
                </div>
              </div>
            </div>

            <div className="wbs-panel wbs-types-panel">
              <div className="wbs-panel-head">
                <span className="wbs-panel-title">{t('wafScreen.blockTypesToday')}</span>
                <span className="wbs-hatch" />
              </div>
              <div className="wbs-panel-body" style={{ display: 'flex', alignItems: 'center', minHeight: 120 }}>
                {blockTypeData.length > 0 ? (
                  <>
                    <div style={{ width: '46%', height: '100%', minHeight: 110 }}>
                      <BaseChart option={typesOption} />
                    </div>
                    <div style={{ flex: 1, minWidth: 0, paddingLeft: 6, maxHeight: '100%', overflowY: 'auto' }}>
                      {blockTypeData.map((b, i) => (
                        <div
                          key={b.key}
                          style={{
                            display: 'flex', alignItems: 'center', gap: 6, fontSize: 12, padding: '3px 0',
                            color: 'rgba(200,245,225,0.82)', whiteSpace: 'nowrap',
                          }}
                        >
                          <span style={{ width: 8, height: 8, borderRadius: '50%', background: PIE_COLORS[i % PIE_COLORS.length], boxShadow: `0 0 6px ${PIE_COLORS[i % PIE_COLORS.length]}`, flexShrink: 0 }} />
                          <span style={{ flex: 1, overflow: 'hidden', textOverflow: 'ellipsis' }}>{b.name}</span>
                          <span style={{ color: '#45ff9f', fontVariantNumeric: 'tabular-nums' }}>{formatNumber(b.value)}</span>
                          <span style={{ color: 'rgba(160,220,195,0.6)', width: 42, textAlign: 'right' }}>{b.percent}%</span>
                        </div>
                      ))}
                    </div>
                  </>
                ) : (
                  <div className="wbs-empty" style={{ width: '100%' }}>{t('wafScreen.noData')}</div>
                )}
              </div>
            </div>
          </div>

          {/* 中间攻击地图 */}
          <div className="wbs-center">
            {mapsReady ? (
              <div className="wbs-map-canvas">
                <BaseChart option={mapOption} />
              </div>
            ) : (
              <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'center', height: '100%' }}>
                <Spin />
              </div>
            )}
            {mapsReady && (attackMap?.arcs?.length || 0) === 0 && (
              <div className="wbs-map-empty">{t('wafScreen.noAttackGeo')}</div>
            )}
          </div>

          {/* 右列 */}
          <div className="wbs-col">
            <div className="wbs-panel wbs-defense-panel">
              <div className="wbs-panel-head">
                <span className="wbs-panel-title">{t('wafScreen.realtimeDefense')}</span>
                <span className="wbs-hatch" />
              </div>
              <div className="wbs-defense-list">
                {defense.length > 0 ? defense.map((item) => (
                  <div className="wbs-defense-item" key={`${item.ip}-${item.rank}`}>
                    <div className="wbs-rank">{String(item.rank).padStart(2, '0')}</div>
                    <div className="wbs-defense-info">
                      <div className="wbs-defense-ip">{item.ip}</div>
                      <div className="wbs-defense-loc">{formatLoc(item.country, item.countryCode, item.city)}</div>
                    </div>
                    <div className="wbs-defense-count">{formatNumber(item.count)}</div>
                  </div>
                )) : (
                  <div className="wbs-empty">{t('wafScreen.noDefenseData')}</div>
                )}
              </div>
            </div>

            <div className="wbs-attack-panel">
              <div className="wbs-attack-side">
                <span className="arrow">▶</span>
                <span>{t('wafScreen.attackIP')}</span>
              </div>
              <div className="wbs-attack-body">
                <div className="wbs-attack-main">
                  <span className="wbs-attack-ip">{latest?.ip || '--'}</span>
                  <span className="wbs-attack-loc">
                    {latest ? formatLoc(latest.country, latest.countryCode, latest.city) : t('wafScreen.unknown')}
                  </span>
                </div>
                <div className="wbs-attack-row">
                  <span className="k">{t('wafScreen.attackType')}:</span>
                  <span className="v">
                    {latest ? t(`wafScreen.attackTypes.${latest.attackType}`, { defaultValue: latest.attackType }) : '--'}
                  </span>
                </div>
                <div className="wbs-attack-row">
                  <span className="k">{t('wafScreen.domain')}:</span>
                  <span className="v">{latest?.domain || '--'}</span>
                </div>
                <div className="wbs-attack-row">
                  <span className="k">{t('wafScreen.time')}:</span>
                  <span className="v">
                    <i className="wbs-attack-time-dot" />
                    {latest?.time || '--'}
                  </span>
                </div>
              </div>
            </div>
          </div>
        </div>
      </div>

      {loading && (
        <div className="wbs-loading">
          <Spin />
        </div>
      )}
    </div>
  )
}

export default WafBigScreen
