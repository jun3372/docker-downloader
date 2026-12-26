package downloader

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

type persistedTask struct {
	ID              string        `json:"id"`
	RefInput        string        `json:"refInput"`
	Platforms       []string      `json:"platforms"`
	OutputDir       string        `json:"outputDir"`
	FilePath        string        `json:"filePath"`
	Status          string        `json:"status"`
	StatusText      string        `json:"statusText"`
	Error           string        `json:"error"`
	TotalBytes      int64         `json:"totalBytes"`
	TotalLayers     int           `json:"totalLayers"`
	CompletedLayers int           `json:"completedLayers"`
	CreatedAt       int64         `json:"createdAt"`
	FinishedAt      int64         `json:"finishedAt"`
	TrashedAt       int64         `json:"trashedAt"`
	Blobs           []trackedBlob `json:"blobs,omitempty"`
	Specs           []ImageSpec   `json:"specs,omitempty"`
}

// store 封装 SQLite 存储（下载记录与应用配置）。
type store struct {
	mu     sync.Mutex
	db     *sql.DB
	closed bool
}

const schemaSQL = `
CREATE TABLE IF NOT EXISTS settings (
	id INTEGER PRIMARY KEY CHECK (id = 1),
	mirrors_json TEXT NOT NULL,
	worker_pool_size INTEGER NOT NULL,
	max_concurrent_tasks INTEGER NOT NULL,
	chunk_threshold_mb INTEGER NOT NULL,
	chunk_size_mb INTEGER NOT NULL,
	max_retries INTEGER NOT NULL,
	stall_timeout_sec INTEGER NOT NULL DEFAULT 30,
	default_output_dir TEXT NOT NULL,
	auto_start_unfinished INTEGER NOT NULL,
	remember_last_dir INTEGER NOT NULL,
	cache_dir TEXT NOT NULL DEFAULT '',
	cache_clean_interval_min INTEGER NOT NULL DEFAULT 30,
	cache_enabled INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS tasks (
	id TEXT PRIMARY KEY,
	ref_input TEXT NOT NULL,
	platforms_json TEXT NOT NULL,
	output_dir TEXT NOT NULL,
	file_path TEXT NOT NULL,
	status TEXT NOT NULL,
	status_text TEXT NOT NULL,
	error TEXT NOT NULL,
	total_bytes INTEGER NOT NULL,
	total_layers INTEGER NOT NULL,
	completed_layers INTEGER NOT NULL,
	created_at INTEGER NOT NULL,
	finished_at INTEGER NOT NULL,
	trashed_at INTEGER NOT NULL DEFAULT 0,
	blobs_json TEXT NOT NULL,
	specs_json TEXT NOT NULL DEFAULT '[]',
	seq INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_tasks_seq ON tasks(seq);
CREATE TABLE IF NOT EXISTS layer_cache (
	digest TEXT PRIMARY KEY,
	size INTEGER NOT NULL DEFAULT 0,
	dependents_json TEXT NOT NULL DEFAULT '{}',
	dirs_json TEXT NOT NULL DEFAULT '[]',
	updated_at INTEGER NOT NULL
);
`

type layerCacheRow struct {
	Digest     string
	Size       int64
	Dependents map[string]string
	Dirs       []string
	UpdatedAt  int64
}

func openStore(path string) (*store, error) {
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
	// 单连接串行访问：既避免 :memory: 多连接各自独立，也避免写事务互相抢锁。
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schemaSQL); err != nil {
		db.Close()
		return nil, fmt.Errorf("初始化 SQLite 表失败: %w", err)
	}
	// 兼容旧版数据库：为已存在的 tasks 表补充回收站时间戳字段
	if _, err := db.Exec(`ALTER TABLE tasks ADD COLUMN trashed_at INTEGER NOT NULL DEFAULT 0`); err != nil {
		if !strings.Contains(err.Error(), "duplicate column name") {
			db.Close()
			return nil, fmt.Errorf("升级 tasks 表结构失败: %w", err)
		}
	}
	if _, err := db.Exec(`ALTER TABLE settings ADD COLUMN stall_timeout_sec INTEGER NOT NULL DEFAULT 30`); err != nil {
		if !strings.Contains(err.Error(), "duplicate column name") {
			db.Close()
			return nil, fmt.Errorf("升级 settings 表结构失败: %w", err)
		}
	}
	if _, err := db.Exec(`ALTER TABLE tasks ADD COLUMN specs_json TEXT NOT NULL DEFAULT '[]'`); err != nil {
		if !strings.Contains(err.Error(), "duplicate column name") {
			db.Close()
			return nil, fmt.Errorf("升级 tasks 表 specs_json 失败: %w", err)
		}
	}
	if _, err := db.Exec(`ALTER TABLE settings ADD COLUMN cache_dir TEXT NOT NULL DEFAULT ''`); err != nil {
		if !strings.Contains(err.Error(), "duplicate column name") {
			db.Close()
			return nil, fmt.Errorf("升级 settings 表 cache_dir 失败: %w", err)
		}
	}
	if _, err := db.Exec(`ALTER TABLE settings ADD COLUMN cache_clean_interval_min INTEGER NOT NULL DEFAULT 30`); err != nil {
		if !strings.Contains(err.Error(), "duplicate column name") {
			db.Close()
			return nil, fmt.Errorf("升级 settings 表 cache_clean_interval_min 失败: %w", err)
		}
	}
	if _, err := db.Exec(`ALTER TABLE settings ADD COLUMN cache_enabled INTEGER NOT NULL DEFAULT 0`); err != nil {
		if !strings.Contains(err.Error(), "duplicate column name") {
			db.Close()
			return nil, fmt.Errorf("升级 settings 表 cache_enabled 失败: %w", err)
		}
	}
	return &store{db: db}, nil
}

