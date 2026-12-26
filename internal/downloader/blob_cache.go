package downloader

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

// 锁顺序约定：
// 1. m.mu -> t.mu（与 scheduleLocked 保持一致），绝不反向；
// 2. m.cacheMu 不内嵌获取 m.mu 或 t.mu（label、cacheDir 等在进入 cacheMu 前算好）。

type layerCacheEntry struct {
	size       int64
	dependents map[string]string // taskID -> 镜像显示名（依赖者集合，计数为 len）
	dirs       map[string]bool   // 可能存放该 digest 的缓存目录集合
}

func (e *layerCacheEntry) dirList(curDir string) []string {
	seen := map[string]bool{}
	var out []string
	for d := range e.dirs {
		if d != "" && !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	if curDir != "" && !seen[curDir] {
		out = append(out, curDir)
	}
	return out
}

func (t *task) getCacheDir() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.cacheDir
}

func (t *task) setCacheDir(dir string) {
	t.mu.Lock()
	t.cacheDir = dir
	t.mu.Unlock()
}

func (t *task) getOwnedDigests() map[string]bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make(map[string]bool, len(t.ownedDigests))
	for k := range t.ownedDigests {
		out[k] = true
	}
	return out
}

func (t *task) setOwnedDigests(set map[string]bool) {
	t.mu.Lock()
	t.ownedDigests = set
	t.mu.Unlock()
}

func (t *task) legacyCacheDir() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return filepath.Join(t.outputDir, ".docker-cache", "blobs")
}

func defaultGlobalCacheDir() string {
	return DefaultSettings().CacheDir
}

// currentCacheDir 返回当前全局共享缓存目录（自动规范化并确保目录存在）。
func (m *Manager) currentCacheDir() string {
	m.mu.Lock()
	dir := m.settings.CacheDir
	m.mu.Unlock()
	dir = strings.TrimSpace(dir)
	if dir == "" {
		dir = defaultGlobalCacheDir()
	}
	dir = filepath.Clean(dir)
	_ = osMkdirAll(dir)
	return dir
}

// taskCacheDir 返回任务当前生效的缓存目录（未启动时回退当前全局缓存目录）。
func (m *Manager) taskCacheDir(t *task) string {
	if d := t.getCacheDir(); d != "" {
		return d
	}
	return m.currentCacheDir()
}

func (m *Manager) loadLayerDeps() {
	m.layerDeps = make(map[string]*layerCacheEntry)
	rows, err := m.st.loadLayerCache()
	if err != nil {
		return
	}
	for _, r := range rows {
		e := &layerCacheEntry{
			size:       r.Size,
			dependents: map[string]string{},
			dirs:       map[string]bool{},
		}
		for k, v := range r.Dependents {
			e.dependents[k] = v
		}
		for _, d := range r.Dirs {
			if d != "" {
				e.dirs[d] = true
			}
		}
		m.layerDeps[r.Digest] = e
	}
}

func (m *Manager) layerDepsSnapshot(digest string) (int, []string) {
	m.cacheMu.Lock()
	defer m.cacheMu.Unlock()
	e := m.layerDeps[digest]
	if e == nil {
		return 0, nil
	}
	out := make([]string, 0, len(e.dependents))
	for id := range e.dependents {
		out = append(out, id)
	}
	return len(e.dependents), out
}

// syncTaskDependencies 让任务当前依赖的 blob digest 集合与传入 blobs 对齐：
// 新增依赖加入集合，移除不再引用的依赖，并把结果持久化到 SQLite。
func (m *Manager) syncTaskDependencies(t *task, blobs []trackedBlob, cacheDir string) {
	newSet := make(map[string]bool, len(blobs))
	sizeMap := make(map[string]int64, len(blobs))
	for _, b := range blobs {
		if b.Digest == "" {
			continue
		}
		newSet[b.Digest] = true
		sizeMap[b.Digest] = b.Size
	}
	label := t.toInfo().DisplayName
	oldSet := t.getOwnedDigests()
	newOwned := make(map[string]bool, len(newSet))
	for d := range newSet {
		newOwned[d] = true
	}
	t.setOwnedDigests(newOwned)

	var upserts []layerCacheRow
	touched := map[string]bool{}

	m.cacheMu.Lock()
	for d := range oldSet {
		if newSet[d] {
			continue
		}
		if e := m.layerDeps[d]; e != nil {
			delete(e.dependents, t.id)
			touched[d] = true
		}
	}
	for d := range newSet {
		e := m.layerDeps[d]
		if e == nil {
			e = &layerCacheEntry{dependents: map[string]string{}, dirs: map[string]bool{}}
			m.layerDeps[d] = e
		}
		if e.dependents == nil {
			e.dependents = map[string]string{}
		}
		if e.dirs == nil {
			e.dirs = map[string]bool{}
		}
		e.dependents[t.id] = label
		e.dirs[cacheDir] = true
		if e.size == 0 {
			e.size = sizeMap[d]
		}
		touched[d] = true
	}
	for d := range touched {
		e := m.layerDeps[d]
		if e == nil {
			continue
		}
		upserts = append(upserts, rowFromEntry(d, e))
	}
	m.cacheMu.Unlock()

	if err := m.st.upsertLayerCache(upserts); err != nil {
		return
	}
	// 缩减依赖后可能变空的层立即尝试清理（拿不到 digest 锁时留给周期巡检）。
	m.cleanZeroDependentDigests(mapKeys(touched))
}

