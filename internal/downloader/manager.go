package downloader

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jun3372/docker-downloader/internal/registry"
)

type trackedBlob struct {
	Digest string
	Size   int64
	IsCfg  bool
	Repo   string // 所属仓库路径（合并任务中不同镜像的 blob 需从各自仓库路径拉取）
}

type bundleImageMeta struct {
	info         BundleImageInfo
	blobDigests  []string // 含 config 与层（按 digest 去重）
	layerDigests []string // 仅非 config 层（按 digest 去重）
}

type task struct {
	id        string
	ref       registry.Reference
	platforms []string
	outputDir string
	createdAt int64

	mu         sync.Mutex
	status     string
	statusText string
	errText    string
	mirror     string
	filePath   string
	cancel     context.CancelFunc
	runID      int64
	running    bool
	finishedAt int64
	trashedAt  int64

	blobsMu sync.Mutex
	blobs   []trackedBlob

	specs []ImageSpec // 合并任务包含的镜像列表（nil 时回退为单镜像 t.ref + t.platforms）

	pool *Pool // 当前运行代际独占的协程池（与 mu 保护一起读写），任务间不共享

	cacheDir     string          // 本代际使用的全局层缓存目录
	ownedDigests map[string]bool // 本任务当前登记了依赖的 blob digest 集合

	// 以下层下载统计字段均由 mu 保护
	images         []BundleImageInfo
	bundleMeta     []bundleImageMeta
	blobOwners     map[string][]int // blob digest -> 引用它的 bundleMeta 下标
	layers         []LayerInfo
	layerMirrors   map[string]string
	layerBytesPrev map[string]int64
	layerTickTime  time.Time
	activeBlobs    map[string]int

	totalBytes      atomic.Int64
	downloadedBytes atomic.Int64
	totalLayers     atomic.Int32
	completedLayers atomic.Int32
	speedBps        atomic.Int64 // math.Float64bits
	lastTickBytes   int64
	lastTickTime    time.Time
}

func (t *task) setStatusRun(runID int64, status, text string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	// 只允许当前代际、且仍处于活动状态的任务推进状态，避免已暂停/已重排的旧 goroutine 覆盖新状态
	if t.runID != runID {
		return
	}
	if t.status == StatusPaused || t.status == StatusCanceled || t.status == StatusQueued {
		return
	}
	t.status = status
	t.statusText = text
	if status == StatusCompleted || status == StatusError || status == StatusCanceled {
		t.finishedAt = time.Now().Unix()
	}
}

func (t *task) getStatus() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.status
}

func (t *task) setErr(errText string) {
	t.mu.Lock()
	t.errText = errText
	t.mu.Unlock()
}

func (t *task) getCancel() context.CancelFunc {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.cancel
}

func (t *task) effectiveSpecsLocked() []ImageSpec {
	if len(t.specs) > 0 {
		out := make([]ImageSpec, len(t.specs))
		for i, sp := range t.specs {
			out[i] = ImageSpec{Ref: sp.Ref, Platforms: append([]string(nil), sp.Platforms...)}
		}
		return out
	}
	refRaw := t.ref.Raw
	if refRaw == "" {
		refRaw = t.ref.Repo
	}
	return []ImageSpec{{Ref: refRaw, Platforms: append([]string(nil), t.platforms...)}}
}

func imageDisplayName(ref registry.Reference) string {
	rt := ref.RepoTag()
	if rt != "" {
		return rt
	}
	return ref.ShortRepo() + "@" + ref.Ref()
}

func unionSpecPlatforms(specs []ImageSpec) []string {
	var out []string
	seen := map[string]bool{}
	for _, sp := range specs {
		for _, p := range sp.Platforms {
			p = strings.TrimSpace(p)
			if p != "" && !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
		}
	}
	if len(out) == 0 {
		out = []string{hostPlatform()}
	}
	return out
}

func cloneImages(in []BundleImageInfo) []BundleImageInfo {
	out := make([]BundleImageInfo, len(in))
	for i, b := range in {
		out[i] = b
		out[i].Platforms = append([]string(nil), b.Platforms...)
	}
	return out
}

func (t *task) toInfo() TaskInfo {
	t.mu.Lock()
	status := t.status
	statusText := t.statusText
	errText := t.errText
	mirror := t.mirror
	filePath := t.filePath
	finishedAt := t.finishedAt
	trashedAt := t.trashedAt
	layers := append([]LayerInfo{}, t.layers...)
	specs := t.effectiveSpecsLocked()
	images := cloneImages(t.images)
	if len(images) == 0 {
		images = placeholderBundleImages(specs)
	}
	pool := t.pool
	t.mu.Unlock()

	var poolBusy int64
	poolSize := 0
	if pool != nil {
		poolBusy = pool.Busy()
		poolSize = pool.Size()
	}

	total := t.totalBytes.Load()
	dl := t.downloadedBytes.Load()
	if status == StatusCompleted {
		dl = total
	}
	if dl > total && total > 0 {
		dl = total
	}
	progress := 0.0
	if total > 0 {
		progress = float64(dl) / float64(total) * 100
		if progress > 100 {
			progress = 100
		}
	}
	speed := 0.0
	if status == StatusDownloading {
		speed = math.Float64frombits(uint64(t.speedBps.Load()))
	}
	repoTag := t.ref.RepoTag()
	if repoTag == "" {
		repoTag = t.ref.ShortRepo() + "@" + t.ref.Ref()
	}
	refInput := t.ref.Raw
	displayName := repoTag
	if len(specs) > 1 {
		raws := make([]string, 0, len(specs))
		for _, sp := range specs {
			raws = append(raws, sp.Ref)
		}
		refInput = strings.Join(raws, "\n")
		firstName := specs[0].Ref
		if len(images) > 0 && images[0].DisplayName != "" {
			firstName = images[0].DisplayName
		}
		displayName = fmt.Sprintf("%s 等 %d 个镜像", firstName, len(specs))
	}
	return TaskInfo{
		ID:              t.id,
		RefInput:        refInput,
		Repo:            t.ref.Repo,
		DisplayName:     displayName,
		Platforms:       unionSpecPlatforms(specs),
		RepoTag:         repoTag,
		Status:          status,
		StatusText:      statusText,
		Error:           errText,
		OutputDir:       t.outputDir,
		FilePath:        filePath,
		TotalBytes:      total,
		DownloadedBytes: dl,
		TotalLayers:     int(t.totalLayers.Load()),
		CompletedLayers: int(t.completedLayers.Load()),
		SpeedBps:        speed,
		Mirror:          mirror,
		Progress:        progress,
		CreatedAt:       t.createdAt,
		FinishedAt:      finishedAt,
		TrashedAt:       trashedAt,
		Layers:          layers,
		Images:          images,
		ActiveWorkers:   poolBusy,
		MaxWorkers:      poolSize,
	}
}

func placeholderBundleImages(specs []ImageSpec) []BundleImageInfo {
	out := make([]BundleImageInfo, 0, len(specs))
	for _, sp := range specs {
		bi := BundleImageInfo{Ref: sp.Ref, Platforms: append([]string(nil), sp.Platforms...)}
		if ref, err := registry.ParseReference(sp.Ref); err == nil {
			bi.DisplayName = imageDisplayName(ref)
		} else {
			bi.DisplayName = sp.Ref
		}
		out = append(out, bi)
	}
	return out
}

