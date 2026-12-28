# Docker 镜像下载器（Docker Downloader）

基于 **Docker Registry HTTP API V2** + **Go** + **Wails v3（React + Vite + TypeScript）** 实现的迅雷风格镜像 `.tar` 下载器。

- **完全独立运行**：不依赖 Docker、Podman、nerdctl 等任何容器 CLI、SDK 或守护进程，直接通过 HTTP 拉取清单与镜像层并自行打包。
- **默认镜像加速源**：内置 `https://docker.m.daocloud.io`、`https://docker.1ms.run`，支持在界面增删、排序、一键测速，某个源失败自动切换到下一个。下载过程中若某个镜像源的层传输长时间卡住（默认 30 秒无任何数据传输，可在设置「高级」中调整），会自动中断该请求、保留已下载断点并立即切换到下一个镜像源继续下载（分块下载同样支持）。
- **独立协程池并发下载**：
  - **每个运行中的任务独享一个协程池，任务之间不共用 worker**：单个任务的慢层或分片占满自己的池也不会阻塞其它任务；
  - 每个任务的池大小可动态调整（默认 8，可在设置中于 1–128 间配置），专门执行该任务的镜像层 / 分片网络下载，修改设置会即时同步到正在运行的各任务池；状态栏「协程池」显示所有运行中任务池的忙碌数与合计大小；
  - 任务级并发数限制（默认同时运行 2 个任务，其余排队）；
  - 大层（默认 ≥ 32MB，可调）自动检测 HTTP Range 并切分为多块并发分片下载；不支持 Range 时自动回退单流。
- **断点续传与跨任务缓存**：
  - 暂停 / 继续 / 取消 / 失败重试（保留 `.part` 临时文件，通过 HTTP Range 从断点偏移继续下载，而非从头重下）；
  - 下载记录与应用配置统一存储到本地 **SQLite** 数据库（`app.db`，无需额外安装数据库服务）：退出应用再打开，未完成的任务自动断点续传，已暂停的任务保留暂停状态可手动继续；
  - **全局共享层缓存与引用计数自动清理**：已完成且 sha256 校验通过的层统一保存在一个全局共享缓存目录（默认 `<系统下载目录>/.docker-cache/blobs`，可在「设置 → 共享层缓存」中自定义并持久化到 SQLite），不再随任务保存目录或移动 `.tar` 而分散/失效；同一层在不同镜像、不同 CPU 架构、不同保存目录、重试之间共享复用，未完成的 `.part` / 分片文件也可断点续传。旧版各保存目录 `.docker-cache` 下的已有层（含 `.part`）首次用到时会自动迁移到新缓存目录，不重复下载。
  - **跨任务并发等待复用**：多个镜像同时需要同一个基础层时，后到任务通过按层 digest 的锁等待先下载者写入缓存完成，随后直接读取缓存文件，整个下载过程只发一次网络请求（同 digest 跨任务去重）。
  - **依赖引用计数与定时巡检清理**：每个缓存层记录一组「依赖者集合」（`taskID -> 镜像名` 的映射，计数即集合大小）持久化在 SQLite `layer_cache` 表。任务解析出层列表后登记依赖；任务**彻底移出列表**（右键彻底删除任务——不论是否勾选删除 `.tar`、清空回收站、清除失效记录、清除已完成记录）时去掉该任务的依赖记录，移入回收站或还原不释放依赖；仅当某层不再有任何依赖者时才删除其缓存文件及 `.part` 残留（正在写入该层的文件跳过本轮删除，留待下轮）。
  - **缓存总开关**：「设置 → 共享层缓存」可勾选开启/关闭共享层缓存（默认关闭）。关闭后各任务在保存目录下的 `.docker-tmp/<任务ID>` 私有目录独立下载和断点续传，互不共享也不占用全局缓存目录；任务打包完成或删除时自动清理该私有目录及空的 `.docker-tmp` 外层目录。开启缓存时暂停/续传中断临时文件仍留在共享缓存目录供续传。
  - **可配置间隔的定时巡检**：按设置中的「无依赖层缓存清理间隔 (分钟)」（默认 30，范围 1–1440，修改即时生效）定时全量检查所有层缓存依赖，并顺带清理缓存目录里没有任何依赖记录的孤儿层文件与临时分片文件。应用重启后会依据仍存在的任务重建依赖集合，避免崩溃残留失效计数。任务打包完成后会清理其保存目录下旧版遗留的 `.docker-cache` 目录（若该目录正是或包含当前全局共享缓存目录则保留不删，避免误删共享缓存）。