// useSharedCache 返回是否开启跨任务共享层缓存。
func (m *Manager) useSharedCache() bool {
	return m.GetSettings().CacheEnabled
}

// workingCacheDir 根据缓存开关返回任务工作目录：
// 开启时返回全局共享缓存目录；关闭时返回该任务私有的临时目录（不共享、不写引用计数、不受巡检影响）。
func (m *Manager) workingCacheDir(outputDir, taskID string) string {
	if m.useSharedCache() {
		return m.currentCacheDir()
	}
	dir := filepath.Join(outputDir, ".docker-tmp", taskID)
	_ = os.MkdirAll(dir, 0o755)
	return dir
}

// cleanupTaskScratchDir 清理任务私有临时缓存目录（仅位于 <outputDir>/.docker-tmp/<taskID> 下）。
func (m *Manager) cleanupTaskScratchDir(t *task) {
	t.mu.Lock()
	outDir := t.outputDir
	id := t.id
	t.mu.Unlock()
	if outDir == "" || id == "" {
		return
	}
	tmpRoot := filepath.Join(outDir, ".docker-tmp")
	_ = os.RemoveAll(filepath.Join(tmpRoot, id))
	// 顺带清理外层的空 .docker-tmp 目录（仅当为空时删除，若其它并发任务仍在使用会自动失败跳过）
	_ = os.Remove(tmpRoot)
}

// cleanupLegacyCacheDir 在任务完成后清理下载目录下遗留的旧版 .docker-cache 目录。
// 安全保护：若该目录本身就是当前全局共享缓存目录或其上级目录，则跳过不删。
func (m *Manager) cleanupLegacyCacheDir(outputDir string) {
	outDir := strings.TrimSpace(outputDir)
	if outDir == "" || filepath.Clean(outDir) == string(filepath.Separator) {
		return
	}
	legacyRoot := filepath.Clean(filepath.Join(outDir, ".docker-cache"))
	if filepath.Base(legacyRoot) != ".docker-cache" {
		return
	}
	curCacheDir := filepath.Clean(m.currentCacheDir())
	if legacyRoot == curCacheDir {
		return
	}
	if rel, err := filepath.Rel(legacyRoot, curCacheDir); err == nil {
		if rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))) {
			// 全局共享缓存目录位于 legacyRoot 内部，保留
			return
		}
	}
	if st, err := os.Stat(legacyRoot); err == nil && st.IsDir() {
		_ = os.RemoveAll(legacyRoot)
	}
}

// releaseTaskDependencies 彻底移除任务时去掉它对各层缓存的依赖记录；
// 只有不再有任何镜像/任务依赖的层才会被删除缓存文件。
func (m *Manager) releaseTaskDependencies(t *task) {
	owned := t.getOwnedDigests()
	if len(owned) == 0 {
		return
	}
	t.setOwnedDigests(nil)

	var upserts []layerCacheRow
	m.cacheMu.Lock()
	for d := range owned {
		if e := m.layerDeps[d]; e != nil {
			delete(e.dependents, t.id)
			if len(e.dependents) > 0 {
				upserts = append(upserts, rowFromEntry(d, e))
			}
		}
	}
	m.cacheMu.Unlock()

	_ = m.st.upsertLayerCache(upserts)
	m.cleanZeroDependentDigests(mapKeys(owned))
}

