# StarGate 使用说明(给操作者和 AI)

StarGate(Proxy Gateway Manager)是 Xray 的管理前端,有两种运行模式:

- **gateway(旁路网关,Linux)**:局域网设备把网关指向本机,流量经 nftables TPROXY 进入 Xray 透明代理。
- **client(桌面客户端,Windows 为唯一模式)**:只为本机提供 SOCKS/HTTP 代理入站,可自动设置系统代理,可选 TUN 接管全部流量。

本文随服务提供(`GET /api/guide`),接口清单见 `GET /api/spec`(机器可读),一键诊断见 `GET /api/diagnose`。**没有源码时以这三者为准。**

## 1. 如何调用接口

网关模式的管理界面默认是 `https://<网关IP>`(自签名证书,curl 加 `-k`),80 端口只做跳转;端口用 `PUT /api/web` 修改。

1. `POST /api/auth/login`,body `{"username","password","remember"}`(`remember:true` 保持登录 30 天),取得会话 Cookie。
2. 之后所有请求带 Cookie;**写操作(POST/PUT/DELETE)必须带请求头 `X-StarGate: 1`**。
3. 失败返回 `{"error":"中文原因"}`,原因通常能直接说明哪里填错。
4. 不要猜字段:`GET` 取回对象,改动后原样 `PUT` 回去(设置、规则、入站、设备都是整体替换)。

## 2. 配置模型:保存 → 应用

- **staged(保存后需应用)**:规则、入站、节点、节点组、设置、代理模式等。保存只改配置;运行中的代理仍按旧配置,直到 `POST /api/apply`。`GET /api/changes` 显示是否有待应用的更改,`POST /api/revert` 放弃它们。
- **now(立即生效)**:系统代理(`PUT /api/system-proxy`)、TUN 开关(`PUT /api/tun`)、流量重置、日志/连接清空、订阅/定时任务设置。
- **action(动作)**:启动/停止/重启、测速、刷新订阅、更新组件、应用/撤销。

没有运行时(代理已停止),所有配置在下一次启动时一并生效。

## 3. 分流模型(rule 模式,"绕过大陆")

判定顺序,自上而下命中即止:

1. 访问控制(设备,网关模式)→ 屏蔽 QUIC/广告 → **用户自定义规则(PUT /api/rules)** → 局域网/私网直连 → 内置规则:
   `geosite:google → 代理`,`geosite:cn → 直连`,`geosite:geolocation-!cn → 代理`,`geoip:cn → 直连`,**兜底:所有 IP → 代理**。
2. 域名若没有命中任何域名规则,Xray 会解析它再按 IP 判断(大陆 IP 直连)。解析使用 DNS 列表:Google 域名问远程 DNS;`geosite:cn` 与私网域名问国内 DNS;其余先问国内 DNS,答案是大陆/私网 IP 才采纳,否则问远程 DNS。
3. 出口为「直连」的自定义规则里的域名,会自动改用**国内 DNS** 解析。所以**内网域名**:加一条规则(域名 → 直连),并把「国内 DNS」设成能解析这些名字的内网/路由器 DNS。

规则字段:`domains`(`geosite:x`/`domain:a.com`含子域/`full:a.com`/`keyword:k`/`regexp:r`)、`ips`、`ports`、`network`、`protocol`、`sources`(客户端 IP)、`process`(进程名,仅 client)、`target`(`proxy|direct|block|node:<id>|group:<id>`)。至少要有一个条件。

只想让某些网段完全不进 Xray:设置里的 `extra_bypass`(CIDR 列表)。

- **入站出口与分流**:入站 `target` 为空=完全跟随分流规则;`direct`=全部直连;`proxy`/`node:<id>`/`group:<id>` 默认=该入站全部流量走此出口(无分流)。若同时设 `split:true`,则该入站也按完整分流规则(局域网/国内直连、广告屏蔽、自定义规则、代理模式)处理,规则里的 `proxy` 指该入站所选节点/组(规则里显式指定的节点仍优先)。无法解析的域名会回落到全局节点。

## 4. 客户端模式要点(Windows)