// Manager 管理下载任务队列与进度统计。每个运行中的任务拥有独立的协程池。
type Manager struct {
	client *registry.Client

	// 按 layer digest 加锁：同一 layer 被多个任务/架构共享时只允许一个任务下载，其它等待后复用缓存
	blobLocks sync.Map

	// 全局层缓存的依赖计数索引（每个层记录哪些任务在依赖它）
	cacheMu        sync.Mutex
	layerDeps      map[string]*layerCacheEntry
	lastCacheSweep time.Time

	mu       sync.Mutex
	tasks    map[string]*task
	order    []string // 按创建顺序追加，展示时倒序
	settings Settings
	running  int
	seq      int64

	dbPath     string
	st         *store
	emitterMu  sync.RWMutex
	emitter    func(Snapshot)
	tasksDirty atomic.Bool

	stopCh chan struct{}
}

func NewManager(settings Settings, dbPath string) *Manager {
	settings.normalize()
	st, err := openStore(dbPath)
	if err != nil {
		log.Printf("打开 SQLite 数据库失败，回退内存库: %v", err)
		st, err = openStore("")
		if err != nil {
			panic(err)
		}
	}
	m := &Manager{
		client:   registry.NewClient(),
		tasks:    make(map[string]*task),
		settings: settings,
		dbPath:   dbPath,
		st:       st,
		stopCh:   make(chan struct{}),
	}
	m.loadLayerDeps()
	m.loadTasks()
	m.rebuildDependenciesOnStartup()
	go m.tickLoop()
	m.schedule()
	return m
}

func (m *Manager) SetEmitter(fn func(Snapshot)) {
	m.emitterMu.Lock()
	m.emitter = fn
	m.emitterMu.Unlock()
}

func (m *Manager) tickLoop() {
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-m.stopCh:
			return
		case now := <-ticker.C:
			m.maybeSweepLayerCache(now)
			snap := m.computeSnapshot(now)
			m.saveTasksIfDirty()
			m.emitterMu.RLock()
			fn := m.emitter
			m.emitterMu.RUnlock()
			if fn != nil {
				fn(snap)
			}
		}
	}
}

func (m *Manager) computeSnapshot(now time.Time) Snapshot {
	m.mu.Lock()
	ordered := make([]*task, 0, len(m.order))
	for _, v := range slices.Backward(m.order) {
		if t, ok := m.tasks[v]; ok {
			ordered = append(ordered, t)
		}
	}
	m.mu.Unlock()

	infos := make([]TaskInfo, 0, len(ordered))
	var totalSpeed float64
	active, queued := 0, 0
	for _, t := range ordered {
		st := t.getStatus()
		// 在下载中或暂停时从磁盘统计精确的临时文件字节数（自动处理重试截断/断点续传），并顺带刷新各层实时信息
		switch st {
		case StatusDownloading, StatusPaused, StatusPacking, StatusCompleted, StatusError:
			if dl, ok := t.computeLayers(st, now); ok && (st == StatusDownloading || st == StatusPaused) {
				t.downloadedBytes.Store(dl)
			}
		}
		if st == StatusDownloading {
			dl := t.downloadedBytes.Load()
			t.mu.Lock()
			if !t.lastTickTime.IsZero() {
				dt := now.Sub(t.lastTickTime).Seconds()
				if dt > 0 {
					inst := float64(dl-t.lastTickBytes) / dt
					if inst < 0 {
						inst = 0
					}
					prev := math.Float64frombits(uint64(t.speedBps.Load()))
					smoothed := prev*0.5 + inst*0.5
					t.speedBps.Store(int64(math.Float64bits(smoothed)))
				}
			}
			t.lastTickBytes = dl
			t.lastTickTime = now
			t.mu.Unlock()
		} else {
			t.speedBps.Store(0)
			t.mu.Lock()
			t.lastTickTime = time.Time{}
			t.lastTickBytes = 0
			t.mu.Unlock()
		}
		info := t.toInfo()
		infos = append(infos, info)
		totalSpeed += info.SpeedBps
		switch st {
		case StatusQueued:
			queued++
		case StatusResolving, StatusDownloading, StatusPacking:
			active++
		}
	}
	var activeWorkers int64
	maxWorkers := 0
	for _, t := range ordered {
		t.mu.Lock()
		pool := t.pool
		t.mu.Unlock()
		if pool != nil {
			activeWorkers += pool.Busy()
			maxWorkers += pool.Size()
		}
	}
	return Snapshot{
		Tasks:           infos,
		TotalSpeedBps:   totalSpeed,
		ActiveTasks:     active,
		QueuedTasks:     queued,
		ActiveWorkers:   activeWorkers,
		MaxWorkers:      maxWorkers,
		HostOS:          osPlatformOS(),
		HostArch:        osPlatformArch(),
		DefaultPlatform: hostPlatform(),
	}
}

// blobDiskDownloaded 统计单个 blob 当前已落盘字节数，第二个返回值表示已完成缓存。
func blobDiskDownloaded(cacheDir string, b trackedBlob) (int64, bool) {
	hexName := registry.DigestHex(b.Digest)
	finalPath := filepath.Join(cacheDir, hexName)
	if st, err := os.Stat(finalPath); err == nil && (b.Size == 0 || st.Size() == b.Size) {
		return st.Size(), true
	}
	// 单流临时文件
	if st, err := os.Stat(finalPath + ".part"); err == nil {
		return st.Size(), false
	}
	// 分块临时文件（排除打包合并用的 .part.assemble，避免重复计入字节）
	var sum int64
	matches, _ := filepath.Glob(finalPath + ".part.*")
	for _, mp := range matches {
		suffix := strings.TrimPrefix(mp, finalPath+".part.")
		if _, err := strconv.Atoi(suffix); err != nil {
			continue
		}
		if st, err := os.Stat(mp); err == nil {
			sum += st.Size()
		}
	}
	return sum, false
}

// diskDownloaded 统计本任务尚未完成 blob 的临时文件大小（已完成的缓存 blob 直接算满）。
func (t *task) diskDownloaded() (int64, bool) {
	t.blobsMu.Lock()
	blobs := append([]trackedBlob(nil), t.blobs...)
	t.blobsMu.Unlock()
	if len(blobs) == 0 {
		return t.downloadedBytes.Load(), false
	}
	cacheDir := t.getCacheDir()
	if cacheDir == "" {
		cacheDir = defaultGlobalCacheDir()
	}
	var sum int64
	for _, b := range blobs {
		n, _ := blobDiskDownloaded(cacheDir, b)
		sum += n
	}
	return sum, true
}

