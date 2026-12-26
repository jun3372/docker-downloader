package downloader

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func seedLocalTask(t *testing.T, m *Manager, id, status, fp string) *task {
	t.Helper()
	tk := &task{
		id:         id,
		platforms:  []string{"linux/amd64"},
		outputDir:  filepath.Dir(fp),
		filePath:   fp,
		createdAt:  time.Now().Unix(),
		status:     status,
		statusText: status,
	}
	tk.ref.Raw = "alpine:latest"
	tk.ref.Repo = "library/alpine"
	m.mu.Lock()
	m.tasks[id] = tk
	m.order = append(m.order, id)
	m.mu.Unlock()
	return tk
}

func findInfo(t *testing.T, m *Manager, id string) TaskInfo {
	t.Helper()
	tk, ok := m.findTask(id)
	if !ok {
		t.Fatalf("任务 %s 不存在", id)
	}
	return tk.toInfo()
}

func TestMoveToTrashAndRestore(t *testing.T) {
	m := newTestManager(t, DefaultSettings(), filepath.Join(t.TempDir(), "app.db"))
	defer m.Close()

	fp := filepath.Join(t.TempDir(), "alpine.tar")
	if err := os.WriteFile(fp, []byte("tar-data"), 0o644); err != nil {
		t.Fatal(err)
	}
	cancelled := false
	tk := seedLocalTask(t, m, "a", StatusDownloading, fp)
	tk.cancel = func() { cancelled = true }

	if err := m.MoveToTrash("a"); err != nil {
		t.Fatalf("MoveToTrash: %v", err)
	}
	info := findInfo(t, m, "a")
	if info.TrashedAt == 0 || info.Status != StatusPaused {
		t.Fatalf("期望进入回收站并暂停，实际 TrashedAt=%d Status=%s", info.TrashedAt, info.Status)
	}
	if !cancelled {
		t.Fatal("移入回收站应取消正在运行的下载")
	}
	if _, err := os.Stat(fp); err != nil {
		t.Fatal("移入回收站不应删除本地文件")
	}

	if err := m.RestoreFromTrash("a"); err != nil {
		t.Fatalf("RestoreFromTrash: %v", err)
	}
	info = findInfo(t, m, "a")
	if info.TrashedAt != 0 || info.Status != StatusPaused {
		t.Fatalf("还原后期望 TrashedAt=0 且为暂停态，实际 %+v", info)
	}
}

func TestTrashedTaskNotAutoScheduledOnRestart(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "app.db")
	m1 := newTestManager(t, DefaultSettings(), dbPath)
	tk := seedLocalTask(t, m1, "queued-trashed", StatusQueued, filepath.Join(t.TempDir(), "q.tar"))
	tk.mu.Lock()
	tk.trashedAt = time.Now().Unix()
	tk.mu.Unlock()
	m1.saveTasksNow()
	m1.Close()

	m2 := newTestManager(t, DefaultSettings(), dbPath)
	defer m2.Close()
	info := findInfo(t, m2, "queued-trashed")
	if info.TrashedAt == 0 {
		t.Fatal("重启后 TrashedAt 未持久化")
	}
	if info.Status != StatusPaused {
		t.Fatalf("回收站内任务重启后应保持暂停，实际 %s", info.Status)
	}
}

func TestRenameTask(t *testing.T) {
	m := newTestManager(t, DefaultSettings(), filepath.Join(t.TempDir(), "app.db"))
	defer m.Close()

	dir := t.TempDir()
	oldPath := filepath.Join(dir, "old.tar")
	if err := os.WriteFile(oldPath, []byte("tar-data"), 0o644); err != nil {
		t.Fatal(err)
	}
	seedLocalTask(t, m, "r1", StatusCompleted, oldPath)

	if err := m.RenameTask("r1", "my-image"); err != nil {
		t.Fatalf("RenameTask: %v", err)
	}
	newPath := filepath.Join(dir, "my-image.tar")
	if got := findInfo(t, m, "r1").FilePath; got != newPath {
		t.Fatalf("期望新路径 %s，实际 %s", newPath, got)
	}
	if _, err := os.Stat(oldPath); !os.IsNotExist(err) {
		t.Fatal("原文件应已被重命名")
	}
	if b, err := os.ReadFile(newPath); err != nil || string(b) != "tar-data" {
		t.Fatal("重命名后文件内容不一致")
	}

	// 重名冲突
	other := filepath.Join(dir, "exist.tar")
	_ = os.WriteFile(other, []byte("other"), 0o644)
	if err := m.RenameTask("r1", "exist.tar"); err == nil {
		t.Fatal("目标文件已存在时应报错")
	}
	if err := m.RenameTask("r1", "   "); err == nil {
		t.Fatal("空文件名应报错")
	}
}

