#!/usr/bin/env bash
# LitePanel 远端安装/升级（发行包 / deployupload / 在线更新共用）
# 固定布局（与 internal/panelpath 一致，不要各写一套）:
#   LP_REMOTE=/usr/local/bin/litepanel
#   LP_DATA=/var/lib/litepanel
#   LP_ENV=/etc/litepanel.env
#   LP_SERVICE=litepanel
# 需要预先 export: LP_REMOTE LP_SERVICE LP_HEALTH LP_DATA LP_ENV LP_ADDR
# 首次安装还需要: LP_PANEL_USER LP_PANEL_PASSWORD
# 可选: LP_MODE=auto|install|upgrade  LP_MIRROR=tencent|aliyun|none
set -euo pipefail

IFS= read -r SUDO_PW || true

REMOTE="${LP_REMOTE:?}"
SERVICE="${LP_SERVICE:?}"
HEALTH="${LP_HEALTH:?}"
DATA_DIR="${LP_DATA:?}"
ENV_FILE="${LP_ENV:?}"
PANEL_ADDR="${LP_ADDR:-:5612}"
PANEL_USER="${LP_PANEL_USER:-admin}"
PANEL_PASSWORD="${LP_PANEL_PASSWORD:-}"
MODE="${LP_MODE:-auto}"
MIRROR="${LP_MIRROR:-tencent}"
TMP="${LP_TMP:-/tmp/litepanel.upload}"
UNIT="/etc/systemd/system/${SERVICE}.service"

sudo_run() {
  if sudo -n true 2>/dev/null; then
    sudo "$@"
  else
    printf '%s\n' "$SUDO_PW" | sudo -S -p '' "$@"
  fi
}

log() { printf '%s\n' "$*"; }

# 安装脚本以普通 SSH 用户执行；docker.sock 默认仅 root 可访问，检测必须走 sudo。
docker_cmd() {
  if command -v docker >/dev/null 2>&1 && docker info >/dev/null 2>&1; then
    docker "$@"
    return $?
  fi
  if command -v docker >/dev/null 2>&1; then
    sudo_run docker "$@"
    return $?
  fi
  return 127
}

have_docker() {
  command -v docker >/dev/null 2>&1 || return 1
  if docker info >/dev/null 2>&1; then
    return 0
  fi
  sudo_run docker info >/dev/null 2>&1
}

have_compose() {
  have_docker || return 1
  if docker compose version >/dev/null 2>&1; then
    return 0
  fi
  sudo_run docker compose version >/dev/null 2>&1
}

have_panel() {
  [[ -x "$REMOTE" ]] || [[ -f "$UNIT" ]] || systemctl list-unit-files "$SERVICE.service" 2>/dev/null | grep -q "$SERVICE.service"
}

resolve_mode() {
  if [[ "$MODE" == "install" || "$MODE" == "upgrade" ]]; then
    echo "$MODE"
    return
  fi
  if have_panel; then
    echo "upgrade"
  else
    echo "install"
  fi
}

ensure_prereqs() {
  if command -v curl >/dev/null 2>&1; then
    return
  fi
  log "正在安装基础依赖 curl…"
  if command -v apt-get >/dev/null 2>&1; then
    sudo_run apt-get update -qq || true
    sudo_run DEBIAN_FRONTEND=noninteractive apt-get install -y -qq curl ca-certificates || true
  elif command -v dnf >/dev/null 2>&1; then
    sudo_run dnf install -y curl ca-certificates || true
  elif command -v yum >/dev/null 2>&1; then
    sudo_run yum install -y curl ca-certificates || true
  elif command -v zypper >/dev/null 2>&1; then
    sudo_run zypper --non-interactive install curl ca-certificates || true
  elif command -v apk >/dev/null 2>&1; then
    sudo_run apk add --no-cache curl ca-certificates || true
  fi
  if ! command -v curl >/dev/null 2>&1; then
    log "缺少 curl，无法下载 Docker 安装脚本" >&2
    exit 1
  fi
}

fetch_get_docker() {
  local out="$1"
  local i
  for i in 1 2 3; do
    if curl -fsSL --connect-timeout 20 --max-time 180 "https://get.docker.com" -o "$out"; then
      if grep -qE 'docker|DOCKER' "$out" 2>/dev/null; then
        return 0
      fi
    fi
    sleep 2
  done
  return 1
}

