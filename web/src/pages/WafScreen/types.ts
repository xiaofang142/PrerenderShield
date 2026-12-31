// WAF 大屏前后端共享数据类型

export interface RangeInfo {
  key: string
  start: string
  end: string
}

export interface StatCompare {
  total: number
  prevTotal: number
  prevFullTotal: number
  deltaPercent: number
}

export interface OverviewSummary {
  requests: StatCompare
  malicious: StatCompare
}

export interface TrafficPoint {
  time: string
  timestamp: number
  total: number
  filtered: number
  blocked: number
  bytes: number
  ips: number
}

export interface RealtimePoint {
  timestamp: number
  time: string
  qps: number
  bytes: number
  requests: number
  blocked: number
}

export interface RealtimeSeries {
  current: number
  points: RealtimePoint[]
}

export interface RealtimeInfo {
  qps: RealtimeSeries
  bandwidth: RealtimeSeries
}

export interface AccessStats {
  pv: number
  uv: number
  ip: number
  pvDiff: number
  uvDiff: number
  ipDiff: number
}

export interface CountryStat {
  name: string
  value: number
  code?: string
}

export interface MapData {
  worldRequests: CountryStat[]
  worldAttacks: CountryStat[]
  chinaRequests: CountryStat[]
  chinaAttacks: CountryStat[]
}

export interface OverviewData {
  range: RangeInfo
  summary: OverviewSummary
  trafficSeries: TrafficPoint[]
  realtime: RealtimeInfo
  access: AccessStats
  map: MapData
  generatedAt: string
}

export interface BigStats {
  todayRequests: number
  maliciousRequests: number
  totalBlocked: number
  todayBlocked: number
}

export interface DayStats {
  date: string
  requests: number
  blocked: number
}

export interface BlockTypeStat {
  key: string
  value: number
  percent: number
}

export interface ArcPoint {
  name: string
  lng: number
  lat: number
}

export interface AttackArc {
  from: ArcPoint
  to: ArcPoint
  value: number
}

export interface AttackMapData {
  countries: CountryStat[]
  arcs: AttackArc[]
  target: ArcPoint
}

export interface DefenseItem {
  rank: number
  ip: string
  country: string
  countryCode: string
  city: string
  count: number
  lastTime: string
}

export interface AttackView {
  ip: string
  country: string
  countryCode: string
  city: string
  attackType: string
  domain: string
  siteId: string
  time: string
  path: string
  method: string
  ruleId: string
  reason: string
}

export interface BigScreenData {
  stats: BigStats
  trend7d: DayStats[]
  realtime: RealtimeInfo
  blockTypes: BlockTypeStat[]
  attackMap: AttackMapData
  realtimeDefense: DefenseItem[]
  latestAttack: AttackView | null
  generatedAt: string
}
