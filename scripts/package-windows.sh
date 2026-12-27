#!/usr/bin/env bash
# 生成 Windows NSIS 安装程序（可在 macOS / Linux / Windows 上通过 makensis 交叉打包）
# 前置: scripts/build-binaries.sh windows 已产出对应架构 .exe
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT_DIR"

WAILS3="${WAILS3:-wails3}"
RELEASE_DIR="${RELEASE_DIR:-bin/release}"
WINDOWS_ARCHES="${WINDOWS_ARCHES:-amd64}"
APP_NAME="${APP_NAME:-Docker 镜像下载器}"
APP_VERSION="${APP_VERSION:-0.0.1}"
INSTALL_SCOPE="${INSTALL_SCOPE:-machine}"
# NSIS VIProductVersion/VIFileVersion 仅接受数字版本，预发布后缀只保留在文件名中
NSIS_VERSION="$(printf '%s' "$APP_VERSION" | sed -E 's/[^0-9.].*$//')"
case "$NSIS_VERSION" in ''|*..*) NSIS_VERSION="0.0.1" ;; esac

if ! command -v makensis >/dev/null 2>&1; then
  echo "错误: 未找到 makensis（NSIS 编译器）。" >&2
  echo "  macOS:  brew install makensis" >&2
  echo "  Ubuntu/Debian: sudo apt install nsis" >&2
  exit 1
fi

NSIS_DIR="build/windows/nsis"
BOOTSTRAPPER="$NSIS_DIR/MicrosoftEdgeWebview2Setup.exe"
if [ ! -f "$BOOTSTRAPPER" ]; then
  echo "==> 准备 Microsoft WebView2 引导安装程序"
  "$WAILS3" generate webview2bootstrapper -dir "$NSIS_DIR" || true
  if [ ! -f "$BOOTSTRAPPER" ]; then
    curl -fsSL --retry 3 -o "$BOOTSTRAPPER" "https://go.microsoft.com/fwlink/p/?LinkId=2124703"
  fi
fi

OUT_DIR="$RELEASE_DIR/windows"
mkdir -p "$OUT_DIR"

for arch in $WINDOWS_ARCHES; do
  exe_path="$ROOT_DIR/$OUT_DIR/docker-downloader-$arch.exe"
  [ -f "$exe_path" ] || { echo "找不到二进制: ${exe_path}，请先执行 make build-windows" >&2; exit 1; }
  # Windows Git Bash / MSYS 环境下 makensis 为原生程序：
  # NSIS 的 File 指令会把路径中的正斜杠 / 当开关解析，必须用 cygpath -w 反斜杠 Windows 路径
  if command -v cygpath >/dev/null 2>&1; then
    exe_path="$(cygpath -w "$exe_path")"
  fi

  case "$arch" in
    amd64) arg_flag="ARG_WAILS_AMD64_BINARY"; nsis_arch="amd64" ;;
    arm64) arg_flag="ARG_WAILS_ARM64_BINARY"; nsis_arch="arm64" ;;
    *) echo "不支持的 Windows 架构: ${arch}（支持 amd64 / arm64）" >&2; exit 1 ;;
  esac

  echo "==> 生成 Windows/$arch NSIS 安装程序"
  (
    cd "$NSIS_DIR"
    scope_args=(-DWAILS_INSTALL_SCOPE=machine -DREQUEST_EXECUTION_LEVEL=admin)
    if [ "$INSTALL_SCOPE" = "user" ]; then
      scope_args=(-DWAILS_INSTALL_SCOPE=user -DREQUEST_EXECUTION_LEVEL=user)
    fi

    extra_defines=(
      "-DINFO_PROJECTNAME=docker-downloader"
      "-DINFO_COMPANYNAME=jun3.work"
      "-DINFO_PRODUCTVERSION=$NSIS_VERSION"
      "-DINFO_COPYRIGHT=(c) 2026 jun3.work"
      "-DPRODUCT_EXECUTABLE=docker-downloader.exe"
      "-D${arg_flag}=$exe_path"
    )

    script_file="project.nsi"
    wrapper_file=""
    trap 'if [ -n "$wrapper_file" ]; then rm -f "$wrapper_file"; fi' EXIT

    # Windows 命令行 -D 传中文会经 ANSI 代码页转换变成 ?????；
    # 在 MSYS 下把中文产品名写入带 UTF-8 BOM 的 wrapper 脚本，由 Unicode NSIS 直接读取文件编译。
    if command -v cygpath >/dev/null 2>&1 && printf '%s' "$APP_NAME" | LC_ALL=C grep -q '[^ -~]'; then
      wrapper_file=".nsis-wrapper-${arch}.nsi"
      # Windows NSIS 的 !include 只按反斜杠拆分目录，正斜杠绝对路径（D:/...）会被当成文件名匹配失败；
      # wrapper 与 project.nsi 同处 $NSIS_DIR 且 makensis 在该目录运行，直接按文件名引用即可。
      {
        printf '\xef\xbb\xbf'
        printf '!define INFO_PRODUCTNAME "%s"\n' "$APP_NAME"
        printf '!include "project.nsi"\n'
      } > "$wrapper_file"
      script_file="$wrapper_file"
    else
      extra_defines+=("-DINFO_PRODUCTNAME=$APP_NAME")
    fi

    makensis "${scope_args[@]}" "${extra_defines[@]}" "$script_file"
  )

  produced="bin/docker-downloader-${nsis_arch}-installer.exe"
  if [ ! -f "$produced" ]; then
    echo "错误: NSIS 输出文件不存在: $produced" >&2
    exit 1
  fi
  dest="$OUT_DIR/docker-downloader-${APP_VERSION}-${arch}-installer.exe"
  mv "$produced" "$dest"
  echo "已生成安装程序: $dest"
done
