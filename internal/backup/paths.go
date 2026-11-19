package backup

import (
	"os"
	"path/filepath"
	"strings"

	"remotecontrol/internal/databases"
	"remotecontrol/internal/gateway"
	"remotecontrol/internal/panelpath"
)

type Paths struct {
	DataDir       string
	AppsRoot      string
	WWWDir        string
	OpenRestyRoot string
	BackupsDir    string
}

func DefaultPaths(dataDir string) Paths {
	dataDir = strings.TrimSpace(dataDir)
	if dataDir == "" {
		dataDir = panelpath.DataDir
	}
	if abs, err := filepath.Abs(dataDir); err == nil {
		dataDir = abs
	}
	www := strings.TrimSpace(os.Getenv("GATEWAY_WWW_DIR"))
	if www == "" {
		www = "/opt/litepanel/www"
	}
	return Paths{
		DataDir:       dataDir,
		AppsRoot:      databases.AppsRoot(),
		WWWDir:        www,
		OpenRestyRoot: gateway.OpenRestyRoot(),
		BackupsDir:    filepath.Join(dataDir, "backups"),
	}
}

func (p Paths) EnsureBackups() error {
	return os.MkdirAll(p.BackupsDir, 0o755)
}

func (p Paths) ArchivePath(id string) string {
	id = strings.TrimSpace(id)
	return filepath.Join(p.BackupsDir, id+".tar.gz")
}

func (p Paths) ACMEDir() string {
	return filepath.Join(p.DataDir, "acme")
}

func (p Paths) ComposeRoot() string {
	return filepath.Join(p.DataDir, "compose")
}