# $1=说明  $2=可选 DOWNLOAD_URL（docker-ce 仓库镜像，空则官方）
run_get_docker() {
  local label="$1"
  local ce_mirror="${2:-}"
  local script=/tmp/get-docker.sh
  local rc=0
  log "正在安装 Docker（$label，仓库当前最新 CE）…"
  if ! fetch_get_docker "$script"; then
    log "下载 get.docker.com 失败" >&2
    return 1
  fi
  # 避免重复安装：若上一次尝试已装好，直接成功
  sudo_run systemctl start docker >/dev/null 2>&1 || true
  if have_docker; then
    log "检测到 Docker 已可用，跳过本次源安装"
    rm -f "$script"
    return 0
  fi
  set +e
  if [[ -n "$ce_mirror" ]]; then
    sudo_run env "DOWNLOAD_URL=$ce_mirror" sh "$script"
    rc=$?
  else
    sudo_run env "DOWNLOAD_URL=" sh "$script"
    rc=$?
  fi
  set -e
  rm -f "$script"
  sudo_run systemctl enable --now docker >/dev/null 2>&1 || true
  # 脚本偶发非 0，但引擎已可用时仍算成功
  if have_docker; then
    return 0
  fi
  return "$rc"
}

try_install_docker_sources() {
  case "$MIRROR" in
    aliyun)
      run_get_docker "阿里云 CE 源" "https://mirrors.aliyun.com/docker-ce" && return 0
      run_get_docker "官方源（回退）" && return 0
      ;;
    none|off|official)
      run_get_docker "官方源" && return 0
      run_get_docker "腾讯云 CE 源（回退）" "https://mirrors.cloud.tencent.com/docker-ce" && return 0
      ;;
    *)
      run_get_docker "腾讯云 CE 源" "https://mirrors.cloud.tencent.com/docker-ce" && return 0
      run_get_docker "官方源（回退）" && return 0
      run_get_docker "阿里云 CE 源（回退）" "https://mirrors.aliyun.com/docker-ce" && return 0
      ;;
  esac
  # 任一轮之后若已可用也算成功（避免误判继续回退）
  have_docker
}

ensure_compose_plugin() {
  if have_compose; then
    log "Docker Compose 插件已可用: $(docker_cmd compose version 2>/dev/null | head -1)"
    return 0
  fi
  log "正在安装 Docker Compose 插件…"
  if command -v apt-get >/dev/null 2>&1; then
    sudo_run apt-get update -qq || true
    sudo_run DEBIAN_FRONTEND=noninteractive apt-get install -y -qq docker-compose-plugin || true
  elif command -v dnf >/dev/null 2>&1; then
    sudo_run dnf install -y docker-compose-plugin || true
  elif command -v yum >/dev/null 2>&1; then
    sudo_run yum install -y docker-compose-plugin || true
  elif command -v zypper >/dev/null 2>&1; then
    sudo_run zypper --non-interactive install docker-compose-plugin || true
  fi
  if have_compose; then
    log "Docker Compose 插件安装成功: $(docker_cmd compose version 2>/dev/null | head -1)"
    return 0
  fi
  log "未检测到 docker compose 插件，面板的 Compose 功能将不可用" >&2
  return 1
}

verify_docker_stack() {
  if ! have_docker; then
    log "Docker 未运行或不可用" >&2
    exit 1
  fi
  local ver
  ver="$(docker_cmd version --format '{{.Server.Version}}' 2>/dev/null || true)"
  log "Docker 引擎: ${ver:-未知}"
  if ! have_compose; then
    log "缺少 docker compose 插件（面板 Compose 页需要）" >&2
    exit 1
  fi
  if command -v systemctl >/dev/null 2>&1; then
    if ! systemctl is-enabled docker >/dev/null 2>&1; then
      sudo_run systemctl enable docker >/dev/null 2>&1 || true
    fi
  fi
  log "Docker 栈检查通过（引擎 + compose + 可通信）"
}

