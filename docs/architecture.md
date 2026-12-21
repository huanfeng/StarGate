# StarGate — 基于 Xray 的轻量 Linux 透明代理网关

> **架构设计 V2.0 草案**（取代 V1.0 `STARGATE_Mihomo_Gateway_Architecture.md`）
> 项目代号：**StarGate（Proxy Gateway Manager）**，暂定名。
> 文档状态：设计基线，接口与字段为草案，需在 M0 原型中验证后定稿。

## 0. 相对 V1.0 的变更摘要

| # | 变更 | 影响 |
| --- | --- | --- |
| 1 | **GUI 复用 StarBox 的 UI**：React 19 + Tailwind 4 + Radix + TanStack Query，沿用其设计令牌、组件与交互约定；适当时机提取为共享库 | 前端栈由 Vue/shadcn-vue 改为 React，见 §8 |
| 2 | **代理核心由 Mihomo 改为 Xray-core** | Xray 没有订阅 / Provider / 策略组 / 连接列表 API，这些能力由 StarGate 自己实现，见 §4、§5 |
| 3 | **功能对标 OpenWrt PassWall**：订阅、多节点、分流规则、按设备访问控制、多个 Socks/HTTP 本地入站 | 见 §5–§7 |
| 4 | **V1 不做故障降级 / 目标保护** | 删除 Guardian 状态机、租约门控、受保护规则集、严格阻断；进程模型大幅简化，见 §3 |
| 5 | 同步精简 | 去掉独立 Updater 进程与签名更新体系；去掉 Server/Guardian 权限拆分（保留代码边界，便于以后拆）；去掉“实时连接”页 |

保持不变：Go 后端 + 单二进制；nftables + TPROXY + policy routing 作为数据面；StarGate 不依赖主路由 API；SmartDNS 外部独立运行；Debian VM 首选部署；StarGate 只改自己拥有的 nft 表/路由规则。

---

## 1. 项目概述与范围

StarGate 是不依赖特定主路由的 Linux 透明代理网关（旁路由）。客户端把默认网关指向 StarGate 后，StarGate 通过 nftables TPROXY 把流量交给 **Xray**，由 Xray 按分流规则选择直连 / 代理 / 屏蔽，并提供 Web UI 管理订阅、节点、规则、设备。

典型环境：PVE 上的 Debian VM，LAN 单网卡 `192.168.1.2`，主路由 `192.168.1.1`（DHCP/NAT/WAN），SmartDNS 继续负责家庭 DNS。

### 1.1 V1 目标

1. 订阅管理：多订阅、定时更新、过滤、节点去重、更新后保持已选节点。
2. 多节点：手动添加 / 分享链接导入 / 订阅导入；延迟测试；一键设为主节点。
3. 透明代理：TCP + UDP，分流规则（国内直连、广告屏蔽、自定义域名/IP 规则指定节点）。
4. 设备访问控制：按设备 IP/MAC 选择“跟随全局 / 直连 / 指定节点”。
5. 多个本地 Socks / HTTP 入站：各自监听地址与端口，各自绑定节点（或跟随全局分流）。
6. Web UI（StarBox 风格）+ 基础 CLI。
7. 安装 / 卸载干净，不污染系统。

### 1.2 V1 非目标

- **不做**故障降级、故障直连/阻断、目标保护、健康检查驱动的自动切换、负载均衡 / 自动测速选优（PassWall 的“故障转移/负载均衡节点”留到 V1.x）。
- 不做 IPv6 接管（文档建议在 LAN 关闭 IPv6 RA/下发，否则 IPv6 流量不经过 StarGate）。
- 不做 DNS 服务器替换；不做 FakeDNS（V1.x 评估）。
- 不做 DHCP、不改 iKuai / SmartDNS、不依赖其 API。
- 不做实时连接列表（Xray 无该 API，见 §4.3）。
- 不做签名验证的自更新体系（V1 手动替换 StarGate 二进制；Xray 与 geodata 可在线更新，见 §10）。
- 不做 Mihomo / sing-box 多核心切换（保留 `Engine` 接口边界即可）。

### 1.3 已知限制（V1 刻意接受）

- Xray 崩溃时：nft 规则保留、由守护逻辑自动重启 Xray（与 PassWall 一致）；重启期间 TPROXY 流量会被丢弃/重置。**不做**降级直连，也不保证不泄漏。
- 网关整机故障时客户端不会自动切回主路由（需外部 VRRP/备用网关，超出范围）。
- 更新订阅、应用配置需要重启 Xray（Xray 无完整热重载），已有连接会断开。

---

## 2. 技术选型

| 领域 | 选型 | 理由 |
| --- | --- | --- |
| 后端 / CLI | **Go**（`net/http` + `chi`，Cobra） | 与 StarBox 同栈，单二进制部署 |
| 代理核心 | **Xray-core（外部独立进程）** | 协议覆盖广（VLESS/Reality、VMess、Trojan、SS、XHTTP、gRPC、WS 等）、dokodemo-door TPROXY、成熟的路由与 geodata |
| 数据面 | **Linux 转发 + nftables + TPROXY + policy routing** | 通过 `nft -f` 原子加载，只操作 `table inet stargate` |
| 存储 | **SQLite**（订阅、节点、规则、设备、设置） + `/etc/stargate/stargate.yaml`（监听/网络等启动配置） | 沿用 V1 的“结构化数据 vs 可审查系统配置”边界 |
| 前端 | **React 19 + TypeScript + Vite + Tailwind 4 + Radix + TanStack Query + react-router** | 与 StarBox `web-next` 完全同栈，才能共享 UI，见 §8 |
| 前端发布 | `go:embed` 嵌入 SPA | 与 StarBox 相同；生产无需 Node/Nginx |
| 进程管理 | systemd 单服务 | 见 §3 |

> 说明：V1.0 文档写的是 Vue 3 + shadcn-vue。StarBox 实际使用 React（旧 Vue 版已被取代），故按“同样 UI”要求改为 React。

---

## 3. 进程与权限模型（简化）

V1.0 的 Server / Guardian / Updater 三进程在“无故障降级”前提下没有必要，V1 合并：

```text
systemd: stargate.service  (User=stargate, AmbientCapabilities=CAP_NET_ADMIN CAP_NET_RAW CAP_NET_BIND_SERVICE)
   └─ stargate serve                     # 单个 Go 进程
        ├─ HTTP API + SPA (embed)
        ├─ Store (SQLite)
        ├─ Compiler: 业务配置 → xray.json + nft 脚本 + ip rule/route
        ├─ Gateway: 应用/清理 nft、ip rule、ip route、sysctl
        ├─ Supervisor: 拉起/重启 xray 子进程（指数退避），采集 stdout/access log
        ├─ Subscription 调度（定时拉取/解析）
        └─ Stats: 通过 Xray gRPC StatsService 采集流量
   └─ xray run -c /run/stargate/xray.json   # 子进程，继承所需 capability
```

