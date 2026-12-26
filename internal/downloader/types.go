package downloader

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// 任务状态常量
const (
	StatusQueued      = "queued"
	StatusWaiting     = "waiting" // 层状态：等待下载
	StatusResolving   = "resolving"
	StatusDownloading = "downloading"
	StatusPacking     = "packing"
	StatusPaused      = "paused"
	StatusCompleted   = "completed"
	StatusError       = "error"
	StatusCanceled    = "canceled"
)

// Settings 全局下载配置。
type Settings struct {
	Mirrors               []string `json:"mirrors"`
	WorkerPoolSize        int      `json:"workerPoolSize"`
	MaxConcurrentTasks    int      `json:"maxConcurrentTasks"`
	ChunkThresholdMB      int      `json:"chunkThresholdMB"`
	ChunkSizeMB           int      `json:"chunkSizeMB"`
	MaxRetries            int      `json:"maxRetries"`
	StallTimeoutSec       int      `json:"stallTimeoutSec"` // 超过该秒数无数据下载视为卡住，自动切换镜像源
	DefaultOutputDir      string   `json:"defaultOutputDir"`
	AutoStartUnfinished   bool     `json:"autoStartUnfinished"`
	RememberLastDir       bool     `json:"rememberLastDir"`
	CacheEnabled          bool     `json:"cacheEnabled"`          // 是否开启跨任务共享层缓存
	CacheDir              string   `json:"cacheDir"`              // 全局共享层缓存目录
	CacheCleanIntervalMin int      `json:"cacheCleanIntervalMin"` // 无依赖层缓存定时巡检间隔（分钟）
}

// DefaultSettings 默认配置。
func DefaultSettings() Settings {
	defDir := systemDownloadDir()
	return Settings{
		Mirrors:               []string{"https://docker.m.daocloud.io", "https://docker.1ms.run"},
		WorkerPoolSize:        8,
		MaxConcurrentTasks:    2,
		ChunkThresholdMB:      32,
		ChunkSizeMB:           16,
		MaxRetries:            3,
		StallTimeoutSec:       30,
		DefaultOutputDir:      defDir,
		AutoStartUnfinished:   true,
		RememberLastDir:       false,
		CacheEnabled:          false,
		CacheDir:              filepath.Join(systemDownloadDir(), ".docker-cache", "blobs"),
		CacheCleanIntervalMin: 30,
	}
}

// systemDownloadDir 返回当前系统的下载目录（Linux 优先遵循 XDG 下载目录配置，其余为 ~/Downloads）。
func systemDownloadDir() string {
	home, _ := userHomeDir()
	if strings.TrimSpace(home) == "" {
		return "."
	}
	if runtime.GOOS == "linux" {
		if xdg := strings.TrimSpace(os.Getenv("XDG_DOWNLOAD_DIR")); xdg != "" {
			return expandHomeVar(xdg, home)
		}
		if data, err := os.ReadFile(filepath.Join(home, ".config", "user-dirs.dirs")); err == nil {
			for line := range strings.SplitSeq(string(data), "\n") {
				line = strings.TrimSpace(line)
				if raw, ok := strings.CutPrefix(line, "XDG_DOWNLOAD_DIR="); ok {
					val := strings.Trim(strings.TrimSpace(raw), `"`)
					if val != "" {
						return expandHomeVar(val, home)
					}
				}
			}
		}
	}
	return filepath.Join(home, "Downloads")
}

func expandHomeVar(p, home string) string {
	if p == "$HOME" {
		return home
	}
	if sub, ok := strings.CutPrefix(p, "$HOME/"); ok {
		return filepath.Join(home, sub)
	}
	return p
}

// DefaultLegacyOutputDir 旧版本使用的默认子目录，用于识别用户从未手动修改过默认路径的情况。
func DefaultLegacyOutputDir() string {
	home, _ := userHomeDir()
	if strings.TrimSpace(home) == "" {
		return ""
	}
	return filepath.Join(home, "Downloads", "docker-images")
}

