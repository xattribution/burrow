import Foundation
import Security
import NetsplineKit

/// Where the key is kept that makes this device one of the account's.
public protocol KeyKeeper: Sendable {
    func load() throws -> Data?
    /// nil forgets it.
    func save(_ key: Data?) throws
}

/// The Keychain, on this device only and never in a backup. It can be read while the screen
/// is locked, once it was unlocked after a restart, so that photos go on being sent.
public struct Keychain: KeyKeeper {
    private let item: String
    public init(item: String = "com.netspline.device") { self.item = item }

    private var query: [CFString: Any] { [kSecClass: kSecClassGenericPassword, kSecAttrService: item, kSecAttrAccount: "device", kSecUseDataProtectionKeychain: true] }

    public func load() throws -> Data? {
        var q = query, found: CFTypeRef?
        q[kSecReturnData] = true
        switch SecItemCopyMatching(q as CFDictionary, &found) {
        case errSecSuccess: return found as? Data
        case errSecItemNotFound: return nil
        case let s: throw Self.wrong(s)
        }
    }

    public func save(_ key: Data?) throws {
        guard let key else {
            let s = SecItemDelete(query as CFDictionary)
            guard s == errSecSuccess || s == errSecItemNotFound else { throw Self.wrong(s) }
            return
        }
        var s = SecItemUpdate(query as CFDictionary, [kSecValueData: key] as CFDictionary)
        if s == errSecItemNotFound {
            var q = query
            q[kSecValueData] = key
            q[kSecAttrAccessible] = kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly
            s = SecItemAdd(q as CFDictionary, nil)
        }
        guard s == errSecSuccess else { throw Self.wrong(s) }
    }

    private static func wrong(_ s: OSStatus) -> NetsplineError {
        NetsplineError(SecCopyErrorMessageString(s, nil) as String? ?? "The Keychain didn’t answer (\(s))")
    }
}
