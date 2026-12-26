#!/usr/bin/env bash
# 根据 Conventional Commits 生成 Release 更新日志与安装包下载链接表
# 用法（环境变量）：
#   RELEASE_TAG    当前发布 tag（默认取 CNB 内置变量 CNB_BRANCH）
#   APP_VERSION    应用版本号（默认取 RELEASE_TAG 去掉前缀 v）
#   NOTES_FILE     输出 Markdown 路径（默认 bin/release/RELEASE_NOTES.md）
#   RELEASE_FILES  可选，附件插件导出的逗号分隔附件相对/完整 URL；传入时生成下载链接表格
#   REPO_DIR       可选，git 仓库目录（默认脚本所在项目根目录，便于独立测试）
set -euo pipefail

ROOT_DIR="${REPO_DIR:-$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)}"
cd "$ROOT_DIR"

RELEASE_TAG="${RELEASE_TAG:-${CNB_BRANCH:-}}"
if [ -z "$RELEASE_TAG" ]; then
  echo "错误: 未指定 RELEASE_TAG 且环境变量 CNB_BRANCH 为空" >&2
  exit 1
fi
APP_VERSION="${APP_VERSION:-${RELEASE_TAG#v}}"
NOTES_FILE="${NOTES_FILE:-bin/release/RELEASE_NOTES.md}"
RELEASE_FILES="${RELEASE_FILES:-}"
WEB_ENDPOINT="${CNB_WEB_ENDPOINT:-https://cnb.cool}"

mkdir -p "$(dirname "$NOTES_FILE")"

# 拉取远端完整 tags（容错，离线或无远端时直接使用本地 tags）
if git remote get-url origin >/dev/null 2>&1; then
  git fetch --tags --force --quiet >/dev/null 2>&1 || true
  if [ -f "$(git rev-parse --git-dir)/shallow" ]; then
    git fetch --unshallow --tags --force --quiet >/dev/null 2>&1 || true
  fi
fi

# 确定比较基准 commit / tag
TARGET_REF="$RELEASE_TAG"
if ! git rev-parse --verify --quiet "${RELEASE_TAG}^{commit}" >/dev/null; then
  TARGET_REF="HEAD"
fi

# 按 tag 创建时间倒序找最近一个指向当前提交祖先的 tag（排除当前 tag 自身）
PREV_TAG=""
while IFS= read -r t; do
  [ -z "$t" ] && continue
  [ "$t" = "$RELEASE_TAG" ] && continue
  if git merge-base --is-ancestor "$t" "$TARGET_REF" 2>/dev/null; then
    PREV_TAG="$t"
    break
  fi
done < <(git for-each-ref --sort=-creatordate --format='%(refname:short)' refs/tags)

if [ -n "$PREV_TAG" ]; then
  RANGE="${PREV_TAG}..${TARGET_REF}"
  echo "==> 生成 ${PREV_TAG} -> ${RELEASE_TAG} 的更新日志"
else
  RANGE="$TARGET_REF"
  echo "==> 未找到上一个 tag，生成首个版本（全部提交）更新日志"
fi

TMP_BASE="${TMPDIR:-/tmp}"
feat_file="$(mktemp "$TMP_BASE/relnotes-feat.XXXXXX")"
fix_file="$(mktemp "$TMP_BASE/relnotes-fix.XXXXXX")"
perf_file="$(mktemp "$TMP_BASE/relnotes-perf.XXXXXX")"
other_file="$(mktemp "$TMP_BASE/relnotes-other.XXXXXX")"
trap 'rm -f "$feat_file" "$fix_file" "$perf_file" "$other_file"' EXIT

subject_re='^([a-zA-Z]+)(\(([^)]*)\))?(!)?:[[:space:]]*(.*)$'
git log "$RANGE" --no-merges --format='%h%x09%s' 2>/dev/null | while IFS=$'\t' read -r short_hash subject; do
  [ -z "$short_hash" ] && continue
  ctype="" scope="" desc="$subject"
  if [[ "$subject" =~ $subject_re ]]; then
    ctype="$(printf '%s' "${BASH_REMATCH[1]}" | tr '[:upper:]' '[:lower:]')"
    scope="${BASH_REMATCH[3]}"
    desc="${BASH_REMATCH[5]}"
  fi
  entry="- $desc (\`${short_hash}\`)"
  if [ -n "$scope" ]; then
    entry="- **${scope}**：${desc} (\`${short_hash}\`)"
  fi
  case "$ctype" in
    feat) printf '%s\n' "$entry" >> "$feat_file" ;;
    fix)  printf '%s\n' "$entry" >> "$fix_file" ;;
    perf) printf '%s\n' "$entry" >> "$perf_file" ;;
    *)    printf '%s\n' "$entry" >> "$other_file" ;;
  esac
done

