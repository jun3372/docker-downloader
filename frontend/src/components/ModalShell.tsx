import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useRef,
  useState,
  type ReactNode,
} from 'react';
import { usePrefs } from '../i18n';
import { CloseIcon } from './Icons';

export const MODAL_EXIT_MS = 200;
export const DRAWER_EXIT_MS = 240;

function prefersReducedMotion(): boolean {
  return typeof window !== 'undefined' && window.matchMedia('(prefers-reduced-motion: reduce)').matches;
}

/**
 * 延迟关闭 Hook：调用 requestClose 后先进入 closing 状态播放退场动画，
 * 动画结束后再调用最新的 onClose；系统开启「减少动态效果」时立即关闭。
 */
export function useDelayedClose(onClose: () => void, duration = MODAL_EXIT_MS, closeDisabled = false) {
  const [closing, setClosing] = useState(false);
  const closingRef = useRef(false);
  const timerRef = useRef<number | null>(null);
  const latestRef = useRef({ onClose, duration, closeDisabled });
  latestRef.current = { onClose, duration, closeDisabled };

  const requestClose = useCallback(() => {
    if (closingRef.current || latestRef.current.closeDisabled) return;
    closingRef.current = true;
    const delay = prefersReducedMotion() ? 0 : latestRef.current.duration;
    if (delay <= 0) {
      latestRef.current.onClose();
      return;
    }
    setClosing(true);
    timerRef.current = window.setTimeout(() => {
      timerRef.current = null;
      latestRef.current.onClose();
    }, delay);
  }, []);

  useEffect(() => {
    return () => {
      if (timerRef.current !== null) window.clearTimeout(timerRef.current);
    };
  }, []);

  return { closing, requestClose };
}

/* ---------- 全局 Overlay 栈：Esc 只作用于最上层弹窗 / 抽屉 ---------- */

interface StackEntry {
  token: symbol;
  requestClose: () => void;
}

const overlayStack: StackEntry[] = [];
let escBound = false;
let zSeed = 1000;

function ensureEscHandler() {
  if (escBound || typeof window === 'undefined') return;
  escBound = true;
  window.addEventListener(
    'keydown',
    (e: KeyboardEvent) => {
      if (overlayStack.length === 0) return;
      if (e.key === 'Escape') {
        e.preventDefault();
        e.stopPropagation();
        overlayStack[overlayStack.length - 1].requestClose();
      } else if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'a') {
        // 阻止弹窗打开时穿透触发底层列表的全选（输入框自身的全选保留）
        const tag = (e.target as HTMLElement | null)?.tagName;
        if (tag !== 'INPUT' && tag !== 'TEXTAREA') e.stopPropagation();
      }
    },
    true,
  );
}

/** 把当前 Overlay（ModalShell 或详情抽屉）注册进全局 Esc 栈，卸载时自动出栈 */
export function useOverlayStack(requestClose: () => void) {
  const cbRef = useRef(requestClose);
  cbRef.current = requestClose;

  useEffect(() => {
    ensureEscHandler();
    const token = Symbol('overlay');
    overlayStack.push({ token, requestClose: () => cbRef.current() });
    return () => {
      const idx = overlayStack.findIndex((it) => it.token === token);
      if (idx >= 0) overlayStack.splice(idx, 1);
    };
  }, []);
}

const ModalCloseContext = createContext<() => void>(() => {});

/** 在 ModalShell 内部封装的子组件（如独立确认内容组件）中获取带动画的关闭函数 */
export function useModalClose(): () => void {
  return useContext(ModalCloseContext);
}

type ContentOrRender = ReactNode | ((requestClose: () => void) => ReactNode);

export interface ModalShellProps {
  title: ReactNode;
  onClose: () => void;
  closeDisabled?: boolean;
  size?: 'sm' | 'md' | 'lg' | 'xl';
  className?: string;
  bodyClassName?: string;
  footerClassName?: string;
  /** 渲染在标题栏与滚动内容区之间（如步骤指示条 .th-steps） */
  headerBottom?: ReactNode;
  /** 可传 ReactNode 或 (requestClose) => ReactNode，确保取消按钮拿到当前外壳的退场关闭函数 */
  footer?: ContentOrRender;
  children: ContentOrRender;
}

function renderContent(content: ContentOrRender, close: () => void): ReactNode {
  return typeof content === 'function' ? (content as (c: () => void) => ReactNode)(close) : content;
}

export default function ModalShell({
  title,
  onClose,
  closeDisabled = false,
  size = 'md',
  className,
  bodyClassName,
  footerClassName,
  headerBottom,
  footer,
  children,
}: ModalShellProps) {
  const { t } = usePrefs();
  const { closing, requestClose } = useDelayedClose(onClose, MODAL_EXIT_MS, closeDisabled);
  useOverlayStack(requestClose);
  const [zIndex] = useState(() => ++zSeed);

  const modalCls = [
    'th-modal',
    `th-modal-${size}`,
    className,
    closing ? 'is-closing' : '',
  ].filter(Boolean).join(' ');

  const maskCls = ['th-modal-mask', closing ? 'is-closing' : ''].filter(Boolean).join(' ');

  return (
    <ModalCloseContext.Provider value={requestClose}>
      <div
        className={maskCls}
        style={{ zIndex }}
        onMouseDown={(e) => {
          if (e.target === e.currentTarget) requestClose();
        }}
      >
        <div
          className={modalCls}
          role="dialog"
          aria-modal="true"
          onMouseDown={(e) => e.stopPropagation()}
        >
          <div className="th-modal-header">
            <div className="th-modal-title">{title}</div>
            <button
              type="button"
              className="th-modal-close"
              onClick={requestClose}
              disabled={closeDisabled}
              title={t('btn.cancel')}
              aria-label={t('btn.cancel')}
            >
              <CloseIcon size={16} />
            </button>
          </div>
          {headerBottom}
          <div className={`th-modal-body${bodyClassName ? ' ' + bodyClassName : ''}`}>
            {renderContent(children, requestClose)}
          </div>
          {footer && (
            <div className={`th-modal-footer${footerClassName ? ' ' + footerClassName : ''}`}>
              {renderContent(footer, requestClose)}
            </div>
          )}
        </div>
      </div>
    </ModalCloseContext.Provider>
  );
}
