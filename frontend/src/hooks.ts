import { useEffect, useRef } from 'react';

function prefersReducedMotion(): boolean {
  return typeof window !== 'undefined' && window.matchMedia('(prefers-reduced-motion: reduce)').matches;
}

/**
 * 监听 deps 变化（跳过首次挂载），在 ref 指向的元素上重放一次进入动画 class。
 * 动画结束（或兜底超时/依赖再次变化）后移除 class，使 transform 回到 none，
 * 不通过 key 重挂载子树，从而保留组件内部 state 与滚动位置。
 */
export function useReplayAnimation<T extends HTMLElement>(
  deps: readonly unknown[],
  className = 'th-anim-enter',
) {
  const ref = useRef<T | null>(null);
  const firstRef = useRef(true);

  useEffect(() => {
    if (firstRef.current) {
      firstRef.current = false;
      return;
    }
    const el = ref.current;
    if (!el || prefersReducedMotion()) return;

    el.classList.remove(className);
    void el.offsetWidth; // 强制 reflow 以便连续切换时也能重新触发 CSS 动画
    el.classList.add(className);

    const onEnd = (e: AnimationEvent) => {
      if (e.target === el) el.classList.remove(className);
    };
    const timer = window.setTimeout(() => {
      el.classList.remove(className);
    }, 420);

    el.addEventListener('animationend', onEnd);
    return () => {
      el.removeEventListener('animationend', onEnd);
      window.clearTimeout(timer);
      el.classList.remove(className);
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, deps);

  return ref;
}
