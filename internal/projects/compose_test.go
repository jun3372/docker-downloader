package projects

import (
	"strings"
	"testing"
)

func TestParseComposeBasicAndInterpolation(t *testing.T) {
	t.Setenv("APP_TAG", "2.0")
	yamlText := `
name: demo-stack
services:
  web:
    image: ${REGISTRY:-registry.example.com}/nginx:${APP_TAG}
    ports:
      - "8080:80"
    environment:
      - MODE=prod
      - PASSWORD=$$secret
  redis:
    image: redis:${REDIS_TAG-6-alpine}
    volumes:
      - redis-data:/data
  builder:
    build: ./builder
volumes:
  redis-data:
networks:
  default:
    driver: bridge
`
	res, err := ParseCompose(yamlText, "REGISTRY=mirror.local\nREDIS_TAG=7\n")
	if err != nil {
		t.Fatalf("ParseCompose failed: %v", err)
	}
	if res.ProjectName != "demo-stack" {
		t.Fatalf("expected projectName demo-stack, got %q", res.ProjectName)
	}
	if len(res.Services) != 2 {
		t.Fatalf("expected 2 services (builder skipped), got %d", len(res.Services))
	}
	// 排序后 redis 在 web 前
	redisSvc := res.Services[0]
	if redisSvc.Name != "redis" || redisSvc.Image != "redis:7" {
		t.Fatalf("unexpected redis service: %+v", redisSvc)
	}
	webSvc := res.Services[1]
	if webSvc.Image != "mirror.local/nginx:2.0" {
		t.Fatalf("unexpected web image: %q", webSvc.Image)
	}
	envList, ok := webSvc.Extra["environment"].([]any)
	if !ok || len(envList) != 2 || envList[1] != "PASSWORD=$secret" {
		t.Fatalf("expected $$ escape to become $, got %#v", webSvc.Extra["environment"])
	}
	if _, ok := webSvc.Extra["image"]; ok {
		t.Fatalf("Extra should not contain image")
	}
	if len(res.Warnings) != 1 || !strings.Contains(res.Warnings[0], "builder") {
		t.Fatalf("expected warning about skipped builder service, got %v", res.Warnings)
	}
	if res.Extra["volumes"] == nil || res.Extra["networks"] == nil {
		t.Fatalf("expected top-level volumes and networks preserved, got %#v", res.Extra)
	}
}

