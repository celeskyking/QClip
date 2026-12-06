import AVFoundation
import Cocoa

/// 语音 / 音频预览。
///
/// AVAudioPlayer 能直接从 Data 播放，不像 AVPlayer 那样必须先落盘；
/// 这里做一条紧凑的播放条，避免 AVPlayerView 给音频显示一大块黑屏。
final class AudioPreviewView: NSView, AVAudioPlayerDelegate {

    private let player: AVAudioPlayer
    private let card = NSView()
    private let iconTile = NSView()
    private let iconView = NSImageView()
    private let titleLabel = NSTextField(labelWithString: "")
    private let metaLabel = NSTextField(labelWithString: "")
    private let playButton = NSButton()
    private let slider = ScrubSlider()
    private let timeLabel = NSTextField(labelWithString: "0:00 / 0:00")

    private var timer: Timer?
    private var isScrubbing = false

    init?(item: Item, data: Data) {
        guard !data.isEmpty, let player = try? AVAudioPlayer(data: data) else { return nil }
        self.player = player
        super.init(frame: .zero)

        player.delegate = self
        player.prepareToPlay()
        build(item: item)
        player.play()
        updatePlayButton()
        startTimer()
    }

    required init?(coder: NSCoder) { fatalError("not supported") }

    deinit {
        timer?.invalidate()
        player.stop()
        player.delegate = nil
    }

    // MARK: - 构建

    private func build(item: Item) {
        wantsLayer = true

        card.wantsLayer = true
        card.layer?.cornerRadius = 20
        card.layer?.borderWidth = 1
        addSubview(card)

        iconTile.wantsLayer = true
        iconTile.layer?.cornerRadius = 14
        iconView.image = NSImage(systemSymbolName: "waveform", accessibilityDescription: "音频")
        iconView.contentTintColor = Theme.accent
        iconView.imageScaling = .scaleProportionallyDown
        iconTile.addSubview(iconView)
        card.addSubview(iconTile)

        titleLabel.stringValue = item.title.isEmpty ? "语音" : item.title
        titleLabel.font = .systemFont(ofSize: 15, weight: .semibold)
        titleLabel.lineBreakMode = .byTruncatingTail
        card.addSubview(titleLabel)

        metaLabel.stringValue = "\(item.mime.isEmpty ? item.previewKind.label : item.mime)  ·  \(Item.humanBytes(item.bytes))"
        metaLabel.font = .systemFont(ofSize: 11)
        metaLabel.textColor = .secondaryLabelColor
        metaLabel.lineBreakMode = .byTruncatingTail
        card.addSubview(metaLabel)

        playButton.isBordered = false
        playButton.bezelStyle = .inline
        playButton.image = NSImage(systemSymbolName: "play.fill", accessibilityDescription: "播放")
        playButton.imageScaling = .scaleProportionallyDown
        playButton.contentTintColor = .white
        playButton.target = self
        playButton.action = #selector(togglePlayback)
        playButton.wantsLayer = true
        playButton.layer?.cornerRadius = 20
        playButton.focusRingType = .none
        playButton.setAccessibilityLabel("播放")
        card.addSubview(playButton)

        slider.minValue = 0
        slider.maxValue = 1
        slider.doubleValue = 0
        slider.isContinuous = true
        slider.controlSize = .small
        slider.target = self
        slider.action = #selector(sliderChanged)
        slider.onDragChanged = { [weak self] dragging in
            self?.isScrubbing = dragging
        }
        card.addSubview(slider)

        timeLabel.font = .monospacedDigitSystemFont(ofSize: 10.5, weight: .regular)
        timeLabel.textColor = .secondaryLabelColor
        timeLabel.alignment = .right
        card.addSubview(timeLabel)

        applyTheme()
        updateTimeLabel()
    }

    // MARK: - 布局