- **阶段一实际实现：以 root 运行并用 systemd 能力白名单/文件系统保护收紧**（写 `/proc/sys` 与 nft/路由需要）；拆为非特权用户是后续优化。下面描述的是目标形态：
- 非 root 用户 + 环境能力即可：`nft`/`ip` 调用需要 `CAP_NET_ADMIN`，Xray TPROXY 的 `IP_TRANSPARENT` 同样需要。若目标系统上 ambient 能力不可用，安装器退化为 root 运行并在文档中提示。
- Xray gRPC API 仅监听 `127.0.0.1`，Web 不透传。
- **代码边界预留**：`gateway`（改系统网络）与 `engine`（管 Xray）分包，不互相调用；将来要拆特权 Guardian 或加故障降级时，只需把 `gateway` 挪到独立进程。
- `stargate` 同一二进制还提供 CLI：`stargate status|doctor|start|stop|restart|node|sub|reset-password|rules clear|uninstall`。CLI 通过本地 Unix Socket（`/run/stargate/stargate.sock`）调用 serve；`stargate rules clear`（兜底）直接删除 `table inet stargate` 与 ip rule/route，不依赖 serve 与 Xray。

---

## 4. Xray 集成设计

### 4.1 StarGate 自己补齐的能力

| Mihomo 原有 | Xray 现状 | StarGate 的做法 |
| --- | --- | --- |
| Proxy Provider / 订阅 | 无 | StarGate 订阅模块拉取并解析为内部 `Node` |
| 策略组 / 手动选择 | 无 | StarGate 数据库中保存“全局节点 / 规则指向节点”，编译进 outbound + routing |
| 规则 Provider | 仅 geosite/geoip.dat 与内联规则 | 规则集 = geodata 标签 + 用户自定义域名/IP 列表（可选远程 URL 列表，StarGate 下载后内联）|
| 节点测速 | `observatory` 仅服务于 balancer | StarGate 自建测速（§6.3） |
| 连接列表 | 无 | **不提供**；提供流量统计与 access log 尾部 |
| 热重载 | 仅 handler API 增删 outbound | V1 一律重启 Xray（毫秒级启动），后续可优化 |

### 4.2 Xray 配置编译结构

```text
inbounds:
  tproxy-main      dokodemo-door  0.0.0.0:12345  network=tcp,udp  followRedirect=true  sockopt.tproxy=tproxy
                   sniffing: enabled, destOverride=[http,tls,quic], routeOnly=false
  tproxy-<profile> 每个“按设备指定节点”的 profile 一个独立端口（见 §7.2）
  socks-<id>/http-<id>  用户配置的本地入站（见 §7.3）
  api              dokodemo-door 127.0.0.1:10085（StatsService）
outbounds:
  node-<id>        仅编译被引用到的节点（订阅可能数百节点，不全部写入）
  direct           freedom
  block            blackhole
routing (domainStrategy=IPIfNonMatch, 顺序即优先级):
  1. api 入站 → api
  2. 各 profile / 本地入站的 inboundTag → 其指定 outbound（若“跟随全局分流”则不加此条）
  3. 用户规则 / 预设规则（按序号）
  4. 兜底：全局默认节点（或 direct，可配）
dns: 仅用于 Xray 内部解析（IPIfNonMatch 的 geoip 判断、节点域名解析），servers = [SmartDNS/上游 IP]
stats + policy: 开启 inbound/outbound 流量统计
log: access/error 写入 /var/log/stargate/ 或 journald，按大小轮转
```

要点：

- **嗅探**：透明代理收到的是 IP 目标，嗅探 `tls/http/quic` 还原域名后才能做域名规则，并把域名交给远端解析，减轻 DNS 污染的影响。无法嗅探的流量按 IP 规则处理。
- **DNS**：V1 保持 SmartDNS 独立运行、客户端 DNS 不被接管。国内域名由 Xray `direct` 出站用系统 DNS（网关 `resolv.conf` 应指向 SmartDNS/主路由）解析；国外域名依赖嗅探后由代理端解析。可选项“DNS 劫持”（把客户端 53 端口重定向到 Xray 内置 DNS）放 V1.x。
- **出站环路**：Xray 所有 outbound（含 direct、各节点）统一设置 `sockopt.mark=255`；nft 的 `output` 链对 mark 255 直接放行，保证 Xray 自身出站不会被再次拦截。开启“代理网关本机流量”（§8.1）后此条是必需的。
- **版本探测**：安装/启动时读取 `xray version`，据此启用或禁用 XHTTP、hysteria2 等协议；`xray run -test -c` 作为配置预检。
- **geodata**：`geoip.dat` / `geosite.dat` 放 `/opt/stargate/xray/`（`XRAY_LOCATION_ASSET`），默认来源可配（推荐社区增强版 v2ray-rules-dat 以包含 `geosite:cn`、广告等分类），支持手动/定时更新。

### 4.3 能力差异的 UI 影响

- 仪表盘展示：Xray 运行状态/版本/运行时长、全局节点、上下行总流量与速率（StatsService）、按入站/出站的流量。
- 去掉“连接”页；日志页提供 Xray access/error 日志实时尾部（SSE）、过滤、下载。

---

## 5. 数据模型（SQLite）

```text
subscriptions  id, name, url, user_agent, include_regex, exclude_regex, name_prefix,
               auto_update(分钟,0=关), fetch_via('direct'|'proxy'), last_updated, last_error,
               node_count, enabled
nodes          id, source('manual'|'sub'), subscription_id, stable_key, name,
               protocol, address, port, settings(JSON: uuid/password/method/flow/…),
               transport(JSON: network/path/host/serviceName/…), security(JSON: tls|reality 参数),
               raw_uri, latency_ms, latency_at, enabled, sort
rule_sets      id, name, kind('domain'|'ip'), items(JSON: geosite:/geoip:/domain:/full:/regexp:/CIDR),
               remote_url(可选), builtin
shunt_rules    id, order, name, rule_set_ids, action('proxy'|'direct'|'block'),
               node_id(NULL=跟随全局默认节点), enabled
local_inbounds id, name, protocol('socks'|'http'), listen, port, auth_user, auth_pass,
               udp(socks), target_type('global'|'node'|'direct'), node_id, enabled
devices        id, name, ip, mac, mode('global'|'direct'|'node'), node_id, enabled
settings       key/value（全局节点 TCP/UDP、默认动作、sniffing 开关、geodata 来源、SNAT 开关等）
```

- `stable_key = hash(protocol, address, port, 身份字段(uuid/password), 传输关键参数)`。订阅更新时按 `stable_key` 对齐：已存在则更新字段并保留 `id`（因此保留“全局节点/规则指向/设备指向”），消失的节点按订阅设置“删除”或“标记失效”（默认标记失效，被引用时不删除）。
- 业务数据是唯一权威；`xray.json` 与 nft 脚本永远是**编译产物**，不手工维护。

---

## 6. 订阅与节点

### 6.1 订阅解析

| 输入格式 | V1 |
| --- | --- |
| Base64 / 明文的分享链接列表（`vmess:// vless:// trojan:// ss:// hysteria2://`） | 支持 |
| SIP008 JSON（Shadowsocks） | 支持 |
| Clash/Mihomo YAML `proxies` | V1.x（按协议能力逐步映射） |
| Xray 完整 JSON 配置片段 | V1.x |

