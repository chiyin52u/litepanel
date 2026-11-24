# LitePanel

A single-binary Linux panel for the local Docker engine, plus sites, databases, files, and backups. The web UI is embedded in the binary.

Use an x86-64 or ARM64 server. The suggested panel port is `5612`. Leave `80` and `443` for the OpenResty gateway, and allow the panel port in the cloud security group. Open `http://SERVER:5612/` after installation.

Compose needs the `docker compose` plugin. The release archive and the push-from-dev-machine flow install Docker only when it is missing.

## What it does

- **Overview**: host and Docker status, processes, disk cleanup, and logs for LitePanel, Docker, and OpenResty. On Linux, open a host terminal from this page.
- **Gateway**: OpenResty reverse proxy, static sites, and TCP/UDP forwarding, with Let's Encrypt certificates for sites.
- **Databases**: create and manage MySQL, MariaDB, PostgreSQL, and Redis.
- **Files**: browse, edit, upload, download, compress, and extract files on the server.
- **Backup**: pack gateway sites, certificates, database data, container settings, custom networks, Compose projects, and selected named volumes into one `.tar.gz` under `backups/` in the data directory. The archive does not include the panel account, the login key, image layers, or Redis data. Restore overwrites resources that share a name, and leaves the login password unchanged.
- **Docker**: containers, images, networks, volumes, and Compose. A running container can open a terminal and show logs. Saving a changed container rebuilds it. Images can be pulled, pushed, exported, and loaded.

## Install on Linux

Run as root. Pick one method.

### Release archive

Download the archive for the release tag (`VER`, for example `0.6.23`) from the [releases](https://gitee.com/vshang/litepanel/releases) page. Use `amd64` or `arm64` to match the server.

```bash
VER=0.6.23
cd /tmp
curl -fL -O "https://gitee.com/vshang/litepanel/releases/download/${VER}/SHA256SUMS"
curl -fL -O "https://gitee.com/vshang/litepanel/releases/download/${VER}/litepanel-${VER}-linux-amd64.tar.gz"
grep "  litepanel-${VER}-linux-amd64.tar.gz$" SHA256SUMS | sha256sum -c -
tar -xzf "litepanel-${VER}-linux-amd64.tar.gz"
cd "litepanel-${VER}-linux-amd64"
export LP_REMOTE=/usr/local/bin/litepanel
export LP_SERVICE=litepanel
export LP_HEALTH=http://127.0.0.1:5612/api/health
export LP_DATA=/var/lib/litepanel
export LP_ENV=/etc/litepanel.env
export LP_ADDR=:5612
export LP_PANEL_USER=admin
export LP_PANEL_PASSWORD='at-least-6-chars'
export LP_MODE=auto
export LP_MIRROR=tencent
export LP_TMP="$PWD/litepanel"
bash bootstrap.sh </dev/null
```

Continue only after `sha256sum` prints `OK`. `LP_MIRROR` is used only when Docker is not installed yet (`tencent`, `aliyun`, or `none`).

`LP_MODE=auto` installs when the panel is absent, and only replaces the binary when the `litepanel` service already exists. An upgrade replaces the binary only; port, account, password, and data directory stay as they are. Always use the fixed paths `/usr/local/bin/litepanel` and `/var/lib/litepanel`.

### Push from a development machine

Build on a machine with Go 1.26 and install over SSH. The server does not need Go.

```bash
cp .env.example .env
```

Fill in the server address, SSH account, SSH password, and panel password. Do not commit `.env`. A new server needs `DEPLOY_PANEL_PASSWORD` of at least 6 characters. `DEPLOY_MODE=auto` upgrades an existing panel and installs only on a new machine.

All install methods share one fixed layout. **Do not change paths via `.env`:**

| Item | Fixed path |
| --- | --- |
| Binary | `/usr/local/bin/litepanel` |
| Data | `/var/lib/litepanel` |
| Env file | `/etc/litepanel.env` |
| Service | `litepanel` |

`.env` only configures connection and new-install options:

| Variable | Purpose |
| --- | --- |
| `DEPLOY_HOST` / `DEPLOY_PORT` / `DEPLOY_USER` / `DEPLOY_PASSWORD` | SSH |
| `DEPLOY_PANEL_PORT` | New-install listen port, default `5612` |
| `DEPLOY_PANEL_USER` / `DEPLOY_PANEL_PASSWORD` | New-install account (not changed on upgrade) |
| `DEPLOY_MODE` | `auto` / `install` / `upgrade` |
| `DEPLOY_ARCH` | `amd64` or `arm64` |
| `DEPLOY_DOCKER_MIRROR` | New install without Docker only: `tencent`, `aliyun`, or `none` |

From the repository root:

```bash
go run ./cmd/deployupload
```

### Manual install

Use this when Docker is already installed. Paths must match the fixed layout above. Take `litepanel` from a release archive, or build it on Linux:

```bash
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o litepanel ./cmd/panel
install -m 755 litepanel /usr/local/bin/litepanel
mkdir -p /var/lib/litepanel
```

Write `/etc/litepanel.env` and set its mode to `600`. Keep `PANEL_DATA=/var/lib/litepanel`. You may change the listen port and first-time account password:

```bash
PANEL_ADDR=:5612
PANEL_DATA=/var/lib/litepanel
PANEL_USER=admin
PANEL_PASSWORD=at-least-6-chars
```

Install the unit from `deploy/litepanel.service` (`ExecStart` already uses the fixed path).

```ini
[Unit]
Description=LitePanel Docker control panel
After=network-online.target docker.service
Wants=docker.service

[Service]
Type=simple
ExecStart=/usr/local/bin/litepanel
EnvironmentFile=-/etc/litepanel.env
Restart=on-failure
RestartSec=3
LimitNOFILE=65535

[Install]
WantedBy=multi-user.target
```

```bash
systemctl daemon-reload
systemctl enable --now litepanel
```

If `PANEL_PASSWORD` is empty, the first start creates user `admin` and writes a random password to `initial-password` in the data directory. Change it after login.

## Upgrade

Run the release archive or the development-machine push again with `auto` or `upgrade`. An upgrade replaces the panel binary and pauses the panel briefly. Running containers keep running.

You can also sign in and click the version at the bottom of the sidebar. When a newer release exists, the button becomes “Update to x.y.z”; confirm it to install. Online update applies only to a panel installed with systemd on Linux amd64 or arm64. The panel pauses briefly. Running containers keep running.

## Local development

```bash
go run ./cmd/panel
```

Go 1.26 is required. The default address is `:8080`. The first start creates user `admin`. With an empty `PANEL_PASSWORD`, the random password is stored in `data/initial-password`.

The same command can run on Windows for UI debugging. The host terminal, systemd logs, and online update work only on Linux.

| Variable | Default | Purpose |
| --- | --- | --- |
| `PANEL_ADDR` | `:8080` | Listen address |
| `PANEL_DATA` | `data` | Database, keys, and Compose files |
| `PANEL_USER` | `admin` | First username |
| `PANEL_PASSWORD` | empty | Password for the first user, at least 6 characters |

Build release archives:

```bash
go run ./cmd/release
```

This removes the previous archives in `dist` and rebuilds the amd64 archive, the arm64 archive, and `SHA256SUMS` for the version in `internal/version/version.go`.

## License

[GNU AGPL-3.0](LICENSE).
