export function formatBytes(n: number | undefined): string {
  if (!n || n <= 0) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let idx = 0;
  let v = n;
  while (v >= 1024 && idx < units.length - 1) {
    v /= 1024;
    idx++;
  }
  if (idx === 0) return `${Math.round(v)} ${units[idx]}`;
  return `${v >= 100 ? v.toFixed(0) : v >= 10 ? v.toFixed(1) : v.toFixed(2)} ${units[idx]}`;
}

export function formatSpeed(bps: number | undefined): string {
  if (!bps || bps <= 0) return '0 B/s';
  return `${formatBytes(bps)}/s`;
}

function formatCompactValue(v: number): string {
  const raw = v >= 10 ? v.toFixed(1) : v.toFixed(2);
  return raw.replace(/\.00$/, '').replace(/(\.\d)0$/, '$1');
}

// formatBytesCompact 返回不带空格的紧凑大小（如 129.4MB、41KB），对齐参考截图样式。
export function formatBytesCompact(n: number | undefined): string {
  if (!n || n <= 0) return '0KB';
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let idx = 0;
  let v = n;
  while (v >= 1024 && idx < units.length - 1) {
    v /= 1024;
    idx++;
  }
  if (idx === 0) return `${Math.round(v)}B`;
  return `${formatCompactValue(v)}${units[idx]}`;
}

// formatSpeedParts 将速度拆分为数值与单位（如 { value: '5.6', unit: 'MB/s' }），便于大号数字 + 小号单位排版。
export function formatSpeedParts(bps: number | undefined): { value: string; unit: string } {
  if (!bps || bps <= 0) return { value: '0', unit: 'B/s' };
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  let idx = 0;
  let v = bps;
  while (v >= 1024 && idx < units.length - 1) {
    v /= 1024;
    idx++;
  }
  if (idx === 0) return { value: `${Math.round(v)}`, unit: 'B/s' };
  return { value: formatCompactValue(v), unit: `${units[idx]}/s` };
}

