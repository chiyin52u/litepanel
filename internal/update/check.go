package update

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"runtime"
	"time"

	"remotecontrol/internal/version"
)

// Check looks up the published release and compares it with this binary.
func Check(ctx context.Context) Info {
	info := Info{Current: version.Version, Arch: runtime.GOARCH}
	if runtime.GOOS != "linux" || (runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64") {
		info.Error = "仅 Linux amd64 / arm64 上以 systemd 安装的面板可以在线更新"
		return info
	}
	rel, err := fetchRelease(ctx)
	if err != nil {
		info.Supported = true
		info.Error = "检查更新失败"
		return info
	}
	return Decide(version.Version, runtime.GOARCH, runtime.GOOS, rel)
}

func fetchRelease(ctx context.Context) (Release, error) {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, latestURL, nil)
	if err != nil {
		return Release{}, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "litepanel")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return Release{}, err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return Release{}, err
	}
	if res.StatusCode != http.StatusOK {
		return Release{}, fmt.Errorf("release status %d", res.StatusCode)
	}
	rel, err := ParseRelease(body)
	if err != nil {
		return Release{}, err
	}
	if !versionRe.MatchString(rel.Tag) {
		return Release{}, errors.New("发行标签不可用")
	}
	return rel, nil
}