func (s *Settings) normalize() {
	def := DefaultSettings()
	if len(s.Mirrors) == 0 {
		s.Mirrors = def.Mirrors
	}
	cleaned := make([]string, 0, len(s.Mirrors))
	for _, m := range s.Mirrors {
		m = strings.TrimSpace(m)
		if m != "" {
			cleaned = append(cleaned, m)
		}
	}
	if len(cleaned) == 0 {
		cleaned = def.Mirrors
	}
	s.Mirrors = cleaned
	if s.WorkerPoolSize < 1 {
		s.WorkerPoolSize = 1
	}
	if s.WorkerPoolSize > 128 {
		s.WorkerPoolSize = 128
	}
	if s.MaxConcurrentTasks < 1 {
		s.MaxConcurrentTasks = 1
	}
	if s.MaxConcurrentTasks > 32 {
		s.MaxConcurrentTasks = 32
	}
	if s.ChunkThresholdMB < 4 {
		s.ChunkThresholdMB = 4
	}
	if s.ChunkSizeMB < 4 {
		s.ChunkSizeMB = 4
	}
	if s.ChunkSizeMB > 256 {
		s.ChunkSizeMB = 256
	}
	if s.MaxRetries < 0 {
		s.MaxRetries = 0
	}
	if s.MaxRetries > 10 {
		s.MaxRetries = 10
	}
	if s.StallTimeoutSec <= 0 {
		s.StallTimeoutSec = def.StallTimeoutSec
	}
	if s.StallTimeoutSec < 5 {
		s.StallTimeoutSec = 5
	}
	if s.StallTimeoutSec > 600 {
		s.StallTimeoutSec = 600
	}
	if strings.TrimSpace(s.DefaultOutputDir) == "" {
		s.DefaultOutputDir = def.DefaultOutputDir
	}
	if strings.TrimSpace(s.CacheDir) == "" {
		s.CacheDir = def.CacheDir
	} else {
		s.CacheDir = filepath.Clean(strings.TrimSpace(s.CacheDir))
	}
	if s.CacheCleanIntervalMin < 1 {
		s.CacheCleanIntervalMin = 1
	}
	if s.CacheCleanIntervalMin > 1440 {
		s.CacheCleanIntervalMin = 1440
	}
}

// LayerInfo 单个镜像层的实时下载信息（用于任务详情「镜像层」选项卡）。
type LayerInfo struct {
	Index       int      `json:"index"` // 层序号（从 1 开始；config 为 0）
	ShortDigest string   `json:"shortDigest"`
	Digest      string   `json:"digest"`
	IsConfig    bool     `json:"isConfig"`
	Size        int64    `json:"size"`
	Downloaded  int64    `json:"downloaded"`
	Progress    float64  `json:"progress"`
	SpeedBps    float64  `json:"speedBps"`
	Mirror      string   `json:"mirror"`
	Status      string   `json:"status"`
	ImageTags   []string `json:"imageTags"` // 引用该层的镜像展示名（合并任务共享层会包含多个）
}

// ImageSpec 合并下载任务中单个镜像的下载请求。
type ImageSpec struct {
	Ref       string   `json:"ref"`
	Platforms []string `json:"platforms"`
}

// BundleImageInfo 合并任务内单个镜像的实时汇总信息（用于详情页分组展示）。
type BundleImageInfo struct {
	Ref             string   `json:"ref"`
	DisplayName     string   `json:"displayName"`
	Platforms       []string `json:"platforms"`
	Mirror          string   `json:"mirror"`
	TotalLayers     int      `json:"totalLayers"`
	CompletedLayers int      `json:"completedLayers"`
	TotalBytes      int64    `json:"totalBytes"`
	DownloadedBytes int64    `json:"downloadedBytes"`
	Progress        float64  `json:"progress"`
}

