package httpapi

import (
	_ "embed"
	"net/http"
	"sort"
	"strings"

	"stargate/internal/version"
)

//go:embed guide.md
var guideMD string

// Guide is the AI/operator guide served at /api/guide and printed by `stargate guide`.
func Guide() string { return guideMD }

// Effect values of an endpoint.
const (
	effRead   = "read"   // no change
	effStaged = "staged" // saved, but only takes effect after POST /api/apply
	effNow    = "now"    // takes effect immediately
	effAction = "action" // performs an action (start/stop/test/update...)
)

type routeDoc struct {
	Summary string `json:"summary"`
	Body    string `json:"body,omitempty"`    // request body / query
	Returns string `json:"returns,omitempty"` // response notes
	Effect  string `json:"effect"`
}

// routeDocs documents every endpoint. TestEveryRouteIsDocumented fails when a
// route is registered without an entry, so this list cannot drift.
var routeDocs = map[string]routeDoc{
	"POST /api/auth/login":    {"登录,成功后返回会话 Cookie(之后的请求带上它)", `{"username":"…","password":"…"} ;写操作都要带请求头 X-StarGate: 1`, "{ok:true}", effAction},
	"POST /api/auth/logout":   {"退出登录", "", "", effAction},
	"GET /api/auth/me":        {"当前登录的用户名", "", "{username, allow_weak}", effRead},
	"PUT /api/auth/account":   {"修改管理员账号/密码", `{"current":"当前密码","username":"新用户名","password":"新密码"}`, "", effNow},
	"GET /api/auth/auto":      {"一次性免密登录链接(托盘用),仅回环地址", "?token=…", "重定向", effAction},
	"GET /healthz":            {"存活探测", "", "ok", effRead},
	"GET /api/guide":          {"本服务的使用说明(Markdown),无需登录:概念、配置流程、排障手册、已知坑、安全红线", "", "text/markdown", effRead},
	"GET /api/spec":           {"本接口清单(机器可读),无需登录:每个端点的用途、请求、返回、是否立即生效", "", "JSON", effRead},
	"GET /api/diagnose":       {"一键诊断包(已脱敏):版本/模式/状态/设置/规则/DNS/路由/检查结果/最近错误/流量,给人或 AI 排障用", "?logs=N 附带最近 N 行日志(默认 80,上限 500)", "JSON,不含任何凭据", effRead},
	"GET /api/status":         {"运行状态总览:是否运行、模式、系统代理、TUN、入站端口、当前出口等", "", "JSON", effRead},
	"POST /api/proxy/enable":  {"启动代理(并设为开机自动启动)", "", "", effAction},
	"POST /api/proxy/disable": {"停止代理并撤销网络规则/系统代理", "", "", effAction},
	"POST /api/proxy/restart": {"重启 Xray(会断开所有现有连接)", "", "", effAction},
	"PUT /api/mode":           {"切换代理模式 rule(绕过大陆)|gfw|global|direct(只保存,需 POST /api/apply 才生效)", `{"mode":"rule"}`, "{pending:…}", effStaged},
	"PUT /api/system-proxy":   {"客户端模式:设置系统代理(set/clear/keep)和入口入站", `{"mode":"set|clear|keep","inbound":"入站ID(可选)"}`, "", effNow},
	"GET /api/changes":        {"是否有已保存但未应用的更改,及涉及哪些部分", "", "{running,pending,sections[]}", effRead},
	"POST /api/apply":         {"把已保存的配置应用到运行中的代理", "", "{ok}", effAction},
	"POST /api/revert":        {"放弃未应用的更改,恢复为正在运行的配置", "", "", effAction},

	"GET /api/nodes":              {"节点列表(含测速结果)", "", "[节点]", effRead},
	"POST /api/nodes":             {"手动添加节点", "节点对象(协议、地址、端口、params)", "", effStaged},
	"POST /api/nodes/import":      {"导入分享链接(vless:// vmess:// trojan:// ss:// hysteria2:// 或订阅文本)", `{"text":"链接,每行一个"}`, "{added,…}", effStaged},
	"POST /api/nodes/test":        {"开始测速(tcp|icmp|real|udp|speed)", `{"kind":"real","ids":["节点ID…"]}`, "", effAction},
	"GET /api/nodes/test":         {"测速进度与结果", "", "", effRead},
	"POST /api/nodes/test/cancel": {"取消测速", "", "", effAction},
	"POST /api/nodes/delete":      {"批量删除节点", `{"ids":[…]}`, "", effStaged},
	"GET /api/nodes/{id}":         {"节点详情", "", "", effRead},
	"PUT /api/nodes/{id}":         {"修改节点", "节点对象", "", effStaged},
	"DELETE /api/nodes/{id}":      {"删除节点", "", "", effStaged},
	"POST /api/nodes/{id}/select": {"把该节点设为全局出口", "", "", effStaged},
	"GET /api/nodes/{id}/link":    {"导出节点分享链接(含凭据,谨慎)", "", "", effRead},
	"POST /api/nodes/{id}/pin":    {"抓取并固定节点的证书指纹", "", "", effNow},

	"GET /api/groups":              {"节点组列表(自动选择/故障转移/负载)", "", "", effRead},
	"POST /api/groups":             {"新建节点组(nodes 有序;failover 时按顺序即优先级)", `{"name","nodes":[ID,有序],"filter":"按名称的正则(追加在 nodes 之后)","strategy":"leastPing|failover|random|roundRobin","check":{"url":"检测地址(默认测速地址)","interval":30,"timeout":8,"fails":3,"no_failback":false,"cooldown":300}}`, "", effStaged},
	"PUT /api/groups/{id}":         {"修改节点组", "同上", "", effStaged},
	"DELETE /api/groups/{id}":      {"删除节点组", "", "", effStaged},
	"POST /api/groups/{id}/select": {"把节点组设为全局出口", "", "", effStaged},
	"GET /api/auth/info":           {"公开:是否为桌面客户端(无账号,登录页据此提示从托盘重新进入)", "", `{"desktop":bool}`, effRead},
	"POST /api/service/restart":    {"完整重启代理服务(停止再启动,应用已保存的配置);用于排查问题", "", "", effNow},
	"GET /api/netaddrs":            {"本机网卡的 IP 地址,供选择代理入站的监听地址", "", `{"addrs":[{"addr","iface","kind":"loopback|lan|other"}]}`, effRead},
	"GET /api/notify":              {"全局通知配置(通道、事件开关与级别、节流)、可用事件目录及队列/历史", "", `{"config":{enabled,channels,events,throttle,max_age},"catalog":[{type,name,desc,group,level,default,throttle}],"status":{queue,history}}`, effRead},
	"PUT /api/notify":              {"保存通知配置(立即生效,不影响代理)", `{"enabled":true,"throttle":300,"max_age":24,"channels":[{"id","name","type":"feishu|webhook","url","secret","enabled","min_level":"info|warn|error","via_proxy"}],"events":{"<type>":{"enabled":true,"level":"info|warn|error"}}}`, "同 GET /api/notify", effNow},
	"GET /api/notify/status":       {"待发送队列(含重试次数与最近错误)与最近的发送记录", "", `{"queue":[...],"history":[{time,channel,type,level,title,result:"sent|failed|dropped",error,delayed}]}`, effRead},
	"POST /api/notify/test":        {"向通道发送一条测试消息(可传已保存的 id,或尚未保存的 channel 定义)", `{"id":"通道ID"} 或 {"channel":{...}}`, `{"ok":bool,"error"}`, effNow},
	"POST /api/notify/clear":       {"清空待发送队列", "", "{queue,history}", effNow},
	"GET /api/failover":            {"故障转移的实时状态(各组当前节点、成员健康)与最近的切换记录", "", `{"groups":[...],"events":[{"t","group","from","to","reason"}]}`, effRead},
	"POST /api/groups/{id}/check":  {"立即对该故障转移组做一轮检测", "", "", effNow},
	"POST /api/groups/{id}/switch": {"手动把故障转移组固定到某节点(不重启 Xray)", `{"node":"节点ID"}`, "", effNow},

	"GET /api/rules":                 {"自定义分流规则(自上而下,命中即止)", "", "[规则]", effRead},
	"PUT /api/rules":                 {"整体替换规则列表", `[{"name","enabled","domains":["geosite:x","domain:a.com","full:b.com","keyword:k","regexp:r"],"ips":["CIDR|geoip:xx"],"ports":"443,1000-2000","network":"tcp|udp","protocol":["http","tls","quic"],"sources":["客户端IP/网段"],"process":["进程名(仅客户端模式)"],"target":"proxy|direct|block|node:<id>|group:<id>"}]`, "{pending}", effStaged},
	"GET /api/inbounds":              {"本机代理入站(SOCKS5/HTTP 端口)", "", "", effRead},
	"PUT /api/inbounds":              {"整体替换入站列表", `[{"id","name","enabled","protocol":"mixed|socks|http","listen":"127.0.0.1","port":10809,"user","pass","target":"rules|proxy|direct|node:<id>|group:<id>"}]`, "", effStaged},
	"GET /api/schedules":             {"定时任务(订阅刷新/组件更新等)", "", "", effRead},
	"PUT /api/schedules/{name}":      {"修改定时任务", `{"enabled","kind":"interval|daily","hours","time"}`, "", effNow},
	"POST /api/schedules/{name}/run": {"立即执行该定时任务", "", "", effAction},
	"GET /api/devices":               {"网关模式:局域网设备的访问控制", "", "", effRead},
	"PUT /api/devices":               {"整体替换设备列表", `[{"addr","mode":"proxy|direct","enabled","name"}]`, "", effStaged},

	"GET /api/subscriptions":               {"订阅列表(地址已只显示主机)", "", "", effRead},
	"POST /api/subscriptions":              {"添加订阅", `{"name","url","user_agent","exclude","via_proxy"}`, "", effNow},
	"PUT /api/subscriptions/{id}":          {"修改订阅", "同上", "", effNow},
	"DELETE /api/subscriptions/{id}":       {"删除订阅及其节点", "", "", effStaged},
	"POST /api/subscriptions/refresh":      {"刷新全部订阅", "", "", effAction},
	"POST /api/subscriptions/{id}/refresh": {"刷新一个订阅", "", "", effAction},

	"GET /api/web":             {"管理界面访问端口与 HTTP 跳转状态", "", "{supported, tls, port, http_port, redirecting, redirect_error}", effRead},
	"PUT /api/web":             {"修改访问端口,立即生效(之后请用新端口访问)", `{"port":443,"http_port":80} ;http_port=0 关闭跳转`, "同 GET /api/web", effNow},
	"GET /api/settings":        {"全部设置。修改请取回整个对象、改字段后用 PUT 整体写回", "", "设置对象(含 dns、remote_dns、run_mode、system_proxy、tun、sys_proxy_* …)", effRead},
	"PUT /api/settings":        {"保存设置(整体)。校验失败返回 400 与中文原因", "GET /api/settings 返回的对象(改动后)", "{pending}", effStaged},
	"GET /api/stats":           {"Xray 实时流量计数(累计,按入站/出口)", "", "", effRead},
	"GET /api/traffic":         {"按天累计的各节点流量", "?days=1|7|30|0(全部)", "{items,daily,reset}", effRead},
	"POST /api/traffic/reset":  {"重置流量统计", `{"tag":"node-<id>|direct|all"}`, "", effNow},
	"GET /api/check":           {"连通性检查结果", "", "", effRead},
	"POST /api/check":          {"执行连通性检查(经代理访问若干站点)", "", "", effAction},
	"GET /api/update":          {"StarGate 版本与更新状态", "", "{current,supported,reason,latest,has_update,job,last}", effRead},
	"POST /api/update/check":   {"向 GitHub 检查 StarGate 新版本", "", "同上", effAction},
	"POST /api/update/apply":   {"下载、校验并安装最新版本(会重启 StarGate)", "", "任务", effAction},
	"GET /api/core":            {"Xray 与 geodata 版本", "", "", effRead},
	"POST /api/core/check":     {"检查组件新版本", "", "", effAction},
	"POST /api/core/update":    {"下载并更新组件", `{"component":"xray|geoip|geosite"}`, "", effAction},
	"GET /api/core/categories": {"geosite 分类列表(规则里可用 geosite:名)", "", "", effRead},
	"GET /api/backup":          {"导出完整配置备份(含节点凭据!)", "", "JSON 文件", effRead},
	"POST /api/restore":        {"用备份覆盖当前配置", "备份 JSON", "", effStaged},
	"GET /api/doctor":          {"环境自检(权限、端口、内核、Xray、规则等)", "", "[{name,status ok|warn|fail,detail}]", effRead},
	"GET /api/logs":            {"最近日志行", "?n=300", "{lines}", effRead},
	"DELETE /api/logs":         {"清空日志", "", "", effNow},
	"GET /api/logs/stream":     {"日志实时流(SSE)", "", "text/event-stream", effRead},
	"GET /api/connections":     {"最近连接记录(来自访问日志):目标、入站、出口", "?since=序号&limit=", "{items,last,enabled}", effRead},
	"DELETE /api/connections":  {"清空连接记录", "", "", effNow},
	"PUT /api/tun":             {"客户端模式:开/关 TUN(需要管理员权限)", `{"enabled":true}`, "", effNow},
	"POST /api/system/elevate": {"客户端模式:以管理员身份重新启动 StarGate", "", "", effAction},
}

