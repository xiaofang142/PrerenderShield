import React, { useState, useEffect, useRef } from 'react';
import { useParams, useNavigate } from 'react-router-dom';
import { Form, Input, InputNumber, Button, Switch, Select, Card, Divider, Row, Col, Table, Tag, Space, Popconfirm, App } from 'antd';
import { ArrowLeftOutlined, SaveOutlined } from '@ant-design/icons';
import { firewallApi, sitesApi } from '../services/api';
import { useTranslation } from 'react-i18next';

const WAFSettings: React.FC = () => {
  const { id } = useParams<{ id: string }>();
  const navigate = useNavigate();
  const { t } = useTranslation()
  const { message } = App.useApp();
  const [form] = Form.useForm();
  const mode = Form.useWatch('mode', form);
  const action = Form.useWatch('action', form);
  const [loading, setLoading] = useState(false);
  const [siteName, setSiteName] = useState('');
  // WAF-05 处罚列表与手动封禁状态
  const [punishments, setPunishments] = useState<any[]>([]);
  const [punishIP, setPunishIP] = useState('');
  const [punishPermanent, setPunishPermanent] = useState(false);
  const [punishSeconds, setPunishSeconds] = useState(3600);
  const [punishBusy, setPunishBusy] = useState(false);
  // 竞态防护：路由参数快速变化时，旧请求的响应不再写入 state
  const requestVersionRef = useRef(0);

  useEffect(() => {
    if (id) {
      fetchData(id);
    }
  }, [id]);

  const fetchData = async (siteId: string) => {
    const version = ++requestVersionRef.current;
    setLoading(true);
    try {
      // 1. Get Site Info for name
      const siteRes = await sitesApi.getSite(siteId);
      if (version !== requestVersionRef.current) return;
      if (siteRes.code === 200) {
        setSiteName(siteRes.data.name);
      }

      // 2. Get WAF Config
      const wafRes = await firewallApi.getWafConfig(siteId);
      if (version !== requestVersionRef.current) return;
      if (wafRes.code === 200) {
        const config = wafRes.data;
        // Map backend data to form
        form.setFieldsValue({
          enabled: config.enabled,
          mode: config.mode || 'block',
          action: config.action || 'block',
          redirect_url: config.redirect_url || '',
          punish_enabled: !!config.punish_enabled,
          punish_threshold: config.punish_threshold || 5,
          punish_window_sec: config.punish_window_sec || 60,
          punish_ban_seconds: config.punish_ban_seconds || 600,
          punish_permanent: !!config.punish_permanent,
          custom_block_page: config.custom_block_page,
          rate_limit_count: config.rate_limit_count,
          rate_limit_window: config.rate_limit_window,
          blocked_countries: config.blocked_countries?.map((c: any) => c.country_code) || [],
          whitelist_ips: config.ip_whitelist?.map((i: any) => i.ip_address) || [],
          blacklist_ips: config.ip_blacklist?.map((i: any) => i.ip_address) || [],
        });
      }
      fetchPunishments(siteId);
    } catch (error) {
      console.error('Failed to fetch WAF settings:', error);
      message.error(t('wafSettings.fetchConfigFailed'));
    } finally {
      setLoading(false);
    }
  };

  const fetchPunishments = async (siteId: string) => {
    try {
      const res = await firewallApi.getPunishments(siteId);
      if (res.code === 200) {
        setPunishments(res.data?.items || []);
      }
    } catch {
      // 处罚列表加载失败不阻塞主配置表单
    }
  };

  const handleAddPunishment = async () => {
    if (!id || !punishIP.trim()) return;
    setPunishBusy(true);
    try {
      const res = await firewallApi.addPunishment({
        site_id: id,
        ip: punishIP.trim(),
        permanent: punishPermanent,
        seconds: punishPermanent ? undefined : punishSeconds,
        reason: 'manual ban',
      });
      if (res.code === 200) {
        message.success(t('wafSettings.punishAdded'));
        setPunishIP('');
        fetchPunishments(id);
      } else {
        message.error(res.message || t('wafSettings.saveFailed'));
      }
    } catch (error) {
      message.error(t('wafSettings.saveFailed'));
    } finally {
      setPunishBusy(false);
    }
  };

  const handleUnban = async (ip: string) => {
    if (!id) return;
    try {
      const res = await firewallApi.deletePunishment(id, ip);
      if (res.code === 200) {
        message.success(t('wafSettings.punishUnbanned'));
        fetchPunishments(id);
      } else {
        message.error(res.message || t('wafSettings.saveFailed'));
      }
    } catch (error) {
      message.error(t('wafSettings.saveFailed'));
    }
  };

  const onFinish = async (values: any) => {
    if (!id) return;
    setLoading(true);
    try {
      const res = await firewallApi.updateWafConfig(id, values);
      if (res.code === 200) {
        message.success(t('wafSettings.saveSuccess'));
        fetchPunishments(id);
      } else {
        message.error(t('wafSettings.saveFailedWithReason', { reason: res.message }));
      }
    } catch (error) {
      console.error('Submit error:', error);
      message.error(t('wafSettings.saveFailed'));
    } finally {
      setLoading(false);
    }
  };

  return (
    <div style={{ padding: '24px' }}>
      <div style={{ marginBottom: 16 }}>
        <Button icon={<ArrowLeftOutlined />} onClick={() => navigate('/sites')}>
          {t('wafSettings.backToSites')}
        </Button>
      </div>

      <Card title={t('wafSettings.title', { siteName })} loading={loading}>
        <Form
          form={form}
          layout="vertical"
          onFinish={onFinish}
          initialValues={{
            enabled: true,
            mode: 'block',
            action: 'block',
            punish_enabled: false,
            punish_threshold: 5,
            punish_window_sec: 60,
            punish_ban_seconds: 600,
            punish_permanent: false,
          }}
        >
          <Form.Item name="enabled" label={t('wafSettings.enableFirewall')} valuePropName="checked">
            <Switch />
          </Form.Item>

          <Divider orientation="left">{t('wafSettings.modeSection')}</Divider>
          <Row gutter={16}>
            <Col span={12}>
              <Form.Item name="mode" label={t('wafSettings.modeLabel')} help={t('wafSettings.modeHelp')}>
                <Select
                  options={[
                    { value: 'block', label: t('wafSettings.modeBlock') },
                    { value: 'observe', label: t('wafSettings.modeObserve') },
                  ]}
                />
              </Form.Item>
            </Col>
            <Col span={12}>
              <Form.Item name="action" label={t('wafSettings.actionLabel')} help={t('wafSettings.actionHelp')}>
                <Select
                  disabled={mode === 'observe'}
                  options={[
                    { value: 'block', label: t('wafSettings.actionBlock') },
                    { value: 'log', label: t('wafSettings.actionLog') },
                    { value: 'challenge', label: t('wafSettings.actionChallenge') },
                    { value: 'redirect', label: t('wafSettings.actionRedirect') },
                  ]}
                />
              </Form.Item>
            </Col>
          </Row>
          {mode !== 'observe' && action === 'redirect' && (
            <Form.Item name="redirect_url" label={t('wafSettings.redirectUrlLabel')} help={t('wafSettings.redirectUrlHelp')}>
              <Input placeholder={t('wafSettings.redirectUrlPlaceholder')} />
            </Form.Item>
          )}

          <Divider orientation="left">{t('wafSettings.rateLimitSection')}</Divider>
          <Row gutter={16}>
            <Col span={12}>
              <Form.Item name="rate_limit_count" label={t('wafSettings.requestCountLabel')} help={t('wafSettings.requestCountHelp')}>
                <Input type="number" suffix={t('wafSettings.countUnit')} />
              </Form.Item>
            </Col>
            <Col span={12}>
              <Form.Item name="rate_limit_window" label={t('wafSettings.windowLabel')} help={t('wafSettings.windowHelp')}>
                <Input type="number" suffix={t('wafSettings.minutesUnit')} />
              </Form.Item>
            </Col>
          </Row>

          <Divider orientation="left">{t('wafSettings.accessControlSection')}</Divider>
          <Form.Item name="blocked_countries" label={t('wafSettings.blockedCountries')}>
            <Select mode="tags" placeholder={t('wafSettings.countryPlaceholder')} tokenSeparators={[',', ' ']} />
          </Form.Item>

          <Form.Item name="whitelist_ips" label={t('wafSettings.whitelistIps')}>
            <Select mode="tags" placeholder={t('wafSettings.ipPlaceholder')} tokenSeparators={[',', '\n']} />
          </Form.Item>

          <Form.Item name="blacklist_ips" label={t('wafSettings.blacklistIps')}>
            <Select mode="tags" placeholder={t('wafSettings.ipPlaceholder')} tokenSeparators={[',', '\n']} />
          </Form.Item>

          <Divider orientation="left">{t('wafSettings.punishSection')}</Divider>
          <Row gutter={16}>
            <Col span={6}>
              <Form.Item name="punish_enabled" label={t('wafSettings.punishEnabled')} valuePropName="checked" help={t('wafSettings.punishEnabledHelp')}>
                <Switch />
              </Form.Item>
            </Col>
            <Col span={6}>
              <Form.Item name="punish_threshold" label={t('wafSettings.punishThreshold')}>
                <InputNumber min={1} max={10000} style={{ width: '100%' }} />
              </Form.Item>
            </Col>
            <Col span={6}>
              <Form.Item name="punish_window_sec" label={t('wafSettings.punishWindow')}>
                <InputNumber min={1} max={86400} style={{ width: '100%' }} />
              </Form.Item>
            </Col>
            <Col span={6}>
              <Form.Item name="punish_ban_seconds" label={t('wafSettings.punishBan')}>
                <InputNumber min={1} max={2592000} style={{ width: '100%' }} />
              </Form.Item>
            </Col>
          </Row>
          <Form.Item name="punish_permanent" label={t('wafSettings.punishPermanent')} valuePropName="checked" help={t('wafSettings.punishPermanentHelp')}>
            <Switch />
          </Form.Item>

          <Divider orientation="left">{t('wafSettings.blockPageSection')}</Divider>
          <Form.Item name="custom_block_page" label={t('wafSettings.customBlockPage')}>
            <Input.TextArea rows={6} placeholder="<html><body><h1>Access Denied</h1></body></html>" />
          </Form.Item>

          <Form.Item>
            <Button type="primary" htmlType="submit" icon={<SaveOutlined />} loading={loading}>
              {t('wafSettings.saveConfig')}
            </Button>
          </Form.Item>
        </Form>
      </Card>

      <Card title={t('wafSettings.punishList')} style={{ marginTop: 16 }}>
        <Space style={{ marginBottom: 12, flexWrap: 'wrap' }} wrap>
          <Input
            placeholder={t('wafSettings.punishManualPlaceholder')}
            value={punishIP}
            onChange={(e) => setPunishIP(e.target.value)}
            style={{ width: 260 }}
          />
          <Select
            value={punishPermanent ? 'perm' : 'temp'}
            onChange={(v) => setPunishPermanent(v === 'perm')}
            style={{ width: 120 }}
            options={[
              { value: 'temp', label: t('wafSettings.punishBan') },
              { value: 'perm', label: t('wafSettings.punishPermanentTag') },
            ]}
          />
          {!punishPermanent && (
            <InputNumber
              min={1}
              max={2592000}
              value={punishSeconds}
              onChange={(v) => setPunishSeconds(v || 60)}
              addonAfter="s"
            />
          )}
          <Button type="primary" onClick={handleAddPunishment} loading={punishBusy} disabled={!punishIP.trim()}>
            {t('wafSettings.punishManualAdd')}
          </Button>
        </Space>
        <Table
          rowKey="ip"
          size="small"
          pagination={false}
          dataSource={punishments}
          locale={{ emptyText: t('wafSettings.punishEmpty') }}
          columns={[
            { title: t('wafSettings.punishIP'), dataIndex: 'ip', key: 'ip' },
            {
              title: t('wafSettings.punishRemaining'), dataIndex: 'remaining_seconds', key: 'remaining_seconds',
              render: (v: number, record: any) => (record.permanent ? <Tag color="red">{t('wafSettings.punishPermanentTag')}</Tag> : `${v}s`),
            },
            { title: t('wafSettings.punishReason'), dataIndex: 'reason', key: 'reason' },
            {
              title: '', key: 'op',
              render: (_: any, record: any) => (
                <Popconfirm title={`${t('wafSettings.punishUnban')} ${record.ip}?`} onConfirm={() => handleUnban(record.ip)}>
                  <Button size="small" danger>{t('wafSettings.punishUnban')}</Button>
                </Popconfirm>
              ),
            },
          ]}
        />
      </Card>
    </div>
  );
};

export default WAFSettings;
