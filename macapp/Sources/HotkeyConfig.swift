import Cocoa

/// 全局热键的配置与展示。
///
/// 热键写死是个真问题：⌥⌘V 在很多编辑器里被占用，用户没得选就只能卸掉 App。
struct HotkeySpec {
    var keyCode: UInt32
    var modifiers: NSEvent.ModifierFlags

    static let `default` = HotkeySpec(keyCode: 0x09, modifiers: [.command, .option]) // ⌥⌘V

    var display: String {
        var s = ""
        if modifiers.contains(.control) { s += "⌃" }
        if modifiers.contains(.option) { s += "⌥" }
        if modifiers.contains(.shift) { s += "⇧" }
        if modifiers.contains(.command) { s += "⌘" }
        s += HotkeySpec.keyName(keyCode)
        return s
    }

    // MARK: 持久化

    private static let codeKey = "ctx.hotkey.keyCode"
    private static let modsKey = "ctx.hotkey.modifiers"

    static func load() -> HotkeySpec {
        let defaults = UserDefaults.standard
        guard defaults.object(forKey: codeKey) != nil else { return .default }
        let code = UInt32(defaults.integer(forKey: codeKey))
        let mods = NSEvent.ModifierFlags(rawValue: UInt(defaults.integer(forKey: modsKey)))
        return HotkeySpec(keyCode: code, modifiers: mods)
    }

    func save() {
        UserDefaults.standard.set(Int(keyCode), forKey: Self.codeKey)
        UserDefaults.standard.set(Int(modifiers.rawValue), forKey: Self.modsKey)
    }

    // MARK: 键名

    private static let names: [UInt32: String] = [
        0x00: "A", 0x0B: "B", 0x08: "C", 0x02: "D", 0x0E: "E", 0x03: "F", 0x05: "G",
        0x04: "H", 0x22: "I", 0x26: "J", 0x28: "K", 0x25: "L", 0x2E: "M", 0x2D: "N",
        0x1F: "O", 0x23: "P", 0x0C: "Q", 0x0F: "R", 0x01: "S", 0x11: "T", 0x20: "U",
        0x09: "V", 0x0D: "W", 0x07: "X", 0x10: "Y", 0x06: "Z",
        0x12: "1", 0x13: "2", 0x14: "3", 0x15: "4", 0x17: "5",
        0x16: "6", 0x1A: "7", 0x1C: "8", 0x19: "9", 0x1D: "0",
        0x31: "Space", 0x24: "Return", 0x30: "Tab", 0x35: "Esc",
    ]

    static func keyName(_ code: UInt32) -> String {
        names[code] ?? "键\(code)"
    }
}

/// 录制热键的小控件：点一下进入录制，按下组合键即生效。
final class HotkeyRecorderView: NSView {

    var onCapture: ((HotkeySpec) -> Void)?

    private let label = NSTextField(labelWithString: "")
    private var isRecording = false {
        didSet { refresh() }
    }
    private var current: HotkeySpec

    init(spec: HotkeySpec) {
        self.current = spec
        super.init(frame: NSRect(x: 0, y: 0, width: 150, height: 26))
        wantsLayer = true
        layer?.cornerRadius = 7
        layer?.borderWidth = 1

        label.frame = NSRect(x: 10, y: 5, width: 130, height: 16)
        label.font = .monospacedSystemFont(ofSize: 12, weight: .medium)
        label.alignment = .center
        addSubview(label)
        refresh()
    }

    required init?(coder: NSCoder) { fatalError("not supported") }

    override func layout() {
        super.layout()
        label.frame = bounds.insetBy(dx: 8, dy: 5)
    }

    override var acceptsFirstResponder: Bool { true }
    override func becomeFirstResponder() -> Bool { true }

    override func mouseDown(with event: NSEvent) {
        window?.makeFirstResponder(self)
        isRecording = true
    }

    override func resignFirstResponder() -> Bool {
        isRecording = false
        return true
    }

    override func keyDown(with event: NSEvent) {
        guard isRecording else {
            super.keyDown(with: event)
            return
        }
        if event.keyCode == 0x35 { // esc 取消
            isRecording = false
            window?.makeFirstResponder(nil)
            return
        }

        let mods = event.modifierFlags.intersection(.deviceIndependentFlagsMask)
            .intersection([.command, .option, .control, .shift])
        // 必须带一个修饰键，否则会和普通输入冲突。
        guard !mods.isEmpty else { NSSound.beep(); return }

        current = HotkeySpec(keyCode: UInt32(event.keyCode), modifiers: mods)
        isRecording = false
        window?.makeFirstResponder(nil)
        onCapture?(current)
    }

    private func refresh() {
        label.stringValue = isRecording ? "按下组合键…" : current.display
        label.textColor = isRecording ? Theme.accent : .labelColor
        layer?.borderColor = (isRecording ? Theme.accent : NSColor.separatorColor).cgColor
    }
}
