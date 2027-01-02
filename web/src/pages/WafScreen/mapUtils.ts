import { useEffect, useState } from 'react'
import echarts from '../../components/charts/echarts'

let mapsPromise: Promise<void> | null = null

/** 注册世界地图与中国地图（全局只加载一次） */
export function ensureMapsRegistered(): Promise<void> {
  if (mapsPromise) return mapsPromise
  mapsPromise = (async () => {
    const fetchJson = async (url: string) => {
      const res = await fetch(url)
      if (!res.ok) throw new Error(`failed to load ${url}: ${res.status}`)
      return res.json()
    }
    const [world, china] = await Promise.all([
      fetchJson('/maps/world.json').catch(() => null),
      fetchJson('/maps/china.json').catch(() => null),
    ])
    if (world) {
      try {
        echarts.registerMap('world', world)
      } catch (e) {
        console.warn('register world map failed', e)
      }
    }
    if (china) {
      try {
        echarts.registerMap('china', china)
      } catch (e) {
        console.warn('register china map failed', e)
      }
    }
  })()
  return mapsPromise
}

/** 地图数据就绪标记 */
export function useMapsReady(): { ready: boolean; error: string } {
  const [ready, setReady] = useState(false)
  const [error, setError] = useState('')
  useEffect(() => {
    let alive = true
    ensureMapsRegistered()
      .then(() => {
        if (alive) setReady(true)
      })
      .catch((e) => {
        if (alive) setError(String(e?.message || e))
      })
    return () => {
      alive = false
    }
  }, [])
  return { ready, error }
}

// ECharts world.json 名称与后端国家名不一致时的归一化映射
const WORLD_NAME_ALIAS: Record<string, string> = {
  'South Korea': 'Korea',
  'Korea, Republic of': 'Korea',
  'Republic of Korea': 'Korea',
  "Korea, Democratic People's Republic of": 'Dem. Rep. Korea',
  'North Korea': 'Dem. Rep. Korea',
  'Czech Republic': 'Czech Rep.',
  'Czechia': 'Czech Rep.',
  'Congo, Democratic Republic of the': 'Dem. Rep. Congo',
  'Democratic Republic of the Congo': 'Dem. Rep. Congo',
  'Bosnia and Herzegovina': 'Bosnia and Herz.',
  'Dominican Republic': 'Dominican Rep.',
  'United Republic of Tanzania': 'Tanzania',
  'Macedonia, the former Yugoslav Republic of': 'Macedonia',
  'North Macedonia': 'Macedonia',
  'U.S. Virgin Islands': 'U.S. Virgin Is.',
  'British Virgin Islands': 'British Virgin Is.',
  'Central African Republic': 'Central African Rep.',
  'Equatorial Guinea': 'Eq. Guinea',
  'South Sudan': 'S. Sudan',
  'Western Sahara': 'W. Sahara',
  'Solomon Islands': 'Solomon Is.',
  'Falkland Islands': 'Falkland Is.',
  'French Southern and Antarctic Lands': 'Fr. S. Antarctic Lands',
}

export function normalizeWorldName(name: string, code?: string): string {
  if (!name) return name
  if (WORLD_NAME_ALIAS[name]) return WORLD_NAME_ALIAS[name]
  if (code === 'KR') return 'Korea'
  if (code === 'KP') return 'Dem. Rep. Korea'
  if (code === 'CZ') return 'Czech Rep.'
  if (code === 'CD') return 'Dem. Rep. Congo'
  if (code === 'BA') return 'Bosnia and Herz.'
  if (code === 'DO') return 'Dominican Rep.'
  if (code === 'TZ') return 'Tanzania'
  if (code === 'MK') return 'Macedonia'
  return name
}