- **系统代理**:`system_proxy` = `set`(运行时指向所选入站,停止时恢复)/`clear`/`keep`。入口入站 `sys_proxy_inbound` 必须是启用的 mixed/http 入站,且不能被删除/停用。
- **系统代理例外**分组:内置「本机」「局域网」两组(默认开,可关)+ 自定义追加;自定义不会覆盖内置组。环境变量代理(`HTTP_PROXY`)不读这个列表。
- **TUN**:需要管理员权限(`elevated`)。严格防泄漏(`tun_strict`,默认开)用 WFP 阻止 DNS 绕过 TUN;因此国内 DNS 要用 DoH(223.5.5.5/223.6.6.6 等会自动改用 DoH),自定义明文 DNS 时只启用基础防泄漏。
- `always_admin`:每次启动自动提权,开机自启改为最高权限计划任务。

## 5. 排障手册

先 `GET /api/diagnose`(已脱敏),重点看 `status`、`changes.pending`、`doctor`、`log_problems`、`running_config.routing/dns`。

| 现象 | 先查 | 常见原因 |
|---|---|---|
| 改了配置不生效 | `GET /api/changes` | 只保存没应用 → `POST /api/apply` |
| 某国内站点慢/不稳定 | `GET /api/connections` 看该域名走了哪个出口 | 不在 geosite:cn 的 CDN 站点;已用 IP 兜底+国内 DNS 优先解决,仍走代理则加「直连」规则 |
| 某站点打不开/混乱 | 连接记录、`log_problems` | DNS 污染(看 DNS 列表)、被错误规则命中、节点故障(测速) |
| 内网域名连不上 | 规则、`settings.dns` | 缺少「直连」规则;国内 DNS 不能解析内网名;DNS 地址手误(组播/保留地址会被拒绝) |
| 开 TUN 后全部断网 | `settings.tun_strict`、`dns`、`elevated`、日志 | 严格防泄漏 + 明文国内 DNS;非管理员;wintun.dll 缺失 |
| 本机服务经代理访问失败 | `settings.sys_proxy_custom_bypass` | 系统代理例外被覆盖(现在内置组不可覆盖);应用不读系统代理 |
| 网关模式客户端无网 | `doctor`(IP 转发、nft、xray) | 内核参数、nft 表未加载、Xray 未启动 |
| 节点全部超时 | `POST /api/nodes/test` kind=real | 订阅过期、节点封锁、本机网络 |

DNS 规则的实际内容在 `running_config.dns.servers`,路由在 `running_config.routing.rules`,按顺序读即可还原判定过程。

组件下载失败时:会依次尝试设置的下载地址、GitHub、公共加速站。首次安装 Xray 用内置的已测试版本与校验值;更新到更新版本需要能从 GitHub 取得校验值(否则拒绝,除非设置里填了你信任的 `xray_base`)。

## 6. 已知坑(不要重复踩)

- 规则模式的兜底必须是 **IP 规则**,不能是 `network: tcp,udp`:后者会让 Xray 在第一轮就命中,从不解析域名。
- `geosite:cn` 里含少量 Google 域名(gstatic 等),所以 `geosite:google → 代理` 放在它前面。
- Windows 严格 TUN(WFP `dns`)会拦截一切 53 端口,包括 Xray 自己的明文 DNS 查询;直连/节点出站需用 Xray 内置 DNS(已自动设置)。
- 系统代理例外列表被自定义覆盖会让 127.0.0.1/局域网也走代理(现已改为内置组 + 自定义追加)。
- Xray 没有"断开某个连接"的接口,只能重启(`POST /api/proxy/restart`)。
- `explorer.exe` 打开带查询串的 URL 会变成打开文件夹(桌面端已改用 rundll32)。

## 7. 安全红线

- **不要重置或猜测管理员密码**,不要把密码写进日志或发送到外部服务。
- 节点分享链接、订阅地址、备份文件(`/api/backup`、`/api/nodes/{id}/link`)含凭据:只给用户本人,不要外传。`/api/diagnose` 已脱敏,可以分享。
- 在没有后路时不要开启 TUN 或改网关/防火墙相关设置:先确认有办法回滚(本机控制台、`POST /api/proxy/disable`、停止 StarGate 即恢复系统代理和 TUN)。
- 修改前先 `GET /api/backup` 保存(仅用户本地),或确认 `GET /api/changes` 能撤销(`POST /api/revert`)。