// formatDuration 将秒数格式化为 HH:MM:SS（用于「剩余 00:00:00」展示）。
export function formatDuration(seconds: number | undefined): string {
  const total = Math.max(0, Math.floor(seconds || 0));
  const h = Math.floor(total / 3600);
  const m = Math.floor((total % 3600) / 60);
  const s = total % 60;
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${pad(h)}:${pad(m)}:${pad(s)}`;
}

// formatDateTime 格式化为 YYYY/M/D HH:mm。
export function formatDateTime(unixSec: number | undefined): string {
  if (!unixSec) return '-';
  const d = new Date(unixSec * 1000);
  const hh = String(d.getHours()).padStart(2, '0');
  const mm = String(d.getMinutes()).padStart(2, '0');
  return `${d.getFullYear()}/${d.getMonth() + 1}/${d.getDate()} ${hh}:${mm}`;
}

export function baseName(p: string | undefined): string {
  if (!p) return '';
  const parts = p.split(/[\\/]/).filter(Boolean);
  return parts.length ? parts[parts.length - 1] : '';
}

export async function copyText(text: string): Promise<void> {
  try {
    if (navigator.clipboard && window.isSecureContext) {
      await navigator.clipboard.writeText(text);
      return;
    }
  } catch {
    // 回退 execCommand 方式
  }
  const ta = document.createElement('textarea');
  ta.value = text;
  ta.style.position = 'fixed';
  ta.style.opacity = '0';
  document.body.appendChild(ta);
  ta.focus();
  ta.select();
  try {
    document.execCommand('copy');
  } finally {
    document.body.removeChild(ta);
  }
}

export function statusKey(status: string): string {
  return `status.${status}`;
}

export function isActiveStatus(st: string): boolean {
  return st === 'queued' || st === 'resolving' || st === 'downloading' || st === 'packing';
}

export function getCreateSwitchPref(): boolean {
  try {
    return localStorage.getItem('app.switchOnCreate') !== 'false';
  } catch {
    return true;
  }
}

export function setCreateSwitchPref(v: boolean) {
  try {
    localStorage.setItem('app.switchOnCreate', v ? 'true' : 'false');
  } catch {
    // ignore
  }
}

export function isDownloadingCategory(st: string): boolean {
  return st !== 'completed' && st !== 'canceled';
}

// defaultTarFileName 生成默认 .tar 文件名，规则与后端 outputFileName 保持一致。
export function defaultTarFileName(imageRef: string, platforms: string[]): string {
  let ref = imageRef.trim().replace(/^https?:\/\//i, '');
  let tag = 'latest';
  const atIdx = ref.indexOf('@');
  if (atIdx >= 0) {
    tag = ref.slice(atIdx + 1).replace(/^sha256:/, '').slice(0, 12);
    ref = ref.slice(0, atIdx);
  } else {
    const lastSlash = ref.lastIndexOf('/');
    const lastColon = ref.lastIndexOf(':');
    if (lastColon > lastSlash) {
      tag = ref.slice(lastColon + 1) || 'latest';
      ref = ref.slice(0, lastColon);
    }
  }
  let parts = ref.split('/').filter(Boolean);
  if (parts.length > 1 && (parts[0].includes('.') || parts[0].includes(':') || parts[0] === 'localhost')) {
    parts = parts.slice(1);
  }
  if (parts[0] === 'library' && parts.length > 1) {
    parts = parts.slice(1);
  }
  const repoPart = (parts.join('/') || 'image').replace(/\//g, '_');
  const tagPart = tag.replace(/[:@/]/g, '_');
  const platPart = platforms.length === 1
    ? platforms[0].replace(/[\\/]/g, '-')
    : 'multi-arch';
  const name = `${repoPart}_${tagPart}_${platPart}.tar`;
  return name.replace(/[\\/\x00*?"<>|]/g, '_');
}

// defaultBundleTarFileName 与后端 bundleOutputFileName 保持一致：多镜像合并为 <repo>_<tag>_bundle_<N>.tar。
export function defaultBundleTarFileName(items: { ref: string; platforms: string[] }[]): string {
  if (items.length === 0) return 'images.tar';
  if (items.length === 1) return defaultTarFileName(items[0].ref, items[0].platforms);
  const first = items[0];
  let s = first.ref.trim().replace(/^https?:\/\//, '').replace(/\/$/, '');
  let tag = 'latest';
  const atIdx = s.lastIndexOf('@');
  if (atIdx >= 0) {
    tag = s.slice(atIdx + 1).replace(/^sha256:/, '').slice(0, 12);
    s = s.slice(0, atIdx);
  } else {
    const lastSlash = s.lastIndexOf('/');
    const lastColon = s.lastIndexOf(':');
    if (lastColon > lastSlash) {
      tag = s.slice(lastColon + 1) || 'latest';
      s = s.slice(0, lastColon);
    }
  }
  let parts = s.split('/').filter(Boolean);
  if (parts.length > 1 && (parts[0].includes('.') || parts[0].includes(':') || parts[0] === 'localhost')) {
    parts = parts.slice(1);
  }
  if (parts[0] === 'library' && parts.length > 1) {
    parts = parts.slice(1);
  }
  const repoPart = (parts.join('/') || 'image').replace(/\//g, '_');
  const tagPart = tag.replace(/[:@/]/g, '_');
  const clean = `${repoPart}_${tagPart}_bundle_${items.length}.tar`.replace(/[\\/\x00*?"<>|]/g, '_');
  return clean;
}

// splitImageRef 将镜像引用拆分为仓库地址与 Tag（无显式 Tag 时 tag 为空，hasExplicitTag 标记是否自带 Tag/digest）。
export function splitImageRef(ref: string): { repo: string; tag: string; hasExplicitTag: boolean } {
  const s = ref.trim();
  const atIdx = s.lastIndexOf('@');
  if (atIdx >= 0) {
    return { repo: s.slice(0, atIdx), tag: s.slice(atIdx + 1), hasExplicitTag: true };
  }
  const lastSlash = s.lastIndexOf('/');
  const lastColon = s.lastIndexOf(':');
  // 最后一个 '/' 之后才出现的 ':' 才是 tag 分隔符（排除 localhost:5000 端口）
  if (lastColon > lastSlash) {
    return { repo: s.slice(0, lastColon), tag: s.slice(lastColon + 1), hasExplicitTag: true };
  }
  return { repo: s, tag: '', hasExplicitTag: false };
}

// composeImageRef 合并地址与 Tag 输入框的值：
// - tag 非空时优先使用 tag（若地址里已含 :tag 则覆盖它），digest 前缀 sha256: 用 '@' 拼接；
// - tag 为空时原样返回地址（保留地址自带的 tag 或使用仓库默认 latest）。
export function composeImageRef(repo: string, tag: string): string {
  const r = repo.trim();
  const t = tag.trim();
  if (!r || !t) return r;
  const parts = splitImageRef(r);
  if (parts.hasExplicitTag) {
    if (parts.repo.includes('@')) return r; // digest 原引用保持不变
    return `${parts.repo}:${t}`;
  }
  if (t.startsWith('sha256:')) return `${r}@${t}`;
  return `${r}:${t}`;
}