// 常见中国省份/城市英文名 → 中文（用于中文界面展示「中国-江苏」）
const CN_CITY_ZH: Record<string, string> = {
  beijing: '北京', tianjin: '天津', shanghai: '上海', chongqing: '重庆',
  hebei: '河北', shanxi: '山西', liaoning: '辽宁', jilin: '吉林', heilongjiang: '黑龙江',
  jiangsu: '江苏', zhejiang: '浙江', anhui: '安徽', fujian: '福建', jiangxi: '江西',
  shandong: '山东', henan: '河南', hubei: '湖北', hunan: '湖南', guangdong: '广东',
  hainan: '海南', sichuan: '四川', guizhou: '贵州', yunnan: '云南', shaanxi: '陕西',
  gansu: '甘肃', qinghai: '青海', taiwan: '台湾', 'inner mongolia': '内蒙古',
  guangxi: '广西', tibet: '西藏', xizang: '西藏', ningxia: '宁夏', xinjiang: '新疆',
  'hong kong': '香港', macau: '澳门', macao: '澳门',
  nanjing: '江苏', suzhou: '江苏', hangzhou: '浙江', guangzhou: '广东', shenzhen: '广东',
  chengdu: '四川', wuhan: '湖北', xian: "陕西", jinan: '山东', qingdao: '山东',
  zhengzhou: '河南', changsha: '湖南', fuzhou: '福建', xiamen: '福建', hefei: '安徽',
  shenyang: '辽宁', dalian: '辽宁', harbin: '黑龙江', changchun: '吉林', kunming: '云南',
  guiyang: '贵州', nanning: '广西', haikou: '海南', lanzhou: '甘肃', xining: '青海',
  yinchuan: '宁夏', urumqi: '新疆', lhasa: '西藏', hohhot: '内蒙古', taiyuan: '山西',
  shijiazhuang: '河北', nanchang: '江西',
}

/** 中文界面下将中国省份/城市英文名转为中文 */
export function localizeCity(city: string, lang: string): string {
  if (!city) return ''
  if (!lang.startsWith('zh')) return city
  const key = city.trim().toLowerCase()
  return CN_CITY_ZH[key] || city
}

/** 将后端国家名转为本地化显示名（地图仍使用英文 key） */
export function localizeCountry(name: string, code: string | undefined, lang: string): string {
  const region = (code && code.length === 2 ? code : '').toUpperCase()
  if (region && region !== 'LOCAL') {
    try {
      const dn = new Intl.DisplayNames([lang || 'zh'], { type: 'region' })
      const localized = dn.of(region)
      if (localized && localized !== region) {
        if (lang.startsWith('zh')) {
          // 统一为中国官方简称
          const zhFix: Record<string, string> = {
            CN: '中国',
            HK: '中国香港',
            MO: '中国澳门',
            TW: '中国台湾',
          }
          if (zhFix[region]) return zhFix[region]
        }
        return localized
      }
    } catch {
      // ignore
    }
  }
  return name
}

/** 转义 ECharts tooltip HTML 片段中的动态值，防止日志/地理字段触发 XSS */
export function escapeHtml(v: unknown): string {
  return String(v ?? '').replace(/[&<>"']/g, (ch) => {
    switch (ch) {
      case '&': return '&amp;'
      case '<': return '&lt;'
      case '>': return '&gt;'
      case '"': return '&quot;'
      default: return '&#39;'
    }
  })
}

export function formatNumber(v: number | null | undefined): string {
  const n = Number(v || 0)
  return n.toLocaleString('en-US')
}

export function formatSigned(n: number): string {
  return n > 0 ? `+${n}` : `${n}`
}

/** 字节数自适应单位 */
export function formatBytes(bytes: number): { value: string; unit: string } {
  const b = Math.max(0, Number(bytes || 0))
  if (b < 1024) return { value: b.toFixed(0), unit: 'B' }
  if (b < 1024 * 1024) return { value: (b / 1024).toFixed(1), unit: 'KB' }
  if (b < 1024 * 1024 * 1024) return { value: (b / 1024 / 1024).toFixed(1), unit: 'MB' }
  return { value: (b / 1024 / 1024 / 1024).toFixed(2), unit: 'GB' }
}

export function formatRate(bytesPerSec: number): { value: string; unit: string } {
  const f = formatBytes(bytesPerSec)
  return { value: f.value, unit: `${f.unit}/s` }
}

export function formatDurationRate(v: number): string {
  const n = Number(v || 0)
  if (Number.isInteger(n)) return String(n)
  return n.toFixed(1)
}
