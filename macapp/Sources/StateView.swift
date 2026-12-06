import Cocoa

/// 空状态 / 加载中 / 出错，共用一套排版。
///
/// 这类画面最容易被忽略，而它恰恰决定了"这像不像一个产品"：
/// 一个没有任何提示的空白面板，用户会以为坏了。
/// 现在空状态会请出 Q 宝，根据场景换成开心 / 想睡 / 担心的表情。
final class StateView: NSView {

    private let iconView = NSImageView()
    private let mascotView = NSImageView()
    private let titleLabel = NSTextField(labelWithString: "")
    private let subtitleLabel = NSTextField(wrappingLabelWithString: "")
    private let actionButton = NSButton()
    private var action: (() -> Void)?
    private let showsMascot: Bool

    init(symbol: String = "", mood: MascotMood? = nil, title: String, subtitle: String,
         actionTitle: String? = nil, action: (() -> Void)? = nil) {
        self.showsMascot = mood != nil
        self.action = action
        super.init(frame: .zero)

        if let mood {
            mascotView.image = Mascot.image(mood: mood, size: 78)
            mascotView.imageScaling = .scaleProportionallyUpOrDown
            addSubview(mascotView)
        }

        iconView.image = NSImage(systemSymbolName: symbol, accessibilityDescription: nil)?
            .withSymbolConfiguration(.init(pointSize: 28, weight: .regular))
        iconView.contentTintColor = .tertiaryLabelColor
        iconView.imageScaling = .scaleProportionallyUpOrDown
        iconView.isHidden = showsMascot
        addSubview(iconView)

        titleLabel.stringValue = title
        titleLabel.font = .systemFont(ofSize: 15, weight: .semibold)
        titleLabel.textColor = .secondaryLabelColor
        titleLabel.alignment = .center
        addSubview(titleLabel)

        subtitleLabel.stringValue = subtitle
        subtitleLabel.font = .systemFont(ofSize: 11.5)
        subtitleLabel.textColor = .tertiaryLabelColor
        subtitleLabel.alignment = .center
        subtitleLabel.maximumNumberOfLines = 0
        addSubview(subtitleLabel)

        if let actionTitle, action != nil {
            actionButton.title = actionTitle
            actionButton.bezelStyle = .rounded
            actionButton.controlSize = .small
            actionButton.font = .systemFont(ofSize: 12, weight: .medium)
            actionButton.target = self
            actionButton.action = #selector(fire)
            addSubview(actionButton)
        } else {
            actionButton.isHidden = true
        }
    }

    required init?(coder: NSCoder) { fatalError("not supported") }

    @objc private func fire() {
        action?()
    }

    override func layout() {
        super.layout()
        let width = bounds.width
        let centerX = width / 2

        let iconY = bounds.height / 2 + (showsMascot ? 44 : 34)
        let iconSize: CGFloat = showsMascot ? 78 : 32
        mascotView.frame = NSRect(x: centerX - iconSize / 2, y: iconY,
                                  width: iconSize, height: iconSize)
        iconView.frame = NSRect(x: centerX - 16, y: iconY + 1, width: 32, height: 32)

        titleLabel.frame = NSRect(x: 40, y: iconY - 36, width: width - 80, height: 20)

        let textWidth = min(width - 96, 360)
        let subHeight = subtitleLabel.sizeThatFits(NSSize(width: textWidth, height: 200)).height
        subtitleLabel.frame = NSRect(x: centerX - textWidth / 2, y: iconY - 40 - subHeight,
                                     width: textWidth, height: subHeight)

        if !actionButton.isHidden {
            actionButton.frame = NSRect(x: centerX - 52, y: subtitleLabel.frame.minY - 42,
                                        width: 104, height: 26)
        }
    }
}
