import { api, type ImageInspectResult, type PlatformInfo } from './api';

export interface ImageItem {
  ref: string;
  platforms: PlatformInfo[];
  selected: string[];
  defaultPlatform: string;
  usedMirror: string;
  error: string;
  querying: boolean;
}

export function inspectResultToItem(
  ref: string,
  res: ImageInspectResult | null,
  prevSelected?: string[],
): ImageItem {
  if (!res || !res.platforms || res.platforms.length === 0) {
    return { ref, platforms: [], selected: [], defaultPlatform: '', usedMirror: '', error: '', querying: false };
  }
  const valid = res.platforms.map((p) => p.platform);
  const def = res.defaultPlatform || valid[0] || '';
  const kept = (prevSelected ?? []).filter((p) => valid.includes(p));
  const nextSel = prevSelected
    ? kept.length > 0
      ? kept
      : def
        ? [def]
        : valid.slice(0, 1)
    : def
      ? [def]
      : valid.slice(0, 1);
  return {
    ref,
    platforms: res.platforms,
    selected: nextSel,
    defaultPlatform: def || valid[0],
    usedMirror: res.usedMirror || '',
    error: '',
    querying: false,
  };
}

type Translate = (key: string, vars?: Record<string, string | number>) => string;

// fetchInspectItem 查询单个镜像的平台列表，失败时返回带 error 的占位项而不抛异常。
export async function fetchInspectItem(ref: string, t: Translate, prevSelected?: string[]): Promise<ImageItem> {
  try {
    const res = await api.inspectImage(ref);
    if (!res || !res.platforms || res.platforms.length === 0) {
      throw new Error(t('newtask.errNoPlats'));
    }
    return inspectResultToItem(ref, res, prevSelected);
  } catch (e) {
    const msg = e instanceof Error ? e.message : String(e);
    return {
      ref,
      platforms: [],
      selected: [],
      defaultPlatform: '',
      usedMirror: '',
      error: msg || t('newtask.errInspect'),
      querying: false,
    };
  }
}

// mergeImageItems 将相同镜像地址合并为一项（平台取并集，供多服务共用同一镜像时使用）。
export function mergeImageItems(items: ImageItem[]): ImageItem[] {
  const out: ImageItem[] = [];
  const idxByRef = new Map<string, number>();
  for (const it of items) {
    const idx = idxByRef.get(it.ref);
    if (idx === undefined) {
      idxByRef.set(it.ref, out.length);
      out.push({ ...it, platforms: [...it.platforms], selected: [...it.selected] });
      continue;
    }
    const prev = out[idx];
    const known = new Map(prev.platforms.map((p) => [p.platform, p]));
    for (const p of it.platforms) {
      if (!known.has(p.platform)) known.set(p.platform, p);
    }
    const mergedPlats = Array.from(known.values());
    const sel = Array.from(new Set([...prev.selected, ...it.selected])).filter((p) =>
      mergedPlats.some((m) => m.platform === p),
    );
    out[idx] = {
      ...prev,
      platforms: mergedPlats.length > 0 ? mergedPlats : prev.platforms,
      selected: sel,
      error: prev.error || it.error,
      usedMirror: prev.usedMirror || it.usedMirror,
    };
  }
  return out;
}