- **迅雷风格界面与全站统一视觉**：左侧导航栏（矢量鲸鱼 SVG 品牌图标、任务分组、底部语言/主题/设置 SVG 圆钮）+ 顶部「正在下载 / 已完成 / 回收站 / 下载记录」页签、状态筛选下拉与「清除失效任务」快捷操作 + 右侧三列表格（`名称 | 大小 | 状态`，完成时间与紧凑大小展示、行选中高亮、带分隔线的行悬停操作、完整错误块）+ 完整右键菜单（打开文件、在 Finder 中显示、放入回收站/还原/彻底删除、重命名、全选、重新下载、移动文件到其他目录、任务详情），回收站记录持久化到 SQLite，设置与新建任务弹窗统一视觉规范。
- **项目管理与 Docker Compose 互通**：
  - 支持按项目分组管理服务（项目与服务均支持新增、编辑、删除，数据持久化到本地 SQLite）；
  - 支持多选导入多个 `docker-compose.yml`（文件对话框多选或直接粘贴 YAML，同名服务跨文件自动合并配置、后者覆盖前者，支持 `${VAR}` / `${VAR:-default}` 等 `.env` 与环境变量插值），导入预览时可选择跳过同名、覆盖同名或自动重命名；自动保留 `ports`、`environment`、`volumes` 等其余编排配置；
  - 支持一键导出回标准 `docker-compose.yml` 文件（含完整服务与顶层 volumes/networks 配置）；
  - 进入项目后可勾选指定服务或「一键全选 / 一键下载全部」，下载时实时查询并勾选各镜像支持的架构，支持「合并打包为一个 `.tar`」与「每个服务独立任务」两种模式。
- **多语言与多主题**：支持简体中文 / 繁體中文 / English 即时切换，支持浅色 / 深色 / 跟随系统主题，偏好自动记忆。
- **多镜像合并下载到一个 tar**：新建向导支持每行输入一个镜像地址，并发查询各镜像支持的架构后可为每个镜像分别勾选多个架构；所有镜像与各自架构合并为一个任务、产出一个 `.tar`（同时包含 OCI `index.json` 与 `manifest.json`，`docker load -i` 可一次导入多个镜像，多架构镜像在现代 Docker 中保留多平台）。任务详情抽屉支持「任务详情 / 镜像层」双选项卡：详情页展示整体进度摘要卡与每个镜像独立的架构、层数、进度卡片；镜像层页展示每层的速度、下载源、归属镜像并支持按镜像筛选。

**三步新建任务向导**：主页面不内嵌输入框，点击右上角 `+` 弹出分步表单：第 1 步输入镜像地址（如 `nginx:alpine`，**不会自动查询架构**），点击「下一步」实时向镜像源查询该镜像实际支持的操作系统与 CPU 架构；第 2 步勾选平台架构；第 3 步选择保存目录并自定义存储 `.tar` 文件名后提交下载。目录选择调用系统原生目录弹窗（sheet 挂载主窗口）。
- **多架构合并单文件**：默认勾选跟随本机（macOS 映射为 `linux/<arch>`）。同时勾选多个平台（如 `linux/amd64` + `linux/arm64`）时，同一个镜像合并为**一个任务**并产出一个**包含全部所选架构的 `.tar`**（如 `alpine_latest_multi-arch.tar`）。
- **两种打包格式自动切换**：
  - 只选 1 个平台：标准 `docker save` 格式（含 `manifest.json`、`<config>.json`、`<layer>/layer.tar`），兼容新老版本 Docker `docker load`。
  - 选多个平台：**OCI Image Layout** 格式（`oci-layout` + `index.json` + `blobs/sha256/...`），内层多架构索引带 `platform` 标识，根索引通过 `org.opencontainers.image.ref.name` 注解写入 `RepoTag`，使 `docker load -i` 能将所有架构作为一个多架构 manifest list 导入并打上同一个标签（传统 docker save 格式多写几条同名 `manifest.json` 记录只会互相覆盖标签，无法实现多架构导入）。

## 产出的 tar 如何使用

将生成的 `.tar` 拷到装有 Docker 的机器上即可导入（本程序自身不需要 Docker）：

```bash
# 单平台 tar（任意支持 Docker schema2 的版本）
docker load -i nginx_1.27_linux-amd64.tar

# 多架构合并 tar（需 Docker 25+，且开启 containerd 镜像存储；Docker Desktop 4.34+ / 新版本 Docker 默认已开启）
docker load -i alpine_latest_multi-arch.tar
```