// computeLayers 扫描各层磁盘进度并计算每层的速度、镜像源与状态，更新到 t.layers；同时返回所有 blob 字节总和。
func (t *task) computeLayers(taskStatus string, now time.Time) (int64, bool) {
	t.blobsMu.Lock()
	blobs := append([]trackedBlob(nil), t.blobs...)
	t.blobsMu.Unlock()
	if len(blobs) == 0 {
		return t.downloadedBytes.Load(), false
	}
	cacheDir := t.getCacheDir()
	if cacheDir == "" {
		cacheDir = defaultGlobalCacheDir()
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	if t.layerBytesPrev == nil {
		t.layerBytesPrev = make(map[string]int64)
	}
	prevSpeed := make(map[string]float64, len(t.layers))
	for _, l := range t.layers {
		prevSpeed[l.Digest] = l.SpeedBps
	}
	var dt float64
	if taskStatus == StatusDownloading && !t.layerTickTime.IsZero() {
		dt = now.Sub(t.layerTickTime).Seconds()
	}
	if taskStatus == StatusDownloading {
		t.layerTickTime = now
	} else {
		t.layerTickTime = time.Time{}
	}

	var sum int64
	layers := make([]LayerInfo, 0, len(blobs))
	blobDownloaded := make(map[string]int64, len(blobs))
	blobCached := make(map[string]bool, len(blobs))
	layerIdx := 0
	for _, b := range blobs {
		downloaded, cached := blobDiskDownloaded(cacheDir, b)
		sum += downloaded
		if taskStatus == StatusCompleted {
			downloaded = b.Size
			cached = true
		}
		if b.Size > 0 && downloaded > b.Size {
			downloaded = b.Size
		}

		shortHex := shortDigest(b.Digest)
		progress := 0.0
		if b.Size > 0 {
			progress = math.Min(100, float64(downloaded)/float64(b.Size)*100)
		} else if cached {
			progress = 100
		}

		idx := 0
		if !b.IsCfg {
			layerIdx++
			idx = layerIdx
		}

		layerStatus := StatusWaiting
		speed := 0.0
		switch {
		case cached:
			layerStatus = StatusCompleted
		case taskStatus == StatusDownloading && t.activeBlobs[b.Digest] > 0:
			layerStatus = StatusDownloading
			if dt > 0 {
				inst := float64(downloaded-t.layerBytesPrev[b.Digest]) / dt
				if inst < 0 {
					inst = 0
				}
				speed = prevSpeed[b.Digest]*0.5 + inst*0.5
			}
		case taskStatus == StatusPaused:
			layerStatus = StatusPaused
		case taskStatus == StatusError:
			layerStatus = StatusError
		}
		t.layerBytesPrev[b.Digest] = downloaded

		imageTags := []string{}
		for _, oi := range t.blobOwners[b.Digest] {
			if oi >= 0 && oi < len(t.bundleMeta) {
				imageTags = append(imageTags, t.bundleMeta[oi].info.DisplayName)
			}
		}
		layers = append(layers, LayerInfo{
			Index:       idx,
			ShortDigest: shortHex,
			Digest:      b.Digest,
			IsConfig:    b.IsCfg,
			Size:        b.Size,
			Downloaded:  downloaded,
			Progress:    progress,
			SpeedBps:    speed,
			Mirror:      t.layerMirrors[b.Digest],
			Status:      layerStatus,
			ImageTags:   imageTags,
		})
		blobDownloaded[b.Digest] = downloaded
		blobCached[b.Digest] = cached
	}
	t.layers = layers

	if len(t.bundleMeta) > 0 {
		imgs := make([]BundleImageInfo, 0, len(t.bundleMeta))
		for _, bm := range t.bundleMeta {
			info := bm.info
			info.Platforms = append([]string(nil), bm.info.Platforms...)
			var dlBytes int64
			var doneLayers int
			for _, d := range bm.blobDigests {
				dlBytes += blobDownloaded[d]
			}
			for _, d := range bm.layerDigests {
				if blobCached[d] {
					doneLayers++
				}
			}
			if taskStatus == StatusCompleted {
				dlBytes = info.TotalBytes
				doneLayers = info.TotalLayers
			}
			if info.TotalBytes > 0 && dlBytes > info.TotalBytes {
				dlBytes = info.TotalBytes
			}
			prog := 0.0
			if info.TotalBytes > 0 {
				prog = math.Min(100, float64(dlBytes)/float64(info.TotalBytes)*100)
			} else if info.TotalLayers == 0 && info.TotalBytes == 0 {
				prog = 100
			}
			info.DownloadedBytes = dlBytes
			info.CompletedLayers = doneLayers
			info.Progress = prog
			imgs = append(imgs, info)
		}
		t.images = imgs
	}
	return sum, true
}

func (m *Manager) Close() {
	close(m.stopCh)
	m.saveTasksNow()
	m.mu.Lock()
	for _, t := range m.tasks {
		if cancel := t.getCancel(); cancel != nil {
			cancel()
		}
	}
	m.mu.Unlock()
	_ = m.st.close()
}

// GetSettings 返回当前配置副本。
func (m *Manager) GetSettings() Settings {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.settings
	s.Mirrors = append([]string(nil), s.Mirrors...)
	return s
}

// UpdateSettings 保存并应用新配置。
func (m *Manager) UpdateSettings(s Settings) Settings {
	s.normalize()
	m.mu.Lock()
	m.settings = s
	m.mu.Unlock()
	_ = m.st.saveSettings(s)
	for _, tk := range m.tasksSnapshot() {
		tk.mu.Lock()
		pool := tk.pool
		tk.mu.Unlock()
		if pool != nil {
			pool.SetSize(s.WorkerPoolSize)
		}
	}
	m.schedule()
	return m.GetSettings()
}

func (m *Manager) tasksSnapshot() []*task {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*task, 0, len(m.tasks))
	for _, t := range m.tasks {
		out = append(out, t)
	}
	return out
}

func (m *Manager) schedule() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.scheduleLocked()
}

func (m *Manager) scheduleLocked() {
	maxRunning := m.settings.MaxConcurrentTasks
	for _, id := range m.order {
		if m.running >= maxRunning {
			break
		}
		t, ok := m.tasks[id]
		if !ok {
			continue
		}
		t.mu.Lock()
		if t.status == StatusQueued && !t.running && t.trashedAt == 0 {
			ctx, cancel := context.WithCancel(context.Background())
			t.cancel = cancel
			t.runID++
			runID := t.runID
			t.running = true
			t.errText = ""
			t.status = StatusResolving
			t.statusText = "排队结束，准备解析镜像清单..."
			t.mu.Unlock()
			m.running++
			m.markTasksDirty()
			go func(tk *task, c context.Context, cancelFn context.CancelFunc, rid int64) {
				defer func() {
					cancelFn()
					tk.mu.Lock()
					tk.running = false
					tk.mu.Unlock()
					m.mu.Lock()
					m.running--
					m.scheduleLocked()
					m.mu.Unlock()
					m.markTasksDirty()
				}()
				m.runTask(c, tk, rid)
			}(t, ctx, cancel, runID)
			continue
		}
		t.mu.Unlock()
	}
}

// CreateTasks 批量创建下载任务。input 支持多行或多个空格/逗号分隔的镜像引用。
func (m *Manager) CreateTasks(input string, platforms []string, outputDir string, fileName string) ([]TaskInfo, error) {
	refsRaw := splitImageInputs(input)
	if len(refsRaw) == 0 {
		return nil, errors.New("请输入至少一个镜像名称，例如 nginx:1.27 或 redis:7")
	}
	if len(platforms) == 0 {
		platforms = []string{hostPlatform()}
	}
	// 去重 platforms
	platforms = uniqueStrings(platforms)
	m.mu.Lock()
	if strings.TrimSpace(outputDir) == "" {
		outputDir = m.settings.DefaultOutputDir
	}
	m.mu.Unlock()
	outputDir = strings.TrimSpace(outputDir)
	if err := os.MkdirAll(outputDir, 0o755); err != nil {
		return nil, fmt.Errorf("创建下载目录失败: %w", err)
	}

	var created []TaskInfo
	m.mu.Lock()
	for _, raw := range refsRaw {
		ref, err := registry.ParseReference(raw)
		if err != nil {
			m.mu.Unlock()
			return nil, err
		}
		// 同一镜像选多个平台时合并为一个任务、最终只产出一个包含多架构的 tar 文件
		duplicate := false
		for _, id := range m.order {
			ex := m.tasks[id]
			if ex.ref.Repo == ref.Repo && ex.ref.Ref() == ref.Ref() && ex.outputDir == outputDir && stringSlicesEqual(ex.platforms, platforms) {
				st := ex.getStatus()
				if st == StatusQueued || st == StatusResolving || st == StatusDownloading || st == StatusPacking || st == StatusPaused {
					duplicate = true
					created = append(created, ex.toInfo())
					break
				}
			}
		}
		if duplicate {
			continue
		}
		m.seq++
		t := &task{
			id:         fmt.Sprintf("task-%d-%d", time.Now().UnixNano(), m.seq),
			ref:        ref,
			platforms:  append([]string(nil), platforms...),
			outputDir:  outputDir,
			createdAt:  time.Now().Unix(),
			status:     StatusQueued,
			statusText: "等待下载...",
		}
		name := outputFileName(ref.ShortRepo(), ref.DisplayTag(), t.platforms)
		if len(refsRaw) == 1 {
			if custom := normalizeTarFileName(fileName); custom != "" {
				name = custom
			}
		}
		t.filePath = filepath.Join(outputDir, name)
		m.tasks[t.id] = t
		m.order = append(m.order, t.id)
		created = append(created, t.toInfo())
	}
	m.markTasksDirty()
	m.scheduleLocked()
	m.mu.Unlock()
	return created, nil
}

