import React, { useState, useEffect, useCallback } from 'react'
import { Card, Row, Col, Table, Select, Button, App, Tag, Space } from 'antd'
import { ReloadOutlined } from '@ant-design/icons'
import { useTranslation } from 'react-i18next'
import { firewallApi, extractErrorMessage } from '../../services/api'
import { useSites } from '../../hooks/useSites'

interface AuditItem {
  endpoint: string
  methods: string[]
  requests: number
  blocked: number
  errors_4xx: number
  errors_5xx: number
  sensitive_hits: number
  error_rate: number
  last_seen: number
}

interface TrendPoint {
  hour: number
  total: number
  blocked: number
  errors: number
  sensitive: number
}

interface AuditReport {
  items: AuditItem[]
  summary: {
    requests: number
    endpoints: number
    blocked: number
    sensitive_hits: number
    error_rate: number
  }
  window: number
}

const ApiAudit: React.FC = () => {
  const { t } = useTranslation()
  const { message } = App.useApp()
  const { sites, selectedSiteId, setSelectedSiteId } = useSites({
    autoSelectFirst: true,
    onFetchError: (msg) => message.error(msg),
  })
  const [loading, setLoading] = useState(false)
  const [report, setReport] = useState<AuditReport | null>(null)
  const [trend, setTrend] = useState<TrendPoint[]>([])

  const fetchData = useCallback(async (siteId: string) => {
    if (!siteId) return
    setLoading(true)
    try {
      const [auditRes, trendRes] = await Promise.all([
        firewallApi.getAPIAudit(siteId),
        firewallApi.getTrend(siteId),
      ])
      if (auditRes.code === 200) setReport(auditRes.data as AuditReport)
      if (trendRes.code === 200) setTrend((trendRes.data?.points || []) as TrendPoint[])
    } catch (error) {
      message.error(extractErrorMessage(error) || t('apiAudit.loadFailed'))
    } finally {
      setLoading(false)
    }
  }, [message, t])

  useEffect(() => {
    if (selectedSiteId) fetchData(selectedSiteId)
  }, [selectedSiteId, fetchData])

  const endpointColumns = [
    { title: t('apiAudit.endpoint'), dataIndex: 'endpoint', key: 'endpoint', render: (v: string) => <code>{v}</code> },
    {
      title: t('apiAudit.methods'), dataIndex: 'methods', key: 'methods',
      render: (v: string[]) => <>{(v || []).map((m) => <Tag key={m}>{m}</Tag>)}</>,
    },
    { title: t('apiAudit.requests'), dataIndex: 'requests', key: 'requests', sorter: (a: AuditItem, b: AuditItem) => a.requests - b.requests },
    { title: t('apiAudit.blocked'), dataIndex: 'blocked', key: 'blocked' },
    { title: t('apiAudit.errors4xx'), dataIndex: 'errors_4xx', key: 'errors_4xx' },
    { title: t('apiAudit.errors5xx'), dataIndex: 'errors_5xx', key: 'errors_5xx' },
    { title: t('apiAudit.sensitiveHits'), dataIndex: 'sensitive_hits', key: 'sensitive_hits' },
    {
      title: t('apiAudit.errorRate'), dataIndex: 'error_rate', key: 'error_rate',
      render: (v: number) => `${((v || 0) * 100).toFixed(1)}%`,
    },
    {
      title: t('apiAudit.lastSeen'), dataIndex: 'last_seen', key: 'last_seen',
      render: (v: number) => (v ? new Date(v * 1000).toLocaleString() : '-'),
    },
  ]

  const trendColumns = [
    {
      title: t('apiAudit.trendHour'), dataIndex: 'hour', key: 'hour',
      render: (v: number) => new Date(v * 1000).toLocaleString(),
    },
    { title: t('apiAudit.trendTotal'), dataIndex: 'total', key: 'total' },
    { title: t('apiAudit.trendBlocked'), dataIndex: 'blocked', key: 'blocked' },
    { title: t('apiAudit.trendErrors'), dataIndex: 'errors', key: 'errors' },
    { title: t('apiAudit.trendSensitive'), dataIndex: 'sensitive', key: 'sensitive' },
  ]

  const s = report?.summary

  return (
    <div style={{ padding: 24 }}>
      <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: 16, flexWrap: 'wrap', gap: 12 }}>
        <div>
          <h1 className="page-title" style={{ marginBottom: 4 }}>{t('apiAudit.title')}</h1>
          <p style={{ color: '#888', margin: 0 }}>{t('apiAudit.subtitle')}</p>
        </div>
        <Space>
          <Select
            style={{ width: 240 }}
            placeholder={t('apiAudit.selectSite')}
            value={selectedSiteId || undefined}
            onChange={setSelectedSiteId}
            options={(sites || []).map((site: any) => ({ label: site.name || site.domains?.[0] || site.id, value: site.id }))}
          />
          <Button icon={<ReloadOutlined />} onClick={() => selectedSiteId && fetchData(selectedSiteId)} loading={loading}>
            {t('apiAudit.refresh')}
          </Button>
        </Space>
      </div>

      <Row gutter={16} style={{ marginBottom: 16 }}>
        <Col span={4}><Card><div style={{ color: '#888', fontSize: 12 }}>{t('apiAudit.summary.requests')}</div><div style={{ fontSize: 24, fontWeight: 600 }}>{s?.requests ?? 0}</div></Card></Col>
        <Col span={4}><Card><div style={{ color: '#888', fontSize: 12 }}>{t('apiAudit.summary.endpoints')}</div><div style={{ fontSize: 24, fontWeight: 600 }}>{s?.endpoints ?? 0}</div></Card></Col>
        <Col span={4}><Card><div style={{ color: '#888', fontSize: 12 }}>{t('apiAudit.summary.blocked')}</div><div style={{ fontSize: 24, fontWeight: 600 }}>{s?.blocked ?? 0}</div></Card></Col>
        <Col span={4}><Card><div style={{ color: '#888', fontSize: 12 }}>{t('apiAudit.summary.sensitive')}</div><div style={{ fontSize: 24, fontWeight: 600 }}>{s?.sensitive_hits ?? 0}</div></Card></Col>
        <Col span={4}><Card><div style={{ color: '#888', fontSize: 12 }}>{t('apiAudit.summary.errorRate')}</div><div style={{ fontSize: 24, fontWeight: 600 }}>{((s?.error_rate ?? 0) * 100).toFixed(1)}%</div></Card></Col>
      </Row>

      <Card title={t('apiAudit.endpoints')} style={{ marginBottom: 16 }}>
        <Table
          rowKey="endpoint"
          size="small"
          loading={loading}
          columns={endpointColumns as any}
          dataSource={report?.items || []}
          pagination={{ pageSize: 20, hideOnSinglePage: true }}
          locale={{ emptyText: t('apiAudit.empty') }}
          scroll={{ x: 960 }}
        />
      </Card>

      <Card title={t('apiAudit.trend')}>
        <Table
          rowKey="hour"
          size="small"
          loading={loading}
          columns={trendColumns as any}
          dataSource={trend}
          pagination={false}
          locale={{ emptyText: t('apiAudit.empty') }}
        />
      </Card>
    </div>
  )
}

export default ApiAudit
