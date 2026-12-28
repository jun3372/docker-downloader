package services

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/jun3372/docker-downloader/internal/downloader"
	"github.com/jun3372/docker-downloader/internal/projects"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// ProjectService 暴露给前端的项目与服务管理服务。
type ProjectService struct {
	mu     sync.Mutex
	store  *projects.Store
	dbPath string
}

// ComposeFileSelection 选择 Compose 文件后返回的内容及同目录 .env 内容。
type ComposeFileSelection struct {
	Path       string `json:"path"`
	FileName   string `json:"fileName"`
	Content    string `json:"content"`
	EnvContent string `json:"envContent"`
}

func NewProjectService() *ProjectService {
	return &ProjectService{dbPath: defaultDBPath()}
}

func (s *ProjectService) ensureStore() (*projects.Store, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.store != nil {
		return s.store, nil
	}
	st, err := projects.OpenStore(s.dbPath)
	if err != nil {
		return nil, err
	}
	s.store = st
	return st, nil
}

// ServiceStartup 由 Wails 在应用启动时调用。
func (s *ProjectService) ServiceStartup() error {
	_, err := s.ensureStore()
	return err
}

// ServiceShutdown 由 Wails 在应用退出时调用。
func (s *ProjectService) ServiceShutdown() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.store != nil {
		err := s.store.Close()
		s.store = nil
		return err
	}
	return nil
}

func (s *ProjectService) ListProjects() ([]projects.Project, error) {
	st, err := s.ensureStore()
	if err != nil {
		return nil, err
	}
	return st.ListProjects()
}

func (s *ProjectService) GetProject(id string) (*projects.Project, error) {
	st, err := s.ensureStore()
	if err != nil {
		return nil, err
	}
	return st.GetProject(id)
}

func (s *ProjectService) CreateProject(name, description string) (*projects.Project, error) {
	st, err := s.ensureStore()
	if err != nil {
		return nil, err
	}
	return st.CreateProject(name, description)
}

func (s *ProjectService) UpdateProject(id, name, description string) error {
	st, err := s.ensureStore()
	if err != nil {
		return err
	}
	return st.UpdateProject(id, name, description)
}

func (s *ProjectService) DeleteProject(id string) error {
	st, err := s.ensureStore()
	if err != nil {
		return err
	}
	return st.DeleteProject(id)
}

func (s *ProjectService) CreateService(projectID string, input projects.ServiceInput) (*projects.Service, error) {
	st, err := s.ensureStore()
	if err != nil {
		return nil, err
	}
	return st.CreateService(projectID, input)
}

func (s *ProjectService) UpdateService(id string, input projects.ServiceInput) (*projects.Service, error) {
	st, err := s.ensureStore()
	if err != nil {
		return nil, err
	}
	return st.UpdateService(id, input)
}

func (s *ProjectService) DeleteService(id string) error {
	st, err := s.ensureStore()
	if err != nil {
		return err
	}
	return st.DeleteService(id)
}

// ParseCompose 解析多份 Compose 文本并合并；若 projectID 非空则标记与该项目已有服务重名的项。
func (s *ProjectService) ParseCompose(contents []string, envContent, projectID string) (*projects.ComposeParseResult, error) {
	res, err := projects.ParseComposeFiles(contents, envContent)
	if err != nil {
		return nil, err
	}
	if projectID != "" {
		st, err := s.ensureStore()
		if err != nil {
			return nil, err
		}
		p, err := st.GetProject(projectID)
		if err == nil && p != nil {
			existing := make(map[string]bool, len(p.Services))
			for _, svc := range p.Services {
				existing[svc.Name] = true
			}
			for i := range res.Services {
				res.Services[i].Conflict = existing[res.Services[i].Name]
			}
		}
	}
	return res, nil
}

