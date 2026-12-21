#!/bin/sh
# StarGate 在线安装/卸载引导脚本(Linux amd64/arm64)。
#   安装/升级: curl -fsSL https://github.com/huanfeng/StarGate/releases/latest/download/get.sh | sudo sh
#   指定版本:  ... | sudo sh -s -- --version 0.1.0
#   全自动:    ... | sudo sh -s -- -y     (缺依赖时直接用包管理器安装,不询问)
#   卸载:      sudo stargate-uninstall [--purge]    (或 get.sh uninstall [--purge])
# 环境变量: STARGATE_MIRROR=GitHub 加速前缀(如 https://ghfast.top/),拼在每个 github.com URL 前
#           STARGATE_REPO=huanfeng/StarGate
set -eu

REPO=${STARGATE_REPO:-huanfeng/StarGate}
MIRROR=${STARGATE_MIRROR:-}
VERSION=${STARGATE_VERSION:-}
ACTION=install
case "${1:-}" in install|uninstall) ACTION=$1; shift ;; esac

while [ $# -gt 0 ]; do
  case "$1" in
    --version) VERSION=${2#v}; shift 2 ;;
    --mirror) MIRROR=$2; shift 2 ;;
    --purge) PURGE=--purge; shift ;;
    -y|--yes) YES=1; shift ;;
    *) echo "未知参数: $1" >&2; exit 2 ;;
  esac
done
PURGE=${PURGE:-}
YES=${YES:-${STARGATE_YES:-0}}

[ "$(id -u)" = 0 ] || { echo "请使用 root 运行(sudo)" >&2; exit 1; }

if [ "$ACTION" = uninstall ]; then
  [ -x /usr/local/sbin/stargate-uninstall ] || { echo "未找到 /usr/local/sbin/stargate-uninstall,可能未安装" >&2; exit 1; }
  [ "$YES" = 1 ] && PURGE="$PURGE -y"
  exec /usr/local/sbin/stargate-uninstall $PURGE
fi

command -v curl >/dev/null 2>&1 || { echo "缺少 curl" >&2; exit 1; }
command -v tar >/dev/null 2>&1 || { echo "缺少 tar" >&2; exit 1; }
command -v sha256sum >/dev/null 2>&1 || { echo "缺少 sha256sum" >&2; exit 1; }

case "$(uname -m)" in
  x86_64|amd64) ARCH=amd64 ;;
  aarch64|arm64) ARCH=arm64 ;;
  *) echo "不支持的架构: $(uname -m)" >&2; exit 1 ;;
esac

BASE="${MIRROR}https://github.com/$REPO/releases"
if [ -z "$VERSION" ]; then
  # /releases/latest 重定向到 /releases/tag/v<版本>
  url=$(curl -fsSL -o /dev/null -w '%{url_effective}' "$BASE/latest") || { echo "无法查询最新版本" >&2; exit 1; }
  VERSION=${url##*/v}
fi
case "$VERSION" in
  [0-9]*.[0-9]*.[0-9]*) ;;
  *) echo "无法识别版本号: $VERSION" >&2; exit 1 ;;
esac

NAME="stargate-$VERSION-linux-$ARCH"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
echo "==> 下载 StarGate $VERSION ($ARCH)"
curl -fsSL -o "$tmp/$NAME.tar.gz" "$BASE/download/v$VERSION/$NAME.tar.gz"
curl -fsSL -o "$tmp/SHA256SUMS" "$BASE/download/v$VERSION/SHA256SUMS"
want=$(grep " $NAME.tar.gz\$" "$tmp/SHA256SUMS" | cut -d' ' -f1)
got=$(sha256sum "$tmp/$NAME.tar.gz" | cut -d' ' -f1)
[ -n "$want" ] && [ "$want" = "$got" ] || { echo "校验失败 (期望 $want, 实际 $got)" >&2; exit 1; }
echo "    sha256 校验通过"

tar -C "$tmp" -xzf "$tmp/$NAME.tar.gz"
# Xray/geodata 也走 GitHub,镜像前缀一并生效
: "${STARGATE_XRAY_BASE:=${MIRROR}https://github.com/XTLS/Xray-core/releases/latest/download}"
: "${STARGATE_GEO_BASE:=${MIRROR}https://github.com/Loyalsoldier/v2ray-rules-dat/releases/latest/download}"
export STARGATE_XRAY_BASE STARGATE_GEO_BASE
if [ "$YES" = 1 ]; then set -- -y; else set --; fi
sh "$tmp/$NAME/scripts/install.sh" "$@"
