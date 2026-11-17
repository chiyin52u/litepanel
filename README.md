# LitePanel

简易 Linux 面板，用来管理本机 Docker：容器、镜像、网络、存储卷和 Compose，以及服务器文件和 OpenResty 网关。程序是单个 Go 二进制，页面嵌在里面。

## 运行

```bash
go run ./cmd/panel
```

需要 Go 1.26。默认监听 `:8080`。首次启动会创建管理员 `admin`，并把随机密码写到 `data/initial-password`。登录后请马上修改密码。

常用环境变量：

| 变量 | 默认 | 说明 |
| --- | --- | --- |
| `PANEL_ADDR` | `:8080` | 监听地址 |
| `PANEL_DATA` | `data` | 数据库、密钥和 Compose 文件 |
| `PANEL_USER` | `admin` | 首次创建的用户名 |
| `PANEL_PASSWORD` | 空 | 首次创建时指定密码，至少 6 位 |

交叉编译到 Linux：

```bash
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o bin/litepanel ./cmd/panel
```

发布到云服务器（读根目录 `.env`，见 `.env.example`）：

```bash
go run ./cmd/deployupload
```

把二进制放到 `/home/cyAdmin/litepanel`（或自行指定），参考 `deploy/litepanel.service` 和 `deploy/litepanel.env.example` 注册成 systemd 服务。运行用户需要能访问 Docker，通常直接用 root。

Compose 功能依赖宿主机已安装 `docker compose` 插件。
