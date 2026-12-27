package downloader

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jun3372/docker-downloader/internal/registry"
)

type cacheTestReg struct {
	mu        sync.Mutex
	blobs     map[string][]byte            // digest -> content
	manifests map[string]map[string][]byte // repo -> tag -> manifest JSON
	counts    map[string]int               // digest -> GET 请求数
	slow      string
	slowHit   atomic.Int32
	gate      chan struct{}
}

func newCacheTestReg() *cacheTestReg {
	return &cacheTestReg{
		blobs:     map[string][]byte{},
		manifests: map[string]map[string][]byte{},
		counts:    map[string]int{},
		gate:      make(chan struct{}),
	}
}

func (f *cacheTestReg) digest(b []byte) string {
	h := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(h[:])
}

func (f *cacheTestReg) addImage(repo, tag string, layers [][]byte, variant string) (cfgDigest string, layerDigests []string) {
	cfg := []byte(`{"architecture":"amd64","os":"linux","variant":"` + variant + `"}`)
	cfgDigest = f.digest(cfg)
	f.blobs[cfgDigest] = cfg
	layerDescs := make([]map[string]any, 0, len(layers))
	for _, l := range layers {
		d := f.digest(l)
		f.blobs[d] = l
		layerDigests = append(layerDigests, d)
		layerDescs = append(layerDescs, map[string]any{
			"mediaType": "application/vnd.oci.image.layer.v1.tar+gzip",
			"digest":    d,
			"size":      len(l),
		})
	}
	doc := map[string]any{
		"schemaVersion": 2,
		"mediaType":     "application/vnd.oci.image.manifest.v1+json",
		"config":        map[string]any{"mediaType": "application/vnd.oci.image.config.v1+json", "digest": cfgDigest, "size": len(cfg)},
		"layers":        layerDescs,
	}
	mb, _ := json.Marshal(doc)
	f.mu.Lock()
	if f.manifests[repo] == nil {
		f.manifests[repo] = map[string][]byte{}
	}
	f.manifests[repo][tag] = mb
	f.mu.Unlock()
	return cfgDigest, layerDigests
}

func (f *cacheTestReg) count(d string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.counts[d]
}

