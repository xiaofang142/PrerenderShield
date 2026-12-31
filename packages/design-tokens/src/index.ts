/**
 * Prerender Shield — 共享设计令牌（单一数据源）
 * 官网 (Vue) 与管理后台 (React/AntD) 通过 Vite alias 引用本文件
 * 数值来源：官网 main.css 现有变量 + 后台 themes.ts 现有 token，保证视觉零回归
 */

export const colors = {
  // Layer 1: 中性底色（暗色主题，官网现状）
  bgFrame: 'hsl(220, 15%, 7%)',
  bgPage: 'hsl(220, 13%, 11%)',
  bgCard: 'hsl(220, 11%, 15%)',
  bgElevated: 'hsl(220, 10%, 19%)',
  borderDefault: 'hsl(220, 10%, 22%)',
  borderSubtle: 'hsl(220, 12%, 18%)',

  textPrimary: 'hsl(220, 10%, 93%)',
  textSecondary: 'hsl(220, 8%, 65%)',
  textTertiary: 'hsl(220, 6%, 45%)',

  // Layer 2: 功能色（青蓝主色，非 AI 紫）
  accent: 'hsl(195, 55%, 50%)',
  accentHover: 'hsl(195, 55%, 42%)',
  accentDim: 'hsl(195, 30%, 25%)',
  accentBlue: 'hsl(215, 50%, 55%)',
  accentRed: 'hsl(0, 55%, 50%)',
  accentGreen: 'hsl(145, 40%, 45%)',

  success: 'hsl(145, 40%, 45%)',
  warning: 'hsl(38, 70%, 50%)',
  error: 'hsl(0, 55%, 50%)',
  info: 'hsl(215, 50%, 55%)',
} as const;

/** Ant Design 明色主题映射（后台 light 模式现状） */
export const antdLight = {
  colorPrimary: '#2f855a',
  colorPrimaryHover: '#389e6d',
  colorPrimaryActive: '#1d684f',
  colorBgLayout: '#ffffff',
  colorBgContainer: '#ffffff',
  colorBgElevated: '#ffffff',
  colorTextPrimary: '#000000',
  colorTextSecondary: '#666666',
  colorTextTertiary: '#999999',
  colorBorder: '#e8e8e8',
  colorSplit: '#e8e8e8',
} as const;

/** Ant Design 暗色主题映射（后台 dark 模式现状） */
export const antdDark = {
  colorPrimary: '#52c41a',
  colorPrimaryHover: '#73d13d',
  colorPrimaryActive: '#389e0d',
  colorBgLayout: '#141414',
  colorBgContainer: '#1f1f1f',
  colorBgElevated: '#262626',
  colorTextPrimary: '#ffffff',
  colorTextSecondary: '#bfbfbf',
  colorTextTertiary: '#8c8c8c',
  colorBorder: '#424242',
  colorSplit: '#424242',
} as const;

export const typography = {
  fontFamily:
    "'Plus Jakarta Sans', system-ui, sans-serif",
  fontFamilyMono: "'JetBrains Mono', 'Fira Code', monospace",
  fontSizeBase: 15,
  fontSizeSm: 13,
  fontSizeXs: 12,
  lineHeightBody: 1.7,
  lineHeightTight: 1.4,
  headingWeight: 700,
  h1: { size: '1.75rem', weight: 700, tracking: '-0.02em' },
  h2: { size: '1.35rem', weight: 600, tracking: '-0.01em' },
  h3: { size: '1.1rem', weight: 600 },
  h4: { size: '1rem', weight: 500 },
} as const;

export const spacing = {
  xs: 4,
  sm: 8,
  md: 16,
  lg: 24,
  xl: 32,
  xxl: 48,
  sectionGap: 64,
  containerMax: 1200,
  containerPad: 24,
  containerPadMobile: 16,
} as const;

export const radii = {
  sm: 3,
  md: 6,
  lg: 8,
  pill: 999,
} as const;

export const shadows = {
  card: '0 2px 8px rgba(0, 0, 0, 0.1)',
  cardDark: '0 2px 8px rgba(0, 0, 0, 0.3)',
  elevated: '0 8px 24px rgba(0, 0, 0, 0.25)',
} as const;

export const breakpoints = {
  mobile: 768,
  tablet: 1024,
  desktop: 1280,
} as const;

export const transitions = {
  fast: '0.15s ease',
  base: '0.2s ease',
  slow: '0.3s cubic-bezier(0.16, 1, 0.3, 1)',
} as const;

/** z-index 分层规范（禁止页面内随意 z-index） */
export const zIndex = {
  base: 0,
  sticky: 100,
  dropdown: 1000,
  modal: 1050,
  popover: 1060,
  tooltip: 1070,
  toast: 1080,
} as const;

/** 轮询间隔统一规范 */
export const pollingIntervals = {
  realtime: 10_000,
  dashboard: 30_000,
  background: 60_000,
} as const;

export type TokensColor = typeof colors;
export type TokensSpacing = typeof spacing;
