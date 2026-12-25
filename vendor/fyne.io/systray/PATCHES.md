# StarGate 对 fyne.io/systray v1.12.2 的补丁

只改了 `systray_windows.go`:

1. 开机时任务栏未就绪导致 `NIM_ADD` 失败不再中止初始化,由 `keepIcon` 重试,并定期确认图标仍在。
2. 用 `ChangeWindowMessageFilterEx` 放行 `TaskbarCreated`,管理员权限运行时 Explorer 重启后图标能恢复。

升级该库时需要重新应用。