func (s *store) close() error {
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

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (s *store) saveSettings(cfg Settings) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	mirrorsJSON, err := json.Marshal(cfg.Mirrors)
	if err != nil {
		return err
	}
	cfg.normalize()
	_, err = s.db.Exec(`INSERT INTO settings
		(id, mirrors_json, worker_pool_size, max_concurrent_tasks, chunk_threshold_mb, chunk_size_mb, max_retries, stall_timeout_sec, default_output_dir, auto_start_unfinished, remember_last_dir, cache_dir, cache_clean_interval_min, cache_enabled)
		VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			mirrors_json=excluded.mirrors_json,
			worker_pool_size=excluded.worker_pool_size,
			max_concurrent_tasks=excluded.max_concurrent_tasks,
			chunk_threshold_mb=excluded.chunk_threshold_mb,
			chunk_size_mb=excluded.chunk_size_mb,
			max_retries=excluded.max_retries,
			stall_timeout_sec=excluded.stall_timeout_sec,
			default_output_dir=excluded.default_output_dir,
			auto_start_unfinished=excluded.auto_start_unfinished,
			remember_last_dir=excluded.remember_last_dir,
			cache_dir=excluded.cache_dir,
			cache_clean_interval_min=excluded.cache_clean_interval_min,
			cache_enabled=excluded.cache_enabled`,
		string(mirrorsJSON), cfg.WorkerPoolSize, cfg.MaxConcurrentTasks, cfg.ChunkThresholdMB, cfg.ChunkSizeMB,
		cfg.MaxRetries, cfg.StallTimeoutSec, cfg.DefaultOutputDir, boolToInt(cfg.AutoStartUnfinished), boolToInt(cfg.RememberLastDir),
		cfg.CacheDir, cfg.CacheCleanIntervalMin, boolToInt(cfg.CacheEnabled))
	return err
}

func (s *store) loadSettings() (Settings, bool, error) {
	if s == nil {
		return Settings{}, false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return Settings{}, false, nil
	}
	var cfg Settings
	var mirrorsJSON string
	var autoStart, rememberLast, cacheEnabled int
	err := s.db.QueryRow(`SELECT mirrors_json, worker_pool_size, max_concurrent_tasks, chunk_threshold_mb, chunk_size_mb, max_retries, stall_timeout_sec, default_output_dir, auto_start_unfinished, remember_last_dir, cache_dir, cache_clean_interval_min, cache_enabled
		FROM settings WHERE id = 1`).
		Scan(&mirrorsJSON, &cfg.WorkerPoolSize, &cfg.MaxConcurrentTasks, &cfg.ChunkThresholdMB, &cfg.ChunkSizeMB,
			&cfg.MaxRetries, &cfg.StallTimeoutSec, &cfg.DefaultOutputDir, &autoStart, &rememberLast, &cfg.CacheDir, &cfg.CacheCleanIntervalMin, &cacheEnabled)
	if errors.Is(err, sql.ErrNoRows) {
		return Settings{}, false, nil
	}
	if err != nil {
		return Settings{}, false, err
	}
	if err := json.Unmarshal([]byte(mirrorsJSON), &cfg.Mirrors); err != nil {
		return Settings{}, false, err
	}
	cfg.AutoStartUnfinished = autoStart != 0
	cfg.RememberLastDir = rememberLast != 0
	cfg.CacheEnabled = cacheEnabled != 0
	cfg.normalize()
	return cfg, true, nil
}

