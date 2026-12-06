import AVKit
import UniformTypeIdentifiers

/// 视频预览：AVPlayerView 自带播放、进度条、音量和全屏。
///
/// AVPlayer 只能从 URL 播放，而条目内容是解密后的 Data；这里按条目的
/// 扩展名（必要时按 MIME）落一个临时文件，预览关闭时删掉。
final class VideoPreviewView: NSView {

    private let playerView = AVPlayerView()
    private var player: AVPlayer?
    private var tempURL: URL?

    init?(item: Item, data: Data) {
        guard !data.isEmpty else { return nil }
        guard let url = Self.writeTemporaryFile(item: item, data: data) else { return nil }

        super.init(frame: .zero)

        tempURL = url
        wantsLayer = true

        let player = AVPlayer(url: url)
        self.player = player

        playerView.player = player
        playerView.controlsStyle = .inline
        playerView.videoGravity = .resizeAspect
        playerView.showsFrameSteppingButtons = true
        playerView.showsFullScreenToggleButton = true
        playerView.allowsPictureInPicturePlayback = true
        playerView.frame = bounds
        playerView.autoresizingMask = [.width, .height]
        addSubview(playerView)

        // 停在第一帧，等用户自己按播放：预览不等于要立刻出声。
        player.seek(to: .zero)
    }

    required init?(coder: NSCoder) { fatalError("not supported") }

    override func layout() {
        super.layout()
        playerView.frame = bounds
    }

    deinit {
        player?.pause()
        playerView.player = nil
        player = nil
        if let tempURL {
            try? FileManager.default.removeItem(at: tempURL)
        }
    }

    private static func writeTemporaryFile(item: Item, data: Data) -> URL? {
        let dir = FileManager.default.temporaryDirectory
            .appendingPathComponent("qclip-preview", isDirectory: true)
        do {
            try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        } catch {
            return nil
        }

        var ext = (item.title as NSString).pathExtension.lowercased()
        if ext.isEmpty, let uti = UTType(mimeType: item.mime) {
            ext = uti.preferredFilenameExtension ?? ""
        }
        if ext.isEmpty {
            ext = "mp4"
        }

        let url = dir.appendingPathComponent(UUID().uuidString)
            .appendingPathExtension(ext)
        do {
            try data.write(to: url, options: .atomic)
            return url
        } catch {
            return nil
        }
    }
}