func normalizeImageSpecs(specs []ImageSpec) ([]ImageSpec, []registry.Reference, error) {
	var out []ImageSpec
	var refs []registry.Reference
	idxByKey := map[string]int{}
	for _, raw := range specs {
		r := strings.TrimSpace(raw.Ref)
		if r == "" {
			continue
		}
		ref, err := registry.ParseReference(r)
		if err != nil {
			return nil, nil, err
		}
		plats := uniqueStrings(raw.Platforms)
		if len(plats) == 0 {
			plats = []string{hostPlatform()}
		}
		key := ref.Repo + "@" + ref.Ref()
		if i, ok := idxByKey[key]; ok {
			out[i].Platforms = uniqueStrings(append(out[i].Platforms, plats...))
			continue
		}
		idxByKey[key] = len(out)
		out = append(out, ImageSpec{Ref: r, Platforms: plats})
		refs = append(refs, ref)
	}
	if len(out) == 0 {
		return nil, nil, errors.New("请输入至少一个镜像名称，例如 nginx:1.27 或 redis:7")
	}
	return out, refs, nil
}

func specsEqual(a, b []ImageSpec) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Ref != b[i].Ref || !stringSlicesEqual(a[i].Platforms, b[i].Platforms) {
			return false
		}
	}
	return true
}

func bundleOutputFileName(refs []registry.Reference, specs []ImageSpec) string {
	if len(specs) == 1 {
		return outputFileName(refs[0].ShortRepo(), refs[0].DisplayTag(), specs[0].Platforms)
	}
	repoPart := strings.ReplaceAll(refs[0].ShortRepo(), "/", "_")
	tagPart := strings.NewReplacer(":", "_", "@", "_", "/", "_").Replace(refs[0].DisplayTag())
	return sanitizeFilePart(fmt.Sprintf("%s_%s_bundle_%d.tar", repoPart, tagPart, len(specs)))
}

// CreateBundleTask 将多个镜像（各镜像可指定不同平台）合并为一个下载任务，最终产出一个支持 docker load -i 的 tar 文件。
func (m *Manager) CreateBundleTask(specs []ImageSpec, outputDir, fileName string) (TaskInfo, error) {
	merged, refs, err := normalizeImageSpecs(specs)
	if err != nil {
		return TaskInfo{}, err
	}
	m.mu.Lock()
	if strings.TrimSpace(outputDir) == "" {
		outputDir = m.settings.DefaultOutputDir
	}
	m.mu.Unlock()
	outputDir = strings.TrimSpace(outputDir)
	if err := os.MkdirAll(outputDir, 0o755); err != nil {
		return TaskInfo{}, fmt.Errorf("创建下载目录失败: %w", err)
	}

	m.mu.Lock()
	for _, id := range m.order {
		ex := m.tasks[id]
		if ex.outputDir != outputDir {
			continue
		}
		ex.mu.Lock()
		exSpecs := ex.effectiveSpecsLocked()
		exStatus := ex.status
		ex.mu.Unlock()
		if specsEqual(exSpecs, merged) {
			if exStatus == StatusQueued || exStatus == StatusResolving || exStatus == StatusDownloading || exStatus == StatusPacking || exStatus == StatusPaused {
				info := ex.toInfo()
				m.mu.Unlock()
				return info, nil
			}
		}
	}
	m.seq++
	t := &task{
		id:         fmt.Sprintf("task-%d-%d", time.Now().UnixNano(), m.seq),
		ref:        refs[0],
		specs:      merged,
		platforms:  unionSpecPlatforms(merged),
		outputDir:  outputDir,
		createdAt:  time.Now().Unix(),
		status:     StatusQueued,
		statusText: "等待下载...",
		images:     placeholderBundleImages(merged),
	}
	name := bundleOutputFileName(refs, merged)
	if custom := normalizeTarFileName(fileName); custom != "" {
		name = custom
	}
	t.filePath = filepath.Join(outputDir, name)
	m.tasks[t.id] = t
	m.order = append(m.order, t.id)
	info := t.toInfo()
	m.markTasksDirty()
	m.scheduleLocked()
	m.mu.Unlock()
	return info, nil
}

func (m *Manager) findTask(id string) (*task, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tasks[id]
	return t, ok
}

func (m *Manager) PauseTask(id string) error {
	t, ok := m.findTask(id)
	if !ok {
		return errors.New("任务不存在")
	}
	t.mu.Lock()
	st := t.status
	if st != StatusPaused && st != StatusCompleted && st != StatusError && st != StatusCanceled {
		t.status = StatusPaused
		t.statusText = "已暂停"
	}
	cancel := t.cancel
	t.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	m.markTasksDirty()
	return nil
}

func (m *Manager) ResumeTask(id string) error {
	t, ok := m.findTask(id)
	if !ok {
		return errors.New("任务不存在")
	}
	t.mu.Lock()
	st := t.status
	if st == StatusPaused || st == StatusError || st == StatusCanceled {
		t.status = StatusQueued
		t.statusText = "断点续传：等待队列调度..."
		t.errText = ""
	}
	t.mu.Unlock()
	m.markTasksDirty()
	m.schedule()
	return nil
}

func (m *Manager) RetryTask(id string) error {
	return m.ResumeTask(id)
}

func (m *Manager) CancelTask(id string) error {
	t, ok := m.findTask(id)
	if !ok {
		return errors.New("任务不存在")
	}
	t.mu.Lock()
	t.status = StatusCanceled
	t.statusText = "已取消"
	t.speedBps.Store(0)
	cancel := t.cancel
	t.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	m.markTasksDirty()
	return nil
}

func (m *Manager) RemoveTask(id string, deleteFiles bool) error {
	t, ok := m.findTask(id)
	if !ok {
		return nil
	}
	_ = m.CancelTask(id)
	m.mu.Lock()
	delete(m.tasks, id)
	for i, oid := range m.order {
		if oid == id {
			m.order = append(m.order[:i], m.order[i+1:]...)
			break
		}
	}
	m.mu.Unlock()

	if deleteFiles {
		t.mu.Lock()
		fp := t.filePath
		t.mu.Unlock()
		if fp != "" {
			_ = os.Remove(fp)
			_ = os.Remove(fp + ".part")
		}
	}
	// 彻底移出列表即释放该任务对层缓存的依赖记录；无其它镜像依赖的层会被自动清理
	m.releaseTaskDependencies(t)
	m.cleanupTaskScratchDir(t)
	m.saveTasksNow()
	return nil
}

func (m *Manager) ClearCompleted() {
	m.mu.Lock()
	var keep []string
	var removed []*task
	for _, id := range m.order {
		t := m.tasks[id]
		st := t.getStatus()
		if st == StatusCompleted || st == StatusCanceled {
			delete(m.tasks, id)
			removed = append(removed, t)
		} else {
			keep = append(keep, id)
		}
	}
	m.order = keep
	m.mu.Unlock()
	for _, t := range removed {
		m.releaseTaskDependencies(t)
		m.cleanupTaskScratchDir(t)
	}
	m.saveTasksNow()
}

func (m *Manager) PauseAll() {
	m.mu.Lock()
	ids := make([]string, len(m.order))
	copy(ids, m.order)
	m.mu.Unlock()
	for _, id := range ids {
		_ = m.PauseTask(id)
	}
}

