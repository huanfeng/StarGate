module stargate

go 1.26.0

require (
	fyne.io/systray v1.12.2
	golang.org/x/sys v0.51.0
)

require github.com/godbus/dbus/v5 v5.1.0 // indirect

// 带 Windows 托盘图标修复,见 third_party/systray/PATCHES.md
replace fyne.io/systray => ./third_party/systray
