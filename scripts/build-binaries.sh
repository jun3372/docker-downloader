#!/usr/bin/env bash
# 跨平台生产可执行程序构建脚本（前端产物与绑定需已由 Makefile 准备好）
# 用法: scripts/build-binaries.sh <macos|windows|linux>
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

GO="${GO:-go}"
WAILS3="${WAILS3:-wails3}"
RELEASE_DIR="${RELEASE_DIR:-bin/release}"
APP_VERSION="${APP_VERSION:-}"
MACOS_ARCHES="${MACOS_ARCHES:-arm64 amd64}"
WINDOWS_ARCHES="${WINDOWS_ARCHES:-amd64}"
LINUX_ARCHES="${LINUX_ARCHES:-amd64 arm64}"
# Linux 默认使用 purego（CGO_ENABLED=0）便于跨架构/跨系统编译；设为 0 切回 CGO
LINUX_PUREGO="${LINUX_PUREGO:-1}"

TARGET="${1:-}"
case "$TARGET" in
  macos|windows|linux) ;;
  *) echo "用法: $0 <macos|windows|linux>" >&2; exit 1 ;;
esac

common_go_flags=(-trimpath -buildvcs=false -ldflags="-w -s")

build_macos() {
  local out_dir="$RELEASE_DIR/macos"
  mkdir -p "$out_dir"
  local arches="$MACOS_ARCHES"
  local need_a=0 need_u=0
  for a in $arches; do
    case "$a" in
      universal) need_a=1; need_u=1 ;;
      arm64|amd64) ;;
      *) echo "不支持的 macOS 架构: ${a}（支持 arm64 / amd64 / universal）" >&2; exit 1 ;;
    esac
  done
  [ "$need_a" = "1" ] && arches="arm64 amd64"

  local build_arches=""
  for a in $arches; do
    case " $build_arches " in *" $a "*) continue ;; esac
    build_arches="$build_arches $a"
    echo "==> 构建 macOS/$a 可执行程序"
    local tags="production" cgo=1
    if [ "$(uname -s)" != "Darwin" ] || [ "${MACOS_PUREGO:-0}" = "1" ]; then
      tags="production,purego"
      cgo=0
    fi
    ( export GOOS=darwin GOARCH="$a" CGO_ENABLED="$cgo"
      export MACOSX_DEPLOYMENT_TARGET=12.0 CGO_CFLAGS="-mmacosx-version-min=12.0" CGO_LDFLAGS="-mmacosx-version-min=12.0"
      "$GO" build -tags "$tags" "${common_go_flags[@]}" -o "$out_dir/docker-downloader-$a" . )
  done

  if [ "$need_u" = "1" ]; then
    echo "==> 合并 macOS universal 可执行程序 (arm64 + amd64)"
    if [ "$(uname -s)" = "Darwin" ] && command -v lipo >/dev/null 2>&1; then
      lipo -create -output "$out_dir/docker-downloader-universal" \
        "$out_dir/docker-downloader-arm64" "$out_dir/docker-downloader-amd64"
    else
      "$WAILS3" tool lipo -output "$out_dir/docker-downloader-universal" \
        -input "$out_dir/docker-downloader-arm64" -input "$out_dir/docker-downloader-amd64"
    fi
  fi
}

WIN_TMP_INFO=""
cleanup_windows() {
  rm -f "$ROOT_DIR"/wails_windows_*.syso
  [ -n "$WIN_TMP_INFO" ] && rm -f "$WIN_TMP_INFO"
}

build_windows() {
  local out_dir="$RELEASE_DIR/windows"
  mkdir -p "$out_dir"
  WIN_TMP_INFO=""
  trap cleanup_windows EXIT
  local info_file="windows/info.json"
  if [ -n "$APP_VERSION" ] && [ -f "build/$info_file" ]; then
    # 将可执行文件属性版本同步为当前发布版本（纯数字 X.Y.Z 供 Windows 资源版本字段使用），不改动仓库原文件
    local win_ver
    win_ver="$(printf '%s' "$APP_VERSION" | sed -E 's/[^0-9.].*$//')"
    case "$win_ver" in ''|*..*) win_ver="0.0.1" ;; esac
    WIN_TMP_INFO="$(mktemp "${TMPDIR:-/tmp}/wails-info.XXXXXX")"
    awk -v v="$win_ver" '{
      if ($1 ~ /^"(file_version|product_version|FileVersion|ProductVersion)":/) {
        sub(/:[[:space:]]*"[^"]*"/, ": \"" v "\"")
      }
      print
    }' "build/$info_file" > "$WIN_TMP_INFO"
    info_file="$WIN_TMP_INFO"
    info_file="$(cd "$(dirname "$info_file")" && pwd)/$(basename "$info_file")"
  fi
  for arch in $WINDOWS_ARCHES; do
    case "$arch" in
      amd64|arm64) ;;
      *) echo "不支持的 Windows 架构: ${arch}（支持 amd64 / arm64）" >&2; exit 1 ;;
    esac
    echo "==> 构建 Windows/$arch 可执行程序"
    ( cd build && "$WAILS3" generate syso -arch "$arch" \
        -icon windows/icon.ico -manifest windows/wails.exe.manifest -info "$info_file" \
        -out "../wails_windows_${arch}.syso" )
    ( export GOOS=windows GOARCH="$arch" CGO_ENABLED=0
      "$GO" build -tags production "${common_go_flags[@]}" -ldflags="-w -s -H windowsgui" \
        -o "$out_dir/docker-downloader-$arch.exe" . )
    rm -f "$ROOT_DIR/wails_windows_${arch}.syso"
  done
}

build_linux() {
  local out_dir="$RELEASE_DIR/linux"
  mkdir -p "$out_dir"
  for arch in $LINUX_ARCHES; do
    case "$arch" in
      amd64|arm64) ;;
      *) echo "不支持的 Linux 架构: ${arch}（支持 amd64 / arm64）" >&2; exit 1 ;;
    esac
    echo "==> 构建 Linux/$arch 可执行程序 (purego=$LINUX_PUREGO)"
    if [ "$LINUX_PUREGO" = "1" ]; then
      ( export GOOS=linux GOARCH="$arch" CGO_ENABLED=0
        "$GO" build -tags "production,purego" "${common_go_flags[@]}" \
          -o "$out_dir/docker-downloader-$arch" . )
    else
      ( export GOOS=linux GOARCH="$arch" CGO_ENABLED=1
        "$GO" build -tags production "${common_go_flags[@]}" \
          -o "$out_dir/docker-downloader-$arch" . )
    fi
  done
}

case "$TARGET" in
  macos) build_macos ;;
  windows) build_windows ;;
  linux) build_linux ;;
esac
