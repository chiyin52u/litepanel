package update

import (
	"os/exec"
	"strings"
	"testing"
)

func TestCompare(t *testing.T) {
	if Compare("0.5.99", "0.5.98") <= 0 {
		t.Fatal("patch")
	}
	if Compare("0.10.0", "0.9.9") <= 0 {
		t.Fatal("minor")
	}
	if Compare("0.5.98", "0.5.98") != 0 {
		t.Fatal("equal")
	}
	if Compare("v0.5.99", "0.5.98") != 0 {
		t.Fatal("prefixed tag is not a version")
	}
}

func TestDecide(t *testing.T) {
	rel := Release{Tag: "0.5.99", Assets: []string{
		"SHA256SUMS",
		ArchiveName("0.5.99", "amd64"),
		ArchiveName("0.5.99", "arm64"),
	}}
	info := Decide("0.5.98", "amd64", "linux", rel)
	if !info.Available || !info.Supported || info.Latest != "0.5.99" {
		t.Fatalf("%+v", info)
	}
	same := Decide("0.5.99", "amd64", "linux", rel)
	if same.Available || same.Error != "" {
		t.Fatalf("current should not update: %+v", same)
	}
	mac := Decide("0.5.98", "amd64", "darwin", rel)
	if mac.Supported || mac.Available {
		t.Fatal("darwin")
	}
	missing := Decide("0.5.98", "amd64", "linux", Release{Tag: "0.5.99", Assets: []string{"SHA256SUMS"}})
	if missing.Available || missing.Error == "" {
		t.Fatal("missing archive")
	}
}

func TestParseReleaseIgnoresDownloadURL(t *testing.T) {
	body := []byte(`{"tag_name":"0.5.98","assets":[{"name":"SHA256SUMS","browser_download_url":"https://evil.example/SHA256SUMS"},{"name":"litepanel-0.5.98-linux-amd64.tar.gz"}]}`)
	rel, err := ParseRelease(body)
	if err != nil {
		t.Fatal(err)
	}
	if rel.Tag != "0.5.98" || !hasAsset(rel, "SHA256SUMS") {
		t.Fatalf("%+v", rel)
	}
}

func TestParseUnitAndCgroup(t *testing.T) {
	remote, envFile, err := ParseUnit(`
[Service]
ExecStart=/usr/local/bin/litepanel
EnvironmentFile=-/etc/litepanel.env
`)
	if err != nil || remote != "/usr/local/bin/litepanel" || envFile != "/etc/litepanel.env" {
		t.Fatalf("%s %s %v", remote, envFile, err)
	}
	if _, _, err := ParseUnit("ExecStart=/tmp/../litepanel\nEnvironmentFile=/etc/litepanel.env\n"); err == nil {
		t.Fatal("dotdot")
	}
	text := "0::/user.slice/user-1000.slice/user@1000.service/app.slice/litepanel.service\n"
	if ServiceFromCgroup(text) != "litepanel" {
		t.Fatal(ServiceFromCgroup(text))
	}
}

func TestScriptUpgradeOnly(t *testing.T) {
	script, err := Script("0.5.99", "amd64", "/usr/local/bin/litepanel", "/etc/litepanel.env", "litepanel")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"LP_MODE=upgrade",
		"LP_REMOTE='/usr/local/bin/litepanel'",
		"sha256sum -c -",
		"https://gitee.com/vshang/litepanel/releases/download/0.5.99",
		"bash \"$DIR/bootstrap.sh\" </dev/null",
		"LP_DATA=\"$(grep -E '^PANEL_DATA=' '/etc/litepanel.env'",
		"rm -rf \"$WORKDIR\"",
		"rm -f '/tmp/litepanel-self-update.sh'",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("missing %s", want)
		}
	}
	if strings.Contains(script, "restart docker") || strings.Contains(script, "LP_MODE=install") {
		t.Fatal(script)
	}
	if _, err := Script("0.5.99", "amd64", "/tmp/../litepanel", "/etc/litepanel.env", "litepanel"); err == nil {
		t.Fatal("bad path")
	}
	if err := exec.Command("bash", "-c", "exit 0").Run(); err != nil {
		t.Log("skip bash -n: bash unavailable")
		return
	}
	cmd := exec.Command("bash", "-n")
	cmd.Stdin = strings.NewReader(script)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("bash -n: %v %s\n%s", err, out, script)
	}
}