func TestMoveTaskFile(t *testing.T) {
	m := newTestManager(t, DefaultSettings(), filepath.Join(t.TempDir(), "app.db"))
	defer m.Close()

	dir1 := t.TempDir()
	dir2 := t.TempDir()
	oldPath := filepath.Join(dir1, "move.tar")
	if err := os.WriteFile(oldPath, []byte("payload"), 0o644); err != nil {
		t.Fatal(err)
	}
	seedLocalTask(t, m, "m1", StatusCompleted, oldPath)

	if err := m.MoveTaskFile("m1", dir2); err != nil {
		t.Fatalf("MoveTaskFile: %v", err)
	}
	newPath := filepath.Join(dir2, "move.tar")
	info := findInfo(t, m, "m1")
	if info.FilePath != newPath || info.OutputDir != dir2 {
		t.Fatalf("移动后路径未更新: %+v", info)
	}
	if b, err := os.ReadFile(newPath); err != nil || string(b) != "payload" {
		t.Fatal("移动后目标文件内容不一致")
	}

	active := filepath.Join(dir1, "active.tar")
	seedLocalTask(t, m, "m2", StatusDownloading, active)
	if err := m.MoveTaskFile("m2", dir2); err == nil {
		t.Fatal("下载中的任务移动文件应报错")
	}
}

func TestClearInvalidTasksAndClearTrash(t *testing.T) {
	m := newTestManager(t, DefaultSettings(), filepath.Join(t.TempDir(), "app.db"))
	defer m.Close()

	dir := t.TempDir()
	okFile := filepath.Join(dir, "ok.tar")
	_ = os.WriteFile(okFile, []byte("ok"), 0o644)
	goneFile := filepath.Join(dir, "gone.tar")

	seedLocalTask(t, m, "ok", StatusCompleted, okFile)
	seedLocalTask(t, m, "gone", StatusCompleted, goneFile)
	seedLocalTask(t, m, "err", StatusError, filepath.Join(dir, "err.tar"))
	seedLocalTask(t, m, "cancel", StatusCanceled, filepath.Join(dir, "c.tar"))
	seedLocalTask(t, m, "paused", StatusPaused, filepath.Join(dir, "p.tar"))
	seedLocalTask(t, m, "trashed-err", StatusError, filepath.Join(dir, "te.tar"))
	if err := m.MoveToTrash("trashed-err"); err != nil {
		t.Fatal(err)
	}

	n := m.ClearInvalidTasks()
	if n != 3 {
		t.Fatalf("期望清除 3 个失效任务，实际 %d", n)
	}
	m.mu.Lock()
	remain := map[string]bool{}
	for _, id := range m.order {
		remain[id] = true
	}
	m.mu.Unlock()
	for _, want := range []string{"ok", "paused", "trashed-err"} {
		if !remain[want] {
			t.Fatalf("任务 %s 不应被清除", want)
		}
	}
	for _, drop := range []string{"gone", "err", "cancel"} {
		if remain[drop] {
			t.Fatalf("失效任务 %s 应被清除", drop)
		}
	}
	// 已存在的本地文件不因清除失效记录而删除
	if _, err := os.Stat(okFile); err != nil {
		t.Fatal("清除失效任务不应删除正常本地文件")
	}

	if err := m.ClearTrash(); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.findTask("trashed-err"); ok {
		t.Fatal("ClearTrash 后回收站任务应被移除")
	}
	if _, ok := m.findTask("ok"); !ok {
		t.Fatal("ClearTrash 不应删除正常任务")
	}
}