install_docker() {
  if have_docker; then
    log "Docker 已可用，跳过安装（不检查/不升级版本）"
    ensure_compose_plugin || true
    return
  fi
  if command -v docker >/dev/null 2>&1; then
    log "检测到 docker 命令但守护进程未就绪，尝试启动"
    sudo_run systemctl enable --now docker || true
    sleep 1
    if have_docker; then
      log "Docker 守护进程已启动，跳过重新安装"
      ensure_compose_plugin || true
      return
    fi
  fi

  ensure_prereqs

  if ! try_install_docker_sources; then
    # 最后再探一次：可能脚本已装好但回退链路误判
    sudo_run systemctl enable --now docker >/dev/null 2>&1 || true
    sleep 2
    if ! have_docker; then
      log "Docker 安装失败，请检查网络或手工安装 Docker CE 后重试" >&2
      exit 1
    fi
  fi

  sudo_run systemctl enable --now docker || true
  if ! have_docker; then
    sudo_run systemctl start docker || true
    sleep 2
  fi
  if ! have_docker; then
    log "Docker 安装后仍不可用（请检查: sudo docker info）" >&2
    exit 1
  fi
  ensure_compose_plugin || true
  log "Docker 安装完成"
}

mirror_url_for() {
  case "$1" in
    tencent) echo "https://mirror.ccs.tencentyun.com" ;;
    # 公共拉取加速（非个人阿里云加速器地址）
    aliyun) echo "https://docker.m.daocloud.io" ;;
    *) echo "" ;;
  esac
}

ensure_docker_mirror() {
  local conf=/etc/docker/daemon.json
  local mirror=""
  case "$MIRROR" in
    none|off|official)
      log "跳过 registry-mirrors（LP_MIRROR=$MIRROR）"
      # 仍尽量补日志轮转
      mirror=""
      ;;
    aliyun)
      mirror="$(mirror_url_for aliyun)"
      ;;
    *)
      mirror="$(mirror_url_for tencent)"
      ;;
  esac

  sudo_run mkdir -p /etc/docker
  if [[ -n "$mirror" ]] && [[ -f "$conf" ]] && grep -q "registry-mirrors" "$conf" 2>/dev/null; then
    if grep -Fq "$mirror" "$conf" 2>/dev/null; then
      log "Docker 镜像源已包含配置，跳过"
      return
    fi
  fi
  if [[ -f "$conf" ]]; then
    sudo_run cp -a "$conf" "${conf}.bak.$(date +%Y%m%d%H%M%S)"
  fi

  if command -v python3 >/dev/null 2>&1; then
    local py=/tmp/litepanel-daemon-mirror.py
    cat >"$py" <<'PY'
import json, sys, os
path, mirror = sys.argv[1], sys.argv[2]
doc = {}
if os.path.isfile(path):
    try:
        with open(path, "r", encoding="utf-8") as f:
            doc = json.load(f) or {}
    except Exception:
        doc = {}
if mirror:
    mirrors = doc.get("registry-mirrors") or []
    if not isinstance(mirrors, list):
        mirrors = []
    if mirror not in mirrors:
        mirrors.insert(0, mirror)
    doc["registry-mirrors"] = mirrors
opts = doc.get("log-opts") or {}
if not isinstance(opts, dict):
    opts = {}
opts.setdefault("max-size", "10m")
opts.setdefault("max-file", "3")
doc["log-driver"] = doc.get("log-driver") or "json-file"
doc["log-opts"] = opts
with open(path, "w", encoding="utf-8") as f:
    json.dump(doc, f, indent=2)
    f.write("\n")
PY
    sudo_run python3 "$py" "$conf" "$mirror"
    rm -f "$py"
  else
    local tmpjson=/tmp/litepanel-daemon.json
    if [[ -n "$mirror" ]]; then
      cat >"$tmpjson" <<EOF
{
  "registry-mirrors": ["$mirror"],
  "log-driver": "json-file",
  "log-opts": {
    "max-size": "10m",
    "max-file": "3"
  }
}
EOF
    else
      cat >"$tmpjson" <<EOF
{
  "log-driver": "json-file",
  "log-opts": {
    "max-size": "10m",
    "max-file": "3"
  }
}
EOF
    fi
    sudo_run cp "$tmpjson" "$conf"
    rm -f "$tmpjson"
  fi
  sudo_run systemctl restart docker || true
  sleep 1
  if [[ -n "$mirror" ]]; then
    log "已配置 Docker 镜像源 $mirror 并重启 Docker"
  else
    log "已写入 Docker 日志轮转配置并重启 Docker"
  fi
}