func (f *cacheTestReg) server(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/v2/") && strings.Contains(r.URL.Path, "/manifests/") {
			idx := strings.Index(r.URL.Path, "/manifests/")
			repo := strings.TrimPrefix(r.URL.Path[:idx], "/v2/")
			ref := r.URL.Path[idx+len("/manifests/"):]
			f.mu.Lock()
			mb, ok := f.manifests[repo][ref]
			f.mu.Unlock()
			if !ok {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/vnd.oci.image.manifest.v1+json")
			w.Header().Set("Docker-Content-Digest", f.digest(mb))
			w.Write(mb)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/v2/") && strings.Contains(r.URL.Path, "/blobs/") {
			idx := strings.Index(r.URL.Path, "/blobs/")
			d := r.URL.Path[idx+len("/blobs/"):]
			f.mu.Lock()
			b, ok := f.blobs[d]
			f.counts[d]++
			f.mu.Unlock()
			if !ok {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Length", strconv.Itoa(len(b)))
			if d == f.slow {
				head := len(b) / 4
				if head == 0 {
					head = len(b)
				}
				w.WriteHeader(http.StatusOK)
				w.Write(b[:head])
				if fl, ok := w.(http.Flusher); ok {
					fl.Flush()
				}
				f.slowHit.Add(1)
				select {
				case <-f.gate:
					w.Write(b[head:])
				case <-r.Context().Done():
				}
				return
			}
			w.Write(b)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func cacheTestSettings(srvURL string) Settings {
	s := DefaultSettings()
	s.Mirrors = []string{srvURL}
	s.MaxConcurrentTasks = 4
	s.ChunkThresholdMB = 64
	s.CacheEnabled = true
	return s
}

func waitCacheTaskStatus(t *testing.T, m *Manager, id, want string, timeout time.Duration) TaskInfo {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var last TaskInfo
	for time.Now().Before(deadline) {
		last = findInfo(t, m, id)
		if last.Status == want {
			return last
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("任务 %s 未在 %s 内进入 %s（当前 %s: %s %s）", id, timeout, want, last.Status, last.StatusText, last.Error)
	return last
}

func cacheBlobFile(t *testing.T, cacheDir, digest string) string {
	t.Helper()
	return filepath.Join(cacheDir, registry.DigestHex(digest))
}

func assertFileGone(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("期望文件已删除: %s (err=%v)", path, err)
	}
}

func assertFileExists(t *testing.T, path string) {
	t.Helper()
	if st, err := os.Stat(path); err != nil || st.IsDir() {
		t.Fatalf("期望文件存在: %s (err=%v)", path, err)
	}
}

func TestSharedBlobCacheAcrossTasksAndDirs(t *testing.T) {
	l0, _ := makeGzipLayer(t, map[string]string{"base.txt": "common base layer content"})
	la, _ := makeGzipLayer(t, map[string]string{"a.txt": "only in image A"})
	lb, _ := makeGzipLayer(t, map[string]string{"b.txt": "only in image B"})
	reg := newCacheTestReg()
	_, dA := reg.addImage("library/cachea", "latest", [][]byte{l0, la}, "a")
	reg.addImage("library/cacheb", "latest", [][]byte{l0, lb}, "b")
	srv := reg.server(t)

	m := newTestManager(t, cacheTestSettings(srv.URL), filepath.Join(t.TempDir(), "app.db"))
	defer m.Close()

	dirA, dirB := t.TempDir(), t.TempDir()
	a, err := m.CreateTasks("cachea:latest", []string{"linux/amd64"}, dirA, "")
	if err != nil {
		t.Fatal(err)
	}
	waitCacheTaskStatus(t, m, a[0].ID, StatusCompleted, 10*time.Second)
	shared := dA[0]
	if got := reg.count(shared); got != 1 {
		t.Fatalf("任务 A 共享层应下载 1 次，实际 %d", got)
	}
	layersA := findInfo(t, m, a[0].ID).Layers

	// 不同保存目录的任务 B 共享 L0，应直接命中全局缓存，L0 请求数不再增加
	b, err := m.CreateTasks("cacheb:latest", []string{"linux/amd64"}, dirB, "")
	if err != nil {
		t.Fatal(err)
	}
	waitCacheTaskStatus(t, m, b[0].ID, StatusCompleted, 10*time.Second)
	if got := reg.count(shared); got != 1 {
		t.Fatalf("任务 B 应直接复用全局缓存层而不重新下载，L0 请求数=%d", got)
	}
	if _, err := os.Stat(filepath.Join(dirB, ".docker-cache")); !os.IsNotExist(err) {
		t.Fatalf("保存目录下不应再生成 .docker-cache: err=%v", err)
	}
	layersB := findInfo(t, m, b[0].ID).Layers
	if len(layersB) != len(layersA) {
		t.Fatalf("层数量不一致: %d vs %d", len(layersB), len(layersA))
	}
	for _, l := range layersB {
		if l.Digest == shared && l.Status != StatusCompleted {
			t.Fatalf("任务 B 共享层状态应为 completed: %+v", l)
		}
	}
}

func TestConcurrentSameLayerWaitsAndReuses(t *testing.T) {
	// 使用较大层确保单流慢速传输窗口充足
	l0 := bytes.Repeat([]byte("shared-slow-layer-payload-"), 16384)
	reg := newCacheTestReg()
	_, _ = reg.addImage("library/cachewa", "latest", [][]byte{l0}, "wa")
	_, _ = reg.addImage("library/cachewb", "latest", [][]byte{l0}, "wb")
	reg.slow = reg.digest(l0)
	srv := reg.server(t)

	s := cacheTestSettings(srv.URL)
	s.MaxConcurrentTasks = 2
	m := newTestManager(t, s, filepath.Join(t.TempDir(), "app.db"))
	defer m.Close()

	a, err := m.CreateTasks("cachewa:latest", []string{"linux/amd64"}, t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	// 等待任务 A 的慢层已建立连接并开始传输（阻塞在 gate）
	deadline := time.Now().Add(5 * time.Second)
	for reg.slowHit.Load() < 1 {
		if time.Now().After(deadline) {
			t.Fatalf("任务 A 慢层未开始传输")
		}
		time.Sleep(20 * time.Millisecond)
	}

	b, err := m.CreateTasks("cachewb:latest", []string{"linux/amd64"}, t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if got := reg.count(reg.slow); got != 1 {
		t.Fatalf("等待期间同一 digest 只应发起 1 次网络下载，实际 %d", got)
	}
	close(reg.gate)

	waitCacheTaskStatus(t, m, a[0].ID, StatusCompleted, 10*time.Second)
	infoB := waitCacheTaskStatus(t, m, b[0].ID, StatusCompleted, 10*time.Second)
	if got := reg.count(reg.slow); got != 1 {
		t.Fatalf("放行后任务 B 应复用任务 A 下好的缓存，digest 请求总数应为 1，实际 %d", got)
	}
	for _, l := range infoB.Layers {
		if !l.IsConfig && l.Status != StatusCompleted {
			t.Fatalf("任务 B 层状态异常: %+v", l)
		}
	}
}

func TestLayerCacheRefCountAndCleanup(t *testing.T) {
	lShared, _ := makeGzipLayer(t, map[string]string{"shared.txt": "shared layer bytes"})
	la, _ := makeGzipLayer(t, map[string]string{"a.txt": "layer only A"})
	lb, _ := makeGzipLayer(t, map[string]string{"b.txt": "layer only B"})
	reg := newCacheTestReg()
	_, digestsA := reg.addImage("library/refa", "latest", [][]byte{lShared, la}, "ra")
	reg.addImage("library/refb", "latest", [][]byte{lShared, lb}, "rb")
	srv := reg.server(t)

	m := newTestManager(t, cacheTestSettings(srv.URL), filepath.Join(t.TempDir(), "app.db"))
	defer m.Close()
	cacheDir := m.GetSettings().CacheDir

	a, _ := m.CreateTasks("refa:latest", []string{"linux/amd64"}, t.TempDir(), "")
	b, _ := m.CreateTasks("refb:latest", []string{"linux/amd64"}, t.TempDir(), "")
	infoA := waitCacheTaskStatus(t, m, a[0].ID, StatusCompleted, 10*time.Second)
	infoB := waitCacheTaskStatus(t, m, b[0].ID, StatusCompleted, 10*time.Second)

	sharedDigest := digestsA[0]
	onlyADigest := digestsA[1]
	if got, _ := m.layerDepsSnapshot(sharedDigest); got != 2 {
		t.Fatalf("共享层应被 2 个任务依赖，实际 %d", got)
	}
	if got, _ := m.layerDepsSnapshot(onlyADigest); got != 1 {
		t.Fatalf("A 独有层应只被 1 个任务依赖，实际 %d", got)
	}

	sharedFile := cacheBlobFile(t, cacheDir, sharedDigest)
	onlyAFile := cacheBlobFile(t, cacheDir, onlyADigest)
	assertFileExists(t, sharedFile)
	assertFileExists(t, onlyAFile)

	// 删除任务 A（不勾选删除 .tar 文件）：A 的 .tar 保留，A 独有层缓存清理，共享层因仍被 B 依赖而保留
	if err := m.RemoveTask(a[0].ID, false); err != nil {
		t.Fatal(err)
	}
	assertFileExists(t, infoA.FilePath)
	assertFileExists(t, sharedFile)
	assertFileGone(t, onlyAFile)
	if got, ids := m.layerDepsSnapshot(sharedDigest); got != 1 || len(ids) != 1 || ids[0] != b[0].ID {
		t.Fatalf("移除 A 后共享层依赖应只剩 B，实际 count=%d ids=%v", got, ids)
	}
	rows, _ := m.st.loadLayerCache()
	for _, r := range rows {
		if r.Digest == onlyADigest {
			t.Fatalf("A 独有层的 layer_cache 记录也应被删除")
		}
	}

	// 删除最后一个依赖任务 B（勾选删除 .tar 文件）：B 的 .tar 与共享层缓存一并删除
	if err := m.RemoveTask(b[0].ID, true); err != nil {
		t.Fatal(err)
	}
	assertFileGone(t, infoB.FilePath)
	assertFileGone(t, sharedFile)
	rows, _ = m.st.loadLayerCache()
	for _, r := range rows {
		if r.Digest == sharedDigest {
			t.Fatalf("最后一个依赖移除后共享层的 layer_cache 记录应删除")
		}
	}
}

func TestTrashAndInvalidCleanupReleaseRules(t *testing.T) {
	l1, _ := makeGzipLayer(t, map[string]string{"trash.txt": "trash layer payload"})
	reg := newCacheTestReg()
	_, digests := reg.addImage("library/trashtest", "latest", [][]byte{l1}, "t")
	srv := reg.server(t)

	m := newTestManager(t, cacheTestSettings(srv.URL), filepath.Join(t.TempDir(), "app.db"))
	defer m.Close()
	cacheDir := m.GetSettings().CacheDir

	created, err := m.CreateTasks("trashtest:latest", []string{"linux/amd64"}, t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	id := created[0].ID
	waitCacheTaskStatus(t, m, id, StatusCompleted, 10*time.Second)
	layerFile := cacheBlobFile(t, cacheDir, digests[0])
	assertFileExists(t, layerFile)

	// 移入回收站不释放依赖；还原后依然保留
	if err := m.MoveToTrash(id); err != nil {
		t.Fatal(err)
	}
	assertFileExists(t, layerFile)
	if got, _ := m.layerDepsSnapshot(digests[0]); got != 1 {
		t.Fatalf("移入回收站后依赖应保留，实际 %d", got)
	}
	if err := m.RestoreFromTrash(id); err != nil {
		t.Fatal(err)
	}
	if err := m.MoveToTrash(id); err != nil {
		t.Fatal(err)
	}
	// 清空回收站 → 任务彻底移出列表 → 释放依赖并清理缓存
	if err := m.ClearTrash(); err != nil {
		t.Fatal(err)
	}
	assertFileGone(t, layerFile)
	if got, _ := m.layerDepsSnapshot(digests[0]); got != 0 {
		t.Fatalf("清空回收站后依赖应为 0，实际 %d", got)
	}

	// 清除失效任务同样释放依赖
	layer2 := bytes.Repeat([]byte("x"), 2048)
	d2 := "sha256:" + sha256Hex(layer2)
	fakeDir := filepath.Join(m.GetSettings().CacheDir)
	if err := os.MkdirAll(fakeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	fakeFile := filepath.Join(fakeDir, strings.TrimPrefix(d2, "sha256:"))
	if err := os.WriteFile(fakeFile, layer2, 0o644); err != nil {
		t.Fatal(err)
	}
	seedLocalTask(t, m, "err-task-cache", StatusError, filepath.Join(t.TempDir(), "err.tar"))
	if tk, ok := m.findTask("err-task-cache"); ok {
		m.syncTaskDependencies(tk, []trackedBlob{{Digest: d2, Size: int64(len(layer2))}}, fakeDir)
	}
	if n := m.ClearInvalidTasks(); n == 0 {
		t.Fatalf("应有失效任务被清理")
	}
	assertFileGone(t, fakeFile)
}

func TestCacheDirPersistAndRestartRebuild(t *testing.T) {
	lShared, _ := makeGzipLayer(t, map[string]string{"s.txt": "persistent shared layer"})
	la, _ := makeGzipLayer(t, map[string]string{"a.txt": "persist A"})
	reg := newCacheTestReg()
	_, digestsA := reg.addImage("library/persista", "latest", [][]byte{lShared, la}, "pa")
	_, _ = reg.addImage("library/persistb", "latest", [][]byte{lShared}, "pb")
	srv := reg.server(t)

	dbPath := filepath.Join(t.TempDir(), "app.db")
	customCache := filepath.Join(t.TempDir(), "custom-layer-cache")

	m1 := newTestManager(t, cacheTestSettings(srv.URL), dbPath)
	s := m1.GetSettings()
	s.CacheDir = customCache
	m1.UpdateSettings(s)

	a, err := m1.CreateTasks("persista:latest", []string{"linux/amd64"}, t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := m1.CreateTasks("persistb:latest", []string{"linux/amd64"}, t.TempDir(), "")
	waitCacheTaskStatus(t, m1, a[0].ID, StatusCompleted, 10*time.Second)
	waitCacheTaskStatus(t, m1, b[0].ID, StatusCompleted, 10*time.Second)
	m1.Close()

	saved, ok := LoadSavedSettings(dbPath)
	if !ok || saved.CacheDir != customCache {
		t.Fatalf("缓存目录设置未持久化到 SQLite: ok=%v dir=%q", ok, saved.CacheDir)
	}
	sharedFile := cacheBlobFile(t, customCache, digestsA[0])

	m2 := NewManager(saved, dbPath)
	defer m2.Close()
	if m2.GetSettings().CacheDir != customCache {
		t.Fatalf("重启后缓存目录应为自定义目录，实际 %s", m2.GetSettings().CacheDir)
	}
	assertFileExists(t, sharedFile)
	if got, _ := m2.layerDepsSnapshot(digestsA[0]); got != 2 {
		t.Fatalf("重启后共享层依赖应重建为 2，实际 %d", got)
	}

	// 重启后逐个删除任务验证引用计数
	if err := m2.RemoveTask(a[0].ID, true); err != nil {
		t.Fatal(err)
	}
	assertFileExists(t, sharedFile)
	if err := m2.RemoveTask(b[0].ID, true); err != nil {
		t.Fatal(err)
	}
	assertFileGone(t, sharedFile)
}

func TestLegacyCacheDirMigrated(t *testing.T) {
	l1 := bytes.Repeat([]byte("legacy-complete-layer-"), 4096)
	l2 := bytes.Repeat([]byte("legacy-part-layer-"), 8192)
	reg := newCacheTestReg()
	_, digests := reg.addImage("library/legacyimg", "latest", [][]byte{l1, l2}, "lg")
	srv := reg.server(t)

	s := cacheTestSettings(srv.URL)
	dir := t.TempDir()
	legacyDir := filepath.Join(dir, ".docker-cache", "blobs")
	if err := os.MkdirAll(legacyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// L1 完整文件放在旧缓存目录；L2 半个文件放在旧目录 .part
	hex1 := registry.DigestHex(digests[0])
	hex2 := registry.DigestHex(digests[1])
	if err := os.WriteFile(filepath.Join(legacyDir, hex1), l1, 0o644); err != nil {
		t.Fatal(err)
	}
	half := len(l2) / 2
	if err := os.WriteFile(filepath.Join(legacyDir, hex2+".part"), l2[:half], 0o644); err != nil {
		t.Fatal(err)
	}

	m := newTestManager(t, s, filepath.Join(t.TempDir(), "app.db"))
	defer m.Close()
	globalCache := m.GetSettings().CacheDir

	created, err := m.CreateTasks("legacyimg:latest", []string{"linux/amd64"}, dir, "")
	if err != nil {
		t.Fatal(err)
	}
	waitCacheTaskStatus(t, m, created[0].ID, StatusCompleted, 10*time.Second)

	if got := reg.count(digests[0]); got != 0 {
		t.Fatalf("旧缓存完整层应直接迁移复用，不应发起网络请求，实际 %d", got)
	}
	assertFileExists(t, filepath.Join(globalCache, hex1))
	assertFileGone(t, filepath.Join(legacyDir, hex1))
	// L2 从 .part 迁移续传完成后成为完整缓存文件（.part 已重命名消失）
	assertFileExists(t, filepath.Join(globalCache, hex2))
	assertFileGone(t, filepath.Join(globalCache, hex2+".part"))
}

func TestPeriodicCacheSweepIntervalAndOrphans(t *testing.T) {
	s := DefaultSettings()
	s.CacheCleanIntervalMin = 5
	s.CacheDir = filepath.Join(t.TempDir(), "sweep-cache")
	m := NewManager(s, filepath.Join(t.TempDir(), "app.db"))
	defer m.Close()
	curDir := m.currentCacheDir()

	// 1) 仍被依赖的层
	keepHex := strings.Repeat("11", 32)
	keepDigest := "sha256:" + keepHex
	keepFile := filepath.Join(curDir, keepHex)
	_ = os.WriteFile(keepFile, []byte("keep"), 0o644)
	tk := seedLocalTask(t, m, "keep-task", StatusCompleted, filepath.Join(t.TempDir(), "k.tar"))
	m.syncTaskDependencies(tk, []trackedBlob{{Digest: keepDigest, Size: 4}}, curDir)

	// 2) 依赖为 0 的记录（模拟刚释放时正被占用未立即删除，稍后由巡检兜底）
	zeroHex := strings.Repeat("22", 32)
	zeroDigest := "sha256:" + zeroHex
	zeroFile := filepath.Join(curDir, zeroHex)
	_ = os.WriteFile(zeroFile, []byte("zero"), 0o644)
	_ = os.WriteFile(zeroFile+".part", []byte("zero-part"), 0o644)
	tk2 := seedLocalTask(t, m, "zero-task", StatusError, filepath.Join(t.TempDir(), "z.tar"))
	m.syncTaskDependencies(tk2, []trackedBlob{{Digest: zeroDigest, Size: 4}}, curDir)
	sem := m.blobLockSem(zeroDigest)
	sem <- struct{}{} // 模拟写入者占用
	m.releaseTaskDependencies(tk2)
	<-sem

	// 3) 完全没有依赖记录的磁盘孤儿文件
	orphanHex := strings.Repeat("33", 32)
	orphanFile := filepath.Join(curDir, orphanHex)
	orphanPart := orphanFile + ".part.0"
	_ = os.WriteFile(orphanFile, []byte("orphan"), 0o644)
	_ = os.WriteFile(orphanPart, []byte("orphan-part"), 0o644)

	base := time.Now()
	// 尚未到 5 分钟间隔：孤儿文件仍保留
	m.maybeSweepLayerCache(base.Add(1 * time.Minute))
	assertFileExists(t, orphanFile)
	assertFileExists(t, zeroFile)

	// 超过 5 分钟：触发巡检，只有仍被依赖的层保留
	m.maybeSweepLayerCache(base.Add(6*time.Minute + 5*time.Second))
	assertFileExists(t, keepFile)
	assertFileGone(t, zeroFile)
	assertFileGone(t, zeroFile+".part")
	assertFileGone(t, orphanFile)
	assertFileGone(t, orphanPart)
	if got, _ := m.layerDepsSnapshot(zeroDigest); got != 0 {
		t.Fatalf("巡检后零依赖条目应被移除，实际 count=%d", got)
	}

	// 动态把间隔改为 1 分钟：新孤儿文件在间隔过后立即被清理
	orphan2 := filepath.Join(curDir, strings.Repeat("44", 32))
	_ = os.WriteFile(orphan2, []byte("orphan2"), 0o644)
	s2 := m.GetSettings()
	s2.CacheCleanIntervalMin = 1
	m.UpdateSettings(s2)
	lastSweep := base.Add(6*time.Minute + 5*time.Second)
	m.maybeSweepLayerCache(lastSweep.Add(70 * time.Second))
	assertFileGone(t, orphan2)

	// normalize 边界校验
	cfg := Settings{CacheCleanIntervalMin: 0}
	cfg.normalize()
	if cfg.CacheCleanIntervalMin != 1 || cfg.CacheDir == "" {
		t.Fatalf("normalize 下限错误: %+v", cfg)
	}
	cfg.CacheCleanIntervalMin = 99999
	cfg.normalize()
	if cfg.CacheCleanIntervalMin != 1440 {
		t.Fatalf("normalize 上限错误: %+v", cfg)
	}
}

func TestCacheDisabledUsesPrivateScratchAndPersistsSwitch(t *testing.T) {
	if DefaultSettings().CacheEnabled || DefaultSettings().RememberLastDir {
		t.Fatalf("默认应关闭共享层缓存与自动使用上次目录: %+v", DefaultSettings())
	}
	l0, _ := makeGzipLayer(t, map[string]string{"base.txt": "shared base content for disabled cache test"})
	la, _ := makeGzipLayer(t, map[string]string{"a.txt": "layer A content"})
	lb, _ := makeGzipLayer(t, map[string]string{"b.txt": "layer B content"})
	reg := newCacheTestReg()
	_, digestsA := reg.addImage("library/cacheoffa", "latest", [][]byte{l0, la}, "oa")
	reg.addImage("library/cacheoffb", "latest", [][]byte{l0, lb}, "ob")
	srv := reg.server(t)

	dbPath := filepath.Join(t.TempDir(), "app.db")
	m := newTestManager(t, cacheTestSettings(srv.URL), dbPath)
	defer m.Close()

	cur := m.GetSettings()
	cur.CacheEnabled = false
	m.UpdateSettings(cur)

	saved, ok := LoadSavedSettings(dbPath)
	if !ok || saved.CacheEnabled {
		t.Fatalf("关闭缓存设置应持久化为 false: ok=%v saved=%+v", ok, saved)
	}
	shared := digestsA[0]
	cacheDir := m.GetSettings().CacheDir

	dirA, dirB := t.TempDir(), t.TempDir()
	a, _ := m.CreateTasks("cacheoffa:latest", []string{"linux/amd64"}, dirA, "")
	b, _ := m.CreateTasks("cacheoffb:latest", []string{"linux/amd64"}, dirB, "")
	infoA := waitCacheTaskStatus(t, m, a[0].ID, StatusCompleted, 10*time.Second)
	waitCacheTaskStatus(t, m, b[0].ID, StatusCompleted, 10*time.Second)
	assertFileExists(t, infoA.FilePath)

	// 关闭缓存后两个任务各自独立下载了同一层，且没有把层文件留在全局缓存目录
	if got := reg.count(shared); got != 2 {
		t.Fatalf("关闭缓存后两个任务应各自下载共享层共 2 次，实际 %d", got)
	}
	assertFileGone(t, cacheBlobFile(t, cacheDir, shared))
	if got, _ := m.layerDepsSnapshot(shared); got != 0 {
		t.Fatalf("关闭缓存后新任务不应登记共享层依赖，实际 %d", got)
	}
	assertFileGone(t, filepath.Join(dirA, ".docker-tmp"))
	assertFileGone(t, filepath.Join(dirB, ".docker-tmp"))

	// 再次开启缓存并落库验证
	s3 := m.GetSettings()
	s3.CacheEnabled = true
	m.UpdateSettings(s3)
	saved2, ok := LoadSavedSettings(dbPath)
	if !ok || !saved2.CacheEnabled {
		t.Fatalf("重新开启缓存应持久化为 true: ok=%v", ok)
	}
}

func TestCompletionRemovesLegacyDockerCacheDir(t *testing.T) {
	l1 := bytes.Repeat([]byte("layer-for-legacy-clean-"), 4096)
	reg := newCacheTestReg()
	_, _ = reg.addImage("library/legacyclean", "latest", [][]byte{l1}, "lc")
	srv := reg.server(t)

	// 场景 1：下载目录下有旧版 .docker-cache 残留，而全局缓存目录在别处 -> 完成后整个 .docker-cache 删除
	m := newTestManager(t, cacheTestSettings(srv.URL), filepath.Join(t.TempDir(), "app.db"))
	dir1 := t.TempDir()
	legacyBlobs := filepath.Join(dir1, ".docker-cache", "blobs")
	_ = os.MkdirAll(legacyBlobs, 0o755)
	_ = os.WriteFile(filepath.Join(legacyBlobs, strings.Repeat("ab", 32)+".part"), []byte("stale-part"), 0o644)

	a, err := m.CreateTasks("legacyclean:latest", []string{"linux/amd64"}, dir1, "")
	if err != nil {
		t.Fatal(err)
	}
	info := waitCacheTaskStatus(t, m, a[0].ID, StatusCompleted, 10*time.Second)
	assertFileExists(t, info.FilePath)
	assertFileGone(t, filepath.Join(dir1, ".docker-cache"))

	// 场景 2：全局共享缓存目录恰好位于下载目录的 .docker-cache 内 -> 绝不误删全局共享缓存
	globalInLegacy := filepath.Join(dir1, ".docker-cache", "blobs")
	s2 := m.GetSettings()
	s2.CacheDir = globalInLegacy
	m.UpdateSettings(s2)

	// 先往全局缓存写入一个合法缓存文件并登记依赖保护或直接验证文件不被删
	l2 := bytes.Repeat([]byte("protected-cached-blob-"), 1024)
	h2 := sha256Hex(l2)
	protectedFile := filepath.Join(globalInLegacy, h2)
	if err := os.MkdirAll(globalInLegacy, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(protectedFile, l2, 0o644); err != nil {
		t.Fatal(err)
	}
	d2 := "sha256:" + h2
	tk := seedLocalTask(t, m, "protect-task", StatusCompleted, filepath.Join(t.TempDir(), "p.tar"))
	m.syncTaskDependencies(tk, []trackedBlob{{Digest: d2, Size: int64(len(l2))}}, globalInLegacy)

	b, err := m.CreateTasks("legacyclean:latest", []string{"linux/amd64"}, dir1, "")
	if err != nil {
		t.Fatal(err)
	}
	waitCacheTaskStatus(t, m, b[0].ID, StatusCompleted, 10*time.Second)
	assertFileExists(t, protectedFile)
	m.Close()
}
