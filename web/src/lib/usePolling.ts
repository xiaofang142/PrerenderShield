/**
 * React 轮询 Hook：统一管理定时器生命周期
 * - 组件卸载自动清理
 * - immediate=true 时立即执行首次
 * - enabled=false 时暂停
 */
import { useEffect, useRef, useCallback } from 'react';

interface UsePollingOptions {
  /** 轮询间隔（毫秒） */
  interval: number;
  /** 是否立即执行一次 */
  immediate?: boolean;
  /** 是否启用轮询 */
  enabled?: boolean;
}

export function usePolling(callback: () => void | Promise<void>, options: UsePollingOptions): void {
  const { interval, immediate = true, enabled = true } = options;

  // 用 ref 存最新回调，避免 callback 变化导致 effect 重启
  const savedCallback = useRef(callback);
  useEffect(() => {
    savedCallback.current = callback;
  }, [callback]);

  const timerRef = useRef<ReturnType<typeof setInterval> | null>(null);

  const stop = useCallback(() => {
    if (timerRef.current !== null) {
      clearInterval(timerRef.current);
      timerRef.current = null;
    }
  }, []);

  useEffect(() => {
    if (!enabled) {
      stop();
      return;
    }

    if (immediate) {
      void savedCallback.current();
    }

    timerRef.current = setInterval(() => {
      void savedCallback.current();
    }, interval);

    return stop;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [interval, enabled, immediate]);

  // 页面不可见时暂停轮询（性能优化）
  useEffect(() => {
    if (typeof document === 'undefined') return;
    const handleVisibility = () => {
      if (document.hidden) {
        stop();
      } else if (enabled && timerRef.current === null) {
        if (immediate) void savedCallback.current();
        timerRef.current = setInterval(() => void savedCallback.current(), interval);
      }
    };
    document.addEventListener('visibilitychange', handleVisibility);
    return () => document.removeEventListener('visibilitychange', handleVisibility);
  }, [enabled, immediate, interval, stop]);
}
