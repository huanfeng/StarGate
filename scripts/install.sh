#!/bin/sh
# StarGate 安装脚本(阶段一): 安装 stargate、Xray、geodata 与 systemd 服务。
# 用法: sudo sh scripts/install.sh [-y|--yes] [--stargate /path/to/stargate]
#   -y/--yes (或 STARGATE_YES=1): 缺少依赖时直接用系统包管理器安装,不再询问
# 环境变量: STARGATE_XRAY_ZIP=本地 Xray zip(离线安装)  STARGATE_GEO_DIR=含 geoip.dat/geosite.dat 的目录(离线)
#           STARGATE_XRAY_BASE / STARGATE_GEO_BASE=下载镜像前缀
set -eu

STARGATE_SRC=""
YES=${STARGATE_YES:-0}
while [ $# -gt 0 ]; do
  case "$1" in
    -y|--yes) YES=1; shift ;;
    --stargate) STARGATE_SRC="$2"; shift 2 ;;
    *) echo "未知参数: $1" >&2; exit 2 ;;
  esac
done

[ "$(id -u)" = 0 ] || { echo "请使用 root 运行" >&2; exit 1; }
here=$(cd "$(dirname "$0")" && pwd)
[ -n "$STARGATE_SRC" ] || STARGATE_SRC="$here/../bin/stargate"
[ -x "$STARGATE_SRC" ] || { echo "找不到 stargate 可执行文件: $STARGATE_SRC (用 --stargate 指定)" >&2; exit 1; }

# 首次安装使用测试过的 Xray 版本并按内置 sha256 校验(与 internal/core/sources.go 一致)
XRAY_VERSION=26.12.22
case "$(uname -m)" in
  x86_64|amd64) XARCH=64; XSHA=70d9c5eaee8950b117c1a00ee118ae1e65d3bfd4217c7447a4b37b0cb9d7d34e ;;
  aarch64|arm64) XARCH=arm64-v8a; XSHA=8285bb6947cd549abdee391ec022860bdf1230a410b4fc57bd2ecbedbe9c4bd6 ;;
  *) echo "不支持的架构: $(uname -m)" >&2; exit 1 ;;
esac

missing=""
for pair in nft:nftables ip:iproute2 unzip:unzip curl:curl; do
  command -v "${pair%%:*}" >/dev/null 2>&1 || missing="$missing ${pair##*:}"
done
if [ -n "$missing" ]; then
  echo "缺少依赖:$missing"
  if command -v apt-get >/dev/null 2>&1; then PM="apt-get install -y"; PRE="apt-get update"
  elif command -v apk >/dev/null 2>&1; then PM="apk add"; PRE=""
  elif command -v dnf >/dev/null 2>&1; then PM="dnf install -y"; PRE=""
  elif command -v yum >/dev/null 2>&1; then PM="yum install -y"; PRE=""
  elif command -v pacman >/dev/null 2>&1; then PM="pacman -S --noconfirm"; PRE=""
  elif command -v zypper >/dev/null 2>&1; then PM="zypper -n install"; PRE=""
  else PM=""; fi
  if [ -z "$PM" ]; then
    echo "未识别包管理器,请手动安装:$missing" >&2; exit 1
  fi
  ok=0
  if [ "$YES" = 1 ]; then ok=1
  elif ( : </dev/tty ) 2>/dev/null; then
    # curl | sh 时标准输入是管道,从终端读取确认
    printf "使用 %s 自动安装? [y/N] " "$PM$missing" >/dev/tty
    read -r a </dev/tty || a=n
    case "$a" in y|Y) ok=1 ;; esac
  fi
  if [ "$ok" != 1 ]; then
    echo "已取消。手动安装: $PM$missing  (或加 -y 自动安装)" >&2; exit 1
  fi
  [ -z "$PRE" ] || $PRE
  # shellcheck disable=SC2086
  $PM $missing
  for pair in nft:nftables ip:iproute2 unzip:unzip curl:curl; do
    command -v "${pair%%:*}" >/dev/null 2>&1 || { echo "依赖仍缺少: ${pair%%:*}" >&2; exit 1; }
  done