    override func layout() {
        super.layout()
        guard bounds.width > 2, bounds.height > 2 else { return }

        let cardWidth = min(440, max(300, bounds.width - 56))
        let cardHeight: CGFloat = 172
        card.frame = NSRect(x: (bounds.width - cardWidth) / 2,
                            y: (bounds.height - cardHeight) / 2,
                            width: cardWidth, height: cardHeight)

        iconTile.frame = NSRect(x: 20, y: cardHeight - 66, width: 46, height: 46)
        iconView.frame = iconTile.bounds.insetBy(dx: 9, dy: 9)
        titleLabel.frame = NSRect(x: 80, y: cardHeight - 50, width: cardWidth - 100, height: 20)
        metaLabel.frame = NSRect(x: 80, y: cardHeight - 70, width: cardWidth - 100, height: 16)

        playButton.frame = NSRect(x: 20, y: 24, width: 40, height: 40)
        slider.frame = NSRect(x: 76, y: 34, width: max(80, cardWidth - 76 - 100), height: 22)
        timeLabel.frame = NSRect(x: cardWidth - 96, y: 37, width: 80, height: 16)
    }

    override func viewDidChangeEffectiveAppearance() {
        super.viewDidChangeEffectiveAppearance()
        applyTheme()
    }

    private func applyTheme() {
        let dark = effectiveAppearance.bestMatch(from: [.darkAqua, .aqua]) == .darkAqua
        card.layer?.backgroundColor = Theme.surface(isDark: dark).cgColor
        card.layer?.borderColor = NSColor.separatorColor.withAlphaComponent(0.28).cgColor
        iconTile.layer?.backgroundColor = Theme.accent.withAlphaComponent(dark ? 0.22 : 0.12).cgColor
        playButton.layer?.backgroundColor = Theme.accent.cgColor
    }

    // MARK: - 播放

    private var duration: Double {
        let value = player.duration
        return value.isFinite && value > 0 ? value : 0
    }

    @objc private func togglePlayback() {
        if player.isPlaying {
            player.pause()
        } else {
            if duration > 0, player.currentTime >= duration - 0.05 {
                player.currentTime = 0
            }
            player.play()
            startTimer()
        }
        updatePlayButton()
        updateTimeLabel()
    }

    @objc private func sliderChanged() {
        player.currentTime = min(max(0, slider.doubleValue), duration > 0 ? duration : slider.doubleValue)
        updateTimeLabel()
    }

    private func startTimer() {
        guard timer == nil else { return }
        let timer = Timer(timeInterval: 0.25, repeats: true) { [weak self] _ in
            self?.tick()
        }
        RunLoop.main.add(timer, forMode: .common)
        self.timer = timer
    }

    private func tick() {
        if duration > 0, slider.maxValue != duration {
            slider.maxValue = duration
        }
        if !isScrubbing {
            slider.doubleValue = min(max(0, player.currentTime), max(slider.maxValue, 0.01))
            updateTimeLabel()
        }
        updatePlayButton()
    }

    private func updatePlayButton() {
        let playing = player.isPlaying
        playButton.image = NSImage(
            systemSymbolName: playing ? "pause.fill" : "play.fill",
            accessibilityDescription: playing ? "暂停" : "播放")
        playButton.setAccessibilityLabel(playing ? "暂停" : "播放")
    }

    private func updateTimeLabel() {
        let total = duration
        timeLabel.stringValue = "\(format(player.currentTime)) / \(format(total, rounded: true))"
        if total > 0, slider.maxValue != total {
            slider.maxValue = total
        }
    }

    private func format(_ seconds: Double, rounded: Bool = false) -> String {
        guard seconds.isFinite, seconds >= 0 else { return "0:00" }
        let total = Int(rounded ? seconds.rounded() : seconds.rounded(.down))
        return String(format: "%d:%02d", total / 60, total % 60)
    }

    func audioPlayerDidFinishPlaying(_ player: AVAudioPlayer, successfully flag: Bool) {
        updatePlayButton()
        updateTimeLabel()
        slider.doubleValue = duration
    }
}

/// NSSlider 默认只在松手时给一次 action；这里把拖动状态告诉播放器，
/// 避免进度定时器在用户拖拽时把滑块抢回去。
private final class ScrubSlider: NSSlider {
    var onDragChanged: ((Bool) -> Void)?

    override func mouseDown(with event: NSEvent) {
        onDragChanged?(true)
        super.mouseDown(with: event)
        onDragChanged?(false)
    }
}
