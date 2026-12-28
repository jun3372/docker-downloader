package projects

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jun3372/docker-downloader/internal/registry"
	_ "modernc.org/sqlite"
)

const schemaSQL = `
CREATE TABLE IF NOT EXISTS projects (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	description TEXT NOT NULL DEFAULT '',
	compose_extra_json TEXT NOT NULL DEFAULT '{}',
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS project_services (
	id TEXT PRIMARY KEY,
	project_id TEXT NOT NULL,
	name TEXT NOT NULL,
	image TEXT NOT NULL,
	extra_json TEXT NOT NULL DEFAULT '{}',
	seq INTEGER NOT NULL DEFAULT 0,
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL,
	UNIQUE(project_id, name)
);
CREATE INDEX IF NOT EXISTS idx_project_services_pid ON project_services(project_id);
`

// Store 项目与服务的 SQLite 存储（可与下载模块共用同一个 app.db，WAL 模式支持多连接）。
type Store struct {
	mu     sync.Mutex
	db     *sql.DB
	closed bool
}

var idCounter atomic.Int64

func nextID(prefix string) string {
	return fmt.Sprintf("%s-%d-%d", prefix, time.Now().UnixNano(), idCounter.Add(1))
}

// OpenStore 打开或初始化项目存储；path 为空时使用内存库（主要用于测试）。
func OpenStore(path string) (*Store, error) {
	dsn := "file::memory:"
	if path != "" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return nil, err
		}
		dsn = "file:" + filepath.ToSlash(path) + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schemaSQL); err != nil {
		db.Close()
		return nil, fmt.Errorf("初始化项目表失败: %w", err)
	}
	return &Store{db: db}, nil
}

// Close 关闭数据库连接。
func (s *Store) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	return s.db.Close()
}

func (s *Store) ensureOpen() error {
	if s == nil || s.closed {
		return errors.New("项目存储未打开或已关闭")
	}
	return nil
}

func validateProjectName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", errors.New("项目名称不能为空")
	}
	if len([]rune(name)) > 100 {
		return "", errors.New("项目名称过长（最多 100 个字符）")
	}
	return name, nil
}

func validateServiceInput(in ServiceInput) (ServiceInput, error) {
	in.Name = strings.TrimSpace(in.Name)
	in.Image = strings.TrimSpace(in.Image)
	if !serviceNamePattern.MatchString(in.Name) {
		return in, fmt.Errorf("服务名称 %q 无效：需以字母或数字开头，只能包含字母、数字、点、下划线和中划线", in.Name)
	}
	if in.Image == "" {
		return in, errors.New("镜像地址不能为空")
	}
	if strings.Contains(in.Image, "${") {
		return in, fmt.Errorf("镜像地址 %q 包含未解析的环境变量，请先替换为具体值", in.Image)
	}
	if _, err := registry.ParseReference(in.Image); err != nil {
		return in, fmt.Errorf("镜像地址无效: %w", err)
	}
	return in, nil
}

func marshalJSONMap(m map[string]any) (string, error) {
	if len(m) == 0 {
		return "{}", nil
	}
	b, err := json.Marshal(m)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func unmarshalJSONMap(raw string) map[string]any {
	out := map[string]any{}
	if strings.TrimSpace(raw) == "" {
		return out
	}
	_ = json.Unmarshal([]byte(raw), &out)
	if out == nil {
		out = map[string]any{}
	}
	return out
}

// ListProjects 返回全部项目（含服务数量，不含服务明细）。
func (s *Store) ListProjects() ([]Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureOpen(); err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`SELECT p.id, p.name, p.description, p.compose_extra_json, p.created_at, p.updated_at,
		(SELECT COUNT(*) FROM project_services ps WHERE ps.project_id = p.id) AS service_count
		FROM projects p ORDER BY p.updated_at DESC, p.created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Project{}
	for rows.Next() {
		var p Project
		var extraJSON string
		if err := rows.Scan(&p.ID, &p.Name, &p.Description, &extraJSON, &p.CreatedAt, &p.UpdatedAt, &p.ServiceCount); err != nil {
			return nil, err
		}
		p.ComposeExtra = unmarshalJSONMap(extraJSON)
		out = append(out, p)
	}
	return out, rows.Err()
}

func scanProject(row interface{ Scan(...any) error }) (*Project, error) {
	var p Project
	var extraJSON string
	if err := row.Scan(&p.ID, &p.Name, &p.Description, &extraJSON, &p.CreatedAt, &p.UpdatedAt); err != nil {
		return nil, err
	}
	p.ComposeExtra = unmarshalJSONMap(extraJSON)
	return &p, nil
}

const projectCols = `id, name, description, compose_extra_json, created_at, updated_at`

// GetProject 返回项目详情及全部服务（按添加顺序）。
func (s *Store) GetProject(id string) (*Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureOpen(); err != nil {
		return nil, err
	}
	p, err := scanProject(s.db.QueryRow(`SELECT `+projectCols+` FROM projects WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errors.New("项目不存在")
	}
	if err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`SELECT id, project_id, name, image, extra_json, created_at, updated_at
		FROM project_services WHERE project_id = ? ORDER BY seq ASC, created_at ASC`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	p.Services = []Service{}
	for rows.Next() {
		var svc Service
		var extraJSON string
		if err := rows.Scan(&svc.ID, &svc.ProjectID, &svc.Name, &svc.Image, &extraJSON, &svc.CreatedAt, &svc.UpdatedAt); err != nil {
			return nil, err
		}
		svc.Extra = unmarshalJSONMap(extraJSON)
		p.Services = append(p.Services, svc)
	}
	p.ServiceCount = len(p.Services)
	return p, rows.Err()
}

