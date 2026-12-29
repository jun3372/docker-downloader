import type { CSSProperties } from 'react';

export interface IconProps {
  size?: number;
  className?: string;
  style?: CSSProperties;
}

/**
 * 统一品牌图标：只保留鲸鱼方块图形（正方形 viewBox，原始比例居中，无右侧 docker 文字）。
 * size 为图标边长（px），填充 currentColor 以适配深浅主题。
 */
export function WhaleLogo({ size = 26, className, style }: IconProps) {
  return (
    <svg
      xmlns="http://www.w3.org/2000/svg"
      viewBox="0 0 1251.75 1251.75"
      width={size}
      height={size}
      fill="currentColor"
      className={className}
      style={style}
      aria-hidden="true"
      focusable="false"
    >
      <path transform="translate(0 248.545)" d="m1077.76 0c-75.81 0-137.27 61.46-137.27 137.27-.01-75.81-61.47-137.27-137.28-137.27h-173.98v110.51c0 84.77 68.72 153.49 153.49 153.49h86.97v82.26h-84.37c-131.59 0-238.28-106.66-238.28-238.25v-108.01h-323.58c-123.42 0-223.46 100.03-223.46 223.43v307.8c0 123.4 100.04 223.43 223.46 223.43h561.87c123.42 0 223.46-100.03 223.46-223.43v-267.23h89.46c84.77 0 153.49-68.72 153.49-153.49v-110.51z" />
    </svg>
  );
}

function strokeProps(size: number) {
  return {
    width: size,
    height: size,
    viewBox: '0 0 24 24',
    fill: 'none',
    stroke: 'currentColor',
    strokeWidth: 1.9,
    strokeLinecap: 'round' as const,
    strokeLinejoin: 'round' as const,
    'aria-hidden': true as const,
  };
}

export function DownloadTrayIcon({ size = 19, className }: IconProps) {
  return (
    <svg {...strokeProps(size)} className={className}>
      <path d="M12 3v12m0 0l-4.5-4.5M12 15l4.5-4.5" />
      <path d="M4 15v3a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-3" />
    </svg>
  );
}

export function CheckCircleIcon({ size = 18, className }: IconProps) {
  return (
    <svg {...strokeProps(size)} strokeWidth={1.8} className={className}>
      <circle cx="12" cy="12" r="8.5" />
      <path d="M8 12.3l2.6 2.6 5.4-5.4" />
    </svg>
  );
}

export function CompassIcon({ size = 18, className }: IconProps) {
  return (
    <svg {...strokeProps(size)} strokeWidth={1.8} className={className}>
      <circle cx="12" cy="12" r="8.5" />
      <path d="M15.5 8.5l-2 5-5 2 2-5z" />
    </svg>
  );
}

export function LangIcon({ size = 22, className }: IconProps) {
  return (
    <svg {...strokeProps(size)} strokeWidth={1.7} className={className}>
      <path d="M3 5h10M8 3v2M11 5c-.8 3.5-3 6.5-6 8.5" />
      <path d="M5.5 9c1.2 2 3.2 3.6 5.5 4.5" />
      <path d="M12.5 21l4-10 4 10M13.8 17.5h5.4" />
    </svg>
  );
}

export function MoonIcon({ size = 21, className }: IconProps) {
  return (
    <svg {...strokeProps(size)} strokeWidth={1.8} className={className}>
      <path d="M20 14.5A8.5 8.5 0 0 1 9.5 4 8.5 8.5 0 1 0 20 14.5z" />
    </svg>
  );
}

export function SunIcon({ size = 21, className }: IconProps) {
  return (
    <svg {...strokeProps(size)} strokeWidth={1.8} className={className}>
      <circle cx="12" cy="12" r="4" />
      <path d="M12 2.5v2M12 19.5v2M4.9 4.9l1.4 1.4M17.7 17.7l1.4 1.4M2.5 12h2M19.5 12h2M4.9 19.1l1.4-1.4M17.7 6.3l1.4-1.4" />
    </svg>
  );
}

