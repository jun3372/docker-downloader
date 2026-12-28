package projects

// Project 一个镜像管理项目，可包含多个服务。
type Project struct {
	ID           string         `json:"id"`
	Name         string         `json:"name"`
	Description  string         `json:"description"`
	ServiceCount int            `json:"serviceCount"`
	ComposeExtra map[string]any `json:"composeExtra"`
	Services     []Service      `json:"services,omitempty"`
	CreatedAt    int64          `json:"createdAt"`
	UpdatedAt    int64          `json:"updatedAt"`
}

// Service 项目中的一个服务（对应 docker compose 的一个 service）。
// Extra 保存除 image 以外的编排字段（如 ports、environment、volumes、depends_on 等），以便导出时完整还原。
type Service struct {
	ID        string         `json:"id"`
	ProjectID string         `json:"projectId"`
	Name      string         `json:"name"`
	Image     string         `json:"image"`
	Extra     map[string]any `json:"extra"`
	CreatedAt int64          `json:"createdAt"`
	UpdatedAt int64          `json:"updatedAt"`
}

// ServiceInput 新增/编辑服务的入参。Extra 为 nil 时编辑操作保留原有 Extra。
type ServiceInput struct {
	Name  string         `json:"name"`
	Image string         `json:"image"`
	Extra map[string]any `json:"extra"`
}

// ComposeParsedService 从 compose 文件解析出的单个服务。
type ComposeParsedService struct {
	Name     string         `json:"name"`
	Image    string         `json:"image"`
	Extra    map[string]any `json:"extra"`
	Conflict bool           `json:"conflict"`
}

// ComposeParseResult compose 文件解析预览结果。
type ComposeParseResult struct {
	ProjectName string                 `json:"projectName"`
	Services    []ComposeParsedService `json:"services"`
	Extra       map[string]any         `json:"extra"`
	Warnings    []string               `json:"warnings"`
}

// ImportResult 导入 compose 的统计结果。
type ImportResult struct {
	Added   int `json:"added"`
	Updated int `json:"updated"`
	Skipped int `json:"skipped"`
}

// 导入冲突策略
const (
	ConflictSkip      = "skip"
	ConflictOverwrite = "overwrite"
	ConflictRename    = "rename"
)
