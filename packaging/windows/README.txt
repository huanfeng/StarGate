StarGate (Proxy Gateway Manager) - Windows 客户端
============================================

使用方法
1. 解压后双击 stargate.exe。程序没有窗口,会在任务栏右下角(托盘)显示图标。
2. 左键单击托盘图标(或右键菜单「打开管理界面」)会在浏览器中打开管理界面并自动登录。
3. 首次使用请到「组件更新」页安装 Xray(以及 geoip/geosite),然后导入订阅或节点。
4. 在仪表盘或托盘菜单中启动代理。默认会把系统代理指向本机代理端口 127.0.0.1:10809,
   停止代理或退出程序时自动恢复。

托盘菜单
- 启动/停止代理
- 系统代理: 自动设置 / 清除 / 不改变
- 代理模式: 规则分流 / GFW 列表 / 全局 / 直连
- 出口节点: 切换节点或节点组
- 开机自启(当前用户登录后启动)
- 退出(停止代理、恢复系统代理)

文件位置
- 配置与日志: %APPDATA%\StarGate\ (state.json, stargate.log)
- Xray 与 geodata: %LOCALAPPDATA%\StarGate\xray\
- 管理界面: http://127.0.0.1:18080 (仅本机可访问)

首次启动会创建管理员账号,初始密码写在 %APPDATA%\StarGate\stargate.log;通过托盘打开管理界面无需密码。
命令行: stargate.exe help 查看全部命令(例如 stargate.exe reset-password 重置密码)。
