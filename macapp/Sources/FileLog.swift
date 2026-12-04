import Foundation

/// 把关键事件同时写到临时文件。
///
/// 系统统一日志（`log show`）在受限环境里读不到，导致"点了没反应"这类问题
/// 完全没法远程诊断。这里落一份明文日志，路径固定且好找。
enum FileLog {

    /// 固定写到 /tmp：既好找，也方便外部工具读取排查。
    static let path = "/tmp/ctx-app.log"

    static func write(_ message: String) {
        let stamp = ISO8601DateFormatter().string(from: Date())
        let line = "[\(stamp)] \(message)\n"

        guard let data = line.data(using: .utf8) else { return }
        if let handle = FileHandle(forWritingAtPath: path) {
            handle.seekToEndOfFile()
            handle.write(data)
            handle.closeFile()
        } else {
            try? data.write(to: URL(fileURLWithPath: path), options: .atomic)
        }
        NSLog("%@", message)
    }
}
