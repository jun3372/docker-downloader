#!/usr/bin/env bash
# 生成 Linux 多架构 .deb / .rpm / .AppImage 安装包
# deb/rpm 使用 wails3 内置纯 Go nFPM（跨平台可用，无需 dpkg/rpmbuild）；
# AppImage 使用官方 type2-runtime + squashfs（优先本机 mksquashfs，否则回退 Docker alpine）。
# 前置: scripts/build-binaries.sh linux 已产出对应架构二进制
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

WAILS3="${WAILS3:-wails3}"
RELEASE_DIR="${RELEASE_DIR:-bin/release}"
LINUX_ARCHES="${LINUX_ARCHES:-amd64 arm64}"
APP_VERSION="${APP_VERSION:-0.0.1}"

OUT_DIR="$RELEASE_DIR/linux"
STAGE_DIR="build/linux/.staging"
RUNTIME_DIR="build/linux/appimage/runtime"
mkdir -p "$OUT_DIR" "$STAGE_DIR" "$RUNTIME_DIR"
trap 'rm -rf "$STAGE_DIR"' EXIT

# nFPM 配置固定读取 STAGE_DIR 下的二进制；版本号按当前构建替换
nfpm_config="$STAGE_DIR/nfpm.yaml"
awk -v v="$APP_VERSION" '{ if ($1 == "version:") print "version: \"" v "\""; else print }' \
  build/linux/nfpm/nfpm.yaml > "$nfpm_config"

rpm_arch_of() {
  case "$1" in
    amd64) echo "x86_64" ;;
    arm64) echo "aarch64" ;;
  esac
}

find_pkg() {
  local dir="$1" ext="$2" f=""
  for f in "$dir"/*.$ext; do [ -f "$f" ] && echo "$f" && return 0; done
  return 1
}

squashfs_build() {
  local appdir="$1" sqfs="$2"
  if command -v mksquashfs >/dev/null 2>&1; then
    mksquashfs "$appdir" "$sqfs" -noappend -comp xz -all-root -no-xattrs -quiet
    return 0
  fi
  if command -v docker >/dev/null 2>&1 && docker info >/dev/null 2>&1; then
    local abs_stage="$ROOT_DIR/$STAGE_DIR"
    local rel_app="${appdir#"$ROOT_DIR"/}"
    rel_app="${rel_app#"$STAGE_DIR"/}"
    local rel_sq="${sqfs#"$ROOT_DIR"/}"
    rel_sq="${rel_sq#"$STAGE_DIR"/}"
    docker run --rm -v "$abs_stage:/work" -w /work alpine sh -c \
      "apk add --no-cache squashfs-tools >/dev/null && mksquashfs '$rel_app' '$rel_sq' -noappend -comp xz -all-root -no-xattrs -quiet"
    return 0
  fi
  echo "错误: 未找到 mksquashfs，且 Docker 不可用。" >&2
  echo "  安装方式：macOS 'brew install squashfs'；Ubuntu/Debian 'sudo apt install squashfs-tools'；或启动 Docker。" >&2
  exit 1
}

for arch in $LINUX_ARCHES; do
  bin_src="$OUT_DIR/docker-downloader-$arch"
  [ -f "$bin_src" ] || { echo "找不到二进制: ${bin_src}，请先执行 make build-linux" >&2; exit 1; }
  rarch="$(rpm_arch_of "$arch")"

  # ---------- DEB ----------
  echo "==> 生成 Linux/$arch deb 安装包"
  deb_out="$STAGE_DIR/out-deb-$arch"
  rm -rf "$deb_out" && mkdir -p "$deb_out"
  cp "$bin_src" "$STAGE_DIR/docker-downloader" && chmod 0755 "$STAGE_DIR/docker-downloader"
  GOARCH="$arch" "$WAILS3" tool package -name "docker-downloader" -format deb \
    -config "$nfpm_config" -out "$deb_out"
  deb_file="$(find_pkg "$deb_out" deb)" || { echo "错误: deb 生成失败 ($arch)" >&2; exit 1; }
  mv "$deb_file" "$OUT_DIR/docker-downloader_${APP_VERSION}_${arch}.deb"
  echo "已生成: $OUT_DIR/docker-downloader_${APP_VERSION}_${arch}.deb"

  # ---------- RPM ----------
  echo "==> 生成 Linux/$arch rpm 安装包"
  rpm_out="$STAGE_DIR/out-rpm-$arch"
  rm -rf "$rpm_out" && mkdir -p "$rpm_out"
  GOARCH="$arch" "$WAILS3" tool package -name "docker-downloader" -format rpm \
    -config "$nfpm_config" -out "$rpm_out"
  rpm_file="$(find_pkg "$rpm_out" rpm)" || { echo "错误: rpm 生成失败 ($arch)" >&2; exit 1; }
  mv "$rpm_file" "$OUT_DIR/docker-downloader-${APP_VERSION}-${rarch}.rpm"
  echo "已生成: $OUT_DIR/docker-downloader-${APP_VERSION}-${rarch}.rpm"

  # ---------- AppImage ----------
  echo "==> 生成 Linux/$arch AppImage 安装包"
  runtime_file="$RUNTIME_DIR/runtime-$rarch"
  if [ ! -f "$runtime_file" ]; then
    echo "下载 AppImage type2-runtime ($rarch)..."
    curl -fsSL --retry 3 -o "$runtime_file" \
      "https://github.com/AppImage/type2-runtime/releases/download/continuous/runtime-$rarch"
  fi
  chmod +x "$runtime_file"

  appdir="$STAGE_DIR/AppDir-$arch"
  rm -rf "$appdir"
  mkdir -p "$appdir/usr/bin"
  cp "$bin_src" "$appdir/usr/bin/docker-downloader" && chmod 0755 "$appdir/usr/bin/docker-downloader"
  cp build/linux/docker-downloader.desktop "$appdir/docker-downloader.desktop"
  cp build/linux/icons/256x256.png "$appdir/docker-downloader.png"
  ln -sf docker-downloader.png "$appdir/.DirIcon"
  cat > "$appdir/AppRun" <<'EOF'
#!/bin/sh
HERE="$(dirname "$(readlink -f "$0" 2>/dev/null || echo "$0")")"
export APPDIR="$HERE"
exec "$HERE/usr/bin/docker-downloader" "$@"
EOF
  chmod 0755 "$appdir/AppRun"

  sqfs="$STAGE_DIR/app-$arch.squashfs"
  rm -f "$sqfs"
  squashfs_build "$appdir" "$sqfs"

  appimage_dest="$OUT_DIR/docker-downloader-${APP_VERSION}-${rarch}.AppImage"
  cat "$runtime_file" "$sqfs" > "$appimage_dest"
  chmod 0755 "$appimage_dest"
  echo "已生成: $appimage_dest"
done
