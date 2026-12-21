#!/bin/sh
# 卸载 StarGate。默认保留数据(/var/lib/stargate);--purge 同时删除数据与 Xray。
set -eu
[ "$(id -u)" = 0 ] || { echo "请使用 root 运行" >&2; exit 1; }
PURGE=0
[ "${1:-}" = "--purge" ] && PURGE=1

echo "提示: 若仍有客户端把默认网关指向本机,卸载后它们会断网。请先把 DHCP/网关改回主路由。"
if [ -t 0 ]; then printf "继续? [y/N] "; read -r a; [ "$a" = y ] || [ "$a" = Y ] || exit 1; fi

systemctl disable --now stargate.service 2>/dev/null || true
# 兜底: 只清除 StarGate 自己的 nft 表/策略路由
[ -x /usr/local/bin/stargate ] && STARGATE_DATA=/var/lib/stargate/state.json /usr/local/bin/stargate rules clear || true
rm -f /etc/systemd/system/stargate.service /usr/local/bin/stargate /etc/modules-load.d/stargate.conf
systemctl daemon-reload
if [ "$PURGE" = 1 ]; then
  rm -rf /var/lib/stargate /etc/stargate /opt/stargate
  echo "已清除全部数据"
else
  echo "已保留 /var/lib/stargate、/etc/stargate、/opt/stargate (使用 --purge 删除)"
fi
rm -f /usr/local/sbin/stargate-uninstall
echo "卸载完成"
