package projects

import (
	"path/filepath"
	"testing"
)

func TestStoreCRUDAndPersistence(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "app.db")
	st, err := OpenStore(dbPath)
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}

	p, err := st.CreateProject("  电商平台  ", "测试项目")
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}
	if p.Name != "电商平台" {
		t.Fatalf("expected trimmed name, got %q", p.Name)
	}
	if _, err := st.CreateProject("  ", ""); err == nil {
		t.Fatal("expected error for empty project name")
	}

	svc1, err := st.CreateService(p.ID, ServiceInput{Name: "web", Image: "nginx:1.27", Extra: map[string]any{"ports": []any{"80:80"}}})
	if err != nil {
		t.Fatalf("CreateService: %v", err)
	}
	if _, err := st.CreateService(p.ID, ServiceInput{Name: "web", Image: "redis:7"}); err == nil {
		t.Fatal("expected duplicate service name error in same project")
	}
	if _, err := st.CreateService(p.ID, ServiceInput{Name: "bad name!", Image: "redis:7"}); err == nil {
		t.Fatal("expected invalid service name error")
	}
	if _, err := st.CreateService(p.ID, ServiceInput{Name: "badimg", Image: "app:${TAG}"}); err == nil {
		t.Fatal("expected unresolved variable image error")
	}

	// 不同项目允许同名服务
	p2, err := st.CreateProject("另一个项目", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateService(p2.ID, ServiceInput{Name: "web", Image: "nginx:1.25"}); err != nil {
		t.Fatalf("expected cross-project same name allowed, got %v", err)
	}

	// Extra 为 nil 时保留原配置
	updated, err := st.UpdateService(svc1.ID, ServiceInput{Name: "web-frontend", Image: "nginx:1.28"})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Extra["ports"] == nil {
		t.Fatalf("expected Extra preserved when nil, got %#v", updated.Extra)
	}
	// 改名与其它服务冲突
	if _, err := st.CreateService(p.ID, ServiceInput{Name: "api", Image: "redis:7"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateService(svc1.ID, ServiceInput{Name: "api", Image: "nginx:1.28"}); err == nil {
		t.Fatal("expected rename conflict error")
	}

	// 关闭重开持久化
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st2, err := OpenStore(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	got, err := st2.GetProject(p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ServiceCount != 2 || len(got.Services) != 2 {
		t.Fatalf("expected 2 services after reopen, got %+v", got)
	}
	list, err := st2.ListProjects()
	if err != nil || len(list) != 2 {
		t.Fatalf("expected 2 projects in list, got %+v, err=%v", list, err)
	}

	// 删除项目级联删除服务
	if err := st2.DeleteProject(p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st2.GetProject(p.ID); err == nil {
		t.Fatal("expected error getting deleted project")
	}
	svcsLeft, err := st2.GetProject(p2.ID)
	if err != nil || len(svcsLeft.Services) != 1 {
		t.Fatalf("other project services should remain, got %+v err=%v", svcsLeft, err)
	}
}

func TestStoreImportConflictModes(t *testing.T) {
	st, err := OpenStore("")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	p, err := st.CreateProject("compose-proj", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateService(p.ID, ServiceInput{Name: "web", Image: "nginx:old"}); err != nil {
		t.Fatal(err)
	}
	items := []ComposeParsedService{
		{Name: "web", Image: "nginx:new", Extra: map[string]any{"ports": []any{"80:80"}}},
		{Name: "redis", Image: "redis:7"},
	}
	extra := map[string]any{"volumes": map[string]any{"data": map[string]any{}}}

	// skip（默认）
	r, err := st.ImportServices(p.ID, items, extra, ConflictSkip)
	if err != nil || r.Added != 1 || r.Updated != 0 || r.Skipped != 1 {
		t.Fatalf("skip import got %+v err=%v", r, err)
	}
	got, _ := st.GetProject(p.ID)
	for _, s := range got.Services {
		if s.Name == "web" && s.Image != "nginx:old" {
			t.Fatalf("skip mode should not update existing image, got %s", s.Image)
		}
	}

	// overwrite
	r, err = st.ImportServices(p.ID, items, extra, ConflictOverwrite)
	if err != nil || r.Added != 0 || r.Updated != 2 || r.Skipped != 0 {
		t.Fatalf("overwrite import got %+v err=%v", r, err)
	}
	got, _ = st.GetProject(p.ID)
	if got.ServiceCount != 2 || got.ComposeExtra["volumes"] == nil {
		t.Fatalf("unexpected project after overwrite: %+v", got)
	}
	for _, s := range got.Services {
		if s.Name == "web" && (s.Image != "nginx:new" || s.Extra["ports"] == nil) {
			t.Fatalf("overwrite mode failed to update web: %+v", s)
		}
	}

	// rename
	r, err = st.ImportServices(p.ID, items, nil, ConflictRename)
	if err != nil || r.Added != 2 {
		t.Fatalf("rename import got %+v err=%v", r, err)
	}
	got, _ = st.GetProject(p.ID)
	names := map[string]bool{}
	for _, s := range got.Services {
		names[s.Name] = true
	}
	if got.ServiceCount != 4 || !names["web-2"] || !names["redis-2"] {
		t.Fatalf("expected renamed services web-2/redis-2, got %+v", names)
	}
}
