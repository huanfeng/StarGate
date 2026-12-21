#!/bin/sh
# StarGate 安装脚本(阶段一): 安装 stargate、Xray、geodata 与 systemd 服务。
# 用法: sudo sh scripts/install.sh [--stargate /path/to/stargate]
# 环境变量: STARGATE_XRAY_ZIP=本地 Xray zip(离线安装)  STARGATE_GEO_DIR=含 geoip.dat/geosite.dat 的目录(离线)
#           STARGATE_XRAY_BASE / STARGATE_GEO_BASE=下载镜像前缀
set -eu

STARGATE_SRC=""
while [ $# -gt 0 ]; do
  case "$1" in
    --stargate) STARGATE_SRC="$2"; shift 2 ;;
    *) echo "未知参数: $1" >&2; exit 2 ;;
  esac
done

[ "$(id -u)" = 0 ] || { echo "请使用 root 运行" >&2; exit 1; }
here=$(cd "$(dirname "$0")" && pwd)
[ -n "$STARGATE_SRC" ] || STARGATE_SRC="$here/../bin/stargate"
[ -x "$STARGATE_SRC" ] || { echo "找不到 stargate 可执行文件: $STARGATE_SRC (用 --stargate 指定)" >&2; exit 1; }

case "$(uname -m)" in
  x86_64|amd64) XARCH=64 ;;
  aarch64|arm64) XARCH=arm64-v8a ;;
  *) echo "不支持的架构: $(uname -m)" >&2; exit 1 ;;
esac

need() { command -v "$1" >/dev/null 2>&1 || { echo "缺少依赖: $1 (apt install $2)" >&2; exit 1; }; }
need nft nftables
need ip iproute2
need unzip unzip
need curl curl

XRAY_BASE=${STARGATE_XRAY_BASE:-https://github.com/XTLS/Xray-core/releases/latest/download}
GEO_BASE=${STARGATE_GEO_BASE:-https://github.com/Loyalsoldier/v2ray-rules-dat/releases/latest/download}
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

echo "==> 安装 stargate"
install -m 0755 "$STARGATE_SRC" /usr/local/bin/stargate
mkdir -p /etc/stargate /var/lib/stargate /opt/stargate/xray
chmod 0750 /var/lib/stargate

echo "==> 安装 Xray"
if [ -n "${STARGATE_XRAY_ZIP:-}" ]; then
  cp "$STARGATE_XRAY_ZIP" "$tmp/xray.zip"
else
  curl -fsSL -o "$tmp/xray.zip" "$XRAY_BASE/Xray-linux-$XARCH.zip"
  if curl -fsSL -o "$tmp/xray.dgst" "$XRAY_BASE/Xray-linux-$XARCH.zip.dgst" 2>/dev/null; then
    want=$(grep -i 'sha2-256' "$tmp/xray.dgst" | head -1 | sed 's/.*= *//')
    got=$(sha256sum "$tmp/xray.zip" | cut -d' ' -f1)
    [ -n "$want" ] && [ "$want" = "$got" ] || { echo "Xray 校验失败 (期望 $want, 实际 $got)" >&2; exit 1; }
    echo "    sha256 校验通过(注意: 摘要与程序来自同一来源)"
  else
    echo "    警告: 未取得 .dgst,跳过校验" >&2
  fi
fi
mkdir -p "$tmp/x"
unzip -q -o "$tmp/xray.zip" xray -d "$tmp/x"
ver=$("$tmp/x/xray" version | head -1 | awk '{print $2}')
[ -n "$ver" ] || { echo "无法识别 Xray 版本" >&2; exit 1; }
mkdir -p "/opt/stargate/xray/$ver"
install -m 0755 "$tmp/x/xray" "/opt/stargate/xray/$ver/xray"
ln -sfn "/opt/stargate/xray/$ver" /opt/stargate/xray/current
echo "    Xray $ver"

echo "==> 安装 geodata"
for f in geoip.dat geosite.dat; do
  if [ -n "${STARGATE_GEO_DIR:-}" ]; then cp "$STARGATE_GEO_DIR/$f" "$tmp/$f"
  else curl -fsSL -o "$tmp/$f" "$GEO_BASE/$f"; fi
  [ -s "$tmp/$f" ] || { echo "$f 为空" >&2; exit 1; }
  install -m 0644 "$tmp/$f" "/opt/stargate/xray/$f"
done

echo "==> 安装 systemd 服务"
install -m 0644 "$here/../packaging/systemd/stargate.service" /etc/systemd/system/stargate.service
if [ ! -f /etc/stargate/stargate.env ]; then
  cat > /etc/stargate/stargate.env <<'ENV'
# StarGate 环境配置(0600)。取消注释以自定义:
#STARGATE_LISTEN=0.0.0.0:8080
#STARGATE_ADMIN_USER=admin
#STARGATE_ADMIN_PASSWORD=
# 仅限开发环境,允许弱密码:
#STARGATE_ALLOW_WEAK_PASSWORD=1
ENV
  chmod 0600 /etc/stargate/stargate.env
fi
systemctl daemon-reload
systemctl enable --now stargate.service
sleep 1

echo
echo "安装完成。Web 管理界面: http://<本机IP>:8080"
echo "首次启动的随机初始密码(仅显示一次):"
echo "    journalctl -u stargate | grep 初始密码"
echo "透明代理默认未启用;在 Web 中添加订阅、选择节点后再打开开关。"
echo "客户端需将默认网关指向本机才会经过 StarGate。卸载: sh scripts/uninstall.sh [--purge]"
