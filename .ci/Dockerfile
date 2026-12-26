# CNB 云原生构建专用环境：Go 1.27 + Node 22 + wails3 + NSIS + squashfs + zip
# 用于在 Linux 容器中交叉编译 macOS / Windows / Linux 三平台二进制与安装包
FROM golang:1.27.5-trixie

ENV DEBIAN_FRONTEND=noninteractive \
    GOPATH=/go \
    GOPROXY=https://goproxy.cn,https://proxy.golang.org,direct \
    npm_config_registry=https://registry.npmmirror.com \
    PATH=/usr/local/go/bin:/go/bin:$PATH

RUN apt-get update && apt-get install -y --no-install-recommends \
      nsis squashfs-tools zip perl curl ca-certificates git python3 xz-utils \
    && rm -rf /var/lib/apt/lists/*

# 安装 Node.js 22（Vite 8 需要 Node 20.19+ / 22.12+；优先 npmmirror，失败回退官方源）
ARG NODE_VERSION=22.14.0
RUN arch="$(dpkg --print-architecture)" \
    && case "$arch" in amd64) node_arch=x64 ;; arm64) node_arch=arm64 ;; *) node_arch="$arch" ;; esac \
    && curl -fsSL --retry 3 -o /tmp/node.tar.xz \
         "https://registry.npmmirror.com/-/binary/node/v${NODE_VERSION}/node-v${NODE_VERSION}-linux-${node_arch}.tar.xz" \
       || curl -fsSL --retry 3 -o /tmp/node.tar.xz \
         "https://nodejs.org/dist/v${NODE_VERSION}/node-v${NODE_VERSION}-linux-${node_arch}.tar.xz" \
    && tar -xJf /tmp/node.tar.xz -C /usr/local --strip-components=1 \
    && rm -f /tmp/node.tar.xz \
    && node -v && npm -v

# 安装与 go.mod 一致的 Wails v3 CLI（任务执行器 / syso / nFPM 打包均依赖 wails3）
RUN go install github.com/wailsapp/wails/v3/cmd/wails3@v3.2.0 \
    && wails3 version || wails3 --help

# 预下载 AppImage type2-runtime，避免流水线运行时访问 GitHub 超时
RUN mkdir -p /opt/appimage-runtime \
    && curl -fsSL --retry 5 --retry-all-errors -o /opt/appimage-runtime/runtime-x86_64 \
         "https://github.com/AppImage/type2-runtime/releases/download/continuous/runtime-x86_64" \
    && curl -fsSL --retry 5 --retry-all-errors -o /opt/appimage-runtime/runtime-aarch64 \
         "https://github.com/AppImage/type2-runtime/releases/download/continuous/runtime-aarch64" \
    && chmod +x /opt/appimage-runtime/runtime-* \
    || echo "提示: 预下载 AppImage runtime 失败，构建时将回退脚本内自动下载"