// ImportCompose 将多份 Compose 文本合并后导入指定项目（conflictMode: skip / overwrite / rename）。
func (s *ProjectService) ImportCompose(projectID string, contents []string, envContent, conflictMode string) (projects.ImportResult, error) {
	parsed, err := projects.ParseComposeFiles(contents, envContent)
	if err != nil {
		return projects.ImportResult{}, err
	}
	st, err := s.ensureStore()
	if err != nil {
		return projects.ImportResult{}, err
	}
	return st.ImportServices(projectID, parsed.Services, parsed.Extra, conflictMode)
}

// ExportCompose 生成指定项目的 Compose YAML 文本。
func (s *ProjectService) ExportCompose(projectID string) (string, error) {
	st, err := s.ensureStore()
	if err != nil {
		return "", err
	}
	p, err := st.GetProject(projectID)
	if err != nil {
		return "", err
	}
	return projects.ExportCompose(p)
}

// ChooseComposeFiles 弹出文件选择框支持一次选中多个 docker-compose.yml，并读取各文件同目录的 .env（如有）。
func (s *ProjectService) ChooseComposeFiles() ([]ComposeFileSelection, error) {
	app := application.Get()
	if app == nil {
		return nil, nil
	}
	startDir := s.managerDefaultDir()
	dlg := app.Dialog.OpenFile().
		CanChooseFiles(true).
		CanChooseDirectories(false).
		CanCreateDirectories(false).
		AddFilter("Compose YAML (*.yml, *.yaml)", "*.yml;*.yaml").
		AddFilter("所有文件", "*").
		SetTitle("选择 Docker Compose 文件（可多选）").
		SetMessage("可同时选中多个 Compose 文件（如 docker-compose.yml 与 docker-compose.override.yml）").
		SetButtonText("选择").
		SetDirectory(startDir)
	if wins := app.Window.GetAll(); len(wins) > 0 {
		dlg = dlg.AttachToWindow(wins[0])
	}
	resetSystemDialogCursor()
	paths, err := dlg.PromptForMultipleSelection()
	if len(paths) == 0 || err != nil {
		return nil, err
	}
	out := make([]ComposeFileSelection, 0, len(paths))
	for _, path := range paths {
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return nil, readErr
		}
		envContent := ""
		if envData, envErr := os.ReadFile(filepath.Join(filepath.Dir(path), ".env")); envErr == nil {
			envContent = string(envData)
		}
		out = append(out, ComposeFileSelection{
			Path:       path,
			FileName:   filepath.Base(path),
			Content:    string(data),
			EnvContent: envContent,
		})
	}
	return out, nil
}

// SaveComposeFile 弹出保存对话框并将 Compose YAML 写入目标路径（取消时返回空字符串）。
func (s *ProjectService) SaveComposeFile(defaultName, content string) (string, error) {
	if strings.TrimSpace(content) == "" {
		return "", errors.New("没有可保存的 Compose 内容")
	}
	app := application.Get()
	if app == nil {
		return "", nil
	}
	name := strings.TrimSpace(defaultName)
	if name == "" {
		name = "docker-compose.yml"
	}
	if filepath.Ext(name) == "" {
		name += ".yml"
	}
	dlg := app.Dialog.SaveFile().
		SetFilename(name).
		AddFilter("Compose YAML (*.yml)", "*.yml").
		AddFilter("YAML (*.yaml)", "*.yaml").
		SetMessage("选择 docker-compose.yml 的保存位置").
		SetButtonText("保存").
		CanCreateDirectories(true)
	if dir := s.managerDefaultDir(); dir != "" {
		dlg = dlg.SetDirectory(dir)
	}
	if wins := app.Window.GetAll(); len(wins) > 0 {
		dlg = dlg.AttachToWindow(wins[0])
	}
	resetSystemDialogCursor()
	path, err := dlg.PromptForSingleSelection()
	if path == "" || err != nil {
		return path, err
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return "", err
	}
	return path, nil
}

func (s *ProjectService) managerDefaultDir() string {
	if cfg, ok := downloader.LoadSavedSettings(s.dbPath); ok {
		if st, err := os.Stat(cfg.DefaultOutputDir); err == nil && st.IsDir() {
			return cfg.DefaultOutputDir
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return home
}