export function GearIcon({ size = 21, className }: IconProps) {
  return (
    <svg {...strokeProps(size)} strokeWidth={1.8} className={className}>
      <circle cx="12" cy="12" r="3.2" />
      <path d="M19.4 15a1.7 1.7 0 0 0 .34 1.88l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.7 1.7 0 0 0-1.88-.34 1.7 1.7 0 0 0-1 1.56V21a2 2 0 1 1-4 0v-.09A1.7 1.7 0 0 0 9 19.36a1.7 1.7 0 0 0-1.88.34l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06A1.7 1.7 0 0 0 4.63 15a1.7 1.7 0 0 0-1.55-1H3a2 2 0 1 1 0-4h.09A1.7 1.7 0 0 0 4.64 9a1.7 1.7 0 0 0-.34-1.88l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06A1.7 1.7 0 0 0 9 4.63 1.7 1.7 0 0 0 10 3.09V3a2 2 0 1 1 4 0v.09a1.7 1.7 0 0 0 1 1.54 1.7 1.7 0 0 0 1.88-.34l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06A1.7 1.7 0 0 0 19.37 9 1.7 1.7 0 0 0 20.91 10H21a2 2 0 1 1 0 4h-.09a1.7 1.7 0 0 0-1.51 1z" />
    </svg>
  );
}

export function SearchIcon({ size = 19, className }: IconProps) {
  return (
    <svg {...strokeProps(size)} strokeWidth={2} className={className}>
      <circle cx="11" cy="11" r="7" />
      <path d="M20 20l-4.2-4.2" />
    </svg>
  );
}

export function PlayIcon({ size = 14, className }: IconProps) {
  return (
    <svg width={size} height={size} viewBox="0 0 24 24" fill="currentColor" className={className} aria-hidden="true">
      <path d="M8 5v14l11-7z" />
    </svg>
  );
}

export function PauseIcon({ size = 14, className }: IconProps) {
  return (
    <svg width={size} height={size} viewBox="0 0 24 24" fill="currentColor" className={className} aria-hidden="true">
      <rect x="6" y="5" width="4" height="14" rx="1" />
      <rect x="14" y="5" width="4" height="14" rx="1" />
    </svg>
  );
}

export function PauseLinesIcon({ size = 16, className }: IconProps) {
  return (
    <svg {...strokeProps(size)} strokeWidth={2} strokeLinecap="round" className={className}>
      <path d="M9 5.5v13M15 5.5v13" />
    </svg>
  );
}

export function SortIcon({ size = 14, className }: IconProps) {
  return (
    <svg {...strokeProps(size)} strokeWidth={2} className={className}>
      <path d="M4 7h10M4 12h7M4 17h4" />
      <path d="M17 5v14m0 0l-3-3m3 3l3-3" />
    </svg>
  );
}

export function FolderIcon({ size = 16, className }: IconProps) {
  return (
    <svg {...strokeProps(size)} strokeWidth={1.8} className={className}>
      <path d="M3 7a2 2 0 0 1 2-2h4.2l2 2H19a2 2 0 0 1 2 2v8.5a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V7z" />
    </svg>
  );
}

export function TrashIcon({ size = 14, className }: IconProps) {
  return (
    <svg {...strokeProps(size)} strokeWidth={2} className={className}>
      <path d="M4 7h16M9 7V4h6v3M6 7l1 13h10l1-13" />
    </svg>
  );
}

export function CloseIcon({ size = 16, className }: IconProps) {
  return (
    <svg {...strokeProps(size)} strokeWidth={2} className={className}>
      <path d="M6 6l12 12M18 6L6 18" />
    </svg>
  );
}

export function CheckIcon({ size = 14, className }: IconProps) {
  return (
    <svg {...strokeProps(size)} strokeWidth={2.4} className={className}>
      <path d="M5 12.5l4.5 4.5L19 7.5" />
    </svg>
  );
}

export function ChevronUpIcon({ size = 10, className }: IconProps) {
  return (
    <svg {...strokeProps(size)} strokeWidth={2.6} className={className}>
      <path d="M5 15l7-7 7 7" />
    </svg>
  );
}