验证多架构导入结果：

```bash
docker image inspect alpine:latest --format '{{json .RepoDigests}}'
docker buildx imagetools inspect alpine:latest  # 或在有网络的机器上对比架构列表
```

## 构建与运行

前置要求：Go 1.27+、Node 18+、`wails3` CLI（v3.2.0，已包含 task 执行器）。

项目根目录提供 `Makefile`（在终端执行 `make help` 查看全部命令）：

```bash
make help            # 查看所有 make 目标说明
make dev             # 开发模式运行（Go + Vite 热更新）
make test            # 运行测试：go vet + Go 竞态单测 + 前端 TS 类型检查
make test-live       # 真实联网拉取测试（需可访问加速源）
make bindings        # 重新生成 Wails TypeScript 绑定
make build-frontend  # 安装前端依赖并构建生产前端产物
make build           # 生产构建原生二进制（bin/Docker 镜像下载器）
make package         # 生产打包为 macOS .app 并签名（别名 make prod / make release）
make clean           # 清理 bin、frontend/dist、frontend/bindings 产物
```

### 跨平台运行程序与安装包构建

所有跨平台产物统一输出到 `bin/release/`（已 gitignore），首次执行会自动生成 TS 绑定并构建一次生产前端。在 macOS 主机上即可交叉构建 Windows、Linux 可执行文件与安装包，无需交叉 C 编译器：

```bash
# 运行程序（可执行文件）
make build-macos       # macOS 可执行文件（默认 arm64 + amd64）
make build-windows     # Windows .exe（默认 amd64，支持 arm64）
make build-linux       # Linux 多架构可执行文件（默认 amd64 + arm64）
make build-all         # 一键构建三平台全部运行程序

# 安装包
make package-macos               # macOS .app 应用包 + .dmg 安装镜像（需 macOS 主机）
make package-macos-universal     # macOS Universal（arm64+amd64 二合一）.app 与 .dmg
make package-windows             # Windows NSIS 安装程序 -installer.exe
make package-linux               # Linux 多架构 .deb、.rpm、.AppImage
make package-all                 # 一键打包三平台全部安装包（推荐在 macOS 主机执行）
```

输出目录与命名规则（`APP_VERSION` 默认读取 `build/config.yml`，可命令行覆盖）：

| 平台 | 运行程序 | 安装包 |
| --- | --- | --- |
| macOS (`bin/release/macos/`) | `docker-downloader-arm64`、`-amd64`、`-universal` | `Docker 镜像下载器-arm64.app`、`docker-downloader-0.0.1-arm64.dmg` 等 |
| Windows (`bin/release/windows/`) | `docker-downloader-amd64.exe`、`-arm64.exe` | `docker-downloader-0.0.1-amd64-installer.exe` 等 |
| Linux (`bin/release/linux/`) | `docker-downloader-amd64`、`docker-downloader-arm64` | `docker-downloader_0.0.1_amd64.deb`（及 `arm64`）、`docker-downloader-0.0.1-x86_64.rpm`（及 `aarch64`）、`docker-downloader-0.0.1-x86_64.AppImage`（及 `aarch64`） |

可覆盖参数：

```bash
make package-windows WINDOWS_ARCHES="amd64 arm64"   # 同时生成 Windows 双架构安装包
make package-linux LINUX_ARCHES="amd64"             # 只打 amd64 架构 Linux 包
make package-windows INSTALL_SCOPE=user             # Windows 安装到当前用户目录，免管理员 UAC
make package-all APP_VERSION=1.2.0                  # 指定安装包版本号
make build-linux LINUX_PUREGO=0                     # Linux 切回原生 CGO 构建（需在 Linux 上且有 GTK/WebKit 开发库）
```

工具与运行依赖说明：

