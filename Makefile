# Docker 镜像下载器 Makefile
# 常用命令：make help / make dev / make test / make build / make build-all / make package-all

SHELL := /bin/bash
.DEFAULT_GOAL := help

export PATH := $(HOME)/go/bin:$(PATH)

APP_NAME   := Docker 镜像下载器
BIN_DIR    := bin
RELEASE_DIR := $(BIN_DIR)/release
WAILS3     ?= wails3
GO         ?= go
NPM        ?= npm
WAILS_CONF := ./build/config.yml

# 从 build/config.yml 读取版本号（可用 make APP_VERSION=x.y.z 覆盖）
APP_VERSION ?= $(shell awk -F'"' '/^[[:space:]]*version:/ {print $$2; exit}' $(WAILS_CONF) 2>/dev/null)
ifeq ($(strip $(APP_VERSION)),)
APP_VERSION := 0.0.1
endif

# 跨平台目标架构（均可通过命令行覆盖，如 make build-linux LINUX_ARCHES=amd64）
MACOS_ARCHES   ?= arm64 amd64
WINDOWS_ARCHES ?= amd64
LINUX_ARCHES   ?= amd64 arm64
# Linux 跨平台交叉编译默认使用 purego（CGO_ENABLED=0），设为 0 切回原生 CGO（需 Linux + GTK/WebKit 开发库）
LINUX_PUREGO   ?= 1
# Windows NSIS 安装范围：machine（默认，需管理员）或 user（免 UAC 装到 LOCALAPPDATA）
INSTALL_SCOPE  ?= machine

RELEASE_EXPORTS := RELEASE_DIR="$(RELEASE_DIR)" APP_NAME="$(APP_NAME)" APP_VERSION="$(APP_VERSION)" \
	WAILS3="$(WAILS3)" GO="$(GO)" MACOS_ARCHES="$(MACOS_ARCHES)" WINDOWS_ARCHES="$(WINDOWS_ARCHES)" \
	LINUX_ARCHES="$(LINUX_ARCHES)" LINUX_PUREGO="$(LINUX_PUREGO)" INSTALL_SCOPE="$(INSTALL_SCOPE)"

.PHONY: help dev test test-live bindings build-frontend build package prod release clean FORCE \
	release-prepare build-macos build-windows build-linux build-all \
	package-macos package-macos-universal package-windows package-linux package-all

help: ## 显示所有可用命令
	@echo "$(APP_NAME) 可用命令："
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  make \033[36m%-26s\033[0m %s\n", $$1, $$2}'

dev: ## 开发模式运行（Go 后端 + Vite 热更新）
	$(WAILS3) dev -config $(WAILS_CONF)

test: ## 运行测试（go vet + Go 竞态单测 + 前端 TS 类型检查）
	$(GO) vet ./...
	$(GO) test -race ./internal/... .
	cd frontend && npx tsc --noEmit

test-live: ## 运行真实联网拉取测试（需可访问镜像加速源）
	LIVE_TEST=1 $(GO) test -run TestLive -v ./internal/downloader/

# purego 构建下需显式传入 purego 标签：-f 中的 -tags 会覆盖环境变量 GOFLAGS 里的 -tags，
# 否则绑定生成器会去类型检查 Linux cgo GTK 文件并产生大量警告（可在环境或命令行覆盖）。
GO_BUILD_TAGS ?= production

bindings: ## 重新生成 Wails TypeScript 绑定
	$(WAILS3) generate bindings -f '-tags $(GO_BUILD_TAGS) -trimpath -buildvcs=false -ldflags="-w -s"' -clean=true -ts -i

build-frontend: ## 安装前端依赖并构建生产前端产物
	cd frontend && $(NPM) install
	cd frontend && $(NPM) run build

build: ## 生产构建（生成 bin/ 下原生可执行文件）
	$(WAILS3) task build

package: ## 生产打包（生成已签名的 bin/Docker 镜像下载器.app）
	$(WAILS3) task package

prod: package ## package 的别名：生产打包

release: package ## package 的别名：发布打包（当前平台 .app）

# 每次 make 调用只执行一次绑定生成与生产前端构建，避免跨平台目标并发重复触发
FORCE:

.task/release-frontend.stamp: FORCE
	@mkdir -p .task
	@[ -d frontend/node_modules ] || (cd frontend && $(NPM) install)
	$(MAKE) bindings
	cd frontend && $(NPM) run build
	@touch $@

release-prepare: .task/release-frontend.stamp ## 准备跨平台构建所需的绑定与生产前端产物

build-macos: release-prepare ## 构建 macOS 运行程序（可执行二进制，默认 arm64 + amd64，可用 MACOS_ARCHES 指定）
	$(RELEASE_EXPORTS) ./scripts/build-binaries.sh macos

build-windows: release-prepare ## 构建 Windows 运行程序（.exe，默认 amd64，可用 WINDOWS_ARCHES 指定）
	$(RELEASE_EXPORTS) ./scripts/build-binaries.sh windows

build-linux: release-prepare ## 构建 Linux 多架构运行程序（默认 amd64 + arm64，可用 LINUX_ARCHES 指定）
	$(RELEASE_EXPORTS) ./scripts/build-binaries.sh linux

build-all: build-macos build-windows build-linux ## 一键构建 macOS、Windows、Linux 运行程序（输出至 bin/release）

package-macos: build-macos ## 打包 macOS 安装包（.app 应用包 + .dmg 镜像，DMG 需在 macOS 上生成）
	$(RELEASE_EXPORTS) ./scripts/package-macos.sh

package-macos-universal: ## 打包 macOS Universal（arm64+amd64 通用）.app 与 .dmg
	$(MAKE) package-macos MACOS_ARCHES="universal"

package-windows: build-windows ## 打包 Windows NSIS 安装程序（需 makensis，支持跨系统打包）
	$(RELEASE_EXPORTS) ./scripts/package-windows.sh

package-linux: build-linux ## 打包 Linux 多架构 deb、rpm、AppImage 安装包
	$(RELEASE_EXPORTS) ./scripts/package-linux.sh

package-all: package-macos package-windows package-linux ## 一键打包三平台全部安装包（输出至 bin/release）

clean: ## 清理构建产物（bin、frontend/dist、frontend/bindings）
	rm -rf "$(BIN_DIR)" frontend/dist frontend/bindings build/linux/.staging wails_windows_*.syso
