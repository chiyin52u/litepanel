package databases

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"remotecontrol/internal/dockerx"
)

const (
	Network   = dockerx.PanelNetwork
	roleLabel = "litepanel.role"
	roleValue = "database"
	engineKey = "litepanel.engine"
)

type Version struct {
	ID    string `json:"id"`
	Image string `json:"image"`
}

type Engine struct {
	ID       string    `json:"id"`
	Title    string    `json:"title"`
	Port     int       `json:"port"`
	User     string    `json:"user"`
	DataPath string    `json:"-"`
	Database bool      `json:"database"`
	Versions []Version `json:"versions"`
}

func Engines() []Engine {
	return []Engine{
		{ID: "mysql", Title: "MySQL", Port: 3306, User: "root", DataPath: "/var/lib/mysql", Database: true, Versions: []Version{
			{ID: "8.4", Image: "mysql:8.4"}, {ID: "8.0", Image: "mysql:8.0"}, {ID: "5.7", Image: "mysql:5.7"},
		}},
		{ID: "mariadb", Title: "MariaDB", Port: 3306, User: "root", DataPath: "/var/lib/mysql", Database: true, Versions: []Version{
			{ID: "11.4", Image: "mariadb:11.4"}, {ID: "10.11", Image: "mariadb:10.11"},
		}},
		{ID: "postgres", Title: "PostgreSQL", Port: 5432, User: "postgres", DataPath: "/var/lib/postgresql/data", Database: true, Versions: []Version{
			{ID: "17", Image: "postgres:17"}, {ID: "16", Image: "postgres:16"},
		}},
		{ID: "redis", Title: "Redis", Port: 6379, DataPath: "/data", Versions: []Version{
			{ID: "8", Image: "redis:8"}, {ID: "7", Image: "redis:7"},
		}},
	}
}

func VersionOf(engine Engine, image string) string {
	ref := image
	if i := strings.LastIndex(ref, "/"); i >= 0 {
		ref = ref[i+1:]
	}
	_, tag, ok := strings.Cut(ref, ":")
	if !ok {
		tag = "latest"
	}
	for _, item := range engine.Versions {
		if image == item.Image || tag == item.ID || strings.HasPrefix(tag, item.ID+".") {
			return item.ID
		}
	}
	return ""
}

func ResolveEdit(engine Engine, currentImage, version, password string, port int) (image string, publish int, changePassword bool, err error) {
	image = strings.TrimSpace(currentImage)
	version = strings.TrimSpace(version)
	if version != "" && version != "current" {
		image = ""
		for _, item := range engine.Versions {
			if item.ID == version {
				image = item.Image
				break
			}
		}
		if image == "" {
			return "", 0, false, fmt.Errorf("请选择数据库版本")
		}
	}
	if image == "" {
		return "", 0, false, fmt.Errorf("镜像无法识别")
	}
	publish = port
	if publish == 0 {
		publish = engine.Port
	}
	if publish < 1 || publish > 65535 {
		return "", 0, false, fmt.Errorf("端口不合法")
	}
	switch publish {
	case 22, 80, 443, 8080:
		return "", 0, false, fmt.Errorf("端口不能使用 22、80、443 或 8080")
	}
	password = strings.TrimSpace(password)
	if password != "" {
		if err := checkPassword(password); err != nil {
			return "", 0, false, err
		}
		changePassword = true
	}
	return image, publish, changePassword, nil
}

func Find(id string) (Engine, bool) {
	for _, item := range Engines() {
		if item.ID == id {
			return item, true
		}
	}
	return Engine{}, false
}

func MatchImage(ref string) (Engine, bool) {
	name := ref
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	name = strings.Split(name, "@")[0]
	name = strings.Split(name, ":")[0]
	switch name {
	case "mysql":
		return Find("mysql")
	case "mariadb":
		return Find("mariadb")
	case "postgres", "postgresql":
		return Find("postgres")
	case "redis":
		return Find("redis")
	default:
		return Engine{}, false
	}
}

type Request struct {
	Engine   string
	Version  string
	Name     string
	Password string
	Database string
	Port     int
}

type Plan struct {
	Spec    dockerx.CreateSpec
	DataDir string
	Engine  Engine
	Image   string
}

func AppsRoot() string {
	if dir := strings.TrimSpace(os.Getenv("PANEL_APPS_DIR")); dir != "" {
		return filepath.Clean(dir)
	}
	return "/opt/litepanel/apps"
}

