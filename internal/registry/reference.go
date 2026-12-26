package registry

import (
	"fmt"
	"strings"
)

// Reference 表示解析后的镜像引用。
type Reference struct {
	Raw          string // 原始输入
	RegistryHost string // 原引用中携带的非官方 registry 域名（如有）
	Repo         string // 规范化后的仓库路径，如 library/nginx
	Tag          string // tag（与 Digest 二选一）
	Digest       string // sha256:...（如有）
}

// Ref 返回用于请求 manifest 的引用（digest 优先于 tag）。
func (r Reference) Ref() string {
	if r.Digest != "" {
		return r.Digest
	}
	if r.Tag != "" {
		return r.Tag
	}
	return "latest"
}

// ShortRepo 返回去掉官方 library/ 前缀的简短仓库名。
func (r Reference) ShortRepo() string {
	return strings.TrimPrefix(r.Repo, "library/")
}

// RepoTag 返回写入 manifest.json RepoTags 的名称（docker load 后可被识别的 tag）。
func (r Reference) RepoTag() string {
	if r.Tag == "" {
		return ""
	}
	return r.ShortRepo() + ":" + r.Tag
}

// PlatformTag 返回用于文件命名展示的标签部分。
func (r Reference) DisplayTag() string {
	if r.Tag != "" {
		return r.Tag
	}
	return strings.TrimPrefix(r.Digest, "sha256:")[:12]
}

// ParseReference 解析常见镜像写法：
//   - nginx / nginx:1.27 / nginx@sha256:...
//   - library/nginx:1.27 / library/nginx
//   - docker.io/library/nginx:latest
//   - registry.example.com/ns/app:tag
//   - https://docker.m.daocloud.io/library/nginx:1.27
func ParseReference(input string) (Reference, error) {
	s := strings.TrimSpace(input)
	s = strings.TrimPrefix(s, "https://")
	s = strings.TrimPrefix(s, "http://")
	s = strings.TrimSuffix(s, "/")
	if s == "" {
		return Reference{}, fmt.Errorf("镜像名不能为空")
	}

	ref := Reference{Raw: strings.TrimSpace(input)}

	if idx := strings.LastIndex(s, "@"); idx >= 0 {
		ref.Digest = s[idx+1:]
		s = s[:idx]
		if !strings.HasPrefix(ref.Digest, "sha256:") {
			return Reference{}, fmt.Errorf("不支持的 digest 格式: %s", ref.Digest)
		}
	}

	lastSlash := strings.LastIndex(s, "/")
	lastColon := strings.LastIndex(s, ":")
	if lastColon > lastSlash {
		ref.Tag = s[lastColon+1:]
		s = s[:lastColon]
	}

	// 检测首段是否为域名
	parts := strings.SplitN(s, "/", 2)
	if strings.Contains(parts[0], ".") || strings.Contains(parts[0], ":") || parts[0] == "localhost" {
		host := parts[0]
		if isDockerHubHost(host) {
			if len(parts) == 2 {
				s = parts[1]
			} else {
				return Reference{}, fmt.Errorf("镜像仓库路径不完整: %s", input)
			}
		} else {
			// 保留域名以便直连该 registry（若用户配了对应加速源也可使用加速源）
			ref.RegistryHost = host
			if len(parts) == 2 {
				s = parts[1]
			} else {
				return Reference{}, fmt.Errorf("镜像仓库路径不完整: %s", input)
			}
		}
	}

	if s == "" {
		return Reference{}, fmt.Errorf("镜像仓库路径不能为空")
	}
	if !strings.Contains(s, "/") {
		s = "library/" + s
	}
	ref.Repo = s
	if ref.Tag == "" && ref.Digest == "" {
		ref.Tag = "latest"
	}
	return ref, nil
}

func isDockerHubHost(host string) bool {
	switch strings.ToLower(host) {
	case "docker.io", "registry-1.docker.io", "index.docker.io", "registry.docker.io":
		return true
	}
	return false
}
