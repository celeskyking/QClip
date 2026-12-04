import Cocoa

/// 面板的底。
///
/// 不再用 NSVisualEffectView：vibrancy 会把窗口后面的桌面混进面板，
/// 浅色桌面上看起来就是"泛白"，而且在深色模式下也压不暗。
/// 这里直接取实色，并跟随系统外观切换（updateLayer 会在外观变化时被调用）。
final class SurfaceView: NSView {

    override var wantsUpdateLayer: Bool { true }

    override func updateLayer() {
        let dark = effectiveAppearance.bestMatch(from: [.darkAqua, .aqua]) == .darkAqua
        layer?.backgroundColor = Theme.surface(isDark: dark).cgColor
        layer?.borderColor = NSColor.separatorColor.withAlphaComponent(0.65).cgColor
    }
}
