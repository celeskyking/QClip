import Cocoa
import CryptoKit
import UniformTypeIdentifiers

/// 剪贴板里的"非文本"内容：图片与文件。
///
/// 之前只读 `pb.string(forType: .string)`，所以复制图片/文件完全不会入库——
/// 这是漏功能，不是配置问题。
enum ClipboardCapture {

    enum Payload {
        case text(String)
        case image(data: Data, mime: String, name: String)
        case file(url: URL)
    }

    /// 从当前剪贴板取出可捕获内容（图片 > 文件 > 文本）。
    static func payload(from pb: NSPasteboard) -> Payload? {
        if let png = pngData(from: pb) {
            return .image(data: png, mime: "image/png", name: defaultName(pb, ext: "png"))
        }
        if let urls = pb.readObjects(forClasses: [NSURL.self],
                                     options: [.urlReadingFileURLsOnly: true]) as? [URL],
           let url = urls.first {
            return .file(url: url)
        }
        if let text = pb.string(forType: .string), !text.isEmpty {
            return .text(text)
        }
        return nil
    }

    /// 优先取 PNG；只有 TIFF 时转成 PNG（TIFF 体积大，上传不划算）。
    static func pngData(from pb: NSPasteboard) -> Data? {
        if let png = pb.data(forType: .png) { return png }
        guard let tiff = pb.data(forType: .tiff),
              let rep = NSBitmapImageRep(data: tiff) else { return nil }
        return rep.representation(using: .png, properties: [:])
    }

    static func defaultName(_ pb: NSPasteboard, ext: String) -> String {
        let f = DateFormatter()
        f.dateFormat = "MM-dd HH.mm"
        return "剪贴板图片 \(f.string(from: Date())).\(ext)"
    }
}

/// 把二进制内容加密后上传到服务器。
///
/// 与 CLI 保持一致：客户端生成 CEK、用 AES-GCM 加密（AAD 绑定 item id），
/// 服务器只接收密文 + 被 DEK 包裹的 CEK，永远不接触明文文件。
enum EncryptedUpload {

    struct Failure: LocalizedError {
        let message: String
        var errorDescription: String? { message }
    }

    static func upload(data: Data, mime: String, title: String, kind: String,
                       completion: @escaping (Result<Item, Error>) -> Void) {
        let itemID = UUID().uuidString.lowercased()

        // 客户端生成 256 位 CEK；Swift 的 combined 表示正好是 nonce||密文||tag，
        // 与 Go 端 envelope.Open 的格式一致，AAD 绑定 item id 防止密文被搬移。
        let key = SymmetricKey(size: .bits256)
        var cek = key.withUnsafeBytes { Data($0) }

        let ciphertext: Data
        do {
            let box = try AES.GCM.seal(data, using: key, authenticating: Data(itemID.utf8))
            guard let combined = box.combined else {
                completion(.failure(Failure(message: "加密结果为空")))
                return
            }
            ciphertext = combined
        } catch {
            completion(.failure(error))
            return
        }

        let sha = SHA256.hash(data: ciphertext).map { String(format: "%02x", $0) }.joined()

        CtxClient.shared.uploadBlob(ciphertext) { result in
            switch result {
            case .failure(let error):
                completion(.failure(error))
            case .success(let blobKey):
                let cekB64 = cek.base64EncodedString()
                cek.resetBytes(in: 0..<cek.count)
                CtxClient.shared.createEncryptedItem(
                    id: itemID, kind: kind, title: title, mime: mime,
                    cek: cekB64, sha256: sha, bytes: ciphertext.count, blobKey: blobKey
                ) { createResult in
                    switch createResult {
                    case .success(let item):
                        LocalCache.shared.storeContent(id: item.id, data: data, mime: mime)
                        completion(.success(item))
                    case .failure(let error):
                        completion(.failure(error))
                    }
                }
            }
        }
    }
}