func Prepare(req Request) (Plan, error) {
	engine, ok := Find(strings.TrimSpace(req.Engine))
	if !ok {
		return Plan{}, fmt.Errorf("请选择数据库类型")
	}
	version := strings.TrimSpace(req.Version)
	image := ""
	for _, item := range engine.Versions {
		if item.ID == version {
			image = item.Image
			break
		}
	}
	if image == "" {
		return Plan{}, fmt.Errorf("请选择数据库版本")
	}
	name := strings.TrimSpace(req.Name)
	if !dockerx.ValidName(name) {
		return Plan{}, fmt.Errorf("名称只允许字母、数字、点、下划线和中横线，且不能以符号开头")
	}
	if err := checkPassword(req.Password); err != nil {
		return Plan{}, err
	}
	database := strings.TrimSpace(req.Database)
	if database != "" && !validDatabase(database) {
		return Plan{}, fmt.Errorf("数据库名只允许字母、数字和下划线，且必须以字母开头")
	}
	if !engine.Database {
		database = ""
	}
	port := req.Port
	if port == 0 {
		port = engine.Port
	}
	if port < 1 || port > 65535 {
		return Plan{}, fmt.Errorf("端口不合法")
	}
	switch port {
	case 22, 80, 443, 8080:
		return Plan{}, fmt.Errorf("端口不能使用 22、80、443 或 8080")
	}
	dir, err := dataDir(AppsRoot(), engine.ID, name)
	if err != nil {
		return Plan{}, err
	}
	env := dockerx.EnsureTimezone(engineEnv(engine.ID, req.Password, database))
	cmd := engineCommand(engine.ID, req.Password)
	if engine.ID == "postgres" && cmd == "" {
		cmd = "postgres -c timezone=" + dockerx.DefaultTimezone
	}
	return Plan{
		Engine:  engine,
		Image:   image,
		DataDir: dir,
		Spec: dockerx.CreateSpec{
			Name:    name,
			Image:   image,
			Ports:   []string{fmt.Sprintf("%d:%d", port, engine.Port)},
			Env:     env,
			Volumes: []string{dir + ":" + engine.DataPath},
			Restart: "unless-stopped",
			Command: cmd,
			Network: Network,
			Start:   true,
			Labels: map[string]string{
				roleLabel:        roleValue,
				engineKey:        engine.ID,
				"litepanel.port": strconv.Itoa(engine.Port),
			},
		},
	}, nil
}

func Managed(labels map[string]string) bool {
	return labels[roleLabel] == roleValue
}

func EngineOf(labels map[string]string, image string) (Engine, bool) {
	if item, ok := Find(labels[engineKey]); ok {
		return item, true
	}
	return MatchImage(image)
}

func Password(engine string, env, cmd []string) string {
	switch engine {
	case "mysql", "mariadb":
		return envValue(env, "MYSQL_ROOT_PASSWORD")
	case "postgres":
		return envValue(env, "POSTGRES_PASSWORD")
	case "redis":
		return flagValue(cmd, "--requirepass")
	default:
		return ""
	}
}

func Account(engine string, env []string) (user, database string) {
	switch engine {
	case "mysql", "mariadb":
		return "root", envValue(env, "MYSQL_DATABASE")
	case "postgres":
		user = envValue(env, "POSTGRES_USER")
		if user == "" {
			user = "postgres"
		}
		database = envValue(env, "POSTGRES_DB")
		if database == "" {
			database = user
		}
		return user, database
	default:
		return "", ""
	}
}

func DataPath(engine, name string) (string, error) {
	if _, ok := Find(engine); !ok {
		return "", fmt.Errorf("数据库类型无法识别")
	}
	if !dockerx.ValidName(name) {
		return "", fmt.Errorf("名称不合法")
	}
	return dataDir(AppsRoot(), engine, name)
}

func dataDir(root, engine, name string) (string, error) {
	dir := filepath.Join(root, engine, name, "data")
	cleanRoot := filepath.Clean(root)
	if !strings.HasPrefix(dir, cleanRoot+string(os.PathSeparator)) {
		return "", fmt.Errorf("数据目录不合法")
	}
	return dir, nil
}

func checkPassword(password string) error {
	if len(password) < 8 || len(password) > 64 {
		return fmt.Errorf("密码需要 8 到 64 位")
	}
	for _, r := range password {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.' || r == '_' || r == '-':
		default:
			return fmt.Errorf("密码只能包含字母、数字、点、下划线和中横线")
		}
	}
	return nil
}

func validDatabase(name string) bool {
	if name == "" || len(name) > 63 {
		return false
	}
	for i, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z':
		case r >= '0' && r <= '9' || r == '_':
			if i == 0 {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func engineEnv(id, password, database string) []string {
	switch id {
	case "mysql", "mariadb":
		env := []string{"MYSQL_ROOT_PASSWORD=" + password}
		if database != "" {
			env = append(env, "MYSQL_DATABASE="+database)
		}
		return env
	case "postgres":
		if database == "" {
			database = "postgres"
		}
		return []string{"POSTGRES_PASSWORD=" + password, "POSTGRES_USER=postgres", "POSTGRES_DB=" + database}
	default:
		return nil
	}
}

func engineCommand(id, password string) string {
	switch id {
	case "mysql", "mariadb":
		return "--character-set-server=utf8mb4 --collation-server=utf8mb4_unicode_ci"
	case "redis":
		return "redis-server --appendonly yes --requirepass " + password
	default:
		return ""
	}
}

func envValue(env []string, key string) string {
	prefix := key + "="
	for _, item := range env {
		if strings.HasPrefix(item, prefix) {
			return strings.TrimPrefix(item, prefix)
		}
	}
	return ""
}

func flagValue(cmd []string, flag string) string {
	for i, item := range cmd {
		if item == flag && i+1 < len(cmd) {
			return cmd[i+1]
		}
		if strings.HasPrefix(item, flag+"=") {
			return strings.TrimPrefix(item, flag+"=")
		}
	}
	return ""
}
