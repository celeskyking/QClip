import Foundation

/// 预览内容的实际形态。
///
/// 条目类型（`kind`）只有 text/link/file/image/note，视频和语音通常都是
/// `kind == "file"`。预览不能只看 `kind`，否则所有视频都会被当成文本、
/// 把二进制解码成乱码。这里优先看 MIME，扩展名只做兜底。
enum PreviewMediaKind {
    case image
    case video
    case audio
    case text
    case file

    var label: String {
        switch self {
        case .image: return "IMAGE"
        case .video: return "VIDEO"
        case .audio: return "AUDIO"
        case .text:  return "TEXT"
        case .file:  return "FILE"
        }
    }
}

private let videoExtensions: Set<String> = [
    "mp4", "m4v", "mov", "webm", "ogv", "avi", "mkv",
]
private let audioExtensions: Set<String> = [
    "mp3", "m4a", "aac", "wav", "aiff", "aif", "flac", "ogg", "opus",
]
private let imageExtensions: Set<String> = [
    "png", "jpg", "jpeg", "gif", "webp", "heic", "heif", "bmp", "tif", "tiff", "svg",
]

extension Item {
    var previewKind: PreviewMediaKind {
        let normalizedMIME = mime
            .split(separator: ";", maxSplits: 1, omittingEmptySubsequences: true)
            .first
            .map(String.init)?
            .trimmingCharacters(in: .whitespacesAndNewlines)
            .lowercased() ?? ""

        if normalizedMIME.hasPrefix("image/") { return .image }
        if normalizedMIME.hasPrefix("video/") { return .video }
        if normalizedMIME.hasPrefix("audio/") { return .audio }
        if kind == "image" { return .image }

        let ext = (title as NSString).pathExtension.lowercased()
        if videoExtensions.contains(ext) { return .video }
        if audioExtensions.contains(ext) { return .audio }
        if imageExtensions.contains(ext) { return .image }

        if normalizedMIME.hasPrefix("text/")
            || normalizedMIME == "application/json"
            || normalizedMIME == "application/xml" {
            return .text
        }
        if kind == "text" || kind == "link" || kind == "note" { return .text }
        return .file
    }
}
