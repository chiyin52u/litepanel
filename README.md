# LitePanel

简易 Linux 面板，用来管理本机 Docker，以及站点、数据库、文件和备份。程序是单个 Go 二进制，页面嵌在里面。

支持 x86-64 和 ARM64。面板建议监听 `5612`。`80` 和 `443` 留给 OpenResty 网关。装好后在云安全组放行面板端口，用 `http://服务器IP:5612/` 打开。

Compose 功能需要宿主机已有 `docker compose` 插件。发行包安装和开发机推送会在机器还没有 Docker 时安装 Docker；已经有 Docker 时不会重装，也不会升级 Docker。

## 能做什么

- **概览**：主机和 Docker 状态、进程、磁盘清理，以及 LitePanel、Docker、OpenResty 的日志。Linux 上可以打开主机终端。
- **网关**：OpenResty 反向代理、静态站点和 TCP/UDP 转发，可为站点申请 Let's Encrypt 证书。
- **数据库**：创建并管理 MySQL、MariaDB、PostgreSQL、Redis。
- **文件**：浏览、编辑、上传、下载、压缩和解压服务器上的文件。
- **备份**：把网关站点、证书、数据库数据、容器配置、自定义网络、Compose，以及勾选的命名卷，打成一个 `.tar.gz`，放在数据目录的 `backups/`。不包含面板账号、登录密钥、镜像层和 Redis 数据。恢复会覆盖同名业务资源，登录密码保持不变。
- **Docker**：容器、镜像、网络、存储卷和 Compose。运行中的容器可以进终端、看日志；改配置后按新配置重建。镜像可以拉取、推送、导出和导入。

## 安装到 Linux

用 root 运行。三种方式任选一种。

### 发行包

适合在服务器上直接安装。到 [发行版](https://gitee.com/vshang/litepanel/releases) 查看标签，下面用 `VER` 表示，例如 `0.6.23`。amd64 机器把包名中的架构写成 `amd64`，ARM 机器写成 `arm64`。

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
export LP_PANEL_PASSWORD='至少6位'
export LP_MODE=auto
export LP_MIRROR=tencent
export LP_TMP="$PWD/litepanel"
bash bootstrap.sh </dev/null
```

`sha256sum` 显示 `OK` 后再解压。`LP_PANEL_PASSWORD` 至少 6 位。`LP_MIRROR` 只在这台机器还没有 Docker 时使用，可改为 `aliyun` 或 `none`。

`LP_MODE=auto`：没有面板就安装，已有 `litepanel` 服务就只替换程序。升级只替换程序，端口、账号、密码和数据目录会保留。请始终使用固定路径 `/usr/local/bin/litepanel` 与 `/var/lib/litepanel`。

### 从开发机推送

适合在自己的电脑上编译，再通过 SSH 装到服务器。开发机需要 Go 1.26，服务器不需要。

```bash
cp .env.example .env
```

填写 `.env` 里的服务器地址、SSH 用户、SSH 密码和面板密码。`.env` 不要提交。新机器的 `DEPLOY_PANEL_PASSWORD` 至少 6 位。`DEPLOY_MODE=auto` 会在服务器已有面板时只升级，新机器才安装。

所有发布方式共用固定安装布局，**.env 不能改路径**：

| 项 | 固定值 |
| --- | --- |
| 程序 | `/usr/local/bin/litepanel` |
| 数据 | `/var/lib/litepanel` |
| 环境文件 | `/etc/litepanel.env` |
| 服务名 | `litepanel` |

`.env` 里可改的只有连接与新装参数：

| 变量 | 作用 |
| --- | --- |
| `DEPLOY_HOST` / `DEPLOY_PORT` / `DEPLOY_USER` / `DEPLOY_PASSWORD` | SSH |
| `DEPLOY_PANEL_PORT` | 新装监听端口，默认 `5612` |
| `DEPLOY_PANEL_USER` / `DEPLOY_PANEL_PASSWORD` | 新装账号（升级不改） |
| `DEPLOY_MODE` | `auto` / `install` / `upgrade` |
| `DEPLOY_ARCH` | `amd64` 或 `arm64` |
| `DEPLOY_DOCKER_MIRROR` | 仅新装且没有 Docker 时：`tencent`、`aliyun` 或 `none` |

然后在仓库根目录执行：

```bash
go run ./cmd/deployupload
```

### 手工安装

适合服务器上已经装好 Docker、自己装面板时使用。路径必须与上面固定布局一致，不要改到别的目录。二进制可以来自发行包里的 `litepanel`，也可以在 Linux 上自行编译：

```bash
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o litepanel ./cmd/panel
install -m 755 litepanel /usr/local/bin/litepanel
mkdir -p /var/lib/litepanel
```

写入 `/etc/litepanel.env`，权限设为 `600`。`PANEL_DATA` 固定为 `/var/lib/litepanel`；可改的是监听端口和首次账号密码：

```bash
PANEL_ADDR=:5612
PANEL_DATA=/var/lib/litepanel
PANEL_USER=admin
PANEL_PASSWORD=至少6位
```

注册 systemd 服务，可直接用仓库里的 `deploy/litepanel.service`（`ExecStart` 已是固定路径）。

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

`PANEL_PASSWORD` 留空时，首次启动会生成管理员 `admin`，并把随机密码写到数据目录的 `initial-password`。登录后请马上修改。

## 升级

已安装的面板可以再用上面的发行包或开发机推送，模式保持 `auto` 或 `upgrade`。升级只替换面板程序，短暂停一下面板；正在运行的容器不会因此重启。

也可以登录面板，点击侧栏底部的版本号检查更新。有更高版本时，按钮会变成「更新到 x.y.z」，确认后安装。在线更新只适用于用 systemd 装在 Linux amd64 或 arm64 上的面板。更新会短暂停一下面板，正在运行的容器不会重启。

## 本地开发

```bash
go run ./cmd/panel
```

需要 Go 1.26。默认监听 `:8080`。首次启动会创建管理员 `admin`。未设置 `PANEL_PASSWORD` 时，随机密码写在 `data/initial-password`。

在 Windows 上可以这样跑起来做界面调试。主机终端、systemd 日志和在线更新只在 Linux 上可用。

| 变量 | 默认 | 说明 |
| --- | --- | --- |
| `PANEL_ADDR` | `:8080` | 监听地址 |
| `PANEL_DATA` | `data` | 数据库、密钥和 Compose 文件 |
| `PANEL_USER` | `admin` | 首次创建的用户名 |
| `PANEL_PASSWORD` | 空 | 首次创建时指定密码，至少 6 位 |

打开发行包：

```bash
go run ./cmd/release
```

这会清掉 `dist` 里上一版压缩包，并按 `internal/version/version.go` 的版本号重新生成 amd64、arm64 压缩包和 `SHA256SUMS`。

## 许可

[GNU AGPL-3.0](LICENSE)。
