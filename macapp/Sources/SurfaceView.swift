import Cocoa

/// 面板的底。
///
/// 不再用 NSVisualEffectView：vibrancy 会把窗口后面的桌面混进面板，
/// 浅色桌面上看起来就是"泛白"，而且在深色模式下也压不暗。
/// 这里用自己画的两段渐变 + 一圈很淡的描边，跟随系统外观切换。
final class SurfaceView: NSView {

    override var wantsUpdateLayer: Bool { false }

    override func draw(_ dirtyRect: NSRect) {
        super.draw(dirtyRect)

        let dark = effectiveAppearance.bestMatch(from: [.darkAqua, .aqua]) == .darkAqua
        let stroke = bounds.insetBy(dx: 0.75, dy: 0.75)
        let path = NSBezierPath(roundedRect: stroke,
                                xRadius: Theme.panelRadius - 1,
                                yRadius: Theme.panelRadius - 1)

        if let gradient = NSGradient(colors: Theme.surfaceGradient(isDark: dark)) {
            gradient.draw(in: path, angle: -90)
        } else {
            Theme.surface(isDark: dark).setFill()
            path.fill()
        }

        NSColor.separatorColor.withAlphaComponent(0.5).setStroke()
        path.lineWidth = 1.2
        path.stroke()
    }

    override func viewDidChangeEffectiveAppearance() {
        super.viewDidChangeEffectiveAppearance()
        needsDisplay = true
    }
}