type endpointDoc struct {
	Method string `json:"method"`
	Path   string `json:"path"`
	Auth   bool   `json:"auth"`
	routeDoc
}

// spec describes the API; the list comes from the registered routes so it
// always matches what the server really serves.
func (s *Server) spec(w http.ResponseWriter, r *http.Request) {
	var eps []endpointDoc
	for _, p := range s.routes {
		method, path, _ := strings.Cut(p, " ")
		d := routeDocs[p]
		eps = append(eps, endpointDoc{Method: method, Path: path, Auth: !publicRoute(p), routeDoc: d})
	}
	sort.Slice(eps, func(i, j int) bool {
		if eps[i].Path != eps[j].Path {
			return eps[i].Path < eps[j].Path
		}
		return eps[i].Method < eps[j].Method
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"name":    "StarGate (Proxy Gateway Manager) HTTP API",
		"version": version.Version,
		"guide":   "/api/guide",
		"auth": "先 POST /api/auth/login 取得会话 Cookie;所有 POST/PUT/DELETE 请求都必须带请求头 X-StarGate: 1;未登录返回 401。" +
			"除标注 auth=false 的端点外都需要登录。",
		"conventions": []string{
			"成功返回 JSON;失败返回 {\"error\":\"中文原因\"} 与 4xx/5xx 状态码。",
			"effect=staged 的写操作只保存配置,需再调用 POST /api/apply 才作用到运行中的代理;GET /api/changes 可查看是否有待应用的更改。",
			"effect=now 的操作立即生效,不需要 apply。",
			"整体替换型接口(PUT /api/rules、/api/inbounds、/api/devices、/api/settings)必须先 GET 取回完整内容,修改后整体写回。",
		},
		"endpoints": eps,
	})
}

func publicRoute(p string) bool {
	switch p {
	case "POST /api/auth/login", "GET /healthz", "GET /api/auth/auto", "GET /api/guide", "GET /api/spec":
		return true
	}
	return false
}

func (s *Server) guide(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	_, _ = w.Write([]byte(guideMD))
}
