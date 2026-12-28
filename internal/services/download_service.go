package services

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/jun3372/docker-downloader/internal/downloader"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// DownloadService 暴露给前端调用的下载服务。
type DownloadService struct {
	manager *downloader.Manager
}

func defaultDBPath() string {
	cfgDir, err := os.UserConfigDir()
	if err != nil {
		cfgDir = "."
	}
	return filepath.Join(cfgDir, "docker-downloader", "app.db")
}

func NewDownloadService() *DownloadService {
	dbPath := defaultDBPath()
	settings := downloader.DefaultSettings()
	if saved, ok := downloader.LoadSavedSettings(dbPath); ok {
		// 若仍是旧版自动生成的默认子目录（用户未手动改过），自动升级为系统下载目录
		if legacy := downloader.DefaultLegacyOutputDir(); legacy != "" && filepath.Clean(saved.DefaultOutputDir) == filepath.Clean(legacy) {
			saved.DefaultOutputDir = settings.DefaultOutputDir
		}
		settings = saved
	}

	return &DownloadService{
		manager: downloader.NewManager(settings, dbPath),
	}
}

// ServiceStartup 由 Wails 在应用启动时调用。
func (s *DownloadService) ServiceStartup(ctx context.Context, options application.ServiceOptions) error {
	s.manager.SetEmitter(func(snap downloader.Snapshot) {
		app := application.Get()
		if app != nil {
			app.Event.Emit("download:progress", snap)
		}
	})
	return nil
}

// ServiceShutdown 由 Wails 在应用退出时调用。
func (s *DownloadService) ServiceShutdown() error {
	s.manager.Close()
	return nil
}

// InspectImage 根据镜像地址查询其支持的系统与 CPU 架构列表。
func (s *DownloadService) InspectImage(imageRef string) (*downloader.ImageInspectResult, error) {
	return s.manager.InspectImage(imageRef)
}

func (s *DownloadService) CreateTasks(input string, platforms []string, outputDir string, fileName string) ([]downloader.TaskInfo, error) {
	return s.manager.CreateTasks(input, platforms, outputDir, fileName)
}

// CreateBundleTask 将多个镜像（各镜像可指定不同架构）合并为一个下载任务，产出一个 docker load -i 可导入的 tar。
func (s *DownloadService) CreateBundleTask(specs []downloader.ImageSpec, outputDir string, fileName string) (downloader.TaskInfo, error) {
	return s.manager.CreateBundleTask(specs, outputDir, fileName)
}

func (s *DownloadService) PauseTask(id string) error  { return s.manager.PauseTask(id) }
func (s *DownloadService) ResumeTask(id string) error { return s.manager.ResumeTask(id) }
func (s *DownloadService) CancelTask(id string) error { return s.manager.CancelTask(id) }
func (s *DownloadService) RetryTask(id string) error  { return s.manager.RetryTask(id) }

func (s *DownloadService) RemoveTask(id string, deleteFiles bool) error {
	return s.manager.RemoveTask(id, deleteFiles)
}

func (s *DownloadService) MoveToTrash(id string) error {
	return s.manager.MoveToTrash(id)
}

func (s *DownloadService) RestoreFromTrash(id string) error {
	return s.manager.RestoreFromTrash(id)
}

func (s *DownloadService) RenameTask(id string, newName string) error {
	return s.manager.RenameTask(id, newName)
}

func (s *DownloadService) MoveTaskFile(id string, destDir string) error {
	return s.manager.MoveTaskFile(id, destDir)
}

func (s *DownloadService) ClearInvalidTasks() int {
	return s.manager.ClearInvalidTasks()
}

func (s *DownloadService) ClearTrash() error {
	return s.manager.ClearTrash()
}

func (s *DownloadService) ClearCompleted() { s.manager.ClearCompleted() }
func (s *DownloadService) PauseAll()       { s.manager.PauseAll() }
func (s *DownloadService) ResumeAll()      { s.manager.ResumeAll() }

func (s *DownloadService) GetTasks() []downloader.TaskInfo {
	return s.manager.GetTasks()
}

func (s *DownloadService) GetSettings() downloader.Settings {
	return s.manager.GetSettings()
}

func (s *DownloadService) SaveSettings(settings downloader.Settings) downloader.Settings {
	return s.manager.UpdateSettings(settings)
}