// rebuildDependenciesOnStartup 启动时以当前仍然存在的任务（含回收站任务）为准重建全部依赖集合，
// 自动丢弃上次异常退出可能残留的旧依赖记录，并做一次零依赖缓存清理。
func (m *Manager) rebuildDependenciesOnStartup() {
	m.mu.Lock()
	ordered := make([]*task, 0, len(m.order))
	for _, id := range m.order {
		if t, ok := m.tasks[id]; ok {
			ordered = append(ordered, t)
		}
	}
	m.mu.Unlock()

	fresh := make(map[string]*layerCacheEntry)
	// 先保留旧记录中已知的目录集合，防止中途换过缓存目录时遗漏文件定位
	m.cacheMu.Lock()
	for d, old := range m.layerDeps {
		dirs := map[string]bool{}
		for k := range old.dirs {
			dirs[k] = true
		}
		fresh[d] = &layerCacheEntry{size: old.size, dependents: map[string]string{}, dirs: dirs}
	}
	m.cacheMu.Unlock()

	curDir := m.currentCacheDir()
	sharedEnabled := m.useSharedCache()
	for _, t := range ordered {
		t.blobsMu.Lock()
		blobs := append([]trackedBlob(nil), t.blobs...)
		t.blobsMu.Unlock()
		tCacheDir := curDir
		if !sharedEnabled && t.getStatus() != StatusCompleted {
			// 关闭共享缓存时，未完成任务后续运行使用私有临时目录；已下完的共享层缓存依赖仍保留到任务移除
			tCacheDir = m.workingCacheDir(tOutputDir(t), t.id)
		}
		t.setCacheDir(tCacheDir)
		label := t.toInfo().DisplayName
		owned := map[string]bool{}
		for _, b := range blobs {
			if b.Digest == "" {
				continue
			}
			owned[b.Digest] = true
			e := fresh[b.Digest]
			if e == nil {
				e = &layerCacheEntry{dependents: map[string]string{}, dirs: map[string]bool{}}
				fresh[b.Digest] = e
			}
			e.dependents[t.id] = label
			e.dirs[curDir] = true
			if e.size == 0 {
				e.size = b.Size
			}
		}
		t.setOwnedDigests(owned)
	}

	// 收集已不存在于 fresh 中的旧 digest，先从数据库删除
	m.cacheMu.Lock()
	var staleDigests []string
	for d := range m.layerDeps {
		if _, ok := fresh[d]; !ok {
			staleDigests = append(staleDigests, d)
		}
	}
	m.layerDeps = fresh
	upserts := make([]layerCacheRow, 0, len(fresh))
	for d, e := range fresh {
		upserts = append(upserts, rowFromEntry(d, e))
	}
	m.cacheMu.Unlock()

	_ = m.st.deleteLayerCache(staleDigests)
	_ = m.st.upsertLayerCache(upserts)

	now := time.Now()
	m.cacheMu.Lock()
	m.lastCacheSweep = now
	m.cacheMu.Unlock()
	m.sweepUnreferencedCache()
}

// cleanZeroDependentDigests 清理指定 digest 中当前依赖数为 0 的层缓存文件（含 .part 残留）。
// 对每个 digest 非阻塞获取 blobLockSem，正在写入/合并的文件本轮跳过。
func (m *Manager) cleanZeroDependentDigests(digests []string) {
	curDir := m.currentCacheDir()
	deletedDB := make([]string, 0, len(digests))
	for _, digest := range digests {
		sem := m.blobLockSem(digest)
		locked := false
		select {
		case sem <- struct{}{}:
			locked = true
		default:
		}
		if !locked {
			continue
		}

		m.cacheMu.Lock()
		e := m.layerDeps[digest]
		if e != nil && len(e.dependents) > 0 {
			m.cacheMu.Unlock()
			<-sem
			continue
		}
		var dirs []string
		if e != nil {
			dirs = e.dirList(curDir)
		} else {
			dirs = []string{curDir}
		}
		if e != nil {
			delete(m.layerDeps, digest)
		}
		m.cacheMu.Unlock()

		hexName := digestHexOrEmpty(digest)
		if hexName != "" {
			for _, dir := range dirs {
				_ = osRemoveIfExists(filepath.Join(dir, hexName))
				matches, _ := filepath.Glob(filepath.Join(dir, hexName+".part*"))
				for _, mp := range matches {
					_ = osRemoveIfExists(mp)
				}
			}
		}
		<-sem
		deletedDB = append(deletedDB, digest)
	}
	_ = m.st.deleteLayerCache(deletedDB)
}

// maybeSweepLayerCache 按 Settings.CacheCleanIntervalMin 指定的间隔定时检查层缓存依赖并清理无依赖文件。
func (m *Manager) maybeSweepLayerCache(now time.Time) {
	interval := time.Duration(m.GetSettings().CacheCleanIntervalMin) * time.Minute
	if interval < time.Minute {
		interval = time.Minute
	}
	m.cacheMu.Lock()
	if !m.lastCacheSweep.IsZero() && now.Sub(m.lastCacheSweep) < interval {
		m.cacheMu.Unlock()
		return
	}
	m.lastCacheSweep = now
	m.cacheMu.Unlock()
	m.sweepUnreferencedCache()
}