// TaskInfo 前端展示用的任务快照。
type TaskInfo struct {
	ID              string            `json:"id"`
	RefInput        string            `json:"refInput"`
	Repo            string            `json:"repo"`
	DisplayName     string            `json:"displayName"`
	Platforms       []string          `json:"platforms"`
	RepoTag         string            `json:"repoTag"`
	Status          string            `json:"status"`
	StatusText      string            `json:"statusText"`
	Error           string            `json:"error"`
	OutputDir       string            `json:"outputDir"`
	FilePath        string            `json:"filePath"`
	TotalBytes      int64             `json:"totalBytes"`
	DownloadedBytes int64             `json:"downloadedBytes"`
	TotalLayers     int               `json:"totalLayers"`
	CompletedLayers int               `json:"completedLayers"`
	SpeedBps        float64           `json:"speedBps"`
	Mirror          string            `json:"mirror"`
	Progress        float64           `json:"progress"`
	CreatedAt       int64             `json:"createdAt"`
	FinishedAt      int64             `json:"finishedAt"`
	TrashedAt       int64             `json:"trashedAt"`
	Layers          []LayerInfo       `json:"layers"`
	Images          []BundleImageInfo `json:"images"`
	ActiveWorkers   int64             `json:"activeWorkers"` // 本任务协程池当前忙碌 worker 数
	MaxWorkers      int               `json:"maxWorkers"`    // 本任务独立协程池大小
}

// Snapshot 全局进度快照，通过事件推送给前端。
type Snapshot struct {
	Tasks           []TaskInfo `json:"tasks"`
	TotalSpeedBps   float64    `json:"totalSpeedBps"`
	ActiveTasks     int        `json:"activeTasks"`
	QueuedTasks     int        `json:"queuedTasks"`
	ActiveWorkers   int64      `json:"activeWorkers"`
	MaxWorkers      int        `json:"maxWorkers"`
	HostOS          string     `json:"hostOS"`
	HostArch        string     `json:"hostArch"`
	DefaultPlatform string     `json:"defaultPlatform"`
}

// MirrorTestResult 镜像源测速结果。
type MirrorTestResult struct {
	Mirror    string `json:"mirror"`
	OK        bool   `json:"ok"`
	LatencyMs int64  `json:"latencyMs"`
	Message   string `json:"message"`
}

func outputFileName(shortRepo, displayTag string, platforms []string) string {
	repoPart := strings.ReplaceAll(shortRepo, "/", "_")
	tagPart := strings.NewReplacer(":", "_", "@", "_", "/", "_").Replace(displayTag)
	var platPart string
	if len(platforms) == 1 {
		platPart = strings.ReplaceAll(strings.ReplaceAll(platforms[0], "/", "-"), "\\", "-")
	} else {
		platPart = "multi-arch"
	}
	name := fmt.Sprintf("%s_%s_%s.tar", repoPart, tagPart, platPart)
	return sanitizeFilePart(name)
}

func sanitizeFilePart(s string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case '/', '\\', '\x00', '*', '?', '"', '<', '>', '|':
			return '_'
		}
		return r
	}, s)
}

// normalizeTarFileName 清洗用户自定义的 .tar 文件名，去掉路径部分并补齐 .tar 后缀。
func normalizeTarFileName(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	name = filepath.Base(name)
	name = sanitizeFilePart(name)
	if strings.Trim(name, "._") == "" {
		return ""
	}
	if !strings.HasSuffix(strings.ToLower(name), ".tar") {
		name += ".tar"
	}
	return name
}

// hostPlatform 默认跟随本机 CPU 架构；macOS 上容器均运行在 Linux 中（与 Docker Desktop 一致），映射为 linux。
func hostPlatform() string {
	osName := runtime.GOOS
	if osName == "darwin" {
		osName = "linux"
	}
	return osName + "/" + runtime.GOARCH
}

// PlatformInfo 镜像支持的一个平台信息（由 Registry 实时查询得到）。
type PlatformInfo struct {
	OS           string `json:"os"`
	Architecture string `json:"architecture"`
	Variant      string `json:"variant"`
	Platform     string `json:"platform"`
}

// ImageInspectResult 输入镜像地址后查询到的平台信息结果。
type ImageInspectResult struct {
	Input           string         `json:"input"`
	RepoTag         string         `json:"repoTag"`
	UsedMirror      string         `json:"usedMirror"`
	DefaultPlatform string         `json:"defaultPlatform"`
	Platforms       []PlatformInfo `json:"platforms"`
}
