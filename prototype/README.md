# M0 原型 / 冒烟验证

## 网络命名空间冒烟(无需真机,不改动宿主网络)

    make build
    unshare -rn sh prototype/netns-smoke.sh

验证 `rules apply` 能在隔离的 netns 中加载 nft 表、ip rule、路由表 100,
`rules clear` 能完整清除。预期输出 `SMOKE_OK`。

## 真机(Debian VM)手工验证清单

1. 安装 xray 到 `/opt/stargate/xray/current/xray`,geoip.dat/geosite.dat 放同目录(推荐 Loyalsoldier/v2ray-rules-dat)。
2. `stargate sub add main <订阅URL>`;`stargate sub update`;`stargate node list`;`stargate node use <ID前缀>`。
3. `stargate set dns <SmartDNS或主路由IP>`;`stargate config check`。
4. `sudo stargate run`(前台)。另一台客户端把网关改为 VM,验证:国内直连、国外走代理、UDP。
5. 待验证项(M0):同 LAN 单网卡回程是否需要 SNAT;QUIC 行为;`tproxy` 在目标内核上的 UDP 表现。
6. Ctrl+C 退出后 `stargate status` 应显示规则已卸载;异常时 `stargate rules clear`。
