import Foundation
import Security

/// 设备令牌与本地缓存密钥都存 macOS Keychain，而不是 UserDefaults。
///
/// 选择 `AfterFirstUnlockThisDeviceOnly`：
///   - App 在后台/登录后不需要解锁也能读；
///   - 不随 iCloud 钥匙串同步到其它设备；
///   - 设备迁移时不会被静默带走。
enum Keychain {
    private static let service = "ai.ctx.inbox"
    private static let account = "device-token"

    /// 自检/CI 用：避免无 GUI 的测试进程去碰真实 Keychain。
    private static var isDisabled: Bool {
        ProcessInfo.processInfo.environment["QCLIP_DISABLE_KEYCHAIN"] == "1"
    }

    static func read() -> String? {
        guard let data = readData(account: account) else { return nil }
        return String(data: data, encoding: .utf8)
    }

    @discardableResult
    static func write(_ value: String) -> Bool {
        writeData(Data(value.utf8), account: account, label: "QClip 设备令牌")
    }

    static func delete() {
        delete(account: account)
    }

    // MARK: - 通用数据项

    /// 本地缓存密钥等非令牌数据。
    static func readData(account: String) -> Data? {
        guard !isDisabled else { return nil }
        let query: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: account,
            kSecReturnData as String: true,
            kSecMatchLimit as String: kSecMatchLimitOne,
        ]
        var item: CFTypeRef?
        let status = SecItemCopyMatching(query as CFDictionary, &item)
        guard status == errSecSuccess, let data = item as? Data else { return nil }
        return data
    }

    @discardableResult
    static func writeData(_ data: Data, account: String, label: String) -> Bool {
        guard !isDisabled else { return false }
        let query: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: account,
        ]
        let updateStatus = SecItemUpdate(query as CFDictionary, [kSecValueData as String: data] as CFDictionary)
        if updateStatus == errSecSuccess { return true }
        guard updateStatus == errSecItemNotFound else { return false }

        var add = query
        add[kSecValueData as String] = data
        add[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly
        add[kSecAttrLabel as String] = label
        return SecItemAdd(add as CFDictionary, nil) == errSecSuccess
    }

    static func delete(account: String) {
        guard !isDisabled else { return }
        let query: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: account,
        ]
        SecItemDelete(query as CFDictionary)
    }
}
