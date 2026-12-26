import { useEffect, useState } from 'react';
import { Events, System, Window } from '@wailsio/runtime';
import { usePrefs } from '../i18n';
import { CloseIcon, MaximiseIcon, MinimiseIcon, RestoreIcon } from './Icons';

/**
 * 是否需要前端绘制窗口控制按钮（Windows / Linux 无边框窗口；macOS 使用系统原生红绿灯）。
 */
export function needsCustomWindowControls(): boolean {
  try {
    if (System.IsWindows() || System.IsLinux()) return true;
    if (System.IsMac()) return false;
  } catch {
    // 浏览器预览等非 Wails 环境下回退到 UA 判断
  }
  const ua = typeof navigator !== 'undefined' ? navigator.userAgent : '';
  return /Windows|Linux/.test(ua) && !/Macintosh/.test(ua) && !/Android/.test(ua);
}

/**
 * Windows / Linux 窗口控制按钮：最小化、最大化/还原、关闭。
 * 点击调用 Wails 原生窗口方法（底层为系统 WM_SYSCOMMAND / gtk_window_* 调用）。
 */
export default function WindowControls() {
  const { t } = usePrefs();
  const [maximised, setMaximised] = useState(false);

  useEffect(() => {
    let cancelled = false;
    const syncState = () => {
      Window.IsMaximised()
        .then((v) => { if (!cancelled) setMaximised(v); })
        .catch(() => {});
    };
    syncState();

    const offFns = [
      Events.On('windows:WindowMaximise', () => { if (!cancelled) setMaximised(true); }),
      Events.On('windows:WindowUnMaximise', () => { if (!cancelled) setMaximised(false); }),
      Events.On('common:WindowMaximise', () => { if (!cancelled) setMaximised(true); }),
      Events.On('common:WindowUnMaximise', () => { if (!cancelled) setMaximised(false); }),
    ];
    window.addEventListener('resize', syncState);
    return () => {
      cancelled = true;
      offFns.forEach((off) => { try { off(); } catch { /* ignore */ } });
      window.removeEventListener('resize', syncState);
    };
  }, []);

  const handle = (fn: () => Promise<void>) => {
    fn().catch(() => {});
  };

  return (
    <div className="win-controls" role="group" aria-label="window-controls">
      <button type="button" className="win-btn" title={t('win.minimise')} onClick={() => handle(() => Window.Minimise())}>
        <MinimiseIcon size={14} />
      </button>
      <button
        type="button"
        className="win-btn"
        title={maximised ? t('win.restore') : t('win.maximise')}
        onClick={() => handle(() => Window.ToggleMaximise())}
      >
        {maximised ? <RestoreIcon size={14} /> : <MaximiseIcon size={14} />}
      </button>
      <button type="button" className="win-btn win-btn-close" title={t('win.close')} onClick={() => handle(() => Window.Close())}>
        <CloseIcon size={14} />
      </button>
    </div>
  );
}