func (m *Manager) ResumeAll() {
	m.mu.Lock()
	ids := make([]string, len(m.order))
	copy(ids, m.order)
	m.mu.Unlock()
	for _, id := range ids {
		_ = m.ResumeTask(id)
	}
}

func (m *Manager) GetTasks() []TaskInfo {
	m.mu.Lock()
	ids := make([]string, len(m.order))
	copy(ids, m.order)
	m.mu.Unlock()
	out := make([]TaskInfo, 0, len(ids))
	for _, id := range slices.Backward(ids) {
		if t, ok := m.findTask(id); ok {
			out = append(out, t.toInfo())
		}
	}
	return out
}

func (m *Manager) TestMirrors(mirrors []string) []MirrorTestResult {
	results := make([]MirrorTestResult, len(mirrors))
	var wg sync.WaitGroup
	for i, mURL := range mirrors {
		wg.Add(1)
		go func(i int, mURL string) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			d, err := m.client.CheckMirror(ctx, mURL)
			if err != nil {
				results[i] = MirrorTestResult{Mirror: mURL, OK: false, Message: err.Error()}
			} else {
				results[i] = MirrorTestResult{Mirror: mURL, OK: true, LatencyMs: d.Milliseconds(), Message: "连接正常"}
			}
		}(i, mURL)
	}
	wg.Wait()
	return results
}

func mirrorsForRef(base []string, ref registry.Reference) []string {
	mirrors := append([]string(nil), base...)
	if ref.RegistryHost == "" {
		return mirrors
	}
	direct := "https://" + ref.RegistryHost
	for _, mm := range mirrors {
		if strings.TrimRight(mm, "/") == direct || strings.HasSuffix(mm, ref.RegistryHost) {
			return mirrors
		}
	}
	return append([]string{direct}, mirrors...)
}

func appendUniqueStr(list []string, items ...string) []string {
	seen := make(map[string]bool, len(list))
	for _, v := range list {
		seen[v] = true
	}
	for _, v := range items {
		if v != "" && !seen[v] {
			seen[v] = true
			list = append(list, v)
		}
	}
	return list
}

