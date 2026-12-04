import Cocoa

/// 无边框浮层，但允许成为 key window —— 否则搜索框收不到键盘。
final class Panel: NSPanel {

    /// ⌘C / ⌘P / ⌘R 这类带修饰键的快捷键不会走 NSTextField 的
    /// doCommandBy 回调，只能在窗口层拦截。
    var keyHandler: ((NSEvent) -> Bool)?

    override var canBecomeKey: Bool { true }
    override var canBecomeMain: Bool { true }

    override func performKeyEquivalent(with event: NSEvent) -> Bool {
        if keyHandler?(event) == true { return true }
        return super.performKeyEquivalent(with: event)
    }
}