func (s *store) loadTasks() ([]persistedTask, error) {
	if s == nil {
		return nil, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, nil
	}
	rows, err := s.db.Query(`SELECT id, ref_input, platforms_json, output_dir, file_path, status, status_text, error,
		total_bytes, total_layers, completed_layers, created_at, finished_at, trashed_at, blobs_json, specs_json FROM tasks ORDER BY seq ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []persistedTask
	for rows.Next() {
		var rec persistedTask
		var platformsJSON, blobsJSON, specsJSON string
		if err := rows.Scan(&rec.ID, &rec.RefInput, &platformsJSON, &rec.OutputDir, &rec.FilePath,
			&rec.Status, &rec.StatusText, &rec.Error, &rec.TotalBytes, &rec.TotalLayers, &rec.CompletedLayers,
			&rec.CreatedAt, &rec.FinishedAt, &rec.TrashedAt, &blobsJSON, &specsJSON); err != nil {
			return nil, err
		}
		if specsJSON != "" {
			_ = json.Unmarshal([]byte(specsJSON), &rec.Specs)
		}
		if err := json.Unmarshal([]byte(platformsJSON), &rec.Platforms); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(blobsJSON), &rec.Blobs); err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

func (s *store) saveTasks(recs []persistedTask) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`DELETE FROM tasks`); err != nil {
		return err
	}
	stmt, err := tx.Prepare(`INSERT INTO tasks
		(id, ref_input, platforms_json, output_dir, file_path, status, status_text, error, total_bytes, total_layers, completed_layers, created_at, finished_at, trashed_at, blobs_json, specs_json, seq)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for i, rec := range recs {
		platformsJSON, err := json.Marshal(rec.Platforms)
		if err != nil {
			return err
		}
		blobs := rec.Blobs
		if blobs == nil {
			blobs = []trackedBlob{}
		}
		blobsJSON, err := json.Marshal(blobs)
		if err != nil {
			return err
		}
		specs := rec.Specs
		if specs == nil {
			specs = []ImageSpec{}
		}
		specsJSON, err := json.Marshal(specs)
		if err != nil {
			return err
		}
		if _, err := stmt.Exec(rec.ID, rec.RefInput, string(platformsJSON), rec.OutputDir, rec.FilePath,
			rec.Status, rec.StatusText, rec.Error, rec.TotalBytes, rec.TotalLayers, rec.CompletedLayers,
			rec.CreatedAt, rec.FinishedAt, rec.TrashedAt, string(blobsJSON), string(specsJSON), i); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// LoadSavedSettings 从指定 SQLite 数据库读取已保存的应用配置（不存在时返回 false）。
func LoadSavedSettings(dbPath string) (Settings, bool) {
	st, err := openStore(dbPath)
	if err != nil {
		return Settings{}, false
	}
	defer st.close()
	cfg, ok, err := st.loadSettings()
	if err != nil {
		return Settings{}, false
	}
	return cfg, ok
}

// loadLayerCache 读取全部层缓存依赖记录。
func (s *store) loadLayerCache() ([]layerCacheRow, error) {
	if s == nil {
		return nil, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, nil
	}
	rows, err := s.db.Query(`SELECT digest, size, dependents_json, dirs_json, updated_at FROM layer_cache`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []layerCacheRow
	for rows.Next() {
		var r layerCacheRow
		var depJSON, dirsJSON string
		if err := rows.Scan(&r.Digest, &r.Size, &depJSON, &dirsJSON, &r.UpdatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(depJSON), &r.Dependents)
		_ = json.Unmarshal([]byte(dirsJSON), &r.Dirs)
		if r.Dependents == nil {
			r.Dependents = map[string]string{}
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// upsertLayerCache 批量写入/更新层缓存依赖记录。
func (s *store) upsertLayerCache(list []layerCacheRow) error {
	if s == nil || len(list) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.Prepare(`INSERT INTO layer_cache (digest, size, dependents_json, dirs_json, updated_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(digest) DO UPDATE SET
			size=excluded.size,
			dependents_json=excluded.dependents_json,
			dirs_json=excluded.dirs_json,
			updated_at=excluded.updated_at`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	now := time.Now().Unix()
	for _, r := range list {
		depJSON, _ := json.Marshal(r.Dependents)
		dirsJSON, _ := json.Marshal(r.Dirs)
		if _, err := stmt.Exec(r.Digest, r.Size, string(depJSON), string(dirsJSON), now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// deleteLayerCache 批量删除层缓存依赖记录。
func (s *store) deleteLayerCache(digests []string) error {
	if s == nil || len(digests) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.Prepare(`DELETE FROM layer_cache WHERE digest = ?`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, d := range digests {
		if _, err := stmt.Exec(d); err != nil {
			return err
		}
	}
	return tx.Commit()
}
