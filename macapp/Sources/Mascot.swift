import Cocoa

/// Q 宝：面板空状态和错误页里的小家伙。
///
/// 用代码画而不是塞 PNG 的原因：
///   - 矢量绘制在 Retina / 深色模式下都清晰；
///   - 表情（开心 / 想睡 / 担心）只差几根线，不需要三套图；
///   - App 仍然保持"一个二进制、无额外资源依赖"的构建方式。
enum MascotMood {
    case happy
    case sleepy
    case worried
}

enum Mascot {

    static func image(mood: MascotMood = .happy, size: CGFloat = 72) -> NSImage {
        let image = NSImage(size: NSSize(width: size, height: size), flipped: false) { rect in
            draw(in: rect, mood: mood)
            return true
        }
        image.isTemplate = false
        return image
    }

    private static func draw(in rect: NSRect, mood: MascotMood) {
        guard let ctx = NSGraphicsContext.current else { return }
        ctx.saveGraphicsState()
        defer { ctx.restoreGraphicsState() }
        ctx.imageInterpolation = .high

        // 64 单位的设计稿，等比缩放到目标尺寸。
        let unit = min(rect.width, rect.height) / 64
        let origin = NSPoint(x: rect.midX - 32 * unit, y: rect.midY - 32 * unit)

        func point(_ x: CGFloat, _ y: CGFloat) -> NSPoint {
            NSPoint(x: origin.x + x * unit, y: origin.y + y * unit)
        }
        func box(_ x: CGFloat, _ y: CGFloat, _ w: CGFloat, _ h: CGFloat) -> NSRect {
            NSRect(x: origin.x + x * unit, y: origin.y + y * unit,
                   width: w * unit, height: h * unit)
        }
        func rounded(_ x: CGFloat, _ y: CGFloat, _ w: CGFloat, _ h: CGFloat,
                     _ radius: CGFloat) -> NSBezierPath {
            NSBezierPath(roundedRect: box(x, y, w, h),
                         xRadius: radius * unit, yRadius: radius * unit)
        }

        let eyeColor = NSColor(srgbRed: 0.290, green: 0.231, blue: 0.400, alpha: 1)   // #4A3B66
        let outline = NSColor(srgbRed: 0.361, green: 0.259, blue: 0.722, alpha: 0.78)  // #5C42B8
        let blush = NSColor(srgbRed: 1.000, green: 0.604, blue: 0.761, alpha: 0.58)   // #FF9AC2
        let sticker = NSColor(srgbRed: 1.000, green: 0.827, blue: 0.478, alpha: 1)    // #FFD37A

        // 轻轻歪头，比正襟危坐更像 Q 版。
        let tilt = NSAffineTransform()
        tilt.translateX(by: rect.midX, yBy: rect.midY)
        tilt.rotate(byDegrees: -4)
        tilt.translateX(by: -rect.midX, yBy: -rect.midY)
        tilt.concat()

        // 地面投影
        NSColor.black.withAlphaComponent(0.075).setFill()
        NSBezierPath(ovalIn: box(17, 3, 30, 6.5)).fill()

        // 后面那张纸
        let backCtx = NSGraphicsContext.current
        backCtx?.saveGraphicsState()
        let backTilt = NSAffineTransform()
        backTilt.translateX(by: point(32, 32).x, yBy: point(32, 32).y)
        backTilt.rotate(byDegrees: 8)
        backTilt.translateX(by: -point(32, 32).x, yBy: -point(32, 32).y)
        backTilt.concat()
        let back = rounded(18.5, 11.5, 29, 39, 9)
        NSColor.white.withAlphaComponent(0.34).setFill()
        back.fill()
        outline.withAlphaComponent(0.22).setStroke()
        back.lineWidth = 1.5 * unit
        back.stroke()
        backCtx?.restoreGraphicsState()

        // 夹板本体
        let body = rounded(15, 10, 34, 43, 10)
        if let gradient = NSGradient(colors: [
            NSColor(srgbRed: 1.000, green: 0.999, blue: 0.992, alpha: 1),
            NSColor(srgbRed: 1.000, green: 0.953, blue: 0.980, alpha: 1),
        ]) {
            gradient.draw(in: body, angle: -90)
        } else {
            NSColor.white.setFill()
            body.fill()
        }
        outline.setStroke()
        body.lineWidth = 2.0 * unit
        body.stroke()

        // 顶部夹子
        let clip = rounded(24.5, 50, 15, 7.5, 3.6)
        if let gradient = NSGradient(colors: [
            NSColor(srgbRed: 1.000, green: 0.886, blue: 0.604, alpha: 1),
            NSColor(srgbRed: 1.000, green: 0.761, blue: 0.322, alpha: 1),
        ]) {
            gradient.draw(in: clip, angle: -90)
        } else {
            sticker.setFill()
            clip.fill()
        }
        NSColor(srgbRed: 0.722, green: 0.502, blue: 0.161, alpha: 0.30).setStroke()
        clip.lineWidth = 1.2 * unit
        clip.stroke()
        // 夹子高光
        let clipShine = NSBezierPath()
        clipShine.lineWidth = 1.1 * unit
        clipShine.lineCapStyle = .round
        NSColor.white.withAlphaComponent(0.7).setStroke()
        clipShine.move(to: point(27.5, 54.4))
        clipShine.line(to: point(30.2, 55.4))
        clipShine.stroke()

        // 眼睛
        if mood == .sleepy {
            eyeColor.setStroke()
            for cx in [CGFloat(26.8), CGFloat(37.2)] {
                let eye = NSBezierPath()
                eye.lineWidth = 1.7 * unit
                eye.lineCapStyle = .round
                eye.move(to: point(cx - 2.6, 34.8))
                eye.curve(to: point(cx + 2.6, 34.8),
                          controlPoint1: point(cx - 1.3, 37.0),
                          controlPoint2: point(cx + 1.3, 37.0))
                eye.stroke()
            }
        } else {
            eyeColor.setFill()
            for cx in [CGFloat(26.8), CGFloat(37.2)] {
                NSBezierPath(ovalIn: box(cx - 2.15, 33.0, 4.3, 5.2)).fill()
            }
            NSColor.white.setFill()
            NSBezierPath(ovalIn: box(27.0, 35.6, 1.35, 1.5)).fill()
            NSBezierPath(ovalIn: box(37.4, 35.6, 1.35, 1.5)).fill()
        }

        // 担心的时候加两条小眉毛
        if mood == .worried {
            eyeColor.setStroke()
            for (start, end) in [
                (point(24.2, 39.8), point(28.6, 40.8)),
                (point(35.4, 40.8), point(39.8, 39.8)),
            ] {
                let brow = NSBezierPath()
                brow.lineWidth = 1.4 * unit
                brow.lineCapStyle = .round
                brow.move(to: start)
                brow.line(to: end)
                brow.stroke()
            }
        }

        // 腮红
        blush.setFill()
        NSBezierPath(ovalIn: box(20.2, 31.2, 6.0, 3.3)).fill()
        NSBezierPath(ovalIn: box(37.8, 31.2, 6.0, 3.3)).fill()

        // 嘴
        eyeColor.setStroke()
        let mouth = NSBezierPath()
        mouth.lineWidth = 1.8 * unit
        mouth.lineCapStyle = .round
        switch mood {
        case .happy:
            mouth.move(to: point(28.3, 30.2))
            mouth.curve(to: point(35.7, 30.2),
                        controlPoint1: point(30.4, 26.4),
                        controlPoint2: point(33.6, 26.4))
            mouth.stroke()
        case .worried:
            mouth.move(to: point(29.4, 27.9))
            mouth.curve(to: point(34.6, 27.9),
                        controlPoint1: point(31.2, 30.3),
                        controlPoint2: point(32.8, 30.3))
            mouth.stroke()
        case .sleepy:
            eyeColor.setFill()
            NSBezierPath(ovalIn: box(30.9, 27.9, 2.6, 3.1)).fill()
        }

        // 身上的小星星贴纸
        let star = starPath(center: point(43.2, 16.8), radius: 3.4 * unit, innerRatio: 0.42)
        sticker.setFill()
        star.fill()
        NSColor(srgbRed: 0.722, green: 0.502, blue: 0.161, alpha: 0.25).setStroke()
        star.lineWidth = 1.0 * unit
        star.stroke()

        // 四周的闪光
        let sparkleButter = starPath(center: point(54.6, 50.6), radius: 4.0 * unit, innerRatio: 0.3)
        sticker.setFill()
        sparkleButter.fill()

        let sparkleMint = starPath(center: point(8.8, 46.0), radius: 2.6 * unit, innerRatio: 0.3)
        Theme.mint.setFill()
        sparkleMint.fill()

        let dot = NSBezierPath(ovalIn: box(51.6, 11.2, 2.6, 2.6))
        NSColor(srgbRed: 0.643, green: 0.576, blue: 1.000, alpha: 0.8).setFill()
        dot.fill()
    }

    private static func starPath(center: NSPoint, radius: CGFloat, innerRatio: CGFloat) -> NSBezierPath {
        let path = NSBezierPath()
        let inner = radius * innerRatio
        for index in 0..<8 {
            let angle = CGFloat(index) * .pi / 4 - .pi / 2
            let length = index.isMultiple(of: 2) ? radius : inner
            let pt = NSPoint(x: center.x + cos(angle) * length,
                             y: center.y + sin(angle) * length)
            if index == 0 { path.move(to: pt) } else { path.line(to: pt) }
        }
        path.close()
        return path
    }
}