ensure_docker_enabled() {
  sudo_run systemctl enable docker >/dev/null 2>&1 || true
  sudo_run systemctl start docker >/dev/null 2>&1 || true
  if ! have_docker; then
    log "Docker 未运行" >&2
    exit 1
  fi
  log "Docker 开机自启已确认"
}

write_unit() {
  local tmpunit=/tmp/litepanel.service.$$
  cat >"$tmpunit" <<EOF
[Unit]
Description=LitePanel Docker control panel
After=network-online.target docker.service
Wants=docker.service

[Service]
Type=simple
ExecStart=$REMOTE
EnvironmentFile=-$ENV_FILE
Restart=on-failure
RestartSec=3
LimitNOFILE=65535

[Install]
WantedBy=multi-user.target
EOF
  sudo_run cp "$tmpunit" "$UNIT"
  rm -f "$tmpunit"
  sudo_run systemctl daemon-reload
}

write_env_fresh() {
  if [[ -z "$PANEL_PASSWORD" || ${#PANEL_PASSWORD} -lt 6 ]]; then
    log "首次安装需要至少 6 位面板密码" >&2
    exit 1
  fi
  sudo_run mkdir -p "$(dirname "$ENV_FILE")" "$DATA_DIR"
  local tmpenv=/tmp/litepanel.env.$$
  cat >"$tmpenv" <<EOF
PANEL_ADDR=$PANEL_ADDR
PANEL_DATA=$DATA_DIR
PANEL_USER=$PANEL_USER
PANEL_PASSWORD=$PANEL_PASSWORD
EOF
  sudo_run cp "$tmpenv" "$ENV_FILE"
  rm -f "$tmpenv"
  sudo_run chmod 600 "$ENV_FILE"
  log "已写入 $ENV_FILE（监听 $PANEL_ADDR）"
}

ensure_firewall() {
  local port="${PANEL_ADDR##*:}"
  port="${port%%/*}"
  if [[ ! "$port" =~ ^[0-9]+$ ]]; then
    return
  fi
  if command -v ufw >/dev/null 2>&1 && sudo_run ufw status 2>/dev/null | grep -qi "Status: active"; then
    sudo_run ufw allow "${port}/tcp" || true
    log "已放行 ufw $port/tcp"
  elif command -v firewall-cmd >/dev/null 2>&1 && sudo_run systemctl is-active --quiet firewalld; then
    sudo_run firewall-cmd --permanent --add-port="${port}/tcp" || true
    sudo_run firewall-cmd --reload || true
    log "已放行 firewalld $port/tcp"
  fi
}

install_binary() {
  # 升级时也可能缺目录（例如家目录被删、仅残留 systemd 单元）
  sudo_run mkdir -p "$(dirname "$REMOTE")"
  sudo_run install -o root -g root -m 755 "$TMP" "$REMOTE.new"
  rm -f "$TMP"
  if [[ -f "$REMOTE" ]]; then
    sudo_run cp -a "$REMOTE" "$REMOTE.bak"
  fi
  sudo_run mv -f "$REMOTE.new" "$REMOTE"
}

rollback() {
  log "新程序未通过健康检查，正在恢复上一版" >&2
  sudo_run systemctl stop "$SERVICE" || true
  if [[ -f "$REMOTE.bak" ]]; then
    sudo_run mv -f "$REMOTE.bak" "$REMOTE"
    sudo_run systemctl start "$SERVICE" || true
  fi
  exit 1
}

resolve_health() {
  if [[ -f "$ENV_FILE" ]]; then
    local addr
    addr="$(sudo_run grep -E '^PANEL_ADDR=' "$ENV_FILE" 2>/dev/null | head -1 | cut -d= -f2- | tr -d '\"' | tr -d "'" | tr -d '\r' || true)"
    if [[ -n "${addr:-}" ]]; then
      local p="${addr##*:}"
      if [[ "$p" =~ ^[0-9]+$ ]]; then
        HEALTH="http://127.0.0.1:${p}/api/health"
        PANEL_ADDR=":$p"
        log "健康检查地址来自配置: $HEALTH"
        return
      fi
    fi
  fi
}

wait_health() {
  local ok=0
  local i url
  local candidates=("$HEALTH" "http://127.0.0.1:5612/api/health" "http://127.0.0.1:8080/api/health")
  for i in $(seq 1 25); do
    for url in "${candidates[@]}"; do
      [[ -z "$url" ]] && continue
      if curl -fsS "$url" >/dev/null 2>&1; then
        HEALTH="$url"
        ok=1
        break 2
      fi
    done
    sleep 1
  done
  if [[ "$ok" != "1" ]]; then
    sudo_run systemctl status "$SERVICE" --no-pager -l >&2 || true
    rollback
  fi
  curl -fsS "$HEALTH" || true
  echo
  sudo_run systemctl is-active "$SERVICE"
  log "健康检查通过: $HEALTH"
}

# 健康检查通过后再清 /tmp 安装残留；失败时保留便于排查。
# 不删 /tmp/litepanel-self-update.log，便于面板查看更新日志。
cleanup_install_tmp() {
  log "清理 /tmp 安装临时文件"
  local self="${BASH_SOURCE[0]:-}"
  local selfdir=""
  if [[ -n "$self" && "$self" == /* ]]; then
    selfdir="$(cd "$(dirname "$self")" 2>/dev/null && pwd || true)"
  fi
  rm -f "$TMP" \
    /tmp/litepanel.upload \
    /tmp/litepanel.bootstrap.sh \
    /tmp/litepanel-daemon-mirror.py \
    /tmp/litepanel-daemon.json \
    /tmp/litepanel-self-update.sh
  rm -f /tmp/litepanel-*.tar.gz 2>/dev/null || true
  local d
  for d in /tmp/litepanel-update-* /tmp/litepanel-*-linux-*; do
    [[ -e "$d" ]] || continue
    if [[ -n "$selfdir" && "$d" == "$selfdir" ]]; then
      continue
    fi
    rm -rf "$d"
  done
  # 最后再删自身所在解压目录 / 脚本，避免删到正在执行的文件
  cd /tmp 2>/dev/null || cd /
  if [[ -n "$selfdir" && "$selfdir" == /tmp/litepanel* ]]; then
    rm -rf "$selfdir"
  elif [[ "$self" == /tmp/litepanel.bootstrap.sh ]]; then
    rm -f "$self"
  fi
}

do_upgrade() {
  # 升级：只换二进制。不改端口、账号、密码、数据目录、环境文件；不重装/不升级 Docker。
  log "模式：升级（仅替换面板程序，配置一律保留）"
  PANEL_PASSWORD=""
  ensure_docker_enabled
  ensure_compose_plugin || true
  resolve_health
  if [[ -f "$ENV_FILE" ]]; then
    log "保留环境文件 $ENV_FILE（端口/账号/密码不修改）"
  else
    log "未找到 $ENV_FILE，不新建；沿用进程原有监听与账号"
  fi
  if [[ -f "$UNIT" ]]; then
    log "保留 systemd 单元 $UNIT"
  else
    log "缺少服务单元，仅补写启动配置（仍不写账号密码）"
    write_unit
    sudo_run systemctl enable "$SERVICE"
  fi
  sudo_run systemctl stop "$SERVICE" || true
  install_binary
  if ! sudo_run systemctl start "$SERVICE"; then
    rollback
  fi
  wait_health
  cleanup_install_tmp
  log "升级完成：未改动端口、密码与数据目录"
}

do_install() {
  log "模式：全新安装"
  install_docker
  ensure_docker_mirror
  ensure_docker_enabled
  verify_docker_stack
  sudo_run mkdir -p "$DATA_DIR" "$(dirname "$REMOTE")"
  write_env_fresh
  write_unit
  resolve_health
  ensure_firewall
  install_binary
  sudo_run systemctl enable "$SERVICE"
  if ! sudo_run systemctl start "$SERVICE"; then
    sudo_run systemctl status "$SERVICE" --no-pager -l >&2 || true
    exit 1
  fi
  wait_health
  cleanup_install_tmp
  log "安装完成：面板 $PANEL_ADDR ，数据目录 $DATA_DIR"
  log "请在云安全组放行端口 ${PANEL_ADDR##*:}"
}

# ---- main ----
trap 'rm -f "$TMP"' EXIT
ACTION="$(resolve_mode)"
log "远端动作: $ACTION"
case "$ACTION" in
  upgrade) do_upgrade ;;
  install) do_install ;;
  *) log "未知模式 $ACTION" >&2; exit 1 ;;
esac