- **Windows NSIS 安装包**：构建依赖 `makensis`（macOS `brew install makensis`，Ubuntu/Debian `sudo apt install nsis`），`.exe` 本身 `CGO_ENABLED=0` 纯 Go 交叉编译；打包脚本会自动准备 `MicrosoftEdgeWebview2Setup.exe` 引导程序（已 gitignore）。
- **Linux 可执行文件**：默认使用 Wails `-tags production,purego`（`CGO_ENABLED=0`），方便免交叉编译直接产出 `amd64`/`arm64` 二进制。
- **Linux deb / rpm**：调用 `wails3 tool package`（内置纯 Go nFPM），跨平台直接打包，会自动写入 `/usr/share/applications/docker-downloader.desktop` 与图标并声明 GTK4 / WebKitGTK 6.0 运行依赖（Fedora 系为 `gtk4` / `webkitgtk6.0`）。
- **Linux AppImage**：采用官方 `type2-runtime`（首次自动下载并缓存于 `build/linux/appimage/runtime/`）+ squashfs 手工拼装 Type 2 格式，因此 arm64 与 x86_64 均可直接打包；squashfs 压缩优先用本机 `mksquashfs`，未安装时自动回退使用运行中的 Docker（`alpine` 容器内安装 `squashfs-tools`）。运行目标机器仍需具备 GTK4 / WebKitGTK 6.0 图形库。
- **macOS .app / .dmg**：在 macOS 上使用原生 `clang` 交叉构建 `arm64` 与 `amd64` 并 adhoc 签名；`.dmg` 由 `wails3 tool package --format dmg`（内部调用 `hdiutil`）生成，必须在 macOS 上执行。

### Tag 自动构建与发布 Release（CNB 云原生构建）

仓库内置 [`.cnb.yml`](.cnb.yml) 流水线：向 CNB 推送以 `v` 开头的标签时自动触发发布，使用 CNB 官方 Linux Docker 构建节点（构建镜像定义见 [`.ci/Dockerfile`](.ci/Dockerfile)，预装 Go、Node、`wails3`、`makensis`、`mksquashfs` 等依赖，跨平台交叉编译）。

```bash
# 版本号取自 tag 去掉前缀 v（需先将 build/config.yml 中的 version 同步为发布版本，或保持流水线上以 tag 为准）
git tag v0.1.0
git push origin v0.1.0

# 预发布版本（tag 含 -alpha / -beta / -rc 时自动标记为「预发布」）
git tag v0.2.0-beta.1
git push origin v0.2.0-beta.1
```

流水线依次执行：准备前端与绑定 → `make test` 质量门禁 → 交叉构建并打包三平台产物 → 生成更新日志并创建 Release → 上传全部安装包附件 → 回写带直接下载链接的 Release 描述（重复推送同名 tag 会先重建 Release，避免旧附件残留）。

每次发布的产物包括：

- **macOS**（`arm64` + `amd64`）：`.app.zip` 应用包（解压后将 `.app` 拖入「应用程序」）及可执行程序 `.tar.gz`。
  因构建节点为 Linux 容器，不生成 DMG 且未做 Apple 开发者签名/公证；首次打开如被 Gatekeeper 拦截，可右键「打开」或执行 `xattr -cr "Docker 镜像下载器-<arch>.app"`。若需 DMG 与正式签名，可在 macOS 本机执行 `make package-macos` 后手动上传。
- **Windows**（`amd64` + `arm64`）：NSIS 安装程序 `docker-downloader-<版本>-<arch>-installer.exe` 及绿色版 `.exe`（Windows `.exe` 文件属性版本号自动与 tag 同步）。
- **Linux**（`amd64` + `arm64`）：`.deb`、`.rpm`、`.AppImage` 安装包及可执行程序 `.tar.gz`。
- **通用**：`SHA256SUMS.txt` 校验和文件；Release 描述自动汇总安装包下载表格、更新日志（「✨ 新增功能 / 🐛 问题修复 / 🚀 性能优化 / 🔧 其他变更」，由 [`scripts/generate-release-notes.sh`](scripts/generate-release-notes.sh) 生成）以及 macOS 未签名应用的使用说明。

为了让更新日志自动归类准确，建议提交信息遵循 Conventional Commits 规范，如 `feat: 支持批量下载`、`fix(ui): 修复进度条刷新问题`、`perf: 优化分片合并速度`；首个 tag 会自动汇总仓库全部提交。

### Tag 自动构建与发布 Release（GitHub Actions）

仓库同时提供 GitHub Actions 流水线 [`.github/workflows/release.yml`](.github/workflows/release.yml)：采用**各平台原生运行器**构建，每个平台均提供「安装包 + 免安装压缩包」双形态产物。

支持两种触发方式：

- **正式发布**：向 GitHub 远端推送 `v*` 标签（如 `git push <github-remote> v0.1.0`）自动触发；tag 含 `-alpha` / `-beta` / `-rc` 时自动标记为 GitHub Pre-release。
- **手动试构建**：在 GitHub **Actions → release → Run workflow** 手动触发（`workflow_dispatch`），只运行三平台构建并上传 Actions 构件（保留 5 天），**不创建 Release**。