// CreateProject 新建项目。
func (s *Store) CreateProject(name, description string) (*Project, error) {
	name, err := validateProjectName(name)
	if err != nil {
		return nil, err
	}
	description = strings.TrimSpace(description)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureOpen(); err != nil {
		return nil, err
	}
	now := time.Now().Unix()
	p := &Project{ID: nextID("proj"), Name: name, Description: description, ComposeExtra: map[string]any{}, CreatedAt: now, UpdatedAt: now}
	_, err = s.db.Exec(`INSERT INTO projects (`+projectCols+`) VALUES (?, ?, ?, '{}', ?, ?)`,
		p.ID, p.Name, p.Description, p.CreatedAt, p.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return p, nil
}

// UpdateProject 更新项目名称与描述。
func (s *Store) UpdateProject(id, name, description string) error {
	name, err := validateProjectName(name)
	if err != nil {
		return err
	}
	description = strings.TrimSpace(description)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureOpen(); err != nil {
		return err
	}
	res, err := s.db.Exec(`UPDATE projects SET name = ?, description = ?, updated_at = ? WHERE id = ?`,
		name, description, time.Now().Unix(), id)
	if err != nil {
		return err
	}
	return requireAffected(res, "项目不存在")
}

// DeleteProject 删除项目并级联删除其下所有服务。
func (s *Store) DeleteProject(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureOpen(); err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`DELETE FROM projects WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if err := requireAffected(res, "项目不存在"); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM project_services WHERE project_id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

func requireAffected(res sql.Result, notFoundMsg string) error {
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return errors.New(notFoundMsg)
	}
	return nil
}

func touchProjectTx(tx *sql.Tx, projectID string, now int64) error {
	_, err := tx.Exec(`UPDATE projects SET updated_at = ? WHERE id = ?`, now, projectID)
	return err
}

// CreateService 在项目下新增服务。
func (s *Store) CreateService(projectID string, in ServiceInput) (*Service, error) {
	in, err := validateServiceInput(in)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureOpen(); err != nil {
		return nil, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var pid string
	if err := tx.QueryRow(`SELECT id FROM projects WHERE id = ?`, projectID).Scan(&pid); errors.Is(err, sql.ErrNoRows) {
		return nil, errors.New("项目不存在")
	} else if err != nil {
		return nil, err
	}
	var dup int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM project_services WHERE project_id = ? AND name = ?`, projectID, in.Name).Scan(&dup); err != nil {
		return nil, err
	}
	if dup > 0 {
		return nil, fmt.Errorf("服务名称 %q 已存在", in.Name)
	}
	var seq int
	if err := tx.QueryRow(`SELECT COALESCE(MAX(seq) + 1, 0) FROM project_services WHERE project_id = ?`, projectID).Scan(&seq); err != nil {
		return nil, err
	}
	now := time.Now().Unix()
	extraJSON, err := marshalJSONMap(in.Extra)
	if err != nil {
		return nil, err
	}
	svc := &Service{ID: nextID("svc"), ProjectID: projectID, Name: in.Name, Image: in.Image,
		Extra: deepCopyMap(in.Extra), CreatedAt: now, UpdatedAt: now}
	if _, err := tx.Exec(`INSERT INTO project_services (id, project_id, name, image, extra_json, seq, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		svc.ID, svc.ProjectID, svc.Name, svc.Image, extraJSON, seq, svc.CreatedAt, svc.UpdatedAt); err != nil {
		return nil, err
	}
	if err := touchProjectTx(tx, projectID, now); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return svc, nil
}

// UpdateService 更新服务名称与镜像；in.Extra 为 nil 时保留原有编排扩展字段。
func (s *Store) UpdateService(id string, in ServiceInput) (*Service, error) {
	in, err := validateServiceInput(in)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureOpen(); err != nil {
		return nil, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var svc Service
	var extraJSON string
	err = tx.QueryRow(`SELECT id, project_id, name, image, extra_json, created_at, updated_at
		FROM project_services WHERE id = ?`, id).
		Scan(&svc.ID, &svc.ProjectID, &svc.Name, &svc.Image, &extraJSON, &svc.CreatedAt, &svc.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, errors.New("服务不存在")
	}
	if err != nil {
		return nil, err
	}
	extra := in.Extra
	if extra == nil {
		extra = unmarshalJSONMap(extraJSON)
	} else {
		extra = deepCopyMap(extra)
	}
	var dup int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM project_services WHERE project_id = ? AND name = ? AND id != ?`,
		svc.ProjectID, in.Name, id).Scan(&dup); err != nil {
		return nil, err
	}
	if dup > 0 {
		return nil, fmt.Errorf("服务名称 %q 已存在", in.Name)
	}
	now := time.Now().Unix()
	extraStr, err := marshalJSONMap(extra)
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`UPDATE project_services SET name = ?, image = ?, extra_json = ?, updated_at = ? WHERE id = ?`,
		in.Name, in.Image, extraStr, now, id); err != nil {
		return nil, err
	}
	if err := touchProjectTx(tx, svc.ProjectID, now); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	svc.Name, svc.Image, svc.Extra, svc.UpdatedAt = in.Name, in.Image, extra, now
	return &svc, nil
}