- 分享链接解析覆盖：VLESS（`encryption/flow/type/security/sni/fp/alpn/pbk/sid/spx/path/host/serviceName/mode`）、VMess（base64 JSON）、Trojan、SS（SIP002）、Hysteria2（取决于所装 Xray 版本）。
- Xray 不支持的协议/插件（如 TUIC、SS 的 simple-obfs 插件）：导入为“不支持”状态，不可选用，在 UI 提示原因。
- 订阅拉取：自定义 UA、超时、`fetch_via` 可选直连或经本机代理；失败保留旧节点并记录错误；订阅地址视为敏感数据，不写入日志，UI 默认遮罩。
- 过滤：包含/排除正则、名称前缀、剔除“剩余流量/到期时间”类信息节点（可配）。
- 定时更新：每个订阅独立间隔；更新结果以事务写入，变更后若被引用节点的参数变了，自动触发一次配置应用。

### 6.2 节点管理

- 手动添加（表单：协议 / 地址 / 端口 / 凭据 / 传输 / TLS·Reality）、粘贴分享链接批量导入、导出分享链接/二维码。
- 列表：搜索、按订阅/协议筛选、排序（延迟、名称）、批量启用/删除、设为“全局节点”。

### 6.3 节点测速

- **TCP 连通延迟**（到服务器地址端口的握手时间）：快，无需 Xray。
- **真实延迟（URL test）**：StarGate 启动临时 Xray 实例，一次性为一批节点各生成 `socks inbound(随机本地端口) → outbound(node)`，并发通过各端口请求 `generate_204`，取耗时；完成后销毁。避免打扰运行中的主实例，也无需写入主配置。
- 并发上限与超时可配；结果写入 `latency_ms/latency_at`，仅作展示与手动选择参考（**V1 不据此自动切换**）。

---

## 7. 分流、设备、本地入站

### 7.1 全局分流

PassWall“分流”模式的精简版：

- **全局节点**：TCP 节点与 UDP 节点（默认“同 TCP”）。
- **默认动作**（规则都不匹配时）：代理（经全局节点）/ 直连。
- **预设规则（可开关/调序）**：局域网与保留地址直连（内置，始终最前）、国内域名/IP 直连（`geosite:cn` `geoip:cn`）、广告屏蔽（`geosite:category-ads-all`）、`geosite:geolocation-!cn` 走代理。
- **自定义规则**：规则集（域名/IP 列表，支持 `domain: full: regexp: geosite: geoip:` 与 CIDR）+ 动作（代理 / 直连 / 屏蔽）+ 可指定节点（例如 “Netflix 走香港节点”）。拖拽排序，序号即 Xray 路由优先级。
- 规则集支持从远程 URL 拉取（StarGate 下载后内联，避免依赖 Xray 联网）。

### 7.2 设备访问控制（对标 PassWall“访问控制”）

| 模式 | 实现 |
| --- | --- |
| 跟随全局（默认） | 进入 `tproxy-main` |
| 直连 | nft 对该设备 `return`，不进入 TPROXY |
| 指定节点 | 该设备流量 TPROXY 到该节点对应的 `tproxy-<profile>` 端口，路由规则 `inboundTag=profile → node-X`（该 profile 内仍可套用全局分流或固定全部走该节点，二选一，V1 默认“全部走该节点”）|

- 设备标识：IP（CIDR 亦可）与 MAC；MAC 通过 nft `ether saddr`（仅同二层可用，本场景成立）。设备列表可由 ARP/邻居表发现后一键加入，名称可编辑。
- nft 使用 map 把源地址集合映射到 tproxy 端口，设备数量增加不线性拖慢规则。
- 全局另提供“默认策略”：未登记设备**代理 / 直连**（局部接管时通常选“仅登记设备走代理”）。
- 注意：UI 展示“期望策略”，实际是否经过 StarGate 取决于客户端网关是否指向 StarGate（V1.0 已有的原则保留）；仪表盘可显示近期在 StarGate 上看到流量的设备作为证据。

### 7.3 多个 Socks / HTTP 本地入站（对标 PassWall“Socks 配置”）

- 任意数量的入站，每项：名称、协议（Socks 或 HTTP；Xray 无 mixed 端口）、监听地址（`127.0.0.1` / LAN IP / `0.0.0.0`）、端口、可选认证、Socks 是否开 UDP、**目标**：
  - 全局分流（套用 §7.1 规则）
  - 指定节点（所有流量走该节点）
  - 直连
- 同一进程内编译为多个 inbound + 按 `inboundTag` 的路由规则，**V1 不为每个入站起独立 Xray 进程**（节省内存；代价是改任何一个入站都要重启整个 Xray）。如需隔离，V1.x 再引入“独立实例”选项。
- 监听 `0.0.0.0` 且无认证时 UI 给出风险提示；端口冲突（含 Web、tproxy 端口、系统已用端口）在保存时校验。
- 这些入站需在 nft `input` 中对 LAN 放行（仅在监听非 loopback 时由 StarGate 在自有表内添加）。

---

## 8. 网络数据面（nftables / TPROXY）

沿用 V1.0 的原则：只管理 `table inet stargate`、专用 fwmark 与路由表，**绝不** `flush ruleset`。

```text
table inet stargate {
  set bypass_v4   { type ipv4_addr; flags interval; elements = { 0.0.0.0/8, 10.0.0.0/8, 100.64.0.0/10,
                    127.0.0.0/8, 169.254.0.0/16, 172.16.0.0/12, 192.168.0.0/16, 224.0.0.0/3 } }
  set direct_dev  { type ipv4_addr; flags interval }          # 设备访问控制：直连设备
  map dev_profile { type ipv4_addr : inet_service; flags interval }  # 设备 → 指定节点 tproxy 端口

  chain prerouting {
    type filter hook prerouting priority mangle; policy accept;
    fib daddr type local return                              # 去往网关自身（Web、DNS、本地入站）不拦截（须在 iif lo 的本机回注规则之前）
    ip daddr @bypass_v4 return
    ip saddr @direct_dev return
    meta l4proto { tcp, udp } socket transparent 1 meta mark set 1 accept   # 已建立的透明连接
    meta l4proto { tcp, udp } ip saddr map @dev_profile tproxy ip to :0 meta mark set 1 accept   # 指定节点设备
    meta l4proto { tcp, udp } tproxy ip to :12345 meta mark set 1 accept     # 全局
  }
}
# ip rule add fwmark 1 lookup 100 ;  ip route add local 0.0.0.0/0 dev lo table 100
```

（上面仅示意结构；具体表达式（尤其 map + tproxy 端口的写法）在 M0 原型中对目标内核验证后定稿。）