## 节点组与故障转移

- 节点组和单个节点平级:全局出口、分流规则、代理入站的出口都可以选 `group:<id>`。
- 策略 `strategy`:`failover`(故障转移:`nodes` 的顺序即优先级,用第一个可用节点)、`leastPing`(延迟最低)、`roundRobin` / `random`(负载均衡)。
- 故障转移参数 `check`(都可省略用默认值):`url`(检测地址,默认测速设置里的连通性地址)、`interval`(检测当前节点的间隔秒,默认 30)、`timeout`(单次超时秒,默认 8)、`fails`(连续失败几次切换,默认 3)、`no_failback`(true=恢复后不自动切回)、`cooldown`(切回前的冷却秒,默认 300)。
- 只有被使用且已应用的故障转移组才会运行检测。`GET /api/failover` 返回各组当前节点、成员健康和最近的切换记录;`POST /api/groups/{id}/check` 立即检测;`POST /api/groups/{id}/switch` 手动固定到某节点。切换通过 Xray API 完成,不重启。
- 所有成员全部不可用时保持当前节点不变,只记录日志。

## 端口冲突

- 启动或重新加载前会检查所有监听端口;被其他程序占用时拒绝启动,错误里写明占用的端口、入站名,Windows 上还会写出进程名和 PID(如 `v2rayN.exe`)。
- Windows 上 `0.0.0.0:端口` 与 `127.0.0.1:端口` 可以同时绑定而不报错,更具体的地址会收走连接,所以运行中每 20 秒复查一次;发现其他进程监听了 StarGate 的端口,`GET /api/status` 的 `service.warnings` 会列出,托盘图标变为警告色。

## 监听地址
- 代理入站默认只监听 `127.0.0.1`(入站默认没有认证)。`listens` 可多选:每个地址对应一个 Xray 入站(标签 `in-<id>`、`in-<id>~N`),分流规则与统计按入站合并。
- `0.0.0.0` / `::` 为通配,不能与同协议族的具体地址并存。`GET /api/netaddrs` 列出本机网卡地址供选择;只想对某个网段开放时选该网卡的地址,不要选 `0.0.0.0`。

## 通知(飞书 / Webhook)
- 配置 `GET/PUT /api/notify`,**立即生效、不进入「待应用」**。组成:通道(飞书自定义机器人 / 通用 Webhook,可带签名密钥、最低级别、是否经 StarGate 代理发送)、事件开关与级别、节流窗口、补发保留时长。
- 事件(级别 info/warn/error,可逐项改级别):`service.start`、`service.abnormal`(上次未正常退出;消息里区分进程崩溃与机器重启)、`service.stop`(默认关)、`xray.crash`、`proxy.error`、`port.conflict`、`node.down`/`node.recovered`(仅单节点出口;每 45 秒经内部代理检测,连续 3 次失败)、`failover.switch`、`failover.alldown`、`sub.failed`、`sub.expiring`(默认每天最多一次)、`auth.blocked`。
- 节流:同一事件+对象在窗口内(默认 300 秒)只发一条,被压下的次数合并进下一条(`count`)。
- 补发:发送失败(网络不通、5xx、429)的消息留在 `notify.json` 队列里,30 秒起指数退避重试(最长 10 分钟),重启后继续;超过保留时长(默认 24 小时)放弃。消息带原始发生时间,延迟送达的标记 `delayed`/「补发」。配置错误(4xx、飞书签名错误)不重试,直接记为失败。
- 状态与历史:`GET /api/notify/status`;测试:`POST /api/notify/test`。Webhook 的负载:`{event,level,title,message,key,time,host,count,delayed,data}`,设了密钥则带 `X-StarGate-Timestamp` 与 `X-StarGate-Signature`(HMAC-SHA256 十六进制,内容 `时间戳 + "." + 请求体`)。