export function ChevronDownIcon({ size = 10, className }: IconProps) {
  return (
    <svg {...strokeProps(size)} strokeWidth={2.6} className={className}>
      <path d="M5 9l7 7 7-7" />
    </svg>
  );
}

export function HexIcon({ size = 24, className }: IconProps) {
  return (
    <svg {...strokeProps(size)} strokeWidth={1.8} className={className}>
      <polygon points="12 2.5 20.2 7.2 20.2 16.8 12 21.5 3.8 16.8 3.8 7.2" />
      <circle cx="12" cy="12" r="3.2" />
    </svg>
  );
}

export function GlobeIcon({ size = 24, className }: IconProps) {
  return (
    <svg {...strokeProps(size)} strokeWidth={1.8} className={className}>
      <circle cx="12" cy="12" r="9" />
      <path d="M3 12h18M12 3c2.5 2.6 3.8 5.6 3.8 9s-1.3 6.4-3.8 9c-2.5-2.6-3.8-5.6-3.8-9s1.3-6.4 3.8-9z" />
    </svg>
  );
}

export function SlidersIcon({ size = 24, className }: IconProps) {
  return (
    <svg {...strokeProps(size)} strokeWidth={1.8} className={className}>
      <path d="M5 4v16M12 4v16M19 4v16" />
      <rect x="3" y="7" width="4" height="3" rx="1" fill="currentColor" />
      <rect x="10" y="13" width="4" height="3" rx="1" fill="currentColor" />
      <rect x="17" y="9" width="4" height="3" rx="1" fill="currentColor" />
    </svg>
  );
}

export function FilterIcon({ size = 15, className }: IconProps) {
  return (
    <svg {...strokeProps(size)} strokeWidth={1.8} className={className}>
      <path d="M4 5h16l-6.2 7.2v5.3l-3.6 1.8v-7.1L4 5z" />
    </svg>
  );
}

export function BroomIcon({ size = 15, className }: IconProps) {
  return (
    <svg {...strokeProps(size)} strokeWidth={1.7} className={className}>
      <path d="M5.93 3.43L10.88 8.38" />
      <path d="M9.61 10.78L13.28 7.11L22.33 11.91L14.41 19.83Z" />
      <path d="M9.04 10.22L12.72 6.54" />
      <path d="M11.16 12.9L15.4 8.66" />
      <path d="M13.85 14.74L16.46 17.36M15.55 13.05L18.16 15.66M17.24 11.35L19.86 13.96" />
    </svg>
  );
}

export function CopyIcon({ size = 16, className }: IconProps) {
  return (
    <svg {...strokeProps(size)} strokeWidth={1.7} className={className}>
      <rect x="8.5" y="8.5" width="11" height="11" rx="2" />
      <path d="M15.5 8.5V6a2 2 0 0 0-2-2H6a2 2 0 0 0-2 2v7.5a2 2 0 0 0 2 2h2.5" />
    </svg>
  );
}

export function FileIcon({ size = 16, className }: IconProps) {
  return (
    <svg {...strokeProps(size)} strokeWidth={1.7} className={className}>
      <path d="M14 3H6.5A1.5 1.5 0 0 0 5 4.5v15A1.5 1.5 0 0 0 6.5 21h11a1.5 1.5 0 0 0 1.5-1.5V8z" />
      <path d="M14 3v5h5" />
    </svg>
  );
}

export function UndoIcon({ size = 16, className }: IconProps) {
  return (
    <svg {...strokeProps(size)} strokeWidth={1.8} className={className}>
      <path d="M4 11a8 8 0 1 1 2.3 5.7M4 5.5V11h5.5" />
    </svg>
  );
}

export function HistoryIcon({ size = 18, className }: IconProps) {
  return (
    <svg {...strokeProps(size)} strokeWidth={1.8} className={className}>
      <path d="M3.5 12a8.5 8.5 0 1 0 2.5-6M3.5 4v4.5H8" />
      <path d="M12 7.5V12l3 2" />
    </svg>
  );
}