- **“默认策略=仅登记设备走代理”**：prerouting 链开头改为“源地址不在 `proxy_dev` 集合则 return”。
- **应用方式**：生成完整 nft 脚本，`nft -c -f` 校验后 `nft -f` 原子替换（先 `delete table inet stargate` 再 `add`，同一事务）；ip rule/route 幂等维护。
- **同 LAN 单网卡**（沿用 V1.0 §3.2 结论）：开启 `net.ipv4.ip_forward=1`；对 `send_redirects`、`rp_filter` 仅做必要且可回滚的调整，记录旧值于 `install-manifest.json`。直连转发的回程不对称问题提供“对非代理转发流量做 SNAT（masquerade）”开关，默认关闭，`stargate doctor` 给出是否建议开启。
- **代理网关本机流量（V1 包含，设置项，默认关）**：
  - 目的：网关自身的 `curl`、系统更新、订阅拉取（`fetch_via=proxy`）等走代理。
  - 实现：增加 `chain output { type route hook output priority mangle; }`：`meta mark 255 return`（Xray 自己的出站）→ `oif lo return` → `ip daddr @bypass_v4 return` → 排除所有节点服务器 IP（StarGate 把已启用节点的解析 IP 写入 `@node_servers` 集合并随订阅/DNS 变化刷新）→ `meta l4proto {tcp,udp} meta mark set 1`。打上 mark 1 的本机包经 `ip rule fwmark 1 → table 100（local default dev lo）` 回注到 lo，再被 `prerouting` 中针对 `iif lo` 且 `mark 1` 的规则 TPROXY 到 Xray（该规则放在 `fib daddr type local return` 之前，或对 lo 来源单独处理，M0 验证）。
  - 约束：Xray 的出站必须带 mark 255；StarGate 自身直连的流量（面板监听、Unix Socket）属本机回环，不受影响；Xray 节点域名解析使用本机 DNS（SmartDNS，私网地址已被 bypass）。
  - 风险：配置错误会造成本机环路或把 SSH 管理会话（目的 LAN 地址已 bypass，通常安全）卷入，故 `stargate doctor` 增加环路自检，启用该开关须先通过自检。
- **UDP/QUIC**：UDP 同样 TPROXY 到 Xray；若节点不支持 UDP，则 UI 提示“UDP 节点”需另选，或开启“屏蔽 QUIC(UDP 443)使浏览器回落 TCP”开关（常见做法，默认关）。
- **开关语义**：
  - 启用透明代理：先确认 Xray 已运行并通过自检（本机 socks 探测），再加载 nft 与路由规则。
  - 停用/停止服务/卸载：先移除 nft 与路由规则，再停 Xray。
  - 系统重启：`stargate.service` 启动 → 拉起 Xray → 通过自检后加载规则（默认开机即不拦截，直到 Xray 就绪）。

**规则模式的兜底规则与国内 DNS 优先（实测结论）**：规则模式最后一条必须是 IP 规则（`0.0.0.0/0, ::/0` → 代理），不能用 `network: tcp,udp`——后者在 Xray 路由第一轮就会命中，导致 `IPIfNonMatch` 永远不会解析域名，所有不在 `geosite:cn` 里的域名（例如 CDN 托管的国内站点 cdn.example.cn）都被送去代理。同时 DNS 里在 `geosite:cn` 之后加一条「国内 DNS + `expectedIPs: geoip:cn`」，未知域名先问国内 DNS，结果是大陆 IP 就直连，否则落到远程 DNS。网关模式开启嗅探后目标会变成域名，同样受益。解析失败的域名落到默认出站（第一个出站，即代理）。

### 8.1 IPv6（三种模式，设置项 `ipv6_mode`）

- **ipv4（默认）**：不拦截 IPv6。Xray DNS 全局 `queryStrategy: UseIP`，远程（被代理域名）DNS 服务器单独 `UseIPv4`，被代理的域名不返回 AAAA，客户端只能经 IPv4（即经本机）访问；国内域名仍返回 AAAA，可走 IPv6 直连。前提：客户端 DNS 指向本机（DNS 劫持）或经本机。
- **tproxy**：nft 增加 `bypass_v6 / direct_src6 / proxy_src6` 集合与按协议族的 `tproxy ip6 to :port` 规则，`ip -6 rule fwmark` + `local ::/0 dev lo`；inbound 监听 `::`，直连出站 `UseIPv4v6`。本地 IPv6 前缀（随运营商下发变化）自动加入 bypass，`Maintain` 每 2 分钟检测变化并重载 nft（不重启 Xray）。sysctl 顺序：先对 LAN 网卡 `accept_ra=2`，再开 `net.ipv6.conf.all.forwarding=1`，停止时逆序恢复。
- **可选 RA 宣告（`ipv6_ra`）**：旁路网关的客户端 IPv6 默认路由一般指向主路由。开启后 StarGate 通过 raw ICMPv6 发送 RFC 4191 高优先级路由通告（不含前缀信息，地址仍由主路由分配；DNS 劫持开启时附带 RDNSS），客户端 IPv6 默认路由改为本机；停止代理时发送 lifetime=0 撤回。
- **off**：不过滤 AAAA，不拦截 IPv6（客户端可能经 IPv6 绕过代理）。

### 8.2 客户端模式（`run_mode: client`，Windows 唯一模式）

对标 v2rayN：不使用 TPROXY/nft/路由，只为本机提供 SOCKS/HTTP（mixed）入站，并可自动设置系统代理。

