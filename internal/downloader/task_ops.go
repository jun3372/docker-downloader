package downloader

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// MoveToTrash 将任务移入回收站：暂停下载但保留本地文件，可在回收站中还原。
func (m *Manager) MoveToTrash(id string) error {
	t, ok := m.findTask(id)
	if !ok {
		return errors.New("任务不存在")
	}
	t.mu.Lock()
	cancel := t.cancel
	t.trashedAt = time.Now().Unix()
	if isActiveTaskStatus(t.status) {
		t.status = StatusPaused
		t.statusText = "已移入回收站（已暂停）"
	}
	t.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	m.saveTasksNow()
	m.schedule()
	return nil
}

// RestoreFromTrash 将任务从回收站还原到原列表。
func (m *Manager) RestoreFromTrash(id string) error {
	t, ok := m.findTask(id)
	if !ok {
		return errors.New("任务不存在")
	}
	t.mu.Lock()
	t.trashedAt = 0
	if t.status != StatusCompleted {
		t.status = StatusPaused
		t.statusText = "已从回收站还原（可继续下载）"
	}
	t.mu.Unlock()

	m.saveTasksNow()
	return nil
}

// RenameTask 重命名任务对应的本地 .tar 文件并同步任务记录。
func (m *Manager) RenameTask(id string, newName string) error {
	t, ok := m.findTask(id)
	if !ok {
		return errors.New("任务不存在")
	}
	name := normalizeTarFileName(newName)
	if name == "" {
		return errors.New("请填写有效的文件名")
	}

	t.mu.Lock()
	dir := t.outputDir
	oldPath := t.filePath
	t.mu.Unlock()

	newPath := filepath.Join(dir, name)
	if newPath == oldPath {
		return nil
	}
	if st, err := os.Stat(newPath); err == nil {
		_ = st
		return errors.New("目标文件名已存在，请换一个名称")
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("检查目标文件失败: %w", err)
	}

	if oldPath != "" {
		if st, err := os.Stat(oldPath); err == nil && !st.IsDir() {
			if err := os.Rename(oldPath, newPath); err != nil {
				return fmt.Errorf("重命名文件失败: %w", err)
			}
		} else if err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("读取原文件失败: %w", err)
		}
	}

	t.mu.Lock()
	t.filePath = newPath
	t.mu.Unlock()
	m.saveTasksNow()
	return nil
}

// MoveTaskFile 将任务对应的本地 .tar 文件移动到其他目录。
func (m *Manager) MoveTaskFile(id string, destDir string) error {
	t, ok := m.findTask(id)
	if !ok {
		return errors.New("任务不存在")
	}
	destDir = strings.TrimSpace(destDir)
	if destDir == "" {
		return errors.New("目标目录不能为空")
	}

	t.mu.Lock()
	status := t.status
	running := t.running
	oldPath := t.filePath
	t.mu.Unlock()

	if running || isActiveTaskStatus(status) {
		return errors.New("任务正在下载或排队中，请先暂停后再移动文件")
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return fmt.Errorf("创建目标目录失败: %w", err)
	}
	newPath := filepath.Join(destDir, filepath.Base(oldPath))
	if newPath == oldPath {
		return nil
	}
	if _, err := os.Stat(newPath); err == nil {
		return errors.New("目标目录中已存在同名文件")
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("检查目标文件失败: %w", err)
	}

	if oldPath != "" {
		if st, err := os.Stat(oldPath); err == nil && !st.IsDir() {
			if err := moveFile(oldPath, newPath); err != nil {
				return fmt.Errorf("移动文件失败: %w", err)
			}
		} else if err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("读取原文件失败: %w", err)
		}
	}

	t.mu.Lock()
	t.outputDir = destDir
	t.filePath = newPath
	t.mu.Unlock()
	m.saveTasksNow()
	return nil
}

// ClearInvalidTasks 清除失效任务记录（失败、已取消、或已完成但本地文件已丢失的任务），不删除磁盘文件。
func (m *Manager) ClearInvalidTasks() int {
	m.mu.Lock()
	candidates := make([]*task, 0, len(m.order))
	for _, id := range m.order {
		if t, ok := m.tasks[id]; ok {
			candidates = append(candidates, t)
		}
	}
	m.mu.Unlock()

	invalid := make(map[string]bool)
	for _, t := range candidates {
		t.mu.Lock()
		st := t.status
		trashed := t.trashedAt > 0
		fp := t.filePath
		t.mu.Unlock()
		if trashed {
			continue
		}
		switch st {
		case StatusError, StatusCanceled:
			invalid[t.id] = true
		case StatusCompleted:
			if fp == "" {
				invalid[t.id] = true
			} else if _, err := os.Stat(fp); os.IsNotExist(err) {
				invalid[t.id] = true
			}
		}
	}
	if len(invalid) == 0 {
		return 0
	}

	m.mu.Lock()
	keep := make([]string, 0, len(m.order))
	removed := make([]*task, 0, len(invalid))
	for _, id := range m.order {
		if invalid[id] {
			removed = append(removed, m.tasks[id])
			delete(m.tasks, id)
		} else {
			keep = append(keep, id)
		}
	}
	m.order = keep
	m.mu.Unlock()

	for _, tk := range removed {
		if tk != nil {
			m.releaseTaskDependencies(tk)
			m.cleanupTaskScratchDir(tk)
		}
	}
	m.saveTasksNow()
	return len(invalid)
}

// ClearTrash 清空回收站中的所有任务记录（不删除本地 .tar 文件）。
func (m *Manager) ClearTrash() error {
	m.mu.Lock()
	keep := make([]string, 0, len(m.order))
	removed := make([]*task, 0)
	for _, id := range m.order {
		t, ok := m.tasks[id]
		if !ok {
			continue
		}
		t.mu.Lock()
		trashed := t.trashedAt > 0
		t.mu.Unlock()
		if !trashed {
			keep = append(keep, id)
		} else {
			delete(m.tasks, id)
			removed = append(removed, t)
		}
	}
	m.order = keep
	m.mu.Unlock()

	for _, tk := range removed {
		m.releaseTaskDependencies(tk)
		m.cleanupTaskScratchDir(tk)
	}
	m.saveTasksNow()
	return nil
}

func isActiveTaskStatus(st string) bool {
	return st == StatusQueued || st == StatusResolving || st == StatusDownloading || st == StatusPacking
}

// moveFile 优先使用 os.Rename 原子移动，跨卷失败时回退为复制后删除。
func moveFile(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		in.Close()
		return err
	}
	_, copyErr := io.Copy(out, in)
	closeOutErr := out.Close()
	in.Close()
	if copyErr != nil {
		_ = os.Remove(dst)
		return copyErr
	}
	if closeOutErr != nil {
		_ = os.Remove(dst)
		return closeOutErr
	}
	return os.Remove(src)
}
