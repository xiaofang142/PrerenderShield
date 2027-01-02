import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { App, DatePicker, Modal, Spin, Tooltip } from 'antd'
import type { Dayjs } from 'dayjs'
import dayjs from 'dayjs'
import {
  CalendarOutlined,
  FilterOutlined,
  GlobalOutlined,
  LineChartOutlined,
  QuestionCircleOutlined,
  ReloadOutlined,
  RobotOutlined,
} from '@ant-design/icons'
import { useTranslation } from 'react-i18next'
import BaseChart from '../../components/charts/BaseChart'
import type { EChartsOption } from 'echarts'
import { screenApi } from '../../services/api'
import { usePolling } from '../../lib/prerender-utils'
import { useMapsReady, normalizeWorldName, formatNumber, formatRate, formatDurationRate, formatBytes, escapeHtml } from './mapUtils'
import type { OverviewData, RealtimePoint, TrafficPoint } from './types'
import './wafScreen.css'

const { RangePicker } = DatePicker

const SERIES_COLORS = {
  total: '#00a44f',
  filtered: '#7f9bb3',
  traffic: '#2f9bff',
  ips: '#7ee0a8',
}

const WafTrafficScreen: React.FC = () => {
  const { t } = useTranslation()
  const { message } = App.useApp()
  const { ready: mapsReady } = useMapsReady()

  const [range, setRange] = useState<'today' | 'yesterday' | 'custom'>('today')
  const [customRange, setCustomRange] = useState<[Dayjs, Dayjs] | null>(null)
  const [customOpen, setCustomOpen] = useState(false)
  const [draftRange, setDraftRange] = useState<[Dayjs, Dayjs] | null>([dayjs().subtract(6, 'day'), dayjs()])
  const [data, setData] = useState<OverviewData | null>(null)
  const [refreshing, setRefreshing] = useState(false)
  const [aiOpen, setAiOpen] = useState(false)

  const [mapMode, setMapMode] = useState<'2d' | '3d'>('2d')
  const [mapScope, setMapScope] = useState<'world' | 'china'>('world')
  const [mapMetric, setMapMetric] = useState<'requests' | 'attacks'>('requests')
  // 请求序号：忽略乱序返回的旧响应（切换时间范围与定时轮询并发时防止旧数据覆盖新数据）
  const requestSeq = useRef(0)
  const realtimeSeq = useRef(0)
  // 秒级实时指标：与态势大屏一致 1s 轮询，避免 5s 轮询导致“实时 QPS/流量”跳动迟滞
  const [liveRealtime, setLiveRealtime] = useState<{ qps: number; bandwidth: number; points: RealtimePoint[] } | null>(null)

  const fetchRealtime = useCallback(async () => {
    const seq = ++realtimeSeq.current
    try {
      const res = await screenApi.getRealtime()
      if (seq !== realtimeSeq.current) return
      if (res && res.code === 200 && res.data) {
        setLiveRealtime({
          qps: Number(res.data.qps || 0),
          bandwidth: Number(res.data.bandwidth || 0),
          points: (res.data.points || []) as RealtimePoint[],
        })
      }
    } catch {
      // 实时接口异常时回退到 overview 响应中的快照，不弹错误打断用户
    }
  }, [])

  const fetchData = useCallback(async (silent = false) => {
    const seq = ++requestSeq.current
    try {
      if (silent) setRefreshing(true)
      const params: { range: string; start?: string; end?: string } = { range }
      if (range === 'custom' && customRange) {
        params.start = customRange[0].format('YYYY-MM-DD')
        params.end = customRange[1].format('YYYY-MM-DD')
      }
      const res = await screenApi.getOverview(params)
      if (seq !== requestSeq.current) return
      if (res.code === 200) {
        setData(res.data as OverviewData)
      } else {
        message.error(res.message || t('wafScreen.fetchFailed'))
      }
    } catch (error) {
      if (seq !== requestSeq.current) return
      console.error('Failed to fetch WAF traffic screen data:', error)
      if (!silent) message.error(t('wafScreen.fetchFailed'))
    } finally {
      if (seq === requestSeq.current) setRefreshing(false)
    }
  }, [range, customRange, message, t])

  useEffect(() => {
    void fetchData()
  }, [range, customRange, fetchData])

  usePolling(() => fetchData(true), { interval: 5000, immediate: false })
  usePolling(() => fetchRealtime(), { interval: 1000, immediate: true })

  const applyCustomRange = () => {
    if (!draftRange || !draftRange[0] || !draftRange[1]) {
      message.warning(t('wafScreen.selectTimeRange'))
      return
    }
    setCustomRange([draftRange[0], draftRange[1]])
    setRange('custom')
    setCustomOpen(false)
  }

  const summary = data?.summary
  const realtime = data?.realtime
  const access = data?.access

  // ─── 实时 QPS 小图 ───
  const rtQps = liveRealtime?.qps ?? realtime?.qps.current ?? 0
  const rtBandwidth = liveRealtime?.bandwidth ?? realtime?.bandwidth.current ?? 0
  const rtPoints = useMemo<RealtimePoint[]>(() => {
    if (liveRealtime?.points?.length) return liveRealtime.points
    return realtime?.qps.points || []
  }, [liveRealtime, realtime])
  const qpsPoints = useMemo(() => rtPoints.slice(-10), [rtPoints])
  const bwPoints = useMemo(() => rtPoints.slice(-10), [rtPoints])

  const buildMiniOption = (points: typeof qpsPoints, values: number[], color: string): EChartsOption => {
    const maxVal = Math.max(1, ...values)
    return {
      animationDuration: 300,
      grid: { left: 34, right: 10, top: 12, bottom: 22 },
      tooltip: {
        trigger: 'axis',
        confine: true,
        formatter: (params: any) => {
          const p = Array.isArray(params) ? params[0] : params
          return `${escapeHtml(p.axisValue)}<br/>${p.marker}${escapeHtml(p.value)}`
        },
      },
      xAxis: {
        type: 'category',
        boundaryGap: false,
        data: points.map((p) => p.time),
        axisLine: { lineStyle: { color: '#cbd5d1' } },
        axisTick: { show: false },
        axisLabel: { color: '#8a97a3', fontSize: 10, interval: Math.max(0, Math.floor(points.length / 2) - 1) },
      },
      yAxis: {
        type: 'value',
        min: 0,
        max: maxVal,
        splitNumber: 3,
        axisLabel: { color: '#8a97a3', fontSize: 10 },
        splitLine: { lineStyle: { color: '#eef2f0', type: 'dashed' } },
      },
      series: [
        {
          type: 'line',
          smooth: true,
          symbol: 'none',
          data: values,
          lineStyle: { color, width: 2 },
          areaStyle: {
            color: {
              type: 'linear', x: 0, y: 0, x2: 0, y2: 1,
              colorStops: [
                { offset: 0, color: `${color}33` },
                { offset: 1, color: `${color}05` },
              ],
            },
          },
        },
      ],
    }
  }

  const qpsValues = qpsPoints.map((p) => Number(p.qps || 0))
  const bwValues = bwPoints.map((p) => Number(p.bytes || 0))
  const qpsOption = useMemo(() => buildMiniOption(qpsPoints, qpsValues, '#00a44f'), [qpsPoints, qpsValues.join(',')]) // eslint-disable-line react-hooks/exhaustive-deps
  const bwOption = useMemo(() => buildMiniOption(bwPoints, bwValues, '#00a44f'), [bwPoints, bwValues.join(',')]) // eslint-disable-line react-hooks/exhaustive-deps

  // ─── 流量过滤请求图 ───
  const trafficSeries: TrafficPoint[] = data?.trafficSeries || []
  const trafficOption: EChartsOption = useMemo(() => {
    const times = trafficSeries.map((p) => p.time)
    const formatter = (params: any) => {
      const arr = Array.isArray(params) ? params : [params]
      if (!arr.length) return ''
      const idx = arr[0].dataIndex
      const p = trafficSeries[idx]
      if (!p) return ''
      return [
        `<div style="font-weight:600;margin-bottom:4px">${escapeHtml(p.time)}</div>`,
        `<div>总请求：<b>${formatNumber(p.total)}</b></div>`,
        `<div>滤后：<b>${formatNumber(p.filtered)}</b></div>`,
        `<div>流量：<b>${formatBytes(p.bytes).value} ${formatBytes(p.bytes).unit}</b></div>`,
        `<div>IP数量：<b>${formatNumber(p.ips)}</b></div>`,
      ].join('')
    }
    return {
      animationDuration: 400,
      tooltip: { trigger: 'axis', confine: true, formatter },
      grid: { left: 46, right: 56, top: 16, bottom: 28 },
      xAxis: {
        type: 'category',
        boundaryGap: false,
        data: times,
        axisLine: { lineStyle: { color: '#d7dfdc' } },
        axisTick: { show: false },
        axisLabel: { color: '#6b7280', fontSize: 11, interval: 'auto' },
      },
      yAxis: [
        {
          type: 'value',
          minInterval: 1,
          axisLabel: { color: '#6b7280', fontSize: 11 },
          splitLine: { lineStyle: { color: '#eef2f0', type: 'dashed' } },
        },
        {
          type: 'value',
          axisLabel: {
            color: '#9aa7b2',
            fontSize: 10,
            formatter: (v: number) => {
              const f = formatBytes(v)
              return `${f.value}${f.unit}`
            },
          },
          splitLine: { show: false },
        },
      ],
      series: [
        {
          name: t('wafScreen.series.total'),
          type: 'line',
          smooth: true,
          symbol: 'none',
          data: trafficSeries.map((p) => p.total),
          lineStyle: { color: SERIES_COLORS.total, width: 2.4 },
          areaStyle: {
            color: {
              type: 'linear', x: 0, y: 0, x2: 0, y2: 1,
              colorStops: [
                { offset: 0, color: 'rgba(0,164,79,0.16)' },
                { offset: 1, color: 'rgba(0,164,79,0.01)' },
              ],
            },
          },
        },
        {
          name: t('wafScreen.series.filtered'),
          type: 'line',
          smooth: true,
          symbol: 'none',
          data: trafficSeries.map((p) => p.filtered),
          lineStyle: { color: SERIES_COLORS.filtered, width: 1.8 },
        },
        {
          name: t('wafScreen.series.traffic'),
          type: 'line',
          smooth: true,
          symbol: 'none',
          yAxisIndex: 1,
          data: trafficSeries.map((p) => p.bytes),
          lineStyle: { color: SERIES_COLORS.traffic, width: 1.8 },
        },
        {
          name: t('wafScreen.series.ips'),
          type: 'line',
          smooth: true,
          symbol: 'none',
          data: trafficSeries.map((p) => p.ips),
          lineStyle: { color: SERIES_COLORS.ips, width: 1.6 },
        },
      ],
    }
  }, [trafficSeries, t])

  // ─── 地图 ───
  const mapRows = useMemo(() => {
    const m = data?.map
    if (!m) return []
    if (mapScope === 'world') return mapMetric === 'requests' ? m.worldRequests : m.worldAttacks
    return mapMetric === 'requests' ? m.chinaRequests : m.chinaAttacks
  }, [data, mapScope, mapMetric])

  const mapOption: EChartsOption = useMemo(() => {
    const merged = new Map<string, number>()
    for (const row of mapRows) {
      const key = mapScope === 'world' ? normalizeWorldName(row.name, row.code) : row.name
      merged.set(key, (merged.get(key) || 0) + Number(row.value || 0))
    }
    const seriesData = Array.from(merged.entries()).map(([name, value]) => ({ name, value }))
    const maxVal = Math.max(1, ...seriesData.map((d) => d.value))
    return {
      animationDuration: 500,
      tooltip: {
        trigger: 'item',
        confine: true,
        formatter: (params: any) => {
          const v = Array.isArray(params.value) ? params.value[1] : params.value
          const safeName = escapeHtml(params.name)
          if (v === undefined || v === null || v === 0) return `${safeName}<br/>${t('wafScreen.noData')}`
          return `${safeName}<br/>${mapMetric === 'requests' ? t('wafScreen.requests') : t('wafScreen.attacks')}：<b>${formatNumber(v)}</b>`
        },
      },
      visualMap: {
        show: false,
        min: 1,
        max: maxVal,
        inRange: { color: ['#c9f0da', '#6fd69f', '#1fb86b', '#00a44f'] },
        outOfRange: { color: '#e7ecea' },
      },
      series: [
        {
          type: 'map',
          map: mapScope,
          roam: false,
          zoom: mapScope === 'world' ? 1.18 : 1.05,
          top: mapScope === 'world' ? 8 : 14,
          bottom: mapScope === 'world' ? 8 : 14,
          left: 'center',
          itemStyle: { areaColor: '#e7ecea', borderColor: '#ffffff', borderWidth: 0.7 },
          emphasis: {
            itemStyle: { areaColor: '#00a44f' },
            label: { show: false },
          },
          select: { disabled: true },
          data: seriesData,
        },
      ],
    }
  }, [mapRows, mapScope, mapMetric, t])

  // ─── AI 总结 ───
  const aiSummary = useMemo(() => {
    if (!data || !summary) return null
    const req = summary.requests
    const mal = summary.malicious
    const ratio = req.total > 0 ? ((mal.total / req.total) * 100).toFixed(2) : '0.00'
    let peak: TrafficPoint | null = null
    for (const p of data.trafficSeries) {
      if (!peak || p.total > peak.total) peak = p
    }
    const topCountry = data.map.worldAttacks?.[0]
    return {
      req,
      mal,
      ratio,
      peak,
      topCountry,
      access: data.access,
    }
  }, [data, summary])

  const renderDelta = (delta: number, prefix = '') => {
    if (!delta) {
      return <span className="wts-stat-delta flat">{prefix}0%</span>
    }
    const up = delta > 0
    return (
      <span className={`wts-stat-delta ${up ? 'up' : 'down'}`}>
        {up ? '↑' : '↓'} {prefix}
        {Math.abs(delta).toFixed(2)}%
      </span>
    )
  }

  const rangeLabel = range === 'today' ? t('wafScreen.today') : range === 'yesterday' ? t('wafScreen.yesterday') : t('wafScreen.custom')

  return (
    <div className="wts-page" data-testid="waf-traffic-screen">
      <div className="wts-grid">
        {/* ───── 左列 ───── */}
        <div className="wts-left">
          <div className="wts-timebar">
            <div className="wts-time-tabs">
              <button
                type="button"
                className={`wts-time-btn ${range === 'yesterday' ? 'active' : ''}`}
                onClick={() => setRange('yesterday')}
              >
                {t('wafScreen.yesterday')}
              </button>
              <button
                type="button"
                className={`wts-time-btn ${range === 'today' ? 'active' : ''}`}
                onClick={() => setRange('today')}
              >
                {t('wafScreen.today')}
              </button>
              <Tooltip title={range === 'custom' && customRange ? `${customRange[0].format('YYYY-MM-DD')} ~ ${customRange[1].format('YYYY-MM-DD')}` : ''}>
                <button
                  type="button"
                  className={`wts-time-btn ${range === 'custom' ? 'active' : ''}`}
                  onClick={() => setCustomOpen(true)}
                >
                  <CalendarOutlined /> {t('wafScreen.custom')}
                </button>
              </Tooltip>
            </div>
            <span className="wts-time-badge" title={t('wafScreen.autoRefresh')}>1</span>
          </div>

          <div className="wts-stat-row">
            <div className="wts-stat-card">
              <div className="wts-stat-title">{t('wafScreen.requests')}</div>
              <div className="wts-stat-value">{formatNumber(summary?.requests.total || 0)}</div>
              {renderDelta(summary?.requests.deltaPercent || 0)}
              <div className="wts-stat-sub">
                {t('wafScreen.yesterdaySameTime')}: {formatNumber(summary?.requests.prevTotal || 0)}
              </div>
            </div>
            <div className="wts-stat-card malicious">
              <div className="wts-stat-title">{t('wafScreen.malicious')}</div>
              <div className="wts-stat-value">{formatNumber(summary?.malicious.total || 0)}</div>
              {renderDelta(summary?.malicious.deltaPercent || 0)}
              <div className="wts-stat-sub">
                {t('wafScreen.yesterdayTotal')}: {formatNumber(summary?.malicious.prevFullTotal || 0)}
              </div>
            </div>
          </div>

          <div className="wts-card wts-mini-card">
            <div className="wts-mini-title">
              <LineChartOutlined />
              <span>{t('wafScreen.realtimeQps')}:</span>
              <span className="wts-mini-value">{formatDurationRate(rtQps)}/s</span>
            </div>
            <div className="wts-mini-chart">
              {data ? <BaseChart option={qpsOption} height={132} /> : null}
            </div>
          </div>

          <div className="wts-card wts-mini-card">
            <div className="wts-mini-title">
              <GlobalOutlined />
              <span>{t('wafScreen.realtimeTraffic')}:</span>
              <span className="wts-mini-value">
                {(() => {
                  const r = formatRate(rtBandwidth)
                  return `${r.value} ${r.unit}`
                })()}
              </span>
            </div>
            <div className="wts-mini-chart">
              {data ? <BaseChart option={bwOption} height={132} /> : null}
            </div>
          </div>
        </div>

        {/* ───── 右列 ───── */}
        <div className="wts-right">
          <div className="wts-card wts-main-card">
            <div className="wts-card-head">
              <div className="wts-card-title">
                <FilterOutlined />
                <span>{t('wafScreen.trafficFilterChart')}</span>
              </div>
              <div style={{ display: 'flex', alignItems: 'center', gap: 6 }}>
                <button type="button" className="wts-ai-btn" onClick={() => setAiOpen(true)}>
                  <RobotOutlined /> {t('wafScreen.aiSummary')}
                </button>
                <button
                  type="button"
                  className="wts-refresh-btn"
                  onClick={() => fetchData(true)}
                  title={t('wafScreen.refresh')}
                >
                  <ReloadOutlined spin={refreshing} />
                </button>
              </div>
            </div>
            <div className="wts-legend-row">
              <span className="wts-legend-item">
                <i className="wts-legend-dot" style={{ background: SERIES_COLORS.total }} />
                {t('wafScreen.series.total')}
              </span>
              <span className="wts-legend-item">
                <i className="wts-legend-dot" style={{ background: SERIES_COLORS.filtered }} />
                {t('wafScreen.series.filtered')}
              </span>
              <span className="wts-legend-item">
                <i className="wts-legend-dot" style={{ background: SERIES_COLORS.traffic }} />
                {t('wafScreen.series.traffic')}
              </span>
              <span className="wts-legend-item">
                <i className="wts-legend-dot" style={{ background: SERIES_COLORS.ips }} />
                {t('wafScreen.series.ips')}
              </span>
            </div>
            <div className="wts-filter-chart">
              {data ? <BaseChart option={trafficOption} height={300} /> : (
                <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'center', height: 300 }}>
                  <Spin />
                </div>
              )}
            </div>
          </div>

          <div className="wts-card wts-map-card">
            <div className="wts-card-head">
              <div className="wts-card-title">
                <GlobalOutlined />
                <span>{t('wafScreen.accessMap')}</span>
                <QuestionCircleOutlined style={{ color: '#f59e0b', fontSize: 14 }} />
              </div>
              <div className="wts-map-head-right">
                <label className="wts-switch-label">
                  {t('wafScreen.map3d')}
                  <button
                    type="button"
                    role="switch"
                    aria-checked={mapMode === '3d'}
                    onClick={() => setMapMode(mapMode === '3d' ? '2d' : '3d')}
                    style={{
                      width: 38, height: 20, borderRadius: 10, border: 'none', cursor: 'pointer', position: 'relative',
                      background: mapMode === '3d' ? '#00a44f' : '#d5ddd9', transition: 'background .2s', padding: 0,
                    }}
                  >
                    <span style={{
                      position: 'absolute', top: 2, left: mapMode === '3d' ? 20 : 2, width: 16, height: 16,
                      borderRadius: '50%', background: '#fff', transition: 'left .2s', boxShadow: '0 1px 3px rgba(0,0,0,.25)',
                    }} />
                  </button>
                </label>
                <a className="wts-report-link" href="/firewall">
                  {t('wafScreen.todayBlockReport')} &gt;
                </a>
              </div>
            </div>

            <div className="wts-map-stats">
              <div className="wts-map-stat">
                <span>{t('wafScreen.pv')}</span>
                <span className="num">{formatNumber(access?.pv || 0)}</span>
                {renderDelta(access?.pvDiff || 0)}
              </div>
              <div className="wts-map-stat">
                <span>{t('wafScreen.uv')}</span>
                <span className="num">{formatNumber(access?.uv || 0)}</span>
                {renderDelta(access?.uvDiff || 0)}
              </div>
              <div className="wts-map-stat">
                <span>{t('wafScreen.uniqueIp')}</span>
                <span className="num">{formatNumber(access?.ip || 0)}</span>
                {renderDelta(access?.ipDiff || 0)}
              </div>
            </div>

            <div className="wts-map-toggles">
              <div className="wts-toggle-group">
                <button type="button" className={`wts-toggle-btn ${mapMode === '2d' ? 'active' : ''}`} onClick={() => setMapMode('2d')}>2D</button>
                <button type="button" className={`wts-toggle-btn ${mapMode === '3d' ? 'active' : ''}`} onClick={() => setMapMode('3d')}>3D</button>
              </div>
              <div className="wts-toggle-group">
                <button type="button" className={`wts-toggle-btn ${mapScope === 'world' ? 'active' : ''}`} onClick={() => setMapScope('world')}>{t('wafScreen.world')}</button>
                <button type="button" className={`wts-toggle-btn ${mapScope === 'china' ? 'active' : ''}`} onClick={() => setMapScope('china')}>{t('wafScreen.china')}</button>
              </div>
              <div className="wts-toggle-group">
                <button type="button" className={`wts-toggle-btn ${mapMetric === 'requests' ? 'active' : ''}`} onClick={() => setMapMetric('requests')}>{t('wafScreen.requests')}</button>
                <button type="button" className={`wts-toggle-btn ${mapMetric === 'attacks' ? 'active' : ''}`} onClick={() => setMapMetric('attacks')}>{t('wafScreen.attacks')}</button>
              </div>
            </div>

            <div className={`wts-map-stage ${mapMode === '3d' ? 'is-3d' : ''}`}>
              {data && mapsReady ? (
                <div className="wts-map-canvas">
                  <BaseChart option={mapOption} height={500} />
                </div>
              ) : (
                <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'center', height: '100%' }}>
                  <Spin />
                </div>
              )}
            </div>
          </div>
        </div>
      </div>

      {/* 自定义时间 */}
      <Modal
        title={t('wafScreen.customTime')}
        open={customOpen}
        onOk={applyCustomRange}
        onCancel={() => setCustomOpen(false)}
        okText={t('common.confirm')}
        cancelText={t('common.cancel')}
        destroyOnClose
      >
        <div style={{ padding: '12px 0' }}>
          <RangePicker
            value={draftRange}
            allowClear={false}
            format="YYYY-MM-DD"
            disabledDate={(current) => Boolean(current && current.isAfter(dayjs(), 'day'))}
            onChange={(vals) => {
              if (vals && vals[0] && vals[1]) setDraftRange([vals[0], vals[1]])
            }}
            style={{ width: '100%' }}
          />
          <div style={{ marginTop: 10, color: '#8a97a3', fontSize: 12 }}>
            {t('wafScreen.customRangeTip')}
          </div>
        </div>
      </Modal>

      {/* AI 总结 */}
      <Modal
        title={
          <span>
            <RobotOutlined style={{ color: '#00a44f', marginRight: 8 }} />
            {t('wafScreen.aiSummaryTitle')}
          </span>
        }
        open={aiOpen}
        onCancel={() => setAiOpen(false)}
        footer={null}
        width={560}
      >
        {aiSummary ? (
          <div className="wts-ai-summary">
            <p>
              {t('wafScreen.aiRangePrefix')} <b>{rangeLabel}</b>
              {data?.range ? `（${data.range.start} ~ ${data.range.end}）` : ''}：
            </p>
            <p>
              {t('wafScreen.aiLine1', {
                total: formatNumber(aiSummary.req.total),
                delta: `${aiSummary.req.deltaPercent >= 0 ? '+' : ''}${aiSummary.req.deltaPercent}%`,
                blocked: formatNumber(aiSummary.mal.total),
                ratio: aiSummary.ratio,
              })}
            </p>
            {aiSummary.peak && (
              <p>
                {t('wafScreen.aiLine2', {
                  time: aiSummary.peak.time,
                  total: formatNumber(aiSummary.peak.total),
                  blocked: formatNumber(aiSummary.peak.blocked),
                })}
              </p>
            )}
            <p>
              {aiSummary.topCountry
                ? t('wafScreen.aiLine3', { country: aiSummary.topCountry.name, hits: formatNumber(aiSummary.topCountry.value) })
                : t('wafScreen.aiLine3None')}
            </p>
            <p>
              {t('wafScreen.aiLine4', {
                pv: formatNumber(aiSummary.access?.pv || 0),
                uv: formatNumber(aiSummary.access?.uv || 0),
                ip: formatNumber(aiSummary.access?.ip || 0),
                qps: formatDurationRate(rtQps),
                traffic: (() => {
                  const r = formatRate(rtBandwidth)
                  return `${r.value} ${r.unit}`
                })(),
              })}
            </p>
            <div style={{ marginTop: 10, color: '#98a2b3', fontSize: 12 }}>
              {t('wafScreen.generatedAt')}: {data?.generatedAt}
            </div>
          </div>
        ) : (
          <div style={{ color: '#98a2b3' }}>{t('wafScreen.noData')}</div>
        )}
      </Modal>
    </div>
  )
}

export default WafTrafficScreen