func (m *Manager) runTask(ctx context.Context, t *task, runID int64) {
	// 每个任务独享自己的协程池，不与其他任务共用；本代际结束时销毁该池。
	pool := NewPool(m.GetSettings().WorkerPoolSize)
	t.mu.Lock()
	t.pool = pool
	t.mu.Unlock()
	defer func() {
		pool.Close()
		t.mu.Lock()
		if t.pool == pool {
			t.pool = nil
		}
		t.mu.Unlock()
	}()
	defer func() {
		// 兜底恢复 panic，避免单个异常导致任务槽位泄漏
		if r := recover(); r != nil {
			t.mu.Lock()
			if t.runID == runID && t.status != StatusPaused && t.status != StatusCanceled && t.status != StatusQueued {
				t.status = StatusError
				t.statusText = "下载异常"
				t.errText = fmt.Sprintf("内部异常: %v", r)
			}
			t.mu.Unlock()
			m.markTasksDirty()
		}
	}()

	m.mu.Lock()
	baseMirrors := append([]string(nil), m.settings.Mirrors...)
	maxRetries := m.settings.MaxRetries
	chunkThreshold := int64(m.settings.ChunkThresholdMB) << 20
	chunkSize := int64(m.settings.ChunkSizeMB) << 20
	stallTimeout := time.Duration(m.settings.StallTimeoutSec) * time.Second
	m.mu.Unlock()

	t.mu.Lock()
	specs := t.effectiveSpecsLocked()
	t.mu.Unlock()
	refs := make([]registry.Reference, 0, len(specs))
	for _, sp := range specs {
		r, err := registry.ParseReference(sp.Ref)
		if err != nil {
			m.finishWithError(ctx, t, runID, fmt.Errorf("解析镜像 %s 失败: %w", sp.Ref, err))
			return
		}
		refs = append(refs, r)
	}
	specMirrorsList := make([][]string, len(specs))
	for i := range specs {
		specMirrorsList[i] = mirrorsForRef(baseMirrors, refs[i])
	}

	if len(specMirrorsList[0]) > 0 {
		t.mu.Lock()
		t.mirror = specMirrorsList[0][0]
		t.mu.Unlock()
	}

	cacheDir := m.workingCacheDir(tOutputDir(t), t.id)
	sharedCache := m.useSharedCache()
	t.setCacheDir(cacheDir)
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		m.finishWithError(ctx, t, runID, fmt.Errorf("创建缓存目录失败: %w", err))
		return
	}
	outPath := t.filePath

	// 1. 解析各镜像各平台 manifest（多镜像任务按镜像分组打包）
	groups := make([]BundleImageGroup, 0, len(specs))
	bundleMeta := make([]bundleImageMeta, 0, len(specs))
	blobOwners := map[string][]int{}
	blobMirrors := map[string][]string{}
	seenBlobDigests := map[string]bool{}
	var allBlobs []trackedBlob
	var totalBytes int64
	multiImg := len(specs) > 1

	for si, sp := range specs {
		specRef := refs[0]
		if si < len(refs) {
			specRef = refs[si]
		}
		specMirrors := specMirrorsList[si]
		plats := sp.Platforms
		if len(plats) == 0 {
			plats = []string{hostPlatform()}
		}
		group := BundleImageGroup{
			RepoTag:   specRef.RepoTag(),
			Artifacts: make([]OCIManifestArtifact, 0, len(plats)),
		}
		if group.RepoTag == "" {
			group.RepoTag = specRef.ShortRepo()
		}
		bm := bundleImageMeta{
			info: BundleImageInfo{
				Ref:         sp.Ref,
				DisplayName: imageDisplayName(specRef),
				Platforms:   append([]string(nil), plats...),
			},
		}
		specBlobSeen := map[string]bool{}
		specLayerSeen := map[string]bool{}
		manifestDigestSeen := map[string]bool{}
		addBlob := func(digest string, size int64, isCfg bool) {
			if !specBlobSeen[digest] {
				specBlobSeen[digest] = true
				bm.blobDigests = append(bm.blobDigests, digest)
				bm.info.TotalBytes += size
			}
			if !isCfg && !specLayerSeen[digest] {
				specLayerSeen[digest] = true
				bm.layerDigests = append(bm.layerDigests, digest)
				bm.info.TotalLayers++
			}
			if !seenBlobDigests[digest] {
				seenBlobDigests[digest] = true
				allBlobs = append(allBlobs, trackedBlob{Digest: digest, Size: size, IsCfg: isCfg, Repo: specRef.Repo})
				totalBytes += size
			}
			owners := blobOwners[digest]
			alreadyOwner := false
			for _, o := range owners {
				if o == si {
					alreadyOwner = true
					break
				}
			}
			if !alreadyOwner {
				blobOwners[digest] = append(owners, si)
			}
			blobMirrors[digest] = appendUniqueStr(blobMirrors[digest], specMirrors...)
		}

		for pi, plat := range plats {
			if multiImg {
				t.setStatusRun(runID, StatusResolving, fmt.Sprintf("正在解析镜像清单 (镜像 %d/%d: %s · %s)...", si+1, len(specs), group.RepoTag, plat))
			} else {
				t.setStatusRun(runID, StatusResolving, fmt.Sprintf("正在解析镜像清单 (%d/%d: %s)...", pi+1, len(plats), plat))
			}
			mani, raw, mt, usedMirror, err := m.client.ResolveManifest(ctx, specMirrors, specRef, plat)
			if err != nil {
				m.finishWithError(ctx, t, runID, fmt.Errorf("镜像 %s 平台 %s: %w", group.RepoTag, plat, err))
				return
			}
			t.mu.Lock()
			t.mirror = usedMirror
			bm.info.Mirror = usedMirror
			t.mu.Unlock()
			h := sha256.Sum256(raw)
			manifestDigest := "sha256:" + hex.EncodeToString(h[:])

			if manifestDigestSeen[manifestDigest] {
				// 平台索引指向同一 manifest 时不重复添加
				continue
			}
			manifestDigestSeen[manifestDigest] = true
			art := OCIManifestArtifact{
				Platform:     plat,
				MediaType:    mt,
				Raw:          raw,
				Digest:       manifestDigest,
				ConfigDigest: mani.Config.Digest,
				ConfigSize:   mani.Config.Size,
				Layers:       make([]tarLayerInfo, 0, len(mani.Layers)),
			}
			addBlob(mani.Config.Digest, mani.Config.Size, true)
			for _, l := range mani.Layers {
				art.Layers = append(art.Layers, tarLayerInfo{Digest: l.Digest, Size: l.Size})
				addBlob(l.Digest, l.Size, false)
			}
			group.Artifacts = append(group.Artifacts, art)
		}
		groups = append(groups, group)
		bundleMeta = append(bundleMeta, bm)
	}

	uniqueLayerCount := 0
	for _, b := range allBlobs {
		if !b.IsCfg {
			uniqueLayerCount++
		}
	}
	t.totalBytes.Store(totalBytes)
	t.totalLayers.Store(int32(uniqueLayerCount))
	t.completedLayers.Store(0)
	t.blobsMu.Lock()
	t.blobs = allBlobs
	t.blobsMu.Unlock()
	t.mu.Lock()
	t.filePath = outPath
	t.bundleMeta = bundleMeta
	t.blobOwners = blobOwners
	t.layerMirrors = make(map[string]string)
	t.layerBytesPrev = make(map[string]int64)
	t.activeBlobs = make(map[string]int)
	t.mu.Unlock()
	t.computeLayers(StatusResolving, time.Now())
	// 开启共享缓存时登记本任务对各层（含 config）的依赖记录；关闭时释放旧依赖并使用私有临时目录
	if sharedCache {
		m.syncTaskDependencies(t, allBlobs, cacheDir)
	} else {
		m.releaseTaskDependencies(t)
	}
	m.saveTasksNow()

	if err := ctx.Err(); err != nil {
		m.finishWithError(ctx, t, runID, err)
		return
	}

	// 2. 并发下载 config + layers（使用本任务独享的协程池）
	t.setStatusRun(runID, StatusDownloading, "正在并发下载镜像层...")
	dlCtx, dlCancel := context.WithCancel(ctx)
	defer dlCancel()

	reportMirror := func(digest, mirror string) {
		t.mu.Lock()
		t.mirror = mirror
		if t.layerMirrors == nil {
			t.layerMirrors = make(map[string]string)
		}
		t.layerMirrors[digest] = mirror
		for _, oi := range t.blobOwners[digest] {
			if oi >= 0 && oi < len(t.bundleMeta) {
				t.bundleMeta[oi].info.Mirror = mirror
			}
		}
		t.mu.Unlock()
	}

	var firstErr error
	var errMu sync.Mutex
	setFirstErr := func(e error) {
		errMu.Lock()
		if firstErr == nil {
			firstErr = e
			dlCancel() // 某一层彻底失败时取消其它层，尽快结束并进入错误/重试
		}
		errMu.Unlock()
	}

	var blobWG sync.WaitGroup
	for i, b := range allBlobs {
		blobWG.Add(1)
		item := b
		seed := i
		blobRepo := item.Repo
		if blobRepo == "" {
			blobRepo = t.ref.Repo
		}
		bMirrors := blobMirrors[item.Digest]
		if len(bMirrors) == 0 {
			bMirrors = baseMirrors
		}
		// 编排 goroutine 不占用本任务协程池的 worker 名额；真正消耗带宽的网络传输均投递到该任务自己的 pool，
		// 避免 worker 内嵌套等待同池任务导致池满死锁，同时不占用其它任务的 worker。
		go func() {
			defer blobWG.Done()
			if sharedCache {
				// 共享缓存开启：同一 digest 通过信号量锁跨任务去重，后到者等待先下者写入后复用
				sem := m.blobLockSem(item.Digest)
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-dlCtx.Done():
					return
				}
			}
			if dlCtx.Err() != nil {
				return
			}
			var cacheHit bool
			if sharedCache {
				// 拿到锁后复查全局缓存（可能已被其它任务下好，或命中旧缓存目录需迁移复用）
				cacheHit = m.isOrMigrateCachedBlob(cacheDir, []string{t.legacyCacheDir()}, item.Digest, item.Size)
			} else {
				// 共享缓存关闭：不复用其它任务的层，仅续传本任务私有临时目录中已下完的部分
				cacheHit = isBlobCached(cacheDir, item.Digest, item.Size)
			}
			if cacheHit {
				if !item.IsCfg {
					t.completedLayers.Add(1)
				}
				return
			}
			if sharedCache {
				// 断点文件若还在旧缓存目录，一并迁移过来续传
				m.migrateLegacyParts(cacheDir, []string{t.legacyCacheDir()}, item.Digest)
			}
			t.mu.Lock()
			if t.activeBlobs == nil {
				t.activeBlobs = make(map[string]int)
			}
			t.activeBlobs[item.Digest]++
			t.mu.Unlock()
			defer func() {
				t.mu.Lock()
				t.activeBlobs[item.Digest]--
				t.mu.Unlock()
			}()
			var err error
			if item.Size >= chunkThreshold && item.Size >= 8<<20 && m.probeRange(dlCtx, bMirrors, seed, blobRepo, item.Digest, stallTimeout) {
				err = m.downloadBlobChunked(dlCtx, pool, bMirrors, seed, blobRepo, item.Digest, item.Size, cacheDir, chunkSize, maxRetries, stallTimeout, reportMirror)
			} else {
				doneCh := make(chan error, 1)
				pool.Submit(func() {
					doneCh <- m.downloadBlobSingle(dlCtx, bMirrors, seed, blobRepo, item.Digest, item.Size, cacheDir, maxRetries, stallTimeout, reportMirror)
				})
				err = <-doneCh
			}
			if err != nil {
				if dlCtx.Err() != nil {
					return
				}
				setFirstErr(err)
				return
			}
			if !item.IsCfg {
				t.completedLayers.Add(1)
			}
		}()
	}
	blobWG.Wait()

	if ctx.Err() != nil {
		m.finishWithError(ctx, t, runID, ctx.Err())
		return
	}
	if firstErr != nil {
		m.finishWithError(ctx, t, runID, firstErr)
		return
	}

	// 3. 打包：单镜像单平台为 docker save 格式，多镜像/多架构合并为一个支持 docker load -i 的 tar
	var err error
	if len(groups) == 1 && len(groups[0].Artifacts) == 1 {
		t.setStatusRun(runID, StatusPacking, "校验完成，正在打包 .tar 文件...")
		g := groups[0]
		err = WriteDockerSaveTar(ctx, cacheDir, outPath, g.Artifacts[0].ConfigDigest, g.Artifacts[0].ConfigSize, g.RepoTag, g.Artifacts[0].Layers)
	} else {
		t.setStatusRun(runID, StatusPacking, "校验完成，正在合并打包所有镜像与架构到单个 .tar...")
		err = WriteMultiImageOCITar(ctx, cacheDir, outPath, groups)
	}
	if err != nil {
		m.finishWithError(ctx, t, runID, fmt.Errorf("打包 tar 失败: %w", err))
		return
	}
	t.mu.Lock()
	if t.runID == runID && t.status != StatusPaused && t.status != StatusCanceled {
		t.status = StatusCompleted
		t.statusText = "下载完成"
		t.filePath = outPath
		t.finishedAt = time.Now().Unix()
	}
	t.mu.Unlock()
	t.computeLayers(StatusCompleted, time.Now())
	// 打包完成后清理下载目录下遗留的旧版 .docker-cache 目录
	m.cleanupLegacyCacheDir(tOutputDir(t))
	if !sharedCache {
		// 缓存关闭时，打包完成后清理本任务私有临时层文件目录，不留缓存副本
		m.cleanupTaskScratchDir(t)
	}
	m.markTasksDirty()
	m.saveTasksNow()
}