fi

# 下载源: 自定义地址(STARGATE_XRAY_BASE / STARGATE_GEO_BASE)→ GitHub → 加速站
XRAY_GH=https://github.com/XTLS/Xray-core/releases/download/v$XRAY_VERSION
XRAY_SOURCES="$XRAY_GH https://gh-proxy.com/$XRAY_GH https://ghproxy.net/$XRAY_GH"
if [ -n "${STARGATE_XRAY_BASE:-}" ]; then
  custom=$(printf '%s' "$STARGATE_XRAY_BASE" | sed "s#/releases/latest/download#/releases/download/v$XRAY_VERSION#")
  XRAY_SOURCES="$custom $XRAY_SOURCES"
fi
GEO_GH=https://github.com/Loyalsoldier/v2ray-rules-dat/releases/latest/download
GEO_SOURCES="${STARGATE_GEO_BASE:-} $GEO_GH https://cdn.jsdelivr.net/gh/Loyalsoldier/v2ray-rules-dat@release https://gh-proxy.com/$GEO_GH https://ghproxy.net/$GEO_GH"

# 无数据超过 20 秒就换下一个源
fetch() { curl -fsSL --connect-timeout 10 --speed-limit 1024 --speed-time 20 -o "$1" "$2"; }
sha() { sha256sum "$1" | cut -d' ' -f1; }

fetch_xray() {
  for src in $XRAY_SOURCES; do
    echo "    下载 $src"
    if fetch "$tmp/xray.zip" "$src/Xray-linux-$XARCH.zip"; then
      [ "$(sha "$tmp/xray.zip")" = "$XSHA" ] && { echo "    sha256 校验通过"; return 0; }
      echo "    内容与内置校验值不符,换下一个源" >&2
    fi
  done
  return 1
}

fetch_geo() {
  for src in $GEO_SOURCES; do
    fetch "$tmp/$1" "$src/$1" && fetch "$tmp/$1.sum" "$src/$1.sha256sum" || continue
    [ -s "$tmp/$1" ] && [ "$(sha "$tmp/$1")" = "$(cut -d' ' -f1 "$tmp/$1.sum")" ] && { echo "    $1 来自 $src"; return 0; }
    echo "    $1 校验失败,换下一个源" >&2
  done
  return 1
}

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

echo "==> 安装 stargate"
install -m 0755 "$STARGATE_SRC" /usr/local/bin/stargate
# 留一份卸载脚本,安装包删除后仍可 sudo stargate-uninstall
if [ -f "$here/uninstall.sh" ]; then
  install -m 0755 "$here/uninstall.sh" /usr/local/sbin/stargate-uninstall
fi
mkdir -p /etc/stargate /var/lib/stargate /opt/stargate/xray
chmod 0750 /var/lib/stargate

echo "==> 安装 Xray"
have=""
[ -x /opt/stargate/xray/current/xray ] && have=$(/opt/stargate/xray/current/xray version 2>/dev/null | head -1 | awk '{print $2}')
# 已安装且不旧于内置版本时保留(不降级你自己更新过的内核)
if [ -z "${STARGATE_XRAY_ZIP:-}" ] && [ -n "$have" ] &&
  [ "$(printf '%s\n%s\n' "$XRAY_VERSION" "$have" | sort -V | tail -1)" = "$have" ]; then
  echo "    保留现有 Xray $have"
