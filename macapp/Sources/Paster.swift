import Cocoa
import ApplicationServices
import UniformTypeIdentifiers

/// 剪贴板写入 + 模拟 Cmd+V。
///
/// 模拟按键需要"辅助功能"授权；没有授权时热键、面板、复制都正常，
/// 只有最后那一下粘贴会静默失败。所以这里显式区分"能不能贴"，
/// 并在 UI 上告诉用户为什么。
enum Paster {

    static func copyText(_ text: String) {
        let pb = NSPasteboard.general
        pb.clearContents()
        pb.setString(text, forType: .string)
        // 让监听器忽略这次变化，否则"粘出去的内容"会立刻被当成"新复制的内容"抓回来。
        ClipboardWatcher.shared.ignoreCurrentChange()
    }

    /// 文件进剪贴板必须写 NSURL —— 这正是命令行做不到、
    /// 原生 App 才做得到的那件事（粘到聊天窗就是附件）。
    static func copyFile(_ url: URL) {
        let pb = NSPasteboard.general
        pb.clearContents()
        pb.writeObjects([url as NSURL])
        ClipboardWatcher.shared.ignoreCurrentChange()
    }

    /// 返回是否真的发出了 ⌘V。
    /// 没有辅助功能权限时返回 false，让调用方能给用户一个明确解释，
    /// 而不是"点了没反应"。
    @discardableResult
    static func paste() -> Bool {
        guard isTrusted else { return false }
        guard let source = CGEventSource(stateID: .combinedSessionState) else { return false }

        // kVK_ANSI_V = 0x09
        let down = CGEvent(keyboardEventSource: source, virtualKey: 0x09, keyDown: true)
        let up = CGEvent(keyboardEventSource: source, virtualKey: 0x09, keyDown: false)
        down?.flags = .maskCommand
        up?.flags = .maskCommand
        down?.post(tap: .cgAnnotatedSessionEventTap)
        up?.post(tap: .cgAnnotatedSessionEventTap)
        return true
    }

    static var isTrusted: Bool {
        AXIsProcessTrusted()
    }

    /// 弹系统授权引导。只在用户主动点按钮时调用，不在启动时骚扰。
    static func requestTrust() {
        let key = kAXTrustedCheckOptionPrompt.takeUnretainedValue() as String
        _ = AXIsProcessTrustedWithOptions([key: true] as CFDictionary)
    }

    /// 把内容落到临时文件，供"文件类"条目写剪贴板。
    static func writeTempFile(name: String, mime: String, data: Data) -> URL? {
        let dir = FileManager.default.temporaryDirectory.appendingPathComponent("ctx-inbox", isDirectory: true)
        try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)

        var ext = (name as NSString).pathExtension
        if ext.isEmpty {
            if let uti = mime.isEmpty ? nil : UTTypeFromMIMEType(mime) {
                ext = uti.preferredFilenameExtension ?? ""
            }
        }
        let safeBase = name.isEmpty ? "item" : (name as NSString).deletingPathExtension
        let fileURL = dir.appendingPathComponent("\(safeBase)-\(UUID().uuidString.prefix(6))")
            .appendingPathExtension(ext.isEmpty ? "dat" : ext)

        do {
            try data.write(to: fileURL, options: .atomic)
            return fileURL
        } catch {
            return nil
        }
    }

    private static func UTTypeFromMIMEType(_ mime: String) -> UTType? {
        UTType(mimeType: mime)
    }
}
