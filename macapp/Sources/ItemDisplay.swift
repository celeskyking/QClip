import Foundation

/// 一条捕获。字段与服务端 /v1/items 的 JSON 对齐（snake_case 自动转换）。
struct Item: Decodable {
    let id: String
    let kind: String
    let title: String
    let mime: String
    let bytes: Int64
    let capturedAt: String
    let sourceApp: String?
    let sourceUrl: String?
    let state: String
    let expiresAt: String?
    let sensitivity: String?
    let seenCount: Int?

    var isNoAgent: Bool { sensitivity == "no_agent" }

    /// 服务端用 RFC3339（可能带纳秒），两种格式都要能解析。
    var date: Date? {
        Item.fractional.date(from: capturedAt) ?? Item.plain.date(from: capturedAt)
    }

    static let fractional: ISO8601DateFormatter = {
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        return f
    }()

    static let plain: ISO8601DateFormatter = {
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime]
        return f
    }()
}

extension Item {
    var isPromoted: Bool { state == "promoted" }

    /// 今天的显示 15:04，更早的显示 12-01。
    var shortTime: String {
        guard let date else {
            // 兜底：从字符串里抠 HH:mm，绝不让 UI 空着。
            guard let t = capturedAt.firstIndex(of: "T") else { return capturedAt }
            return String(capturedAt[capturedAt.index(after: t)...].prefix(5))
        }
        let cal = Calendar.current
        if cal.isDateInToday(date) {
            let f = DateFormatter()
            f.dateFormat = "HH:mm"
            return f.string(from: date)
        }
        let f = DateFormatter()
        f.dateFormat = "MM-dd"
        return f.string(from: date)
    }

    /// 距离被遗忘还有多久。时间线是这个产品的核心，面板上必须能直接看到。
    var expiryLabel: String {
        guard let expiresAt,
              let date = Item.fractional.date(from: expiresAt) ?? Item.plain.date(from: expiresAt) else {
            return "永久"
        }
        let hours = date.timeIntervalSinceNow / 3600
        if hours <= 0 { return "即将清理" }
        if hours < 24 { return "\(max(1, Int(hours.rounded()))) 小时后遗忘" }
        return "\(Int((hours / 24).rounded())) 天后遗忘"
    }

    var subtitle: String {
        var parts: [String] = []
        if let source = sourceApp, !source.isEmpty {
            parts.append(source)
        }
        parts.append(shortTime)
        parts.append(Self.humanBytes(bytes))
        return parts.joined(separator: "  ·  ")
    }

    /// 用于分组的标题：今天 / 昨天 / 本周 / 更早。
    var sectionTitle: String {
        guard let date else { return "更早" }
        let cal = Calendar.current
        if cal.isDateInToday(date) { return "今天" }
        if cal.isDateInYesterday(date) { return "昨天" }
        if let week = cal.date(byAdding: .day, value: -7, to: Date()), date > week {
            return "本周"
        }
        return "更早"
    }

    static func humanBytes(_ n: Int64) -> String {
        if n < 1024 { return "\(n) B" }
        let kb = Double(n) / 1024
        if kb < 1024 { return String(format: "%.1f KB", kb) }
        return String(format: "%.1f MB", kb / 1024)
    }
}
