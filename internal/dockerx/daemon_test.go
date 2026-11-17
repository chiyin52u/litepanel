package dockerx

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSaveDaemonSettingsMirrorsAndBackup(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "daemon.json")
	t.Setenv("DOCKER_DAEMON_JSON", path)
	if err := os.WriteFile(path, []byte(`{"debug":true,"registry-mirrors":["https://old.example"]}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := SaveDaemonSettings(DaemonUpdate{
		RegistryMirrors:    []string{"https://mirror.aliyuncs.com", "https://mirror.aliyuncs.com/"},
		InsecureRegistries: []string{"192.168.1.10:5000"},
		LogMaxSize:         "20m",
		LogMaxFile:         "3",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.RegistryMirrors) != 1 || got.RegistryMirrors[0] != "https://mirror.aliyuncs.com" {
		t.Fatalf("mirrors %+v", got.RegistryMirrors)
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(body)
	for _, want := range []string{`"debug": true`, `"registry-mirrors"`, `mirror.aliyuncs.com`, `"insecure-registries"`, `"max-size": "20m"`, `"log-driver": "json-file"`} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %s\n%s", want, text)
		}
	}
	bak, err := os.ReadFile(path + ".bak")
	if err != nil || !strings.Contains(string(bak), "old.example") {
		t.Fatalf("backup %q %v", bak, err)
	}
	if _, err := SaveDaemonSettings(DaemonUpdate{RegistryMirrors: []string{"ftp://bad"}}); err == nil {
		t.Fatal("bad mirror accepted")
	}
}

func TestCleanRegistryList(t *testing.T) {
	got, err := cleanRegistryList([]string{"http://reg.local:5000/", "reg.local:5000"})
	if err != nil || len(got) != 1 || got[0] != "reg.local:5000" {
		t.Fatalf("%v %v", got, err)
	}
}