func (m *Manager) finishWithError(ctx context.Context, t *task, runID int64, err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.runID != runID {
		return
	}
	st := t.status
	if st == StatusPaused || st == StatusCanceled || st == StatusCompleted || st == StatusQueued {
		return
	}
	if errors.Is(err, context.Canceled) && ctx.Err() != nil {
		t.status = StatusCanceled
		t.statusText = "已取消"
	} else {
		t.status = StatusError
		t.statusText = "下载失败"
		t.errText = err.Error()
	}
	t.finishedAt = time.Now().Unix()
	m.markTasksDirty()
}

// blobLockSem 返回指定 digest 的容量为 1 的信号量锁（可响应 context 取消）。
func (m *Manager) blobLockSem(digest string) chan struct{} {
	v, _ := m.blobLocks.LoadOrStore(digest, make(chan struct{}, 1))
	return v.(chan struct{})
}

func isBlobCached(cacheDir, digest string, size int64) bool {
	st, err := os.Stat(filepath.Join(cacheDir, registry.DigestHex(digest)))
	if err != nil || st.IsDir() {
		return false
	}
	return size <= 0 || st.Size() == size
}

// probeRange 探测是否支持 HTTP Range (206)。单个源探测超时或卡住也继续尝试下一个源。
func (m *Manager) probeRange(ctx context.Context, mirrors []string, seed int, repo, digest string, stallTimeout time.Duration) bool {
	if stallTimeout <= 0 {
		stallTimeout = 30 * time.Second
	}
	for i := range mirrors {
		mirror := mirrors[(seed+i)%len(mirrors)]
		attemptCtx, cancel := context.WithTimeout(ctx, stallTimeout)
		resp, err := m.client.OpenBlob(attemptCtx, mirror, repo, digest, "bytes=0-0")
		if err != nil {
			cancel()
			continue
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 128))
		resp.Body.Close()
		isPartial := resp.StatusCode == http.StatusPartialContent
		cancel()
		if isPartial {
			return true
		}
	}
	return false
}

func reportMirrorOrNoop(fn func(string, string), digest, mirror string) {
	if fn != nil {
		fn(digest, mirror)
	}
}

func (m *Manager) downloadBlobSingle(ctx context.Context, mirrors []string, seed int, repo, digest string, size int64, cacheDir string, maxRetries int, stallTimeout time.Duration, reportMirror func(string, string)) error {
	finalPath := filepath.Join(cacheDir, registry.DigestHex(digest))
	partPath := finalPath + ".part"
	totalAttempts := max((maxRetries+1)*len(mirrors), 1)
	var lastErr error
	for attempt := range totalAttempts {
		if err := ctx.Err(); err != nil {
			return err
		}
		var existing int64
		if st, err := os.Stat(partPath); err == nil {
			existing = st.Size()
		}
		if size > 0 && existing > size {
			_ = os.Truncate(partPath, 0)
			existing = 0
		}
		if size > 0 && existing == size {
			// 已下完但尚未改名（例如上次打包前退出），直接校验
			if err := verifyAndRename(partPath, finalPath, digest); err == nil {
				return nil
			}
			_ = os.Remove(partPath)
			existing = 0
		}

		mirror := mirrors[(seed+attempt)%len(mirrors)]
		reportMirrorOrNoop(reportMirror, digest, mirror)
		rangeHdr := ""
		if existing > 0 {
			rangeHdr = fmt.Sprintf("bytes=%d-", existing)
		}
		attemptCtx, attemptCancel := context.WithCancel(ctx)
		watchdog := newStallWatchdog(stallTimeout, attemptCancel)
		resp, err := m.client.OpenBlob(attemptCtx, mirror, repo, digest, rangeHdr)
		if err != nil {
			watchdog.Stop()
			attemptCancel()
			if ctx.Err() != nil {
				return ctx.Err()
			}
			lastErr = err
		} else {
			flags := os.O_CREATE | os.O_WRONLY | os.O_TRUNC
			if existing > 0 && resp.StatusCode == http.StatusPartialContent {
				flags = os.O_CREATE | os.O_WRONLY
			} else {
				existing = 0
			}
			f, openErr := os.OpenFile(partPath, flags, 0o644)
			if openErr != nil {
				watchdog.Stop()
				attemptCancel()
				resp.Body.Close()
				return openErr
			}
			if existing > 0 {
				if _, err := f.Seek(0, io.SeekEnd); err != nil {
					f.Close()
					watchdog.Stop()
					attemptCancel()
					resp.Body.Close()
					return err
				}
			}
			n, cpErr := io.Copy(f, &activityReader{r: resp.Body, w: watchdog})
			watchdog.Stop()
			resp.Body.Close()
			f.Close()
			stalled := watchdog.timedOut.Load()
			attemptCancel()

			if ctx.Err() != nil {
				return ctx.Err()
			}
			if stalled {
				// 长时间无数据被看门狗中断：保留已写入的断点字节，立即切换下一个镜像源（不退避等待）
				lastErr = fmt.Errorf("镜像源 %s 超过 %s 未传输数据，已自动切换镜像源", mirror, stallTimeout)
				log.Printf("[下载] %s", lastErr.Error())
				continue
			}
			if cpErr != nil {
				lastErr = cpErr
			} else if size > 0 && existing+n != size {
				lastErr = fmt.Errorf("镜像层大小不符: 期望 %d 字节，实际得到 %d 字节", size, existing+n)
			} else if err := verifyAndRename(partPath, finalPath, digest); err != nil {
				lastErr = err
				_ = os.Remove(partPath) // digest 不匹配说明数据损坏，不复用
			} else {
				return nil
			}
		}
		if err := sleepBackoff(ctx, attempt); err != nil {
			return err
		}
	}
	return fmt.Errorf("下载镜像层失败 (digest %s): %w", shortDigest(digest), lastErr)
}