# 平台/类型识别辅助
classify_asset() {
  local name="$1"
  case "$name" in
    *-installer.exe) echo "Windows 安装程序（NSIS）" ;;
    *-windows.zip)   echo "Windows 免安装压缩包" ;;
    *.exe)           echo "Windows 可执行程序" ;;
    *.dmg)           echo "macOS 安装镜像（.dmg）" ;;
    *.app.zip)       echo "macOS 应用包（.app.zip，解压即用）" ;;
    *darwin*bin.tar.gz) echo "macOS 可执行程序压缩包" ;;
    *.deb)           echo "Linux Debian / Ubuntu 安装包" ;;
    *.rpm)           echo "Linux Fedora / RHEL 安装包" ;;
    *.AppImage)      echo "Linux 通用 AppImage" ;;
    *linux*bin.tar.gz) echo "Linux 可执行程序压缩包" ;;
    SHA256SUMS.txt)  echo "SHA-256 校验和文件" ;;
    *)               echo "其他附件" ;;
  esac
}

arch_of_asset() {
  local name="$1"
  case "$name" in
    *arm64*|*aarch64*) echo "arm64" ;;
    *amd64*|*x86_64*)  echo "amd64" ;;
    *)                 echo "-" ;;
  esac
}

{
  echo "## 🚀 Docker 镜像下载器 v${APP_VERSION}"
  echo
  echo "### 📦 下载与安装"
  echo
  echo "| 平台 / 包类型 | 架构 | 文件名 | 下载 |"
  echo "| --- | --- | --- | --- |"

  if [ -n "$RELEASE_FILES" ]; then
    IFS=',' read -ra file_arr <<< "$RELEASE_FILES"
    # 先列安装包/应用包，其他附件排在后面
    for pass in pkg other; do
      for item in "${file_arr[@]}"; do
        item="$(printf '%s' "$item" | sed -E 's/^[[:space:]]+|[[:space:]]+$//g')"
        [ -z "$item" ] && continue
        url="$item"
        case "$url" in
          http://*|https://*) ;;
          /*) url="${WEB_ENDPOINT}${url}" ;;
          *)  url="" ;;
        esac
        base="${item##*/}"
        # URL 编码或带 query 的情况取纯文件名兜底
        base="${base%%\?*}"
        kind="$(classify_asset "$base")"
        if [ "$pass" = "pkg" ] && { [ "$kind" = "其他附件" ] || [ "$kind" = "SHA-256 校验和文件" ] || echo "$kind" | grep -q "可执行程序压缩包\|Windows 可执行程序"; }; then
          continue
        fi
        if [ "$pass" = "other" ] && ! { [ "$kind" = "其他附件" ] || [ "$kind" = "SHA-256 校验和文件" ] || echo "$kind" | grep -q "可执行程序压缩包\|Windows 可执行程序"; }; then
          continue
        fi
        arch="$(arch_of_asset "$base")"
        if [ -n "$url" ]; then
          echo "| ${kind} | ${arch} | \`${base}\` | [点击下载](${url}) |"
        else
          echo "| ${kind} | ${arch} | \`${base}\` | 见下方附件列表 |"
        fi
      done
    done
  else
    echo "| 全部安装包与校验文件 | 多架构 | 见本 Release 附件列表 | 见页面底部附件 |"
  fi

  echo
  if [ -n "${CNB_REPO_SLUG:-}" ]; then
    echo "全部附件也可在本 Release 页面底部查看与下载：[${RELEASE_TAG} 附件列表](${WEB_ENDPOINT}/${CNB_REPO_SLUG}/-/releases/tag/${RELEASE_TAG})"
    echo
  fi
  cat <<'EOF'
> **macOS 用户注意**：安装包（`.dmg` / `.app.zip`）未经过 Apple 开发者证书签名与公证。`.dmg` 请挂载后将应用拖入「应用程序」，`.app.zip` 解压后得到 `.app`；如提示“无法打开”或“已损坏”，可右键「打开」或在终端执行：
>
> ```bash
> xattr -cr "Docker 镜像下载器-arm64.app"   # 或对应的 amd64 路径，亦可右键 -> 打开
> ```
>
> 校验文件完整性：下载 `SHA256SUMS.txt` 后执行 `shasum -a 256 -c SHA256SUMS.txt`（Linux 使用 `sha256sum -c SHA256SUMS.txt`）。

---

## 📝 更新日志

EOF

  if [ -n "$PREV_TAG" ]; then
    echo "> 对比版本：\`${PREV_TAG}\` → \`${RELEASE_TAG}\`"
    echo
  fi

  wrote=0
  for group in "✨ 新增功能:$feat_file" "🐛 问题修复:$fix_file" "🚀 性能优化:$perf_file" "🔧 其他变更:$other_file"; do
    title="${group%%:*}"
    file="${group#*:}"
    if [ -s "$file" ]; then
      wrote=1
      echo "### ${title}"
      echo
      cat "$file"
      echo
    fi
  done

  if [ "$wrote" -eq 0 ]; then
    echo "- 本次版本无新的功能性提交记录。"
    echo
  fi
} > "$NOTES_FILE"

echo "已生成 Release 描述文件: $NOTES_FILE"
