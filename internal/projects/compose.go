package projects

import (
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

var (
	// 匹配 $$、${VAR...} 或裸 $VAR
	varPattern = regexp.MustCompile(`\$\$|\$\{([^}]+)\}|\$([A-Za-z_][A-Za-z0-9_]*)`)
	// compose 服务名规则（兼容 docker compose 命名习惯）
	serviceNamePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]*$`)
)

// parseEnvFile 解析 .env 文件的 KEY=VALUE 行（支持 export 前缀与引号）。
func parseEnvFile(content string) map[string]string {
	out := map[string]string{}
	for _, raw := range strings.Split(content, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
		idx := strings.Index(line, "=")
		if idx <= 0 {
			continue
		}
		key := strings.TrimSpace(line[:idx])
		val := strings.TrimSpace(line[idx+1:])
		if len(val) >= 2 {
			if (val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'') {
				val = val[1 : len(val)-1]
			}
		}
		out[key] = val
	}
	return out
}

// interpolateString 按 docker compose 规则替换字符串中的变量。
// 优先级：进程环境变量 > .env 文件；无默认值的未设置变量保留 ${VAR} 原样并返回警告标记。
func interpolateString(s string, envFile map[string]string, unset *[]string) string {
	lookup := func(key string) (string, bool) {
		if v, ok := os.LookupEnv(key); ok {
			return v, true
		}
		v, ok := envFile[key]
		return v, ok
	}
	return varPattern.ReplaceAllStringFunc(s, func(match string) string {
		if match == "$$" {
			return "$"
		}
		var expr string
		if strings.HasPrefix(match, "${") {
			expr = match[2 : len(match)-1]
		} else {
			expr = match[1:]
		}
		// ${VAR:-def}：未设置或为空时取默认值；${VAR-def}：仅未设置时取默认值
		if idx := strings.Index(expr, ":-"); idx >= 0 {
			name, def := expr[:idx], expr[idx+2:]
			if v, ok := lookup(name); ok && v != "" {
				return v
			}
			return def
		}
		if idx := strings.Index(expr, "-"); idx >= 0 {
			name, def := expr[:idx], expr[idx+1:]
			if v, ok := lookup(name); ok {
				return v
			}
			return def
		}
		if v, ok := lookup(expr); ok {
			return v
		}
		if unset != nil {
			*unset = append(*unset, expr)
		}
		return match
	})
}

// normalizeYAML 递归把 YAML 解出的 map[any]any 统一转为 map[string]any，并做变量插值。
func normalizeYAML(v any, envFile map[string]string, unset *[]string) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			out[k] = normalizeYAML(val, envFile, unset)
		}
		return out
	case map[any]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			out[fmt.Sprint(k)] = normalizeYAML(val, envFile, unset)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, item := range t {
			out[i] = normalizeYAML(item, envFile, unset)
		}
		return out
	case string:
		return interpolateString(t, envFile, unset)
	default:
		return v
	}
}

func cloneYAMLValue(v any) any {
	switch t := v.(type) {
	case map[string]any:
		return deepCopyMap(t)
	case map[any]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			out[fmt.Sprint(k)] = cloneYAMLValue(val)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, item := range t {
			out[i] = cloneYAMLValue(item)
		}
		return out
	default:
		return v
	}
}

func deepCopyMap(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = cloneYAMLValue(v)
	}
	return out
}

// ParseCompose 解析 docker compose YAML 内容，提取各服务镜像及其余编排配置。
func ParseCompose(content string, envContent string) (*ComposeParseResult, error) {
	if strings.TrimSpace(content) == "" {
		return nil, fmt.Errorf("Compose 内容为空")
	}
	var root map[string]any
	if err := yaml.Unmarshal([]byte(content), &root); err != nil {
		return nil, fmt.Errorf("YAML 解析失败: %w", err)
	}
	if root == nil {
		return nil, fmt.Errorf("YAML 内容为空")
	}
	rawServices, ok := root["services"].(map[string]any)
	if !ok {
		if m2, isM := root["services"].(map[any]any); isM {
			rawServices = map[string]any{}
			for k, v := range m2 {
				rawServices[fmt.Sprint(k)] = v
			}
			ok = true
		}
	}
	if !ok || len(rawServices) == 0 {
		return nil, fmt.Errorf("未找到有效的 services 配置")
	}

	envFile := parseEnvFile(envContent)
	res := &ComposeParseResult{
		Extra:    map[string]any{},
		Warnings: []string{},
	}
	if nameVal, ok := root["name"].(string); ok {
		res.ProjectName = strings.TrimSpace(nameVal)
	}
	for k, v := range root {
		if k == "services" || k == "name" {
			continue
		}
		res.Extra[k] = normalizeYAML(v, envFile, nil)
	}

	names := make([]string, 0, len(rawServices))
	for name := range rawServices {
		names = append(names, name)
	}
	sort.Strings(names)

	seenUnset := map[string]bool{}
	for _, name := range names {
		cfgRaw, ok := rawServices[name].(map[string]any)
		if !ok {
			res.Warnings = append(res.Warnings, fmt.Sprintf("服务 %s 配置格式无效，已跳过", name))
			continue
		}
		var unset []string
		norm, _ := normalizeYAML(cfgRaw, envFile, &unset).(map[string]any)
		if !serviceNamePattern.MatchString(name) {
			res.Warnings = append(res.Warnings, fmt.Sprintf("服务名 %s 不符合命名规范，已跳过", name))
			continue
		}
		for _, u := range unset {
			if !seenUnset[u] {
				seenUnset[u] = true
				res.Warnings = append(res.Warnings, fmt.Sprintf("变量 ${%s} 未设置且无默认值，已保留原样", u))
			}
		}
		img, _ := norm["image"].(string)
		img = strings.TrimSpace(img)
		if img == "" {
			res.Warnings = append(res.Warnings, fmt.Sprintf("服务 %s 未配置 image（可能仅使用 build），已跳过", name))
			continue
		}
		delete(norm, "image")
		res.Services = append(res.Services, ComposeParsedService{
			Name:  name,
			Image: img,
			Extra: norm,
		})
	}
	if len(res.Services) == 0 {
		return nil, fmt.Errorf("未解析到包含 image 的有效服务")
	}
	return res, nil
}

// ExportCompose 将项目导出为标准 docker compose YAML。
func ExportCompose(p *Project) (string, error) {
	root := deepCopyMap(p.ComposeExtra)
	delete(root, "services")
	services := make(map[string]any, len(p.Services))
	for _, svc := range p.Services {
		entry := deepCopyMap(svc.Extra)
		entry["image"] = svc.Image
		services[svc.Name] = entry
	}
	root["services"] = services
	data, err := yaml.Marshal(root)
	if err != nil {
		return "", fmt.Errorf("生成 Compose YAML 失败: %w", err)
	}
	return "# Generated by Docker 镜像下载器\n" + string(data), nil
}

// mergeMaps 递归合并映射：两侧同为 map 时深度合并，其余情况用后者覆盖前者。
func mergeMaps(base, overlay map[string]any) map[string]any {
	out := deepCopyMap(base)
	for k, v := range overlay {
		if bm, ok := out[k].(map[string]any); ok {
			if om, ok := v.(map[string]any); ok {
				out[k] = mergeMaps(bm, om)
				continue
			}
		}
		out[k] = cloneYAMLValue(v)
	}
	return out
}

// ParseComposeFiles 解析多份 Compose 内容并合并（兼容 docker compose -f a.yml -f b.yml 的覆盖/合并语义）：
// 同名服务的 image 与 extra 字段合并（后者覆盖前者的同名字段），顶层 volumes/networks 等配置同样合并。
// 单份解析失败时跳过该份并写入 Warnings，仅当全部失败、无任何有效服务时才返回错误。
func ParseComposeFiles(contents []string, envContent string) (*ComposeParseResult, error) {
	nonEmpty := make([]string, 0, len(contents))
	for _, c := range contents {
		if strings.TrimSpace(c) != "" {
			nonEmpty = append(nonEmpty, c)
		}
	}
	if len(nonEmpty) == 0 {
		return nil, fmt.Errorf("Compose 内容为空")
	}
	merged := &ComposeParseResult{
		Extra:    map[string]any{},
		Warnings: []string{},
	}
	svcIndex := map[string]int{}
	seenWarnings := map[string]bool{}
	for i, c := range nonEmpty {
		part, err := ParseCompose(c, envContent)
		if err != nil {
			// 单个文件解析失败不影响其余文件，跳过并记入警告供预览确认
			w := fmt.Sprintf("第 %d 份 Compose 解析失败已跳过：%s", i+1, err.Error())
			if !seenWarnings[w] {
				seenWarnings[w] = true
				merged.Warnings = append(merged.Warnings, w)
			}
			continue
		}
		if merged.ProjectName == "" && part.ProjectName != "" {
			merged.ProjectName = part.ProjectName
		}
		merged.Extra = mergeMaps(merged.Extra, part.Extra)
		for _, w := range part.Warnings {
			if !seenWarnings[w] {
				seenWarnings[w] = true
				merged.Warnings = append(merged.Warnings, w)
			}
		}
		for _, s := range part.Services {
			if idx, ok := svcIndex[s.Name]; ok {
				merged.Services[idx].Image = s.Image
				merged.Services[idx].Extra = mergeMaps(merged.Services[idx].Extra, s.Extra)
			} else {
				svcIndex[s.Name] = len(merged.Services)
				merged.Services = append(merged.Services, s)
			}
		}
	}
	if len(merged.Services) == 0 {
		return nil, fmt.Errorf("所有 Compose 均未解析出有效服务：%s", strings.Join(merged.Warnings, "；"))
	}
	return merged, nil
}
