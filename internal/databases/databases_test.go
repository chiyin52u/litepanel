package databases

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveEditKeepsImageAndChecksPort(t *testing.T) {
	engine, _ := Find("mysql")
	image, port, change, err := ResolveEdit(engine, "mysql:5.7.44", "", "", 3307)
	if err != nil || image != "mysql:5.7.44" || port != 3307 || change {
		t.Fatalf("image=%s port=%d change=%v err=%v", image, port, change, err)
	}
	image, _, change, err = ResolveEdit(engine, "mysql:5.7.44", "8.0", "db-pass_1", 3306)
	if err != nil || image != "mysql:8.0" || !change {
		t.Fatalf("image=%s change=%v err=%v", image, change, err)
	}
	if _, _, _, err = ResolveEdit(engine, "mysql:5.7", "8.0", "short", 3306); err == nil {
		t.Fatal("short password")
	}
	if _, _, _, err = ResolveEdit(engine, "mysql:5.7", "8.0", "", 8080); err == nil {
		t.Fatal("panel port")
	}
	if VersionOf(engine, "mysql:5.7.44") != "5.7" {
		t.Fatal(VersionOf(engine, "mysql:5.7.44"))
	}
}

func TestPrepareMySQL(t *testing.T) {
	t.Setenv("PANEL_APPS_DIR", t.TempDir())
	plan, err := Prepare(Request{Engine: "mysql", Version: "8.4", Name: "shop", Password: "dbpass_12", Database: "shop", Port: 3307})
	if err != nil {
		t.Fatal(err)
	}
	if plan.Image != "mysql:8.4" || plan.Spec.Network != Network || plan.Spec.Ports[0] != "3307:3306" {
		t.Fatalf("%+v", plan.Spec)
	}
	if plan.Spec.Labels["litepanel.role"] != "database" || !strings.Contains(plan.DataDir, "mysql") {
		t.Fatalf("%+v %s", plan.Spec.Labels, plan.DataDir)
	}
	joined := strings.Join(plan.Spec.Env, "\n")
	if !strings.Contains(joined, "MYSQL_ROOT_PASSWORD=dbpass_12") || !strings.Contains(joined, "MYSQL_DATABASE=shop") {
		t.Fatal(joined)
	}
	if !strings.Contains(joined, "TZ=Asia/Shanghai") {
		t.Fatalf("missing default TZ: %s", joined)
	}
}

func TestPreparePostgresTimezone(t *testing.T) {
	t.Setenv("PANEL_APPS_DIR", t.TempDir())
	plan, err := Prepare(Request{Engine: "postgres", Version: "16", Name: "appdb", Password: "dbpass_12", Database: "app", Port: 5433})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(plan.Spec.Env, "\n"), "TZ=Asia/Shanghai") {
		t.Fatal(plan.Spec.Env)
	}
	if !strings.Contains(plan.Spec.Command, "timezone=Asia/Shanghai") {
		t.Fatal(plan.Spec.Command)
	}
}

func TestPrepareRedisUsesHostDataDir(t *testing.T) {
	plan, err := Prepare(Request{Engine: "redis", Version: "7", Name: "cache", Password: "dbpass_12", Port: 6379})
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(AppsRoot(), "redis", "cache", "data")
	if plan.DataDir != want {
		t.Fatalf("dataDir %s want %s", plan.DataDir, want)
	}
	if len(plan.Spec.Volumes) != 1 || plan.Spec.Volumes[0] != want+":/data" {
		t.Fatalf("volumes %#v", plan.Spec.Volumes)
	}
	// Linux 部署路径以 / 开头；Windows 开发机上 filepath.IsAbs("/opt/...") 为 false
	if !strings.Contains(plan.DataDir, string(filepath.Join("redis", "cache", "data"))) && !strings.HasSuffix(filepath.ToSlash(plan.DataDir), "/redis/cache/data") {
		t.Fatalf("unexpected path %s", plan.DataDir)
	}
}

func TestPrepareRejectsPanelPortAndShortPassword(t *testing.T) {
	if _, err := Prepare(Request{Engine: "redis", Version: "8", Name: "cache", Password: "short", Port: 6379}); err == nil {
		t.Fatal("short password accepted")
	}
	if _, err := Prepare(Request{Engine: "postgres", Version: "16", Name: "db", Password: "longpass1", Port: 8080}); err == nil {
		t.Fatal("panel port accepted")
	}
	if _, err := Prepare(Request{Engine: "mongo", Version: "7", Name: "db", Password: "longpass1"}); err == nil {
		t.Fatal("unknown engine accepted")
	}
}

func TestMatchImageAndPassword(t *testing.T) {
	engine, ok := MatchImage("mysql:5.7.44")
	if !ok || engine.ID != "mysql" {
		t.Fatalf("%+v %v", engine, ok)
	}
	if _, ok := MatchImage("openresty/openresty:1.31"); ok {
		t.Fatal("gateway image matched a database")
	}
	if got := Password("redis", nil, []string{"redis-server", "--requirepass", "secret-1"}); got != "secret-1" {
		t.Fatal(got)
	}
	user, db := Account("postgres", []string{"POSTGRES_USER=postgres", "POSTGRES_DB=app"})
	if user != "postgres" || db != "app" {
		t.Fatalf("%s %s", user, db)
	}
}
