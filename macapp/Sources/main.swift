import Cocoa

// 菜单栏常驻应用：没有 Dock 图标，没有主窗口，只有一个状态栏图标。
let app = NSApplication.shared
let delegate = AppDelegate()
app.delegate = delegate
app.setActivationPolicy(.accessory)
app.run()