else
  if [ -n "${STARGATE_XRAY_ZIP:-}" ]; then
    cp "$STARGATE_XRAY_ZIP" "$tmp/xray.zip"
  else
    fetch_xray || { echo "Xray 下载失败。可手动下载后用 STARGATE_XRAY_ZIP=/路径/Xray-linux-$XARCH.zip 安装" >&2; exit 1; }
  fi
  mkdir -p "$tmp/x"
  unzip -q -o "$tmp/xray.zip" xray -d "$tmp/x"
  ver=$("$tmp/x/xray" version | head -1 | awk '{print $2}')
  [ -n "$ver" ] || { echo "无法识别 Xray 版本" >&2; exit 1; }
  mkdir -p "/opt/stargate/xray/$ver"
  install -m 0755 "$tmp/x/xray" "/opt/stargate/xray/$ver/xray"
  ln -sfn "/opt/stargate/xray/$ver" /opt/stargate/xray/current
  echo "    Xray $ver"
fi

echo "==> 安装 geodata"
for f in geoip.dat geosite.dat; do
  if [ -n "${STARGATE_GEO_DIR:-}" ]; then cp "$STARGATE_GEO_DIR/$f" "$tmp/$f"
  elif ! fetch_geo "$f"; then
    [ -s "/opt/stargate/xray/$f" ] && { echo "    警告: $f 下载失败,保留现有文件" >&2; continue; }
    echo "$f 下载失败" >&2; exit 1
  fi
  [ -s "$tmp/$f" ] || { echo "$f 为空" >&2; exit 1; }
  install -m 0644 "$tmp/$f" "/opt/stargate/xray/$f"
done

echo "==> 安装 systemd 服务"
install -m 0644 "$here/../packaging/systemd/stargate.service" /etc/systemd/system/stargate.service
install -m 0644 "$here/../packaging/systemd/stargate-update.service" /etc/systemd/system/stargate-update.service
if [ ! -f /etc/stargate/stargate.env ]; then
  cat > /etc/stargate/stargate.env <<'ENV'
# StarGate 环境配置(0600)。取消注释以自定义:
# 管理界面默认 https://<本机IP>(443,自签名证书),80 跳转;端口可在网页「设置 → 访问端口」修改。
# 指定下面两项会固定地址(网页中不可改);STARGATE_TLS=0 改用明文 HTTP。
#STARGATE_LISTEN=0.0.0.0:443
#STARGATE_TLS=0
#STARGATE_ADMIN_USER=admin
#STARGATE_ADMIN_PASSWORD=
# 仅限开发环境,允许弱密码:
#STARGATE_ALLOW_WEAK_PASSWORD=1
ENV
  chmod 0600 /etc/stargate/stargate.env
fi
# TPROXY 需要内核模块。容器(LXC)里加载不了,须在宿主机加载。
if modprobe nft_tproxy 2>/dev/null; then
  modprobe nft_socket 2>/dev/null || true
  mkdir -p /etc/modules-load.d
  printf 'nft_tproxy\nnft_socket\n' > /etc/modules-load.d/stargate.conf
else
  echo "警告: 无法加载 nft_tproxy。物理机/虚拟机请检查内核是否带 nft_tproxy;" >&2
  echo "      LXC 容器需在宿主机执行 modprobe nft_tproxy nft_socket 并写入 /etc/modules-load.d/。" >&2
fi
systemctl daemon-reload
systemctl enable stargate.service
# 升级时服务已在运行,必须 restart 才会用上新二进制(enable --now 不会)
systemctl restart stargate.service
sleep 1

echo
echo "安装完成。Web 管理界面: https://<本机IP> (自签名证书,浏览器首次访问需手动信任;指纹见 journalctl -u stargate)"
echo "从旧版本升级: 默认的 http://<本机IP>:8080 已改为 https://<本机IP>"
echo "首次启动的随机初始密码(仅显示一次):"
echo "    journalctl -u stargate | grep 初始密码"
echo "透明代理默认未启用;在 Web 中添加订阅、选择节点后再打开开关。"
echo "客户端需将默认网关指向本机才会经过 StarGate。卸载: sudo stargate-uninstall [--purge]"