func (m *Manager) downloadBlobChunked(ctx context.Context, pool *Pool, mirrors []string, seed int, repo, digest string, size int64, cacheDir string, chunkSize int64, maxRetries int, stallTimeout time.Duration, reportMirror func(string, string)) error {
	if pool == nil {
		pool = NewPool(4)
		defer pool.Close()
	}
	hexName := registry.DigestHex(digest)
	finalPath := filepath.Join(cacheDir, hexName)
	if chunkSize <= 0 {
		chunkSize = 16 << 20
	}
	type chunkRange struct {
		idx        int
		start, end int64
		partPath   string
	}
	var chunks []chunkRange
	for start, idx := int64(0), 0; start < size; start, idx = start+chunkSize, idx+1 {
		end := min(start+chunkSize-1, size-1)
		chunks = append(chunks, chunkRange{
			idx:      idx,
			start:    start,
			end:      end,
			partPath: filepath.Join(cacheDir, fmt.Sprintf("%s.part.%d", hexName, idx)),
		})
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var firstErr error
	var errMu sync.Mutex
	var wg sync.WaitGroup

	for _, c := range chunks {
		expectedLen := c.end - c.start + 1
		if st, err := os.Stat(c.partPath); err == nil && st.Size() == expectedLen {
			continue
		}
		wg.Add(1)
		item := c
		pool.Submit(func() {
			defer wg.Done()
			err := m.downloadRangePart(ctx, mirrors, seed+item.idx, repo, digest, item.start, item.end, item.partPath, maxRetries, stallTimeout, reportMirror)
			if err != nil && ctx.Err() == nil {
				errMu.Lock()
				if firstErr == nil {
					firstErr = err
					cancel()
				}
				errMu.Unlock()
			}
		})
	}
	wg.Wait()
	if firstErr != nil {
		return firstErr
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	// 合并所有分块到 .part 并做整体 sha256 校验
	assemblePath := finalPath + ".part.assemble"
	out, err := os.OpenFile(assemblePath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	h := sha256.New()
	writer := io.MultiWriter(out, h)
	for _, c := range chunks {
		pf, err := os.Open(c.partPath)
		if err != nil {
			out.Close()
			os.Remove(assemblePath)
			return err
		}
		_, err = io.Copy(writer, pf)
		pf.Close()
		if err != nil {
			out.Close()
			os.Remove(assemblePath)
			return err
		}
	}
	closeErr := out.Close()
	gotDigest := "sha256:" + hex.EncodeToString(h.Sum(nil))
	if closeErr != nil {
		os.Remove(assemblePath)
		return closeErr
	}
	if !strings.EqualFold(gotDigest, digest) {
		os.Remove(assemblePath)
		// 分块数据有误时清理分块文件，避免下次继续使用坏块
		for _, c := range chunks {
			_ = os.Remove(c.partPath)
		}
		return fmt.Errorf("镜像层 sha256 校验失败: 期望 %s，实际 %s", digest, gotDigest)
	}
	if err := os.Rename(assemblePath, finalPath); err != nil {
		_ = os.Remove(finalPath)
		if err := os.Rename(assemblePath, finalPath); err != nil {
			os.Remove(assemblePath)
			return err
		}
	}
	for _, c := range chunks {
		_ = os.Remove(c.partPath)
	}
	return nil
}

func (m *Manager) downloadRangePart(ctx context.Context, mirrors []string, seed int, repo, digest string, start, end int64, partPath string, maxRetries int, stallTimeout time.Duration, reportMirror func(string, string)) error {
	expectedLen := end - start + 1
	totalAttempts := (maxRetries + 1) * len(mirrors)
	var lastErr error
	for attempt := range totalAttempts {
		if err := ctx.Err(); err != nil {
			return err
		}
		var existing int64
		if st, err := os.Stat(partPath); err == nil {
			existing = st.Size()
		}
		if existing > expectedLen {
			_ = os.Truncate(partPath, 0)
			existing = 0
		}
		if existing == expectedLen {
			return nil
		}
		mirror := mirrors[(seed+attempt)%len(mirrors)]
		reportMirrorOrNoop(reportMirror, digest, mirror)
		rangeHdr := fmt.Sprintf("bytes=%d-%d", start+existing, end)
		attemptCtx, attemptCancel := context.WithCancel(ctx)
		watchdog := newStallWatchdog(stallTimeout, attemptCancel)
		resp, err := m.client.OpenBlob(attemptCtx, mirror, repo, digest, rangeHdr)
		if err != nil {
			watchdog.Stop()
			attemptCancel()
			if ctx.Err() != nil {
				return ctx.Err()
			}
			lastErr = err
		} else {
			flags := os.O_CREATE | os.O_WRONLY
			if existing == 0 || resp.StatusCode != http.StatusPartialContent {
				flags |= os.O_TRUNC
				existing = 0
			}
			f, openErr := os.OpenFile(partPath, flags, 0o644)
			if openErr != nil {
				watchdog.Stop()
				attemptCancel()
				resp.Body.Close()
				return openErr
			}
			if existing > 0 {
				if _, err := f.Seek(existing, io.SeekStart); err != nil {
					f.Close()
					watchdog.Stop()
					attemptCancel()
					resp.Body.Close()
					return err
				}
			}
			n, cpErr := io.Copy(f, io.LimitReader(&activityReader{r: resp.Body, w: watchdog}, expectedLen-existing))
			watchdog.Stop()
			resp.Body.Close()
			f.Close()
			stalled := watchdog.timedOut.Load()
			attemptCancel()

			if ctx.Err() != nil {
				return ctx.Err()
			}
			if stalled {
				lastErr = fmt.Errorf("镜像源 %s 分块超过 %s 未传输数据，已自动切换镜像源", mirror, stallTimeout)
				log.Printf("[下载] %s", lastErr.Error())
				continue
			}
			if cpErr != nil {
				lastErr = cpErr
			} else if n != expectedLen-existing {
				lastErr = fmt.Errorf("分块下载字节数不足 (%d/%d)", n, expectedLen-existing)
			} else {
				return nil
			}
		}
		if err := sleepBackoff(ctx, attempt); err != nil {
			return err
		}
	}
	return fmt.Errorf("下载分块失败: %w", lastErr)
}

func verifyAndRename(partPath, finalPath, wantDigest string) error {
	f, err := os.Open(partPath)
	if err != nil {
		return err
	}
	got, err := registry.VerifyDigest(f)
	f.Close()
	if err != nil {
		return err
	}
	if !strings.EqualFold(got, wantDigest) {
		return fmt.Errorf("sha256 校验失败: 期望 %s，实际 %s", wantDigest, got)
	}
	if err := os.Rename(partPath, finalPath); err != nil {
		_ = os.Remove(finalPath)
		return os.Rename(partPath, finalPath)
	}
	return nil
}

func sleepBackoff(ctx context.Context, attempt int) error {
	d := min(time.Duration(attempt+1)*800*time.Millisecond, 5*time.Second)
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func shortDigest(d string) string {
	d = registry.DigestHex(d)
	if len(d) > 12 {
		return d[:12]
	}
	return d
}

func splitImageInputs(s string) []string {
	fields := strings.FieldsFunc(s, func(r rune) bool {
		return r == '\n' || r == '\r' || r == '\t' || r == ' ' || r == ',' || r == ';'
	})
	seen := map[string]bool{}
	var out []string
	for _, f := range fields {
		f = strings.TrimSpace(f)
		if f == "" || strings.HasPrefix(f, "#") || seen[f] {
			continue
		}
		seen[f] = true
		out = append(out, f)
	}
	return out
}

func stringSlicesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func uniqueStrings(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

// InspectImage 查询指定镜像在 Registry 上实际支持的平台列表。
func (m *Manager) InspectImage(imageRef string) (*ImageInspectResult, error) {
	ref, err := registry.ParseReference(imageRef)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	mirrors := append([]string(nil), m.settings.Mirrors...)
	m.mu.Unlock()

	if ref.RegistryHost != "" {
		direct := "https://" + ref.RegistryHost
		found := false
		for _, mm := range mirrors {
			if strings.TrimRight(mm, "/") == direct || strings.HasSuffix(mm, ref.RegistryHost) {
				found = true
				break
			}
		}
		if !found {
			mirrors = append([]string{direct}, mirrors...)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	opts, usedMirror, err := m.client.InspectPlatforms(ctx, mirrors, ref)
	if err != nil {
		return nil, err
	}
	list := make([]PlatformInfo, 0, len(opts))
	for _, o := range opts {
		list = append(list, PlatformInfo{OS: o.OS, Architecture: o.Architecture, Variant: o.Variant, Platform: o.Platform})
	}
	defPlat := hostPlatform()
	foundDef := false
	for _, p := range list {
		if p.Platform == defPlat {
			foundDef = true
			break
		}
	}
	if !foundDef && len(list) > 0 {
		defPlat = list[0].Platform
	}
	repoTag := ref.RepoTag()
	if repoTag == "" {
		repoTag = ref.ShortRepo()
	}
	return &ImageInspectResult{
		Input:           imageRef,
		RepoTag:         repoTag,
		UsedMirror:      usedMirror,
		DefaultPlatform: defPlat,
		Platforms:       list,
	}, nil
}
