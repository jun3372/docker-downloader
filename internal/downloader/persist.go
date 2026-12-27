package downloader

import (
	"os"
	"path/filepath"
	"time"

	"github.com/jun3372/docker-downloader/internal/registry"
)

func (m *Manager) markTasksDirty() {
	m.tasksDirty.Store(true)
}

func (m *Manager) saveTasksIfDirty() {
	if !m.tasksDirty.Load() {
		return
	}
	m.saveTasksNow()
}

func (m *Manager) saveTasksNow() {
	m.mu.Lock()
	ordered := make([]*task, 0, len(m.order))
	for _, id := range m.order {
		if t, ok := m.tasks[id]; ok {
			ordered = append(ordered, t)
		}
	}
	m.mu.Unlock()

	recs := make([]persistedTask, 0, len(ordered))
	for _, t := range ordered {
		t.mu.Lock()
		rec := persistedTask{
			ID:         t.id,
			RefInput:   t.ref.Raw,
			Platforms:  append([]string(nil), t.platforms...),
			OutputDir:  t.outputDir,
			FilePath:   t.filePath,
			Status:     t.status,
			StatusText: t.statusText,
			Error:      t.errText,
			CreatedAt:  t.createdAt,
			FinishedAt: t.finishedAt,
			TrashedAt:  t.trashedAt,
		}
		rec.Specs = t.effectiveSpecsLocked()
		t.mu.Unlock()
		t.blobsMu.Lock()
		rec.Blobs = append([]trackedBlob(nil), t.blobs...)
		t.blobsMu.Unlock()
		rec.TotalBytes = t.totalBytes.Load()
		rec.TotalLayers = int(t.totalLayers.Load())
		rec.CompletedLayers = int(t.completedLayers.Load())
		recs = append(recs, rec)
	}

	if err := m.st.saveTasks(recs); err == nil {
		m.tasksDirty.Store(false)
	}
}

func (m *Manager) loadTasks() {
	recs, err := m.st.loadTasks()
	if err != nil || len(recs) == 0 {
		return
	}

	now := time.Now().Unix()
	for _, rec := range recs {
		if rec.ID == "" || rec.RefInput == "" || rec.OutputDir == "" {
			continue
		}
		if _, exists := m.tasks[rec.ID]; exists {
			continue
		}
		ref, err := registry.ParseReference(rec.RefInput)
		if err != nil {
			continue
		}
		platforms := append([]string(nil), rec.Platforms...)
		if len(platforms) == 0 {
			platforms = []string{hostPlatform()}
		}
		var specs []ImageSpec
		if len(rec.Specs) > 0 {
			specs = append([]ImageSpec(nil), rec.Specs...)
			platforms = unionSpecPlatforms(specs)
			if firstRef, perr := registry.ParseReference(specs[0].Ref); perr == nil {
				ref = firstRef
			}
		}
		t := &task{
			id:         rec.ID,
			ref:        ref,
			specs:      specs,
			platforms:  platforms,
			outputDir:  rec.OutputDir,
			filePath:   rec.FilePath,
			createdAt:  rec.CreatedAt,
			finishedAt: rec.FinishedAt,
			trashedAt:  rec.TrashedAt,
			images:     placeholderBundleImages(rec.Specs),
			cacheDir:   m.workingCacheDir(rec.OutputDir, rec.ID),
		}
		if len(rec.Specs) == 0 {
			t.images = placeholderBundleImages([]ImageSpec{{Ref: rec.RefInput, Platforms: platforms}})
		}
		if t.createdAt == 0 {
			t.createdAt = now
		}
		if t.filePath == "" {
			if len(specs) > 1 {
				refs := make([]registry.Reference, 0, len(specs))
				for _, sp := range specs {
					if r, e := registry.ParseReference(sp.Ref); e == nil {
						refs = append(refs, r)
					}
				}
				if len(refs) == len(specs) {
					t.filePath = filepath.Join(rec.OutputDir, bundleOutputFileName(refs, specs))
				} else {
					t.filePath = filepath.Join(rec.OutputDir, outputFileName(ref.ShortRepo(), ref.DisplayTag(), platforms))
				}
			} else {
				t.filePath = filepath.Join(rec.OutputDir, outputFileName(ref.ShortRepo(), ref.DisplayTag(), platforms))
			}
		}

		t.totalBytes.Store(rec.TotalBytes)
		t.totalLayers.Store(int32(rec.TotalLayers))
		t.blobsMu.Lock()
		t.blobs = append([]trackedBlob(nil), rec.Blobs...)
		t.blobsMu.Unlock()

		// 判断最终 tar 是否已在磁盘上生成
		outExists := false
		if st, statErr := os.Stat(t.filePath); statErr == nil && !st.IsDir() {
			outExists = true
		}

		switch {
		case outExists:
			t.status = StatusCompleted
			t.statusText = "下载完成"
			t.errText = ""
			if rec.TotalLayers > 0 {
				t.completedLayers.Store(int32(rec.TotalLayers))
			}
		case rec.Status == StatusCompleted:
			// 记录显示完成但文件已被移走/删除，重新续传打包
			t.status = StatusQueued
			t.statusText = "原 .tar 文件不存在，将重新下载/打包..."
			t.errText = ""
		case rec.Status == StatusPaused:
			t.status = StatusPaused
			t.statusText = "已暂停（可点击继续断点续传）"
			t.errText = ""
		case rec.Status == StatusError:
			t.status = StatusError
			t.statusText = "下载失败（可点击重试断点续传）"
			t.errText = rec.Error
		case rec.Status == StatusCanceled:
			t.status = StatusCanceled
			t.statusText = "已取消（可点击继续断点续传）"
		default:
			// queued / resolving / downloading / packing：应用退出前正在跑的任务
			if m.settings.AutoStartUnfinished {
				t.status = StatusQueued
				t.statusText = "断点续传：自动继续未完成任务..."
				t.errText = ""
			} else {
				t.status = StatusPaused
				t.statusText = "已暂停（未开启启动后自动开始）"
				t.errText = ""
			}
		}

		// 回收站中的任务保持暂停，不在启动时自动续传
		if t.trashedAt > 0 && t.status != StatusCompleted && t.status != StatusCanceled {
			t.status = StatusPaused
			t.statusText = "在回收站中（已暂停）"
			t.errText = ""
		}

		// 依据磁盘上已缓存 blob 与 .part 计算恢复时的已下载字节与完成层数
		if t.status != StatusCompleted && len(rec.Blobs) > 0 {
			if dl, ok := t.diskDownloaded(); ok {
				t.downloadedBytes.Store(dl)
			}
			cacheDir := t.getCacheDir()
			doneLayers := 0
			for _, b := range rec.Blobs {
				if !b.IsCfg && isBlobCached(cacheDir, b.Digest, b.Size) {
					doneLayers++
				}
			}
			t.completedLayers.Store(int32(doneLayers))
		}

		m.tasks[t.id] = t
		m.order = append(m.order, t.id)
	}
}
