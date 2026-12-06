import Cocoa

/// 图片预览：支持触控板捏合、按钮缩放、双击切换。
///
/// 用 NSScrollView 的 magnification 而不是自己去算 transform：
/// 捏合、滚动条、可见区域裁剪都由系统处理，行为更接近「预览」App。
final class ImagePreviewView: NSView {

    private let scroll = NSScrollView()
    private let imageView = DoubleClickImageView()
    private let toolbar = NSView()

    private let minusButton = NSButton()
    private let plusButton = NSButton()
    private let fitButton = NSButton()
    private let actualButton = NSButton()
    private let zoomLabel = NSTextField(labelWithString: "100%")
    private let hintLabel = NSTextField(labelWithString: "双指缩放 · 双击 1:1")

    private let image: NSImage
    private var didInitialFit = false
    private var fitMagnification: CGFloat = 1
    private var userZoomed = false

    private let toolbarHeight: CGFloat = 38

    init(image: NSImage) {
        self.image = image
        super.init(frame: .zero)
        build()
    }

    required init?(coder: NSCoder) { fatalError("not supported") }

    deinit {
        NotificationCenter.default.removeObserver(self)
    }

    // MARK: - 构建

    private func build() {
        wantsLayer = true

        scroll.drawsBackground = false
        scroll.backgroundColor = .clear
        scroll.borderType = .noBorder
        scroll.focusRingType = .none
        scroll.allowsMagnification = true
        scroll.minMagnification = 0.02
        scroll.maxMagnification = 8
        scroll.hasHorizontalScroller = true
        scroll.hasVerticalScroller = true
        scroll.autohidesScrollers = true
        scroll.scrollerStyle = .overlay

        let clip = CenteringClipView()
        clip.drawsBackground = false
        clip.backgroundColor = .clear
        scroll.contentView = clip

        imageView.image = image
        imageView.imageScaling = .scaleNone
        imageView.frame = NSRect(origin: .zero, size: image.size)
        imageView.wantsLayer = true
        imageView.layer?.cornerRadius = 10
        imageView.layer?.masksToBounds = true
        imageView.onDoubleClick = { [weak self] in self?.toggleZoom() }
        scroll.documentView = imageView

        toolbar.wantsLayer = true
        configureButton(minusButton, title: "−", action: #selector(zoomOut))
        configureButton(plusButton, title: "+", action: #selector(zoomIn))
        configureButton(fitButton, title: "适应", action: #selector(fitToWindow))
        configureButton(actualButton, title: "1:1", action: #selector(actualSize))

        zoomLabel.font = .monospacedDigitSystemFont(ofSize: 10.5, weight: .medium)
        zoomLabel.textColor = .secondaryLabelColor
        zoomLabel.alignment = .center

        hintLabel.font = .systemFont(ofSize: 10, weight: .regular)
        hintLabel.textColor = .tertiaryLabelColor
        hintLabel.alignment = .right

        toolbar.addSubview(minusButton)
        toolbar.addSubview(plusButton)
        toolbar.addSubview(fitButton)
        toolbar.addSubview(actualButton)
        toolbar.addSubview(zoomLabel)
        toolbar.addSubview(hintLabel)

        addSubview(scroll)
        addSubview(toolbar)

        NotificationCenter.default.addObserver(
            self, selector: #selector(liveMagnifyStarted),
            name: NSScrollView.willStartLiveMagnifyNotification, object: scroll)
        NotificationCenter.default.addObserver(
            self, selector: #selector(liveMagnifyEnded),
            name: NSScrollView.didEndLiveMagnifyNotification, object: scroll)
    }

    private func configureButton(_ button: NSButton, title: String, action: Selector) {
        button.title = title
        button.target = self
        button.action = action
        button.isBordered = false
        button.bezelStyle = .inline
        button.font = .systemFont(ofSize: 13, weight: .medium)
        button.contentTintColor = Theme.accent
        button.wantsLayer = true
        button.layer?.cornerRadius = 8
        button.layer?.backgroundColor = Theme.accent.withAlphaComponent(0.10).cgColor
        button.focusRingType = .none
    }

    // MARK: - 布局

    override func layout() {
        super.layout()
        guard bounds.width > 2, bounds.height > toolbarHeight + 2 else { return }

        toolbar.frame = NSRect(x: 0, y: 0, width: bounds.width, height: toolbarHeight)
        scroll.frame = NSRect(x: 0, y: toolbarHeight, width: bounds.width,
                              height: bounds.height - toolbarHeight)
        layoutToolbar()

        scroll.layoutSubtreeIfNeeded()

        if !didInitialFit {
            didInitialFit = true
            applyFit()
        } else if !userZoomed {
            applyFit()
        } else {
            updateZoomLabel()
        }
    }

    private func layoutToolbar() {
        let h = toolbarHeight
        var x: CGFloat = 2
        let buttonHeight: CGFloat = 26
        let y = (h - buttonHeight) / 2

        minusButton.frame = NSRect(x: x, y: y, width: 28, height: buttonHeight)
        x += 31
        zoomLabel.frame = NSRect(x: x, y: (h - 16) / 2, width: 46, height: 16)
        x += 48
        plusButton.frame = NSRect(x: x, y: y, width: 28, height: buttonHeight)
        x += 34
        fitButton.frame = NSRect(x: x, y: y, width: 44, height: buttonHeight)
        x += 48
        actualButton.frame = NSRect(x: x, y: y, width: 44, height: buttonHeight)

        let hintWidth = min(190, max(0, toolbar.bounds.width - x - 60))
        hintLabel.frame = NSRect(x: toolbar.bounds.width - hintWidth - 4, y: (h - 15) / 2,
                                 width: hintWidth, height: 15)
    }

    // MARK: - 缩放

    private var clipSize: NSSize {
        let size = scroll.contentView.bounds.size
        return NSSize(width: max(size.width, 1), height: max(size.height, 1))
    }

    private func applyFit() {
        guard image.size.width > 0, image.size.height > 0 else { return }
        let clip = clipSize
        let fit = min(clip.width / image.size.width, clip.height / image.size.height, 1)
        fitMagnification = max(0.02, fit)
        userZoomed = false
        setMagnification(fitMagnification, centered: true)
    }

    private func setMagnification(_ value: CGFloat, centered: Bool) {
        let clamped = min(8, max(0.02, value))
        if centered {
            let center = NSPoint(x: scroll.contentView.bounds.midX,
                                 y: scroll.contentView.bounds.midY)
            scroll.setMagnification(clamped, centeredAt: center)
        } else {
            scroll.magnification = clamped
        }
        updateZoomLabel()
    }

    private func updateZoomLabel() {
        let percent = Int((scroll.magnification * 100).rounded())
        zoomLabel.stringValue = "\(percent)%"
        let atFit = abs(scroll.magnification - fitMagnification) < 0.01
        minusButton.isEnabled = scroll.magnification > 0.0201
        plusButton.isEnabled = scroll.magnification < 7.999
        fitButton.contentTintColor = atFit ? Theme.accent : .secondaryLabelColor
    }

    @objc private func zoomIn() {
        userZoomed = true
        setMagnification(scroll.magnification * 1.25, centered: true)
    }

    @objc private func zoomOut() {
        userZoomed = true
        setMagnification(scroll.magnification / 1.25, centered: true)
    }

    @objc private func fitToWindow() {
        applyFit()
    }

    @objc private func actualSize() {
        userZoomed = true
        setMagnification(1, centered: true)
    }

    private func toggleZoom() {
        if userZoomed {
            applyFit()
        } else {
            userZoomed = true
            setMagnification(max(1, fitMagnification * 2), centered: true)
        }
    }

    @objc private func liveMagnifyStarted() {
        userZoomed = true
    }

    @objc private func liveMagnifyEnded() {
        userZoomed = abs(scroll.magnification - fitMagnification) > 0.01
        updateZoomLabel()
    }
}

/// 文档视图比裁剪区小时保持居中，避免缩放后图片缩在左下角。
private final class CenteringClipView: NSClipView {
    override func constrainBoundsRect(_ proposedBounds: NSRect) -> NSRect {
        var rect = super.constrainBoundsRect(proposedBounds)
        guard let document = documentView else { return rect }

        if document.frame.width < rect.width {
            rect.origin.x = (document.frame.width - rect.width) / 2
        }
        if document.frame.height < rect.height {
            rect.origin.y = (document.frame.height - rect.height) / 2
        }
        return rect
    }
}

private final class DoubleClickImageView: NSImageView {
    var onDoubleClick: (() -> Void)?

    override func mouseDown(with event: NSEvent) {
        if event.clickCount == 2 {
            onDoubleClick?()
            return
        }
        super.mouseDown(with: event)
    }
}