流水线包含四个 Job：

1. **`build-linux`（`ubuntu-latest`）**：purego 交叉编译 `amd64` + `arm64`（`CGO_ENABLED=0` 不绑定构建机 glibc 符号版本），并执行 `make test` 质量门禁。产物：`.deb`、`.rpm`、`.AppImage` 安装包及绿色二进制 `-linux-bin.tar.gz`。
2. **`build-macos`（`macos-latest` 原生运行器）**：交叉编译 `arm64` + `amd64` 二进制并 adhoc 签名，原生通过 `hdiutil` 生成 **`.dmg` 安装镜像**，并将完整 `.app` 用 `ditto` 压缩为 **`.app.zip` 免安装包**（另附二进制 `.tar.gz`）。
3. **`build-windows`（`windows-2022` 原生运行器）**：原生编译 `amd64` + `arm64`（`CGO_ENABLED=0`）并用原生 NSIS 打包。产物：NSIS `-installer.exe` 安装程序与解压即用的 `docker-downloader.exe` 免安装 **`-windows.zip`**。
4. **`release`（`ubuntu-latest`，仅在 tag 推送时执行）**：汇总三平台产物生成统一的 `SHA256SUMS.txt`，使用 `softprops/action-gh-release` 创建 Release 并上传全部附件（`fail_on_unmatched_files: true`），随后获取真实附件地址回填带**直接下载链接表格**与 Conventional Commits 更新日志的 Release 描述。

无需手动配置 Token，流水线使用内置 `GITHUB_TOKEN`（workflow 已声明 `permissions: contents: write`）。若组织或仓库禁用了默认写权限，请在 GitHub 仓库 **Settings → Actions → General → Workflow permissions** 中勾选 **Read and write permissions**。macOS 与 Windows 产物未做商业证书签名/公证，首次打开如被 Gatekeeper 或 SmartScreen 拦截，可右键「打开」/「仍要运行」或执行 `xattr -cr`。

### 安装包图标与背景图

安装包的图标与背景图均基于当前应用图标 `build/appicon.png`（蓝色鲸鱼图标）：

- **macOS**：应用与挂载卷图标为 `build/darwin/icons.icns`；`.dmg` 文件在 Finder 中的图标为 `build/darwin/dmg-file-icon.icns`；DMG 窗口背景为 `build/darwin/dmg-background.png`（浅蓝渐变 + 安装方向箭头，图标中心固定在 `151,164` 与 `389,164`）。
- **Windows**：安装程序、卸载程序与 `.exe` 图标使用 `build/windows/icon.ico`；NSIS 欢迎/完成页左侧竖图背景为 `build/windows/nsis/resources/leftimage.bmp`（蓝色渐变品牌面板），内页页眉图为 `build/windows/nsis/resources/header.bmp`（在 `project.nsi` 中通过 `MUI_WELCOMEFINISHPAGE_BITMAP` / `MUI_HEADERIMAGE_BITMAP` 引入）。

如果以后更换了 `build/appicon.png`，重新生成以上图标与背景资源（需 `python3` + Pillow）后重新打包即可：

```bash
python3 scripts/generate-installer-assets.py
make package-macos package-windows
```

也可以不使用 make 直接执行底层命令：

```bash
# 开发模式
wails3 dev -config ./build/config.yml

# 打包为 macOS .app 应用包（自动执行前端构建与 TS 绑定生成）
wails3 task package
```

## 测试

```bash
# 推荐直接运行 make 目标（含 vet、Go 竞态测试与前端 tsc 类型检查）
make test

# 或单独运行 Go 单元测试（模拟 Registry 认证、故障转移、SQLite 持久化、分块 Range、暂停恢复、tar 打包）
go test -race ./internal/... .

# 真实联网拉取 alpine:latest 测试（需能访问加速源）
LIVE_TEST=1 go test -run TestLiveAlpineDownload -v ./internal/downloader/
```

## 数据存储与镜像加速源配置

所有应用数据（应用配置、下载记录、任务恢复状态）统一保存在本地 **SQLite** 数据库中：

- macOS：`~/Library/Application Support/docker-downloader/app.db`
- Linux：`~/.config/docker-downloader/app.db`

镜像加速源在「设置 → 加速源」页中编辑、排序、测速，保存后写入 SQLite 的 `settings` 表并即时生效；下载记录保存在 `tasks` 表，退出重开自动恢复并支持断点续传。