/** Windows / Linux 自定义无边框窗口控制图标（遵循系统风格的小号线条图标） */
export function MinimiseIcon({ size = 14, className }: IconProps) {
  return (
    <svg width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth={1.8} strokeLinecap="butt" className={className} aria-hidden="true">
      <path d="M4 12h16" />
    </svg>
  );
}

export function MaximiseIcon({ size = 14, className }: IconProps) {
  return (
    <svg width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth={1.8} className={className} aria-hidden="true">
      <rect x="5" y="5" width="14" height="14" />
    </svg>
  );
}

export function RestoreIcon({ size = 14, className }: IconProps) {
  return (
    <svg width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth={1.8} strokeLinejoin="miter" className={className} aria-hidden="true">
      <rect x="4" y="8" width="12" height="12" />
      <path d="M8 8V4h12v12h-4" />
    </svg>
  );
}

export function LayersIcon({ size = 18, className }: IconProps) {
  return (
    <svg {...strokeProps(size)} className={className}>
      <path d="M12 3l9 5-9 5-9-5 9-5z" />
      <path d="M3 12l9 5 9-5" />
      <path d="M3 16l9 5 9-5" />
    </svg>
  );
}

export function EditIcon({ size = 14, className }: IconProps) {
  return (
    <svg {...strokeProps(size)} className={className}>
      <path d="M12 20h9" />
      <path d="M16.5 3.5a2.1 2.1 0 0 1 3 3L7 19l-4 1 1-4L16.5 3.5z" />
    </svg>
  );
}

export function BackIcon({ size = 14, className }: IconProps) {
  return (
    <svg {...strokeProps(size)} className={className}>
      <path d="M19 12H5" />
      <path d="M11 18l-6-6 6-6" />
    </svg>
  );
}

export function MoreIcon({ size = 18, className }: IconProps) {
  return (
    <svg width={size} height={size} viewBox="0 0 24 24" fill="currentColor" className={className} aria-hidden="true">
      <circle cx="5.5" cy="12" r="1.7" />
      <circle cx="12" cy="12" r="1.7" />
      <circle cx="18.5" cy="12" r="1.7" />
    </svg>
  );
}

export function ArrowDownIcon({ size = 18, className }: IconProps) {
  return (
    <svg {...strokeProps(size)} strokeWidth={2} className={className}>
      <path d="M12 4v15m0 0l-6-6m6 6l6-6" />
    </svg>
  );
}

export function InfoIcon({ size = 16, className }: IconProps) {
  return (
    <svg {...strokeProps(size)} strokeWidth={1.8} className={className}>
      <circle cx="12" cy="12" r="8.5" />
      <path d="M12 11v5M12 7.8h.01" />
    </svg>
  );
}

/** 仿桌面下载器的扩展名徽标：白色圆角文件块 + 顶部蓝色弧条 + TAR 字样 */
export function TarFileIcon({ size = 48, className }: IconProps) {
  return (
    <svg
      width={size}
      height={size * (52 / 48)}
      viewBox="0 0 48 52"
      className={className}
      aria-hidden="true"
      focusable="false"
    >
      <rect x="2" y="4.5" width="44" height="46" rx="10" fill="rgba(22, 119, 255, 0.08)" />
      <rect x="2" y="2.5" width="44" height="46" rx="10" fill="#ffffff" stroke="rgba(27, 139, 255, 0.14)" strokeWidth="1" />
      <path d="M6 16.5c5.5-5.6 30.5-5.6 36 0l-1.2 3.2c-5.2-4.6-27.4-4.6-32.6 0z" fill="#1fa2ff" />
      <text
        x="24"
        y="38.5"
        textAnchor="middle"
        fill="#1b8bff"
        fontSize="13.5"
        fontWeight="700"
        fontFamily="-apple-system, BlinkMacSystemFont, 'Segoe UI', sans-serif"
        letterSpacing="0.6"
      >
        TAR
      </text>
    </svg>
  );
}
