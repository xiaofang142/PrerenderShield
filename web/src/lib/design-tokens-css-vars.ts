/**
 * 将 design tokens 注入为 CSS 自定义属性（官网使用）
 * 在 main.ts 中调用 installTokens() 即可
 */
import {
  colors,
  typography,
  spacing,
  radii,
  shadows,
  transitions,
  zIndex,
} from './design-tokens-index';

function toKebab(key: string): string {
  return key.replace(/([a-z0-9])([A-Z])/g, '$1-$2').toLowerCase();
}

export function tokensToCssVars(prefix = 'ps'): string {
  const groups: Record<string, Record<string, string | number>> = {
    color: colors as unknown as Record<string, string>,
    font: { body: typography.fontFamily, mono: typography.fontFamilyMono },
    space: spacing as unknown as Record<string, number>,
    radius: radii as unknown as Record<string, number>,
    shadow: shadows as unknown as Record<string, string>,
    transition: transitions as unknown as Record<string, string>,
    z: zIndex as unknown as Record<string, number>,
  };

  // 长度类令牌（间距/圆角）以数字定义，注入 CSS 变量时需补充单位
  const lengthGroups = new Set(['space', 'radius']);

  const lines: string[] = [];
  for (const [group, values] of Object.entries(groups)) {
    for (const [key, value] of Object.entries(values)) {
      const formatted =
        typeof value === 'number' && lengthGroups.has(group) ? `${value}px` : String(value);
      lines.push(`--${prefix}-${group}-${toKebab(key)}: ${formatted};`);
    }
  }
  return lines.join('\n');
}

export function installTokens(styleTarget?: HTMLStyleElement): void {
  let styleEl = styleTarget ?? (document.getElementById('ps-design-tokens') as HTMLStyleElement | null);
  if (!styleEl) {
    styleEl = document.createElement('style');
    styleEl.id = 'ps-design-tokens';
    document.head.appendChild(styleEl);
  }
  styleEl.textContent = `:root {\n${tokensToCssVars()}\n}`;
}
