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

GH="https://github.com/$REPO/releases"
fetch() { curl -fsSL --connect-timeout 10 --speed-limit 1024 --speed-time 20 -o "$1" "$2"; }
api() { curl -fsSL --connect-timeout 10 --max-time 30 "https://api.github.com/repos/$REPO/releases/$1" 2>/dev/null; }

if [ -z "$VERSION" ]; then
  VERSION=$(api latest | sed -n 's/.*"tag_name": *"v\([0-9.]*\)".*/\1/p' | head -1) || VERSION=""
fi
if [ -z "$VERSION" ]; then
  # /releases/latest 重定向到 /releases/tag/v<版本>
  url=$(curl -fsSL --connect-timeout 10 -o /dev/null -w '%{url_effective}' "${MIRROR}$GH/latest") || { echo "无法查询最新版本,请用 --version 指定" >&2; exit 1; }
  VERSION=${url##*/v}
fi
case "$VERSION" in
  [0-9]*.[0-9]*.[0-9]*) ;;
  *) echo "无法识别版本号: $VERSION (请用 --version 指定)" >&2; exit 1 ;;
esac

NAME="stargate-$VERSION-linux-$ARCH"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

# 校验值只从 GitHub 取(直接下载或 API);只有你自己指定了 --mirror 时才信任镜像给的值
want=""
if fetch "$tmp/SHA256SUMS" "$GH/download/v$VERSION/SHA256SUMS"; then
  want=$(grep " $NAME.tar.gz\$" "$tmp/SHA256SUMS" | cut -d' ' -f1)
fi
if [ -z "$want" ]; then
  want=$(api "tags/v$VERSION" | awk -v n="\"$NAME.tar.gz\"" '
    /"name":/ { hit = index($0, n) > 0 }
    hit && /"digest":/ { sub(/.*sha256:/, ""); sub(/".*/, ""); print; exit }')
fi
if [ -z "$want" ] && [ -n "$MIRROR" ] && fetch "$tmp/SHA256SUMS" "${MIRROR}$GH/download/v$VERSION/SHA256SUMS"; then
  want=$(grep " $NAME.tar.gz\$" "$tmp/SHA256SUMS" | cut -d' ' -f1)
  echo "    注意: 无法访问 GitHub,校验值来自你指定的镜像 $MIRROR" >&2
fi
[ -n "$want" ] || { echo "无法从 GitHub 获取校验值。如信任某个镜像,请用 --mirror <前缀> 指定" >&2; exit 1; }

echo "==> 下载 StarGate $VERSION ($ARCH)"
ok=0
for prefix in "$MIRROR" "" https://gh-proxy.com/ https://ghproxy.net/; do
  fetch "$tmp/$NAME.tar.gz" "${prefix}$GH/download/v$VERSION/$NAME.tar.gz" || continue
  [ "$(sha256sum "$tmp/$NAME.tar.gz" | cut -d' ' -f1)" = "$want" ] && { ok=1; break; }
  echo "    校验不符,换下一个源" >&2
done
[ "$ok" = 1 ] || { echo "下载失败" >&2; exit 1; }
echo "    sha256 校验通过"

tar -C "$tmp" -xzf "$tmp/$NAME.tar.gz"
# 指定了镜像时让 Xray/geodata 优先走它;否则由 install.sh 按默认顺序尝试
if [ -n "$MIRROR" ]; then
  : "${STARGATE_XRAY_BASE:=${MIRROR}https://github.com/XTLS/Xray-core/releases/latest/download}"
  : "${STARGATE_GEO_BASE:=${MIRROR}https://github.com/Loyalsoldier/v2ray-rules-dat/releases/latest/download}"
  export STARGATE_XRAY_BASE STARGATE_GEO_BASE
fi
if [ "$YES" = 1 ]; then set -- -y; else set --; fi
sh "$tmp/$NAME/scripts/install.sh" "$@"
