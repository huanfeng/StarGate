# StarGate

StarGate 是 Star 系列中的代理网关:基于 Xray,Linux 上作为透明代理旁路网关,Windows 上作为带托盘的代理客户端。设计见 [docs/architecture.md](docs/architecture.md)。

## 当前进度(阶段一)

- Go 后端:订阅/节点、Xray 配置生成与进程守护、nftables TPROXY 规则、Web API、登录。
- Web 界面(React,沿用 StarBox 的 UI):仪表盘、节点与订阅、日志、设置(含账号)。
- `scripts/install.sh` / `uninstall.sh`、systemd 单元、`stargate doctor` 风格的环境检查(Web 仪表盘中运行)。

## 安装

**Linux 网关**(amd64/arm64,需 root,依赖 `nft`、`ip`、`unzip`、`curl`):

    curl -fsSL https://github.com/huanfeng/StarGate/releases/latest/download/get.sh | sudo sh
    # 指定版本: ... | sudo sh -s -- --version 0.1.0
    # 全自动(缺依赖时直接用 apt/dnf/apk 等安装,不询问): ... | sudo sh -s -- -y
    # GitHub 访问慢时加镜像前缀: STARGATE_MIRROR=https://<镜像>/ sudo -E sh get.sh

缺少依赖时会询问是否用系统包管理器安装(`curl | sh` 时从终端读取确认;无终端则需加 `-y`)。脚本会校验 sha256、安装 stargate 与 Xray/geodata、启用 systemd 服务。重复运行即升级(会重启服务,期间代理短暂中断)。**在网关本机上**安装或升级时,本机出站默认不经过代理,可能连不上 GitHub:让 curl 走 StarGate 自己的本地 socks 入口即可,例如 `curl -fsSL …/get.sh | sudo ALL_PROXY=socks5h://127.0.0.1:<helper 端口> sh`(也可用 `STARGATE_MIRROR`)。容器(LXC)里需在宿主机先加载 `nft_tproxy nft_socket`。

**在应用内更新**:组件页的“StarGate”卡片(Windows 托盘菜单也有“检查更新”),只在点击时检查和安装。网关上由 `stargate-update.service` 替换程序并重启,新版本起不来会回滚。scoop 安装的请用 `scoop update stargate`。只更新程序本身;systemd 单元等有变化时重新运行 `get.sh`。

**卸载**:`sudo stargate-uninstall`(保留数据)或 `sudo stargate-uninstall --purge`(同时删除数据与 Xray),加 `-y` 跳过确认。卸载前先把客户端的网关/DHCP 改回主路由。

**下载源**:Xray 与 geodata 依次尝试你填写的地址(设置页的下载地址,或 `STARGATE_XRAY_BASE` / `STARGATE_GEO_BASE`)、GitHub、公共加速站(gh-proxy.com、ghproxy.net,geodata 另有 jsDelivr)。首次安装固定使用测试过的 Xray 版本并按内置 sha256 校验;之后更新的校验值只从 GitHub 获取。自己填写的下载地址视为可信:拿不到 GitHub 校验值时会使用它提供的校验文件。

**Windows**:`scoop bucket add huanfeng https://github.com/huanfeng/scoop-bucket && scoop install stargate`,或从 Release 下载 zip 解压;卸载用 `scoop uninstall stargate` 或直接删除目录。

## 访问管理界面(网关)

默认 `https://<网关IP>`(443,自签名证书),访问 80 端口自动跳转。两个端口可在「设置 → 访问端口」修改(HTTP 端口填 0 关闭跳转),改完立即生效。改错进不去时在网关上执行 `sudo systemctl stop stargate && sudo stargate set web_listen 0.0.0.0:443 && sudo systemctl start stargate`(`web_http_port` 同理;透明代理期间会短暂中断)。从 0.1.x 升级时,旧默认的 `8080` 自动改为 443;自己改过的地址保持不变,但同样改为 HTTPS。在前面另有 TLS 反向代理时,设 `STARGATE_TLS=0` 使用明文 HTTP。

## Windows 客户端

`make windows` 生成 `dist/stargate-*-windows-amd64.zip`(托盘 + Web 配置,系统代理 / TUN,对标 v2rayN),说明见 [packaging/windows/README.txt](packaging/windows/README.txt) 与架构文档 §8.2–8.4。

## 开发

版本号以根目录 `VERSION` 为准(与 `internal/version` 的 `Base` 一致,有测试保证);发版前先改它再打同号的 `v*` 标签。未经发布流程的构建显示为「版本号-dev+提交号」。界面在登录页和侧栏底部显示版本。

本机未装 Go/Node,通过 docker 构建(见 Makefile):

    make test      # Go 测试
    make web       # 构建前端 → internal/httpapi/static(含前端测试)
    make build     # 构建 bin/stargate(内嵌前端)

开发时允许弱密码(**仅限开发**):

    STARGATE_DATA=/tmp/stargate.json STARGATE_LISTEN=127.0.0.1:8080 \
    STARGATE_TLS=0 STARGATE_ADMIN_USER=dev STARGATE_ADMIN_PASSWORD=dev STARGATE_ALLOW_WEAK_PASSWORD=1 ./bin/stargate serve

## 登录与密码

- 首次启动:若未设置 `STARGATE_ADMIN_PASSWORD`,会生成随机强密码并**只打印一次**到日志(`journalctl -u stargate`)。
- 默认强密码策略:≥10 位,大小写/数字/符号至少三类。`STARGATE_ALLOW_WEAK_PASSWORD=1` 才允许弱密码。
- 自定义账号:启动前设置 `STARGATE_ADMIN_USER` / `STARGATE_ADMIN_PASSWORD`;之后可在 Web「设置 → 管理员账号」修改,或 `stargate user set <用户名>`;忘记密码用 `stargate reset-password`。
- 登录表单带标准 `autocomplete`,浏览器/密码管理器可以记住用户名与密码。
- 密码以 PBKDF2-SHA256(60 万次)加盐保存;会话为 HttpOnly + SameSite=Strict Cookie;登录有限速;写操作需要 `X-StarGate` 头。

## 验证

    unshare -rn sh prototype/netns-smoke.sh   # nft/路由 应用与清理(无需 Xray)
    # 真实 Xray 的完整 run 流程见 prototype/netns-run.sh

## 许可证

[MIT](LICENSE)。StarGate 不包含 Xray 与规则数据:运行时从各自的官方发布下载,分别遵循其许可证(Xray-core 为 MPL-2.0,v2ray-rules-dat 为 GPL-3.0)。界面组件来自同样以 MIT 发布的 [starui](https://github.com/huanfeng/starui)。
