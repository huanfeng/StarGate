# 在隔离 netns 中用真实 Xray 跑完整的 run 流程: 启动 → 就绪 → 加载规则 → SIGTERM → 清理
# 需要: STARGATE_DATA 指向已配置好 xray_bin/asset_dir/节点 的状态文件
set -e
ip link set lo up
P=./bin/stargate
$P run &
PID=$!
for i in $(seq 1 30); do $P status 2>/dev/null | grep -q "nft 规则已加载: true" && break; sleep 0.5; done
$P status
nft list table inet stargate >/dev/null && echo RULES_LOADED
kill -TERM $PID
wait $PID || true
if nft list table inet stargate >/dev/null 2>&1; then echo "LEFTOVER RULES"; exit 1; fi
if ip rule show | grep -q fwmark; then echo "LEFTOVER IP RULE"; exit 1; fi
echo RUN_OK