// DeleteService 删除指定服务。
func (s *Store) DeleteService(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureOpen(); err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var projectID string
	if err := tx.QueryRow(`SELECT project_id FROM project_services WHERE id = ?`, id).Scan(&projectID); errors.Is(err, sql.ErrNoRows) {
		return errors.New("服务不存在")
	} else if err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM project_services WHERE id = ?`, id); err != nil {
		return err
	}
	if err := touchProjectTx(tx, projectID, time.Now().Unix()); err != nil {
		return err
	}
	return tx.Commit()
}

// ImportServices 将解析出的 Compose 服务批量导入指定项目，按 mode 处理同名冲突。
func (s *Store) ImportServices(projectID string, parsed []ComposeParsedService, composeExtra map[string]any, mode string) (ImportResult, error) {
	var res ImportResult
	if mode != ConflictOverwrite && mode != ConflictRename {
		mode = ConflictSkip
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureOpen(); err != nil {
		return res, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return res, err
	}
	defer tx.Rollback()

	var existingExtraJSON string
	err = tx.QueryRow(`SELECT compose_extra_json FROM projects WHERE id = ?`, projectID).Scan(&existingExtraJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return res, errors.New("项目不存在")
	}
	if err != nil {
		return res, err
	}

	idByName := map[string]string{}
	rows, err := tx.Query(`SELECT id, name FROM project_services WHERE project_id = ?`, projectID)
	if err != nil {
		return res, err
	}
	for rows.Next() {
		var id, name string
		if err := rows.Scan(&id, &name); err != nil {
			rows.Close()
			return res, err
		}
		idByName[name] = id
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return res, err
	}
	rows.Close()

	var maxSeq int
	if err := tx.QueryRow(`SELECT COALESCE(MAX(seq) + 1, 0) FROM project_services WHERE project_id = ?`, projectID).Scan(&maxSeq); err != nil {
		return res, err
	}

	now := time.Now().Unix()
	for _, item := range parsed {
		in, err := validateServiceInput(ServiceInput{Name: item.Name, Image: item.Image, Extra: item.Extra})
		if err != nil {
			res.Skipped++
			continue
		}
		extraStr, err := marshalJSONMap(in.Extra)
		if err != nil {
			return res, err
		}
		if existingID, exists := idByName[in.Name]; exists {
			switch mode {
			case ConflictSkip:
				res.Skipped++
				continue
			case ConflictOverwrite:
				if _, err := tx.Exec(`UPDATE project_services SET image = ?, extra_json = ?, updated_at = ? WHERE id = ?`,
					in.Image, extraStr, now, existingID); err != nil {
					return res, err
				}
				res.Updated++
				continue
			case ConflictRename:
				base := in.Name
				for i := 2; ; i++ {
					candidate := fmt.Sprintf("%s-%d", base, i)
					if _, taken := idByName[candidate]; !taken && len(candidate) <= 120 {
						in.Name = candidate
						break
					}
				}
			}
		}
		newID := nextID("svc")
		if _, err := tx.Exec(`INSERT INTO project_services (id, project_id, name, image, extra_json, seq, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			newID, projectID, in.Name, in.Image, extraStr, maxSeq, now, now); err != nil {
			return res, err
		}
		idByName[in.Name] = newID
		maxSeq++
		res.Added++
	}

	mergedExtra := unmarshalJSONMap(existingExtraJSON)
	for k, v := range composeExtra {
		mergedExtra[k] = cloneYAMLValue(v)
	}
	mergedExtraStr, err := marshalJSONMap(mergedExtra)
	if err != nil {
		return res, err
	}
	if _, err := tx.Exec(`UPDATE projects SET compose_extra_json = ?, updated_at = ? WHERE id = ?`, mergedExtraStr, now, projectID); err != nil {
		return res, err
	}
	if err := tx.Commit(); err != nil {
		return res, err
	}
	return res, nil
}