- **配置生成**：省略 `tproxy-in` 与 `dns-in`（DNS 劫持强制关闭），直连出站不设 domainStrategy（用系统解析器）；其余分流、节点组、代理入站与网关模式相同。
- **服务**：启动时等待内部 SOCKS（helper）端口可连接后视为就绪（Windows 上不能用“绑定通配地址探测”）；不调用任何 gateway 操作；在网关⇄客户端之间切换时整体 stop/start。
- **系统代理（`system_proxy`）**：`set` 运行时把 HKCU Internet Settings 指向 `sys_proxy_inbound` 所选入站（必须是启用的 mixed/HTTP；默认「本机代理」`127.0.0.1:10809`；被选中的入站不可删除/停用/改成 SOCKS，API 与界面都会拒绝）。例外列表分组：内置「本机」(`localhost;127.*;[::1];<local>`) 与「局域网」(私网段) 两组可分别关闭，自定义项只做追加，不会覆盖内置组；停止/退出时只撤销自己设置的值；`clear` 关闭系统代理；`keep` 不改。启动时若检测到上次崩溃遗留、指向本机端口的系统代理会自动清除。
- **托盘（`stargate client`）**：状态行、启动/停止、系统代理、代理模式、出口节点（节点组 + 前 40 个节点）、打开管理界面（一次性令牌免密登录，仅限回环地址、60 秒、单次）、开机自启（HKCU Run）、退出。图标按接入方式配色：停止（灰）/ 系统代理（蓝）/ 仅本机端口（绿）/ TUN（紫）/ 错误（红橙），由 `scripts/genicons` 生成。单击无动作，双击打开管理界面（2 秒防重复，用 `rundll32` 打开：`explorer.exe` 对带查询串的 URL 会打开文件夹）；TUN 项在非管理员时禁用。`always_admin`：启动时自动提权，开机自启改为最高权限登录计划任务（免 UAC）。
- **Windows 布局**：数据 `%APPDATA%\StarGate\state.json`、日志 `stargate.log`；Xray 与 geodata `%LOCALAPPDATA%\StarGate\xray\`（目录含 `.stargate-managed` 标记即由 StarGate 更新；运行中的 xray.exe 先改名 `.old` 再替换）；Web 仅监听 `127.0.0.1:18080`。子进程隐藏窗口并加入 Job Object（StarGate 退出时 Xray 一并结束）。
- **构建**：依赖已 vendor，`make windows` 离线交叉编译（`-H=windowsgui`），产物 `dist/stargate-<版本>-windows-amd64.zip`。

### 8.3 TUN 模式（仅客户端模式）

- **实现**：使用 Xray 自带的 `tun` 入站（Xray ≥ 26，已用 26.11.9 在 Linux 与 Windows 实测），不依赖 sing-box（v2rayN 的 TUN 需要 sing-box，StarGate 不需要）。设置项 `tun`、`tun_ipv6`、`tun_strict`。
- **配置**：网卡 `stargate-tun`，网关 `198.18.0.1/30`（IPv6 可选 `fdfe:dcba:9876::1/126`），`autoSystemRoutingTable` 加入 `0.0.0.0/0`（可选 `::/0`）；`autoOutboundsInterface: auto` 把所有出站绑定到物理网卡以避免回环；Windows 默认再加 `autoSystemWfpBlockLeak: [dns, misconfigtun]`（严格防泄漏，可关闭）。
- **DNS**：网卡 DNS 指向 `198.18.0.2`（Windows），`tun-in` 上目的端口 53 的流量路由到 `dns-out`，由 Xray 的国内/远程分流 DNS 应答；被代理域名不返回 AAAA（与 §8.1 的 ipv4 模式一致）。
- **权限**：需要管理员（Linux 需 root/CAP_NET_ADMIN）。启动前检查：未提权则提示，Windows 还检查 `wintun.dll`（随 Xray 官方包一起安装到 xray.exe 同目录）。界面与托盘提供“以管理员身份重新启动”：以 `runas` 启动新实例 `client --after <旧PID>`，新实例等待旧进程退出后再监听端口、读取状态文件。已知限制：开机自启不会自动提权。
- **验证**：Linux（独立 netns + veth，StarGate 本体启动）与 Windows 真机各跑通一次：路由接管、DNS、连接记录、停止后网卡与路由恢复。

**严格防泄漏与 DNS（实测结论）**：WFP `dns` 防泄漏会拦截一切绕过 TUN 的 53 端口流量，包括 Xray 自身对国内 DNS 的明文查询，以及直连/节点出站使用系统解析器解析域名。因此严格模式下：国内 DNS 为 223.5.5.5 / 119.29.29.29 等已知 IP 时自动升级为 DoH（443）；非 DoH 的自定义明文 DNS 则只启用 `misconfigtun`，不启用 `dns` 守卫；启用守卫时所有出站的 `sockopt.domainStrategy` 设为 `UseIPv4`（开启 TUN IPv6 时为 `UseIP`），改由 Xray 内置 DNS 解析，避免 AAAA 结果在无 IPv6 路由时挂起。

### 8.4 日志与连接记录

- **日志**：`LogBuf`（2000 行环形缓冲，SSE 实时推送）合并 StarGate 事件与 Xray 输出。页面按来源/级别过滤、搜索、暂停（缓冲不丢）、换行、导出、清空。
- **连接记录**：Xray 访问日志在任何 loglevel 下都输出到 stdout，格式 `时间 from [tcp:]来源 accepted [tcp:|udp:]目标 [入站 >> 出站]`（`>>` 默认路由，`->` 命中规则）。`LogBuf` 的 sink 把这类行交给 `ConnLog`（3000 条环形、仅内存）解析，不再进入文本日志；`/api/connections?since=` 增量拉取。入站/出站标签在 API 层映射成入站名称/节点名称。StarGate 自己的 helper/api 入站标记为内部，界面默认隐藏。`no_access_log` 可关闭（`log.access: none`）。
- **能力边界**：Xray 没有“活动连接/连接时长/每连接流量”接口，因此只提供“最近接受的连接”历史；每入站/出站的流量统计仍来自 StatsService（仪表盘）。

---

### 8.5 流量统计、实时速度与按应用分流

- **流量统计**：`Service.sampleLoop` 每 5 秒读取 Xray 统计（`xray api statsquery`），把 `outbound>>>node-*` 与 `direct` 的增量按天累计到 `traffic.json`（与 `state.json` 同目录，保留 400 天，30 秒落盘、停止时落盘）。计数器回退视为 Xray 重启，整值计为新增。API：`GET /api/traffic?days=N`（0=全部）、`POST /api/traffic/reset {tag: node-xxx|direct|all}`（立即生效，不走「保存→应用」）。网页「流量」页按今日/7 天/30 天/全部查看，并可按节点或全部重置。
- **实时速度**：同一采样算出代理/直连的上下行速度，显示在托盘悬停提示与菜单「速度」行（`Snapshot.Speed`）。
- **按应用分流**：规则新增 `process`（进程名或路径），编译为 Xray 路由 `process` 条件；仅客户端模式可用，匹配本机发起的连接（Windows 实测经 HTTP 入站可匹配 `curl.exe`，`curl` 不带后缀也可）。
- **连接断开**：Xray 没有按连接断开的接口；要中断现有连接只能重启 Xray（仪表盘「重启」）。

### 8.6 自描述接口（给无源码环境下的运维/AI）

服务自己提供使用说明，不依赖源码：`GET /api/guide`（内嵌的 Markdown：概念、配置流程、分流模型、排障手册、已知坑、安全红线，源文件 `internal/httpapi/guide.md`，也可 `stargate guide` 打印）、`GET /api/spec`（机器可读的接口清单：方法、路径、是否需登录、用途、请求/返回、`effect` = read/staged/now/action；清单由实际注册的路由生成，`TestEveryRouteIsDocumented` 保证新增路由必须补文档）、`GET /api/diagnose`（登录后可用的脱敏诊断包：状态、设置、规则、实际运行的路由与 DNS、检查结果、最近问题日志；单元测试保证不含节点地址/密码/订阅令牌/入站密码）。前两者无需登录。后续计划：限权 Bearer 令牌、`POST /api/trace`（真实请求并返回命中出口与 DNS）、配置预览与带自动回滚的安全应用、变更日志。

## 9. Web UI（复用 StarBox）

### 9.1 与 StarBox 的一致性要求

按 StarBox `web-next` 现状复用：

- **技术栈**：React 19、TypeScript、Vite、Tailwind CSS 4（`@tailwindcss/vite`）、Radix UI 原语、`class-variance-authority` + `clsx` + `tailwind-merge`、lucide-react、`motion`、`sonner`（toast）、TanStack Query、react-router、vitest + Testing Library、pnpm、Prettier（单引号、无分号、行宽 160）。
- **设计令牌**：`styles.css` 中基于 CSS 变量的 oklch 令牌（`--bg --surface --border --text --accent …`）+ `@theme inline` 映射，亮/暗主题只切换变量层，`AccentPicker` 强调色。
- **组件**：`components/ui/*`（button、card、dialog、confirm、input、label、select、switch、popover、context-menu、tooltip、badge、skeleton）、`AppShell`（侧边栏 + 顶栏 + 移动端抽屉）、`ThemeToggle`、`AccentPicker`、`CommandPalette (Ctrl+K)`、`ErrorBoundary`、`YamlEditor`（高级页编辑 JSON/YAML 预览）、`LineChart`（流量曲线，替代 ECharts，减小体积）、`Logo`。
- **交互约定（直接沿用 StarBox AGENTS.md）**：
  - 禁用 `window.confirm/alert/prompt`，统一 `useConfirm` / `Dialog`；
  - 悬停提示统一 `Tooltip`/`Button tooltip`，不用原生 `title`；
  - 有未保存修改的对话框，点外部/Esc 不关闭，点 X/取消先确认；
  - 界面文案中文；移动宽度 360/390/430 不得整页横向溢出（沿用 `scripts/mobile-audit`）；
  - 配套的源码扫描测试（`no-native-dialogs`、`no-native-title`）一并带上。
- 构建目标同样放宽到旧浏览器（`chrome87/edge88/firefox78/safari14`，oklch 由 Lightning CSS 回退）。

### 9.2 页面规划

| 页面 | 内容 |
| --- | --- |
| **仪表盘** | 总开关（透明代理 启/停）、Xray 状态/版本、全局节点、实时上下行速率与流量曲线、近期设备、`stargate doctor` 摘要（转发、nft 规则、TPROXY 监听、Xray、DNS） |
| **节点** | Tab：节点列表（搜索/筛选/测速/设为全局节点/分享/二维码）、订阅（增删改、立即更新、过滤规则、更新结果与错误） |
| **分流规则** | 全局节点（TCP/UDP）、默认动作、预设规则开关、自定义规则列表（拖拽排序）、规则集管理、geodata 更新 |
| **设备** | 设备列表（发现/手动添加）、模式切换（跟随全局/直连/指定节点）、默认策略 |
| **本地入站** | Socks/HTTP 入站列表与编辑（监听、端口、认证、目标节点） |
| **日志与诊断** | Xray access/error 实时尾部、系统事件、诊断工具（端口占用、规则检查、节点连通性） |
| **设置** | Web 监听与账号、网络（网卡、上游网关、DNS 地址、SNAT 开关）、Xray 版本管理、备份/恢复、关于 |

高级区（折叠）：查看编译后的 `xray.json`（脱敏）、`nft list table inet stargate`、路由表。UI 对“期望状态 / 已应用状态”做区分：保存 ≠ 已生效，应用按钮给出进度与结果。

### 9.3 目录结构

```text
web/src/
├── app/            # 路由、布局、providers
├── pages/          # dashboard / nodes / rules / devices / inbounds / logs / settings / login
├── features/       # nodes, subscriptions, rules, devices, inbounds（各自 hooks + 组件）
├── shared/         # ← 来自共享 UI 库（见 §9.4），StarGate 内不直接修改
│   ├── ui/ shell/ lib/ styles/ test-guards/
├── api/            # client.ts + 类型（OpenAPI 生成或手写）
└── lib/            # StarGate 专有工具
```

### 9.4 共享 GUI 库：提取方案

共享库名称与位置已定：`starui` / `@star/ui`，独立目录（见文末决策）。提取分**两步**，避免过早抽象，也避免长期复制漂移：

**现状评估**：StarBox 的 `components/ui/*`、`styles.css`、`lib/cn.ts`、`ThemeToggle`、`AccentPicker`、`ErrorBoundary`、`Logo`、`CommandPalette`、`LineChart`、`YamlEditor` 基本是叶子/弱耦合，可直接提取；`AppShell` / `SidebarContent` / `TopBar` 与 StarBox 业务（`session`、`useBranding`、`audioPlayer`、`filesMemory`、`AccountDialog`）耦合，需要改成“由应用传入导航项、品牌、账户菜单、顶部插槽”的 props 化外壳。

**步骤**：

1. **阶段 A（StarGate 起步，M2 开始时）**：把叶子部分原样拷贝进 `web/src/shared/`（`ui/`、`styles.css` 令牌、`cn`、主题/强调色、对话约定测试），外壳 `AppShell` 在 StarGate 内先写一个只含侧栏+顶栏+抽屉的精简版。约定：**shared 目录只从上游同步，不在 StarGate 内改**，需要的改动先在 StarBox 做或记录到清单。
2. **阶段 B（StarGate 有 3~4 个页面稳定后，约 M3 结束）**：新建独立仓库/目录（`starui`，包名 `@star/ui`），迁入：令牌样式、`ui/*`、props 化的 `AppShell`、`ThemeToggle`、`AccentPicker`、`CommandPalette`、`LineChart`、`YamlEditor`、`ErrorBoundary`、`cn`/`format`/`clipboard` 等通用 lib 与测试守卫；StarBox 与 StarGate 同时改为依赖它。
3. **发布方式**：本地私有 pnpm workspace / git 依赖即可，暂不上公共 npm。样式通过导出一个 `tokens.css` + Tailwind `@source` 指向包源码；组件保持源码形态（类似 shadcn 分发）或打成 ESM，二选一，阶段 B 开始前定。
4. **理由**：此时已有两个真实消费者，抽象边界来自真实差异（例如 AppShell 的插槽）而非猜测；StarBox 已有较完整的测试，迁移回归成本可控。
5. **待回传上游的 shared 改动清单**：
   - `shared/lib/favicon.ts`：新增 `setFaviconGlyph({ d, stroke })`，应用可替换默认五角星（StarGate 用分流图形，在 `main.tsx` 中于 `initTheme` 前调用）；未调用时行为与原来一致。
6. **注意**：StarBox 计划开源，其 `AGENTS.md` 对个人信息有严格约束，共享库与 StarGate 示例/文档同样遵循（用 `example.com`、`192.168.1.x`）。

### 9.5 API（草案）

| 方法 | 路径 | 含义 |
| --- | --- | --- |
| POST | `/api/auth/login`、`/api/auth/logout` | 登录（单管理员；沿用 StarBox 的登录与会话风格，首次启动随机密码打印日志，`stargate reset-password`） |
| GET | `/api/status` | 总状态：服务、Xray、规则是否已加载、流量速率 |
| POST | `/api/proxy/enable`、`/api/proxy/disable` | 启停透明代理 |
| GET/POST/PUT/DELETE | `/api/subscriptions[/{id}]`；POST `/api/subscriptions/{id}/refresh` | 订阅管理与更新 |
| GET/POST/PUT/DELETE | `/api/nodes[/{id}]`；POST `/api/nodes/import`、`/api/nodes/test` | 节点 CRUD、导入、测速 |
| GET/PUT | `/api/rules`、`/api/rule-sets` | 分流规则与规则集 |
| GET/PUT | `/api/devices[/{id}]`；GET `/api/devices/discovered` | 设备策略与发现 |
| GET/POST/PUT/DELETE | `/api/inbounds[/{id}]` | 本地 Socks/HTTP 入站 |
| GET/PUT | `/api/settings` | 全局设置 |
| POST | `/api/config/preview`、`/api/config/apply` | 预览编译结果 / 应用（返回操作 ID） |
| GET | `/api/logs/stream`（SSE） | Xray 日志与系统事件 |
| POST | `/api/system/doctor` | 诊断 |
| POST | `/api/xray/update`、`/api/geodata/update` | 核心与 geodata 更新 |

实时数据（流量、日志）用 SSE。认证、CSRF、登录限速沿用 StarBox 做法。

---

## 10. 配置应用、安装、更新、卸载（V1 简化版）

### 10.1 配置应用流程

```text
保存业务配置(SQLite) → 编译候选 xray.json + nft 脚本
  → 校验: xray run -test、nft -c、端口冲突、节点引用完整性
  → 备份上一次成功配置(last-good)
  → 重启 Xray → 自检(经临时/本机 socks 探测)
  → 加载/更新 nft 与路由
  → 失败：自动恢复 last-good 并报告原因
```

这里的回滚只是“应用失败时恢复上一份配置”，用于防止用户把 Web/网关配坏，不属于运行期故障降级。**决定：V1 保留。**

### 10.2 安装

- `install.sh`（最小引导：识别架构，下载 StarGate 发布包，校验 sha256，调用 `stargate install`）+ 离线包安装。V1 不做签名体系（V1.x 补上）。
- `stargate install --check` 只读环境检查：Debian/Ubuntu、systemd、nftables、`nft_tproxy`/`xt_socket` 相关内核能力、policy routing、默认路由、端口冲突；LXC 须通过真实能力测试。
- 安装内容：`stargate` 二进制、受限用户 `stargate`、systemd 单元、Xray 官方发布包（校验其 `.dgst` 摘要）与 geodata、默认配置；**默认不启用透明拦截**，须用户在 Web/CLI 明确启用。
- 记录 `install-manifest.json`（文件、用户、单元、sysctl 旧值、路由规则标识），供卸载使用。

### 10.3 路径

```text
/usr/local/bin/stargate
/opt/stargate/xray/<version>/xray + /opt/stargate/xray/current -> <version>
/opt/stargate/xray/geoip.dat, geosite.dat
/etc/stargate/stargate.yaml                  # 监听、网卡、上游网关、DNS 等启动配置
/var/lib/stargate/stargate.db                # SQLite
/var/lib/stargate/backups/, install-manifest.json
/run/stargate/xray.json, /run/stargate/stargate.sock
/etc/systemd/system/stargate.service
```

### 10.4 更新

- **Xray**：UI/CLI 一键检查并下载新版本到 `/opt/stargate/xray/<version>/`，校验后切换 `current`，重启并自检；保留上一版本，失败自动切回。
- **geodata**：手动或定时更新，下载后校验可读再替换。
- **订阅**：见 §6。
- **StarGate 自身**：V1 手动替换二进制并重启服务（保留旧二进制备份）；签名验证的自更新推迟。

### 10.5 卸载

`stargate uninstall [--purge]`：检查是否仍有设备使用 StarGate 为网关并提示 → 移除 nft 表与路由规则 → 停止并删除服务 → 仅恢复安装时记录过的 sysctl → 删除程序与 Xray →（`--purge`）删除数据与备份 → 验证无残留。不触碰其他 nft 规则、iKuai、SmartDNS。

---

## 11. 代码结构

```text
stargate/
├── cmd/stargate/main.go
├── internal/
│   ├── app/            # 装配
│   ├── api/            # HTTP / SSE
│   ├── auth/
│   ├── cli/            # Cobra
│   ├── store/          # SQLite + migrations
│   ├── sub/            # 订阅拉取、分享链接解析（vmess/vless/trojan/ss/hy2）、stable_key 对齐
│   ├── node/           # 节点模型与校验、测速
│   ├── compile/
│   │   ├── xray/       # 业务配置 → xray.json
│   │   └── nft/        # 业务配置 → nft 脚本
│   ├── engine/         # Engine 接口 + xray 实现：二进制管理、Supervisor、StatsService、日志
│   ├── gateway/        # nft/ip rule/route/sysctl 应用与清理（不依赖 engine）
│   ├── devices/        # 邻居表发现
│   ├── geodata/
│   ├── doctor/
│   ├── installer/
│   └── updater/        # 仅 xray/geodata
├── web/                # React SPA（见 §9）
├── packaging/{systemd,installer}
└── tests/{unit,integration,netns}
```

核心接口（草案）：

```go
type Engine interface {
    Validate(ctx context.Context, cfg []byte) error
    Start(ctx context.Context, cfg []byte) error
    Restart(ctx context.Context, cfg []byte) error
    Stop(ctx context.Context) error
    Status(ctx context.Context) (EngineStatus, error)
    Traffic(ctx context.Context) (TrafficStats, error)
}

type Gateway interface {
    Plan(settings Settings, devices []Device) (NetPlan, error)
    Apply(ctx context.Context, p NetPlan) error   // nft 原子替换 + ip rule/route
    Clear(ctx context.Context) error              // 仅清理 StarGate 自有资源
    Inspect(ctx context.Context) (GatewayState, error)
}
```

网络层可用 `network namespace` 做集成测试（客户端 ns / 网关 ns / 上游 ns），无需真机。

---

## 12. 里程碑

| 阶段 | 范围 | 完成标准 |
| --- | --- | --- |
| **M0 原型验证** | 手写 xray.json + nft 脚本，在 Debian VM 上验证 TPROXY TCP/UDP、同 LAN 单网卡回程、设备 map→端口、socks/http 入站、本机流量 output 回注与 mark 255 放行 | 一台客户端以 VM 为网关，国内直连、国外走代理、UDP 正常；确认 nft 表达式与内核兼容 |
| **M1 核心后端** | store、订阅解析、节点、xray 编译、Supervisor、gateway 应用/清理、CLI 基础 | 命令行完成：导入订阅 → 选节点 → 启用透明代理 |
| **M2 UI 骨架** | 拷入 StarBox 叶子 UI（阶段 A）、登录、AppShell、仪表盘、节点/订阅页 | Web 完成订阅与节点管理，风格与 StarBox 一致 |
| **M3 功能完整** | 分流规则、设备访问控制、本地入站、日志与诊断、设置、流量统计 | PassWall 对标功能齐全；配置应用事务稳定 |
| **M4 发布** | install.sh、`stargate install/uninstall`、systemd、Xray/geodata 更新、amd64/arm64 构建 | 干净安装与卸载，无残留 |
| **M5 共享 UI 抽取** | 阶段 B：提取共享库，StarBox 与 StarGate 同时迁移 | 两个项目测试通过，视觉无回归 |

---

### 12.1 阶段一（Phase 1）：能基本运行的旁路代理网关

> **实现状态（见仓库 README）**：后端、最小 Web、登录（强密码默认、开发期可经环境变量放宽、账号可自改）、安装/卸载脚本均已实现；存储暂用 JSON 文件而非 SQLite；真机（同 LAN 单网卡回程、UDP/QUIC）验证待做。

**目标**：在 Debian VM 上装好后，把一台客户端的网关指到 StarGate，就能按“国内直连、其余走代理”上网（TCP+UDP），节点可通过订阅或分享链接导入，并能通过 Web 或 CLI 启停。其余功能均不阻塞此目标。对应 M0 + M1，加一个最小 Web。

| 范围 | 阶段一**包含** | 推迟到后续阶段 |
| --- | --- | --- |
| 数据面 | IPv4 转发；`table inet stargate` 的 TPROXY（TCP+UDP）；bypass 私网/保留地址；ip rule/route；启停时幂等加载与清理；单网卡回程所需的 sysctl；`stargate rules clear` | 设备 map→端口、本机流量 output 回注、SNAT 开关、QUIC 屏蔽开关 |
| Xray | 下载/校验官方包（或指定本地路径）；编译配置（tproxy 入站 + 嗅探 + direct/block/节点出站 + 预设路由）；子进程拉起、异常自动重启、日志；`xray run -test` 预检 | StatsService 流量统计、geodata 在线更新（阶段一手动放置或安装时下载一次） |
| 节点/订阅 | 分享链接解析（vless/vmess/trojan/ss）；手动粘贴导入；**一个或多个订阅**的手动“立即更新”；`stable_key` 对齐；选定一个全局节点 | 定时更新、过滤正则、hysteria2、测速（阶段一仅 TCP 连通延迟，真实延迟后补）、节点编辑表单 |
| 分流 | 固定预设：私网直连 → `geosite:cn`/`geoip:cn` 直连 → 其余走全局节点；广告屏蔽可开关 | 自定义规则/规则集、按规则指定节点 |
| 本地入站 | 暂不做（仅内部 api 入站，若无统计则连 api 都不需要） | 多 Socks/HTTP 入站 |
| 设备 | 不做访问控制，**接入的所有客户端都走全局**（接管范围由 DHCP/客户端网关决定） | 设备三种模式 |
| 管理 | 单管理员登录；**最小 Web：仪表盘（状态、总开关）+ 节点/订阅页 + 日志尾部**，样式使用拷入的 StarBox 叶子 UI；CLI：`serve/status/start/stop/node/sub/rules clear/reset-password` | 其余页面、命令面板、共享库提取 |
| 安装 | 一个 `install.sh`/手动步骤：二进制、`stargate` 用户、systemd 单元、Xray、geodata；`stargate doctor` 基础检查（转发、内核模块、端口、DNS 解析、nft 规则、Xray 进程、出口探测） | 签名更新、完整 `stargate install/uninstall` 与 manifest、配置恢复事务（阶段一仅保存 last-good 副本，失败时手动/简单回滚） |

**阶段一完成标准**
1. 全新 Debian VM：安装 → 打开 Web 登录 → 添加订阅并更新 → 选一个节点 → 打开总开关。
2. 一台测试客户端把网关改为 StarGate：国内站点直连、国外站点经代理，UDP（如 DNS over 代理之外的游戏/QUIC 场景）可用；LAN 内访问与 SmartDNS 解析不受影响。
3. 关闭总开关或 `stargate rules clear` 后，客户端回到普通转发（网关仍可作为普通旁路由直连），无 nft/路由残留。
4. 重启 VM：服务自启，Xray 就绪后才加载拦截规则；Xray 被 kill 后自动拉起。
5. 已知并接受：Xray 失效时流量断（无降级），见 §1.3。

**阶段一建议开发顺序**：①手写配置跑通 M0（见上）→ ②`gateway` 包：nft/路由的生成、应用、清理 + netns 集成测试 → ③`engine` 包：Xray 编译与 Supervisor → ④`sub`/`node`：链接解析与订阅 → ⑤store + CLI 贯通命令行流程 → ⑥最小 API + Web → ⑦安装脚本与 doctor。

## 13. 测试与验收（V1）

- 基础：仅开转发不启代理时，客户端 IPv4、LAN、SmartDNS、Web 管理正常；无路由环路与 ICMP redirect 干扰。
- 透明代理：TCP/UDP 经 Xray；国内直连、广告屏蔽、自定义规则指定节点；嗅探后的域名规则生效。
- 设备：跟随全局 / 直连 / 指定节点三种模式分别生效；MAC 与 IP 两种标识。
- 订阅：多订阅、过滤、更新后保持已选节点；无效订阅不破坏旧节点；不支持协议被正确标记。
- 本地入站：同时存在多个 Socks/HTTP 入站，各自绑定不同节点，出口 IP 各不相同；认证、端口冲突校验有效。
- 运维：Xray 被 kill 后自动拉起；停用/卸载后无 nft/路由残留；重启后默认不拦截直至 Xray 就绪；`stargate rules clear` 在服务不可用时可用。
- UI：深浅色、移动宽度、无原生对话框/`title`（沿用源码扫描测试）。
- 环境：PVE Debian VM 为标准验收；LXC 需单独验证后才声明支持。

---

## 14. 风险与待确认

1. **Xray 无热重载**：订阅更新或改一个入站就重启全部，连接会断。缓解：变更合并、仅在引用节点变化时重启；后续用 handler API 做增量。
2. **DNS 污染与嗅探盲区**：非 TLS/HTTP/QUIC 流量只能按 IP 判断；SmartDNS 返回的国外域名 IP 可能不准。V1.x 评估 FakeDNS / DNS 劫持。
3. **QUIC 与 UDP 节点**：部分节点不支持 UDP，需 UI 明确提示与“屏蔽 QUIC”开关。
4. **单 Xray 进程承载所有入站**：隔离性弱于 PassWall 的多进程；若有稳定性问题再引入独立实例。
5. **geodata 来源**：官方 `geoip.dat` 无 `geosite:cn` 等增强分类，需默认使用社区增强版并允许自定义源。
6. **共享 UI 抽取的 AppShell 耦合**：需先梳理 StarBox 中 `AppShell/SidebarContent` 对业务模块的依赖，确定插槽接口。
7. **无降级的后果**：Xray 异常/节点失效时用户体验是“断网”而非“直连”；V1 明确接受，并在 UI 状态上醒目提示。

### 已确认的决策

- **共享 UI 库**（由我决定）：名称 `starui`，包名 `@star/ui`；放在 `workspace` 下的独立仓库/目录（如 `workspace/libs/starui`），不放进 StarBox 仓库，避免 StarGate 依赖 StarBox 全仓；StarBox 与 StarGate 通过 pnpm `link:` / git 依赖消费；以**源码形态**分发（Vite alias + Tailwind `@source` + `tokens.css`），不预编译，方便跟随各自的构建目标；沿用 StarBox 的格式与隐私约束。提取时机见 §9.4（阶段 B）。
- **应用失败自动恢复上一份配置**：保留（§10.1）。
- **设备“指定节点”模式**：纳入 V1（§7.2，M3 交付）。
- **代理网关本机流量**：纳入 V1，设置项、默认关（§8）；M0 原型需一并验证 output 链回注与 mark 255 放行。