// sweepUnreferencedCache 全量巡检：除了清理内存/DB 中依赖为 0 的条目，
// 还扫描全局缓存目录中没有任何依赖记录的孤儿 <hex> 与 .part 文件。
func (m *Manager) sweepUnreferencedCache() {
	curDir := m.currentCacheDir()
	candidates := map[string]bool{}

	m.cacheMu.Lock()
	for d, e := range m.layerDeps {
		if len(e.dependents) == 0 {
			candidates[d] = true
		}
	}
	m.cacheMu.Unlock()

	if entries, err := osReadDirNames(curDir); err == nil {
		for _, name := range entries {
			hexPart := name
			if idx := strings.IndexByte(name, '.'); idx >= 0 {
				hexPart = name[:idx]
			}
			if !isHex64(hexPart) {
				continue
			}
			digest := "sha256:" + hexPart
			m.cacheMu.Lock()
			e := m.layerDeps[digest]
			orphan := e == nil || len(e.dependents) == 0
			m.cacheMu.Unlock()
			if orphan {
				candidates[digest] = true
			}
		}
	}

	m.cleanZeroDependentDigests(mapKeys(candidates))
}

func rowFromEntry(d string, e *layerCacheEntry) layerCacheRow {
	deps := make(map[string]string, len(e.dependents))
	for k, v := range e.dependents {
		deps[k] = v
	}
	dirs := make([]string, 0, len(e.dirs))
	for k := range e.dirs {
		if k != "" {
			dirs = append(dirs, k)
		}
	}
	return layerCacheRow{Digest: d, Size: e.size, Dependents: deps, Dirs: dirs}
}

func mapKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func digestHexOrEmpty(digest string) string {
	const prefix = "sha256:"
	if !strings.HasPrefix(digest, prefix) {
		return ""
	}
	h := strings.TrimPrefix(digest, prefix)
	if !isHex64(h) {
		return ""
	}
	return h
}

func isHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			return false
		}
	}
	return true
}

// isOrMigrateCachedBlob 检查全局缓存是否已有所需 blob；若没有，尝试把旧位置缓存迁移到全局缓存复用。
// 调用方须已持有该 digest 的 blobLockSem，保证不会与其它写入者冲突。
func (m *Manager) isOrMigrateCachedBlob(cacheDir string, legacyDirs []string, digest string, size int64) bool {
	if isBlobCached(cacheDir, digest, size) {
		return true
	}
	hexName := digestHexOrEmpty(digest)
	if hexName == "" {
		return false
	}
	for _, dir := range legacyDirs {
		if dir == "" || dir == cacheDir {
			continue
		}
		if !isBlobCached(dir, digest, size) {
			continue
		}
		if err := osMkdirAll(cacheDir); err != nil {
			return false
		}
		src := filepath.Join(dir, hexName)
		dst := filepath.Join(cacheDir, hexName)
		if err := moveFile(src, dst); err == nil && isBlobCached(cacheDir, digest, size) {
			return true
		}
	}
	return false
}

// migrateLegacyParts 在确定缓存未命中后，把旧目录下同 digest 的未下完 .part 断点文件迁到全局缓存目录续传。
func (m *Manager) migrateLegacyParts(cacheDir string, legacyDirs []string, digest string) {
	hexName := digestHexOrEmpty(digest)
	if hexName == "" || osMkdirAll(cacheDir) != nil {
		return
	}
	dstPart := filepath.Join(cacheDir, hexName+".part")
	if osFileExists(dstPart) {
		return
	}
	for _, dir := range legacyDirs {
		if dir == "" || dir == cacheDir {
			continue
		}
		if matches, _ := filepath.Glob(filepath.Join(dir, hexName+".part")); len(matches) > 0 {
			_ = moveFile(matches[0], dstPart)
		}
		chunkMatches, _ := filepath.Glob(filepath.Join(dir, hexName+".part.*"))
		for _, src := range chunkMatches {
			base := filepath.Base(src)
			if strings.HasSuffix(base, ".assemble") {
				continue
			}
			dst := filepath.Join(cacheDir, base)
			if !osFileExists(dst) {
				_ = moveFile(src, dst)
			}
		}
	}
}

func osMkdirAll(dir string) error { return os.MkdirAll(dir, 0o755) }

func osRemoveIfExists(path string) error {
	err := os.Remove(path)
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func osFileExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}

func osReadDirNames(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() {
			names = append(names, e.Name())
		}
	}
	return names, nil
}

func tOutputDir(t *task) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.outputDir
}