func TestParseComposeUnsetVariableWarning(t *testing.T) {
	res, err := ParseCompose("services:\n  app:\n    image: myapp:${UNSET_VAR_XYZ_123}\n", "")
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if res.Services[0].Image != "myapp:${UNSET_VAR_XYZ_123}" {
		t.Fatalf("expected literal ${...} kept, got %q", res.Services[0].Image)
	}
	found := false
	for _, w := range res.Warnings {
		if strings.Contains(w, "UNSET_VAR_XYZ_123") {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected warning about unset variable, got %v", res.Warnings)
	}
}

func TestParseComposeErrors(t *testing.T) {
	if _, err := ParseCompose("", ""); err == nil {
		t.Fatal("expected error for empty content")
	}
	if _, err := ParseCompose("version: '3'\n", ""); err == nil {
		t.Fatal("expected error for missing services")
	}
	if _, err := ParseCompose("services:\n  only-build:\n    build: .\n", ""); err == nil {
		t.Fatal("expected error when no image services")
	}
}

func TestExportComposeRoundTrip(t *testing.T) {
	p := &Project{
		Name: "stack",
		ComposeExtra: map[string]any{
			"volumes": map[string]any{"pgdata": map[string]any{}},
		},
		Services: []Service{
			{
				Name:  "db",
				Image: "postgres:16",
				Extra: map[string]any{
					"ports":       []any{"5432:5432"},
					"environment": map[string]any{"POSTGRES_PASSWORD": "pass$word"},
				},
			},
			{Name: "web", Image: "nginx:alpine", Extra: nil},
		},
	}
	out, err := ExportCompose(p)
	if err != nil {
		t.Fatalf("ExportCompose failed: %v", err)
	}
	// 校验导出时环境变量值里的 $ 不被二次替换
	if !strings.Contains(out, "pass$word") {
		t.Fatalf("expected $ preserved in export output:\n%s", out)
	}
	parsed, err := ParseCompose(out, "")
	if err != nil {
		t.Fatalf("re-parse exported compose failed: %v", err)
	}
	if len(parsed.Services) != 2 {
		t.Fatalf("expected 2 services, got %d", len(parsed.Services))
	}
	byName := map[string]ComposeParsedService{}
	for _, s := range parsed.Services {
		byName[s.Name] = s
	}
	if byName["db"].Image != "postgres:16" || byName["web"].Image != "nginx:alpine" {
		t.Fatalf("unexpected images: %+v", parsed.Services)
	}
	if byName["db"].Extra["ports"] == nil || byName["db"].Extra["environment"] == nil {
		t.Fatalf("expected extra fields round-tripped, got %#v", byName["db"].Extra)
	}
	if parsed.Extra["volumes"] == nil {
		t.Fatalf("expected top-level volumes round-tripped, got %#v", parsed.Extra)
	}
}

func TestParseComposeFilesMerge(t *testing.T) {
	f1 := `
name: myapp
services:
  web:
    image: nginx:1.25
    ports:
      - "80:80"
    environment:
      - FOO=1
      - BAR=1
  db:
    image: postgres:15
volumes:
  pgdata: {}
`
	f2 := `
services:
  web:
    image: nginx:1.27
    environment:
      BAR: "2"
      EXTRA: "yes"
  redis:
    image: redis:7
volumes:
  cache: {}
`
	res, err := ParseComposeFiles([]string{f1, f2}, "")
	if err != nil {
		t.Fatalf("ParseComposeFiles failed: %v", err)
	}
	if res.ProjectName != "myapp" || len(res.Services) != 3 {
		t.Fatalf("unexpected merged result: %+v", res)
	}
	byName := map[string]ComposeParsedService{}
	for _, s := range res.Services {
		byName[s.Name] = s
	}
	web := byName["web"]
	if web.Image != "nginx:1.27" {
		t.Fatalf("expected override image nginx:1.27, got %s", web.Image)
	}
	// ports 来自 f1 保留；environment f1 为数组 f2 为 map，后者覆盖前者
	if web.Extra["ports"] == nil || web.Extra["environment"].(map[string]any)["FOO"] != nil {
		t.Fatalf("expected environment replaced by map, ports kept: %#v", web.Extra)
	}
	if byName["db"].Image != "postgres:15" || byName["redis"].Image != "redis:7" {
		t.Fatalf("expected services from both files, got %+v", byName)
	}
	if res.Extra["volumes"] == nil {
		t.Fatalf("expected merged top-level volumes")
	}
	// 合并后再走一次导入，同名服务不会被误判为冲突或重命名成 web-2
	if _, err := ParseComposeFiles([]string{"not: [valid"}, ""); err == nil {
		t.Fatal("expected error on invalid second file")
	}
}

func TestParseComposeFilesPartialFailure(t *testing.T) {
	good := "services:\n  web:\n    image: nginx:1.27\n"
	bad := "services:\n  broken: [unclosed\n"
	// 第一份坏、第二份好 -> 正常返回 web，Warnings 带第 1 份跳过说明
	res, err := ParseComposeFiles([]string{bad, good}, "")
	if err != nil {
		t.Fatalf("expected partial success, got err: %v", err)
	}
	if len(res.Services) != 1 || res.Services[0].Name != "web" {
		t.Fatalf("expected surviving web service, got %+v", res.Services)
	}
	hasSkipWarning := false
	for _, w := range res.Warnings {
		if strings.Contains(w, "第 1 份 Compose 解析失败已跳过") {
			hasSkipWarning = true
		}
	}
	if !hasSkipWarning {
		t.Fatalf("expected warning about skipped file 1, got %v", res.Warnings)
	}

	// 第二份无有效 image 服务也不影响第一份
	res2, err := ParseComposeFiles([]string{good, "services:\n  b:\n    build: .\n"}, "")
	if err != nil || len(res2.Services) != 1 || res2.Services[0].Image != "nginx:1.27" {
		t.Fatalf("expected partial success when one file has no image, got %+v err=%v", res2, err)
	}

	// 全部失败才返回错误
	if _, err := ParseComposeFiles([]string{bad, "services:\n  b:\n    build: .\n"}, ""); err == nil {
		t.Fatal("expected error when all files fail")
	}
}
