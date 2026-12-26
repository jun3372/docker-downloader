#!/usr/bin/env bash
# 生成 macOS .app 应用包与 .dmg 安装镜像（.dmg 需在 macOS 上生成）
# 前置: scripts/build-binaries.sh macos 已产出对应架构二进制
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

WAILS3="${WAILS3:-wails3}"
RELEASE_DIR="${RELEASE_DIR:-bin/release}"
MACOS_ARCHES="${MACOS_ARCHES:-arm64 amd64}"
APP_NAME="${APP_NAME:-Docker 镜像下载器}"
APP_VERSION="${APP_VERSION:-0.0.1}"
# CFBundleVersion 仅接受数字与点分版本，预发布后缀仅体现在产物文件名中
BUNDLE_VERSION="$(printf '%s' "$APP_VERSION" | sed -E 's/[^0-9.].*$//')"
case "$BUNDLE_VERSION" in ''|*..*) BUNDLE_VERSION="0.0.1" ;; esac

OUT_DIR="$RELEASE_DIR/macos"
mkdir -p "$OUT_DIR"
WORK_DIR="$(mktemp -d "$RELEASE_DIR/.dmg-work-XXXXXX")"
trap 'rm -rf "$WORK_DIR"' EXIT

make_bundle() {
  local label="$1" arch_bin="$2"
  [ -f "$arch_bin" ] || { echo "找不到二进制: ${arch_bin}，请先执行 make build-macos" >&2; exit 1; }

  local app_dir="$OUT_DIR/${APP_NAME}-${label}.app"
  rm -rf "$app_dir"
  mkdir -p "$app_dir/Contents/MacOS" "$app_dir/Contents/Resources"
  cp "$arch_bin" "$app_dir/Contents/MacOS/$APP_NAME"
  chmod 0755 "$app_dir/Contents/MacOS/$APP_NAME"
  cp build/darwin/icons.icns "$app_dir/Contents/Resources/icons.icns"
  [ -f build/darwin/Assets.car ] && cp build/darwin/Assets.car "$app_dir/Contents/Resources/Assets.car"
  cp build/darwin/Info.plist "$app_dir/Contents/Info.plist"
  # 同步 Info.plist 中的版本号
  perl -0pi -e 's{(<key>CFBundleVersion</key>\s*<string>)[^<]*(</string>)}{${1}'"$BUNDLE_VERSION"'${2}}; s{(<key>CFBundleShortVersionString</key>\s*<string>)[^<]*(</string>)}{${1}'"$BUNDLE_VERSION"'${2}}' \
    "$app_dir/Contents/Info.plist" 2>/dev/null || true

  if [ "$(uname -s)" = "Darwin" ]; then
    xattr -cr "$app_dir" 2>/dev/null || true
    codesign --force --deep --sign - "$app_dir"
    codesign --verify --deep --strict "$app_dir"
  else
    echo "提示: 非 macOS 主机，跳过 .app 签名"
  fi
  echo "已生成应用包: $app_dir"

  if [ "$(uname -s)" != "Darwin" ]; then
    echo "提示: DMG 镜像依赖 macOS hdiutil，非 macOS 主机跳过 DMG 生成" >&2
    return 0
  fi

  # wails3 的 dmg 打包器要求 <out>/<name>.app 存在
  local dmg_stage="$WORK_DIR/$label"
  mkdir -p "$dmg_stage"
  cp -R "$app_dir" "$dmg_stage/${APP_NAME}.app"
  echo "==> 生成 macOS/$label DMG 安装镜像"
  if ! "$WAILS3" tool package --format dmg --name "$APP_NAME" --out "$dmg_stage" \
    --background "build/darwin/dmg-background.png" \
    --volume-icon "build/darwin/icons.icns" \
    --file-icon "build/darwin/dmg-file-icon.icns" \
    --window-width 540 --window-height 380 \
    --icon-size 96 --app-position "151,164" --applications-position "389,164"; then
    echo "错误: DMG 生成失败。" >&2
    echo "  若报错为 'hdiutil: create failed - 设备未配置'，说明当前终端环境限制了磁盘映像设备（例如沙箱环境），请在系统普通终端中重试 make package-macos。" >&2
    exit 1
  fi

  local dmg_file=""
  for f in "$dmg_stage"/*.dmg; do [ -f "$f" ] && dmg_file="$f" && break; done
  if [ -z "$dmg_file" ]; then
    echo "错误: 未在 $dmg_stage 找到生成的 DMG 文件" >&2
    exit 1
  fi
  mv "$dmg_file" "$OUT_DIR/docker-downloader-${APP_VERSION}-${label}.dmg"
  rm -rf "$dmg_stage"
  echo "已生成安装镜像: $OUT_DIR/docker-downloader-${APP_VERSION}-${label}.dmg"
}

mkdir -p "$OUT_DIR"
done_list=" "
for a in $MACOS_ARCHES; do
  case " $done_list " in *" $a "*) continue ;; esac
  done_list="$done_list$a "
  make_bundle "$a" "$OUT_DIR/docker-downloader-$a"
done