func (s *DownloadService) TestMirrors(mirrors []string) []downloader.MirrorTestResult {
	return s.manager.TestMirrors(mirrors)
}

// ChooseDirectory 弹出系统目录选择框（以 sheet 形式挂在主窗口上，避免浮动窗口被遮挡）。
func (s *DownloadService) ChooseDirectory() (string, error) {
	app := application.Get()
	if app == nil {
		return "", nil
	}
	startDir := s.manager.GetSettings().DefaultOutputDir
	if startDir == "" {
		if home, err := os.UserHomeDir(); err == nil {
			startDir = home
		}
	} else if st, err := os.Stat(startDir); err != nil || !st.IsDir() {
		if home, err := os.UserHomeDir(); err == nil {
			startDir = home
		}
	}
	dlg := app.Dialog.OpenFile().
		CanChooseFiles(false).
		CanChooseDirectories(true).
		CanCreateDirectories(true).
		SetTitle("选择镜像保存目录").
		SetMessage("请选择镜像 .tar 文件的保存位置").
		SetButtonText("选择").
		SetDirectory(startDir)
	if wins := app.Window.GetAll(); len(wins) > 0 {
		dlg = dlg.AttachToWindow(wins[0])
	}
	resetSystemDialogCursor()
	return dlg.PromptForSingleSelection()
}

// SaveTarget 文件选择框选中后换算出的下载目录与文件名。
type SaveTarget struct {
	Dir      string `json:"dir"`
	FileName string `json:"fileName"`
}

// ChooseTargetFile 弹出系统文件选择框（可选中某个文件作为保存位置）：
// 选中文件后返回其父目录作为下载目录、文件名为保存文件名；用户取消时返回空字符串字段且不报错。
func (s *DownloadService) ChooseTargetFile() (SaveTarget, error) {
	app := application.Get()
	if app == nil {
		return SaveTarget{}, nil
	}
	startDir := s.manager.GetSettings().DefaultOutputDir
	if st, err := os.Stat(startDir); strings.TrimSpace(startDir) == "" || err != nil || !st.IsDir() {
		if home, err := os.UserHomeDir(); err == nil {
			startDir = home
		}
	}
	dlg := app.Dialog.OpenFile().
		CanChooseFiles(true).
		CanChooseDirectories(false).
		CanCreateDirectories(true).
		AllowsOtherFileTypes(true).
		AddFilter("Tar 归档 (*.tar)", "*.tar").
		SetTitle("选择保存位置文件").
		SetMessage("选中的文件所在目录与文件名将成为本次任务的下载位置和文件名").
		SetButtonText("选择").
		SetDirectory(startDir)
	if wins := app.Window.GetAll(); len(wins) > 0 {
		dlg = dlg.AttachToWindow(wins[0])
	}
	resetSystemDialogCursor()
	path, err := dlg.PromptForSingleSelection()
	if path == "" {
		return SaveTarget{}, nil
	}
	if err != nil {
		return SaveTarget{}, err
	}
	return SaveTarget{Dir: filepath.Dir(path), FileName: filepath.Base(path)}, nil
}

// OpenFile 使用系统默认应用打开目标文件。
func (s *DownloadService) OpenFile(path string) error {
	if path == "" {
		return fmt.Errorf("文件路径为空")
	}
	if st, err := os.Stat(path); err != nil || st.IsDir() {
		return fmt.Errorf("文件不存在或已被移动")
	}
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", path).Start()
	case "windows":
		return exec.Command("explorer", path).Start()
	default:
		return exec.Command("xdg-open", path).Start()
	}
}

// OpenFileLocation 在系统文件管理器中打开或定位目标文件。
func (s *DownloadService) OpenFileLocation(path string) error {
	if path == "" {
		return nil
	}
	_, statErr := os.Stat(path)
	switch runtime.GOOS {
	case "darwin":
		if statErr == nil {
			return exec.Command("open", "-R", path).Start()
		}
		return exec.Command("open", filepath.Dir(path)).Start()
	case "windows":
		if statErr == nil {
			return exec.Command("explorer", "/select,"+path).Start()
		}
		return exec.Command("explorer", filepath.Dir(path)).Start()
	default:
		return exec.Command("xdg-open", filepath.Dir(path)).Start()
	}
}
