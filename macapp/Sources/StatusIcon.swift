import Cocoa

/// 菜单栏状态图标。
///
/// 造型来自 Lucide Icons 的 `clipboard-check`（24×24、2px 描边、圆头圆角），
/// 按 20×20 的菜单栏模板图重绘；线稿比实心剪影更接近 macOS 原生图标的气质。
///
/// Icon: Lucide `clipboard-check` — https://lucide.dev/icons/clipboard-check
/// License: ISC, Copyright (c) 2026 Lucide Icons and Contributors.
/// 完整许可见仓库根目录 THIRD_PARTY_NOTICES.md。
enum StatusIcon {

    static func image() -> NSImage {
        let image = NSImage(size: NSSize(width: 20, height: 20), flipped: false) { rect in
            draw(in: rect)
            return true
        }
        image.isTemplate = true
        return image
    }

    private static func draw(in rect: NSRect) {
        guard let ctx = NSGraphicsContext.current else { return }
        ctx.saveGraphicsState()
        defer { ctx.restoreGraphicsState() }

        // 在 Lucide 的 24×24 坐标系里画，再缩放到 20×20；
        // 上下留 1pt，避免线宽在菜单栏里顶到边缘。
        let inset: CGFloat = 1
        let scale = (min(rect.width, rect.height) - inset * 2) / 24
        ctx.cgContext.translateBy(x: rect.minX + inset, y: rect.maxY - inset)
        ctx.cgContext.scaleBy(x: scale, y: -scale)

        NSColor.black.setStroke()
        NSColor.black.setFill()

        func stroke(_ path: NSBezierPath) {
            path.lineWidth = 2
            path.lineCapStyle = .round
            path.lineJoinStyle = .round
            path.stroke()
        }

        // 夹板外框：顶部给夹子留出缺口。
        let body = NSBezierPath()
        body.move(to: NSPoint(x: 16, y: 4))
        body.line(to: NSPoint(x: 18, y: 4))
        body.curve(to: NSPoint(x: 20, y: 6),
                   controlPoint1: NSPoint(x: 19.1, y: 4),
                   controlPoint2: NSPoint(x: 20, y: 4.9))
        body.line(to: NSPoint(x: 20, y: 20))
        body.curve(to: NSPoint(x: 18, y: 22),
                   controlPoint1: NSPoint(x: 20, y: 21.1),
                   controlPoint2: NSPoint(x: 19.1, y: 22))
        body.line(to: NSPoint(x: 6, y: 22))
        body.curve(to: NSPoint(x: 4, y: 20),
                   controlPoint1: NSPoint(x: 4.9, y: 22),
                   controlPoint2: NSPoint(x: 4, y: 21.1))
        body.line(to: NSPoint(x: 4, y: 6))
        body.curve(to: NSPoint(x: 6, y: 4),
                   controlPoint1: NSPoint(x: 4, y: 4.9),
                   controlPoint2: NSPoint(x: 4.9, y: 4))
        body.line(to: NSPoint(x: 8, y: 4))
        stroke(body)

        // 顶部夹子
        let clip = NSBezierPath(roundedRect: NSRect(x: 8, y: 2, width: 8, height: 4),
                                xRadius: 1, yRadius: 1)
        stroke(clip)

        // 一个对勾：比两行列表在 20px 菜单栏里更容易一眼认出来。
        let check = NSBezierPath()
        check.move(to: NSPoint(x: 9, y: 14))
        check.line(to: NSPoint(x: 11, y: 16))
        check.line(to: NSPoint(x: 15, y: 12))
        stroke(check)
    }
}
