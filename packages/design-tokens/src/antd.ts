/**
 * Ant Design ConfigProvider 主题映射
 * 从共享 tokens 生成，替代 web/src/styles/themes.ts 的硬编码
 */
import { theme as antdTheme } from 'antd';
import type { ThemeConfig } from 'antd';
import { antdLight, antdDark, radii, shadows, typography } from './index';

const baseTokens = {
  borderRadius: radii.md,
  fontFamily: typography.fontFamily,
  fontSize: typography.fontSizeBase,
};

export const lightTheme: ThemeConfig = {
  algorithm: antdTheme.defaultAlgorithm,
  token: {
    ...baseTokens,
    colorPrimary: antdLight.colorPrimary,
    colorPrimaryHover: antdLight.colorPrimaryHover,
    colorPrimaryActive: antdLight.colorPrimaryActive,
    colorBgLayout: antdLight.colorBgLayout,
    colorBgContainer: antdLight.colorBgContainer,
    colorBgElevated: antdLight.colorBgElevated,
    colorText: antdLight.colorTextPrimary,
    colorTextSecondary: antdLight.colorTextSecondary,
    colorTextTertiary: antdLight.colorTextTertiary,
    colorBorder: antdLight.colorBorder,
    colorBorderSecondary: antdLight.colorSplit,
    boxShadow: shadows.card,
  },
  components: {
    Layout: {
      headerBg: antdLight.colorBgContainer,
      siderBg: antdLight.colorBgContainer,
      bodyBg: '#f5f5f5',
      triggerBg: antdLight.colorBgContainer,
    },
    Menu: {
      itemBg: antdLight.colorBgContainer,
      subMenuItemBg: antdLight.colorBgContainer,
    },
  },
};

export const darkTheme: ThemeConfig = {
  algorithm: antdTheme.darkAlgorithm,
  token: {
    ...baseTokens,
    colorPrimary: antdDark.colorPrimary,
    colorPrimaryHover: antdDark.colorPrimaryHover,
    colorPrimaryActive: antdDark.colorPrimaryActive,
    colorBgLayout: antdDark.colorBgLayout,
    colorBgContainer: antdDark.colorBgContainer,
    colorBgElevated: antdDark.colorBgElevated,
    colorText: antdDark.colorTextPrimary,
    colorTextSecondary: antdDark.colorTextSecondary,
    colorTextTertiary: antdDark.colorTextTertiary,
    colorBorder: antdDark.colorBorder,
    colorBorderSecondary: antdDark.colorSplit,
    boxShadow: shadows.cardDark,
  },
  components: {
    Layout: {
      headerBg: antdDark.colorBgContainer,
      siderBg: antdDark.colorBgContainer,
      bodyBg: antdDark.colorBgLayout,
      triggerBg: antdDark.colorBgContainer,
    },
    Menu: {
      itemBg: antdDark.colorBgContainer,
      subMenuItemBg: antdDark.colorBgContainer,
      darkItemBg: antdDark.colorBgContainer,
    },
  },
};

export const getAntdTheme = (isDark: boolean): ThemeConfig =>
  isDark ? darkTheme : lightTheme;
