import Foundation

/// Everything the program says about this device, its account and the other devices.
public struct AppState: Codable, Equatable, Sendable {
    public enum Phase: String, Codable, Sendable { case welcome, signin, approve, check, ready, removed }

    public struct This: Codable, Equatable, Sendable {
        @Or public var id: String
        @Or public var name: String
        @Or public var kind: String
    }
    public struct Notice: Codable, Equatable, Sendable {
        @Or public var about: String
        @Or public var text: String
    }
    public struct Server: Codable, Equatable, Sendable {
        @Or public var address: String
        /// Not the one this app comes with.
        @Or public var own: Bool
        @Or public var `default`: Bool
        /// google, apple, password. Nil until the server has answered.
        public var providers: [String]?
        @Or public var error: String
        @Or public var help: String
    }
    public struct SignIn: Codable, Equatable, Sendable {
        @Or public var url: String
        @Or public var error: String
        @Or public var declined: Bool
    }
    public struct Approval: Codable, Equatable, Sendable {
        /// The six digits to type on the other device.
        @Or public var code: String
        @Or public var error: String
        /// What the person has to answer: "confirm" or "again".
        @Or public var ask: String
        /// connect, device, or code when only the recovery code helps.
        @Or public var waiting: String
        /// A page of the server where this device can be let in.
        @Or public var at: String
    }
    public struct Plan: Codable, Equatable, Sendable {
        /// trial, active, past_due, ended or self_hosted
        @Or public var state: String
        public var until: Date?
    }
    /// What went through the server this month, in bytes. No limit is 0.
    public struct Relay: Codable, Equatable, Sendable {
        @Or public var used: Int64
        @Or public var limit: Int64
    }
    public struct Account: Codable, Equatable, Sendable {
        @Or public var email: String
        @Or public var provider: String
        @Or public var manager: Bool
        @Or public var lastManager: Bool
        @Or public var recoverySaved: Bool
        @Or public var recoveryExists: Bool
        /// Why it is time for another recovery code: used or gone.
        @Or public var newCode: String
        @Or public var url: String
        public var plan: Plan?
        public var relay: Relay?
    }
    public struct Join: Codable, Equatable, Identifiable, Sendable {
        public var id: String
        @Or public var kind: String
        public var created: Date
        @Or public var ip: String
    }
    public struct Drive: Codable, Equatable, Sendable {
        @Or public var available: Bool
        @Or public var on: Bool
        @Or public var path: String
        @Or public var error: String
        @Or public var pending: Int
        @Or public var failed: Int
    }

    @Or public var version: String
    @Or public var platform: String
    @Or public var online: Bool
    public var phase: Phase
    @Or public var leaving: Bool
    @Many public var alerts: [Notice]
    public var device: This
    public var server: Server
    public var signin: SignIn?
    public var approve: Approval
    public var account: Account
    @Many public var devices: [Device]
    @Many public var joins: [Join]
    @Many public var folders: [SharedFolder]
    public var drive: Drive?
}

public struct Device: Codable, Hashable, Identifiable, Sendable {
    public enum Kind: String, Codable, Sendable {
        case windows, mac, linux, nas, android, ios, web, other
        public init(from d: any Decoder) throws { self = Self(rawValue: try d.singleValueContainer().decode(String.self)) ?? .other }
        /// Phones open files but don't serve any yet.
        public var hasFiles: Bool { ![.android, .ios, .web].contains(self) }
    }
    public enum Link: String, Codable, Sendable {
        /// ready: it is on, and the way there isn't known yet.
        case this, home, tailscale, vpn, direct, relay, ready, offline
        public init(from d: any Decoder) throws { self = Self(rawValue: try d.singleValueContainer().decode(String.self)) ?? .ready }
    }

    public var id: String
    @Or public var name: String
    public var kind: Kind
    @Or public var manager: Bool
    @Or public var this: Bool
    @Or public var online: Bool
    public var link: Link
    /// The server it is reached through is behind Cloudflare.
    @Or public var cloudflare: Bool
    public var lastSeen: Date?
    @Or public var folders: Int
    public var free: Int64?
    public var total: Int64?
}

extension AppState {
    /// The app's own server goes by its name, any other one by its address.
    public var through: String { "Through \(server.own && !server.address.isEmpty ? server.address : "Netspline Connect")" }

    /// How a device is connected, nothing while that isn't known.
    public func way(_ d: Device) -> String {
        switch d.link {
        case .home: "Home network"
        case .tailscale: "Tailscale"
        case .vpn: "VPN"
        case .direct: "Direct"
        case .relay: d.cloudflare ? "Cloudflare" : through
        case .this, .ready, .offline: ""
        }
    }

    /// The NAS that runs the account, where the server is one. On the app's own server a NAS can
    /// be the first of the devices too, and runs nothing.
    public var host: Device? { server.own ? devices.first { $0.kind == .nas && $0.manager } : nil }

    /// Where accounts to sign in with, the recovery email, the authenticator app and passwords
    /// are set: always in the browser, on the server.
    public var page: (title: String, url: URL)? {
        guard !account.url.isEmpty, let u = URL(string: account.url) else { return nil } // a NAS goes on from there to its settings
        return (host.map { "All Settings of \($0.name)" } ?? "Account Page", u)
    }
    /// A username on someone's NAS is theirs to delete.
    public var deleting: URL? { host == nil && !account.url.isEmpty ? URL(string: account.url + "#delete") : nil }

    /// The same where there is only room for a word.
    public func shortWay(_ d: Device) -> String {
        d.link == .home ? "Home" : d.link == .relay && !d.cloudflare ? "Via server" : way(d)
    }
}

/// A folder of this computer that the other devices see.
public struct SharedFolder: Codable, Hashable, Identifiable, Sendable {
    public var id: String { name }
    public var name: String
    @Or public var path: String
    @Or public var ok: Bool
    @Or public var files: Int64
    @Or public var bytes: Int64
}

/// What is chosen from on this computer.
public struct Place: Codable, Hashable, Identifiable, Sendable {
    public var id: String { path }
    @Or public var name: String
    @Or public var path: String
    public init(name: String, path: String) { (_name, _path) = (Or(wrappedValue: name), Or(wrappedValue: path)) }
}

public struct Browsed: Codable, Sendable {
    @Or public var path: String
    @Or public var parent: String
    @Many public var places: [Place]
    @Many public var dirs: [Place]
    @Many public var files: [Place]
}

/// An edit made in the drive that its device doesn't have yet.
public struct Outgoing: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    /// The device, then the path on it.
    @Or public var path: String
    @Or public var size: Int64
    @Or public var mtime: Int64
    @Or public var sent: Int64
    /// writing, waiting, sending or failed
    @Or public var state: String
    @Or public var error: String
    public var changed: Date { Date(timeIntervalSince1970: Double(mtime) / 1000) }
    public var name: String { path.split(separator: "/").last.map(String.init) ?? "" }
    public var device: String { path.split(separator: "/").first.map(String.init) ?? "" }
    public var place: String { path.split(separator: "/").dropLast().joined(separator: " / ") }
}

public struct Invitation: Codable, Sendable {
    public var code: String
    public var expires: Date
    /// A data: address with a picture of the QR code.
    @Or public var qr: String
}

public enum ApprovalAnswer: String, Codable, Sendable { case yes, no, again }

extension Netspline {
    public func state() async throws -> AppState { try await call("GET", "/api/app/state") }

    // MARK: signing in

    /// Gives the page to open in the system's sheet. On iPhone and iPad it comes back with a
    /// link that goes to `signedIn`; on the Mac the browser tells the program itself.
    public func signIn(with provider: String = "") async throws -> URL {
        struct Said: Codable { var url: URL }
        return try await call("POST", "/api/app/signin", body: ["provider": provider], as: Said.self).url
    }
    public func signedIn(_ link: URL) async throws { try await act("POST", "/api/app/signin/back", body: ["url": link.absoluteString]) }
    public func cancelSignIn() async throws { try await act("DELETE", "/api/app/signin") }
    public func useServer(_ address: String) async throws { try await act("PUT", "/api/app/server", body: ["address": address]) }
    public func useDefaultServer() async throws { try await act("DELETE", "/api/app/server") }
    public func join(code: String) async throws { try await act("POST", "/api/app/join", body: ["code": code]) }
    public func recover(code: String) async throws { try await act("POST", "/api/app/recover", body: ["code": code]) }
    public func startOver() async throws { try await act("POST", "/api/app/startover") }
    public func answer(_ a: ApprovalAnswer) async throws { try await act("POST", "/api/app/approval", body: ["answer": a]) }
    /// After a recovery: these other devices are the person's own.
    public func checked(devices: [String]) async throws { try await act("POST", "/api/app/check", body: ["devices": devices]) }
    /// Fails with the code "last_manager" when nobody could let this person back in.
    public func signOut(evenIfLast: Bool = false) async throws { try await act("POST", "/api/app/signout", body: ["last_manager": evenIfLast]) }

    // MARK: devices

    public func openJoin(_ id: String) async throws { try await act("POST", "/api/app/joins/\(id)/open") }
    public func approve(_ id: String, digits: String) async throws { try await act("POST", "/api/app/joins/\(id)/approve", body: ["code": digits]) }
    public func deny(_ id: String) async throws { try await act("DELETE", "/api/app/joins/\(id)") }
    public func invite(hours: Int = 1) async throws -> Invitation { try await call("POST", "/api/app/invites", body: ["hours": hours]) }
    public func rename(to name: String) async throws { try await act("PATCH", "/api/app/device", body: ["name": name]) }
    public func removeDevice(_ id: String) async throws { try await act("DELETE", "/api/app/devices/\(Request.escaped(id))") }
    public func newRecoveryCode() async throws -> String { try await call("POST", "/api/app/recovery", as: [String: String].self)["code"] ?? "" }
    public func recoveryCodeSaved() async throws { try await act("POST", "/api/app/recovery/saved") }
    public func dismissNotice() async throws { try await act("DELETE", "/api/app/notice") }

    // MARK: what this computer shares, and what else only a Mac has

    public func browse(_ path: String = "", files: Bool = false) async throws -> Browsed {
        try await call("GET", "/api/app/browse", query: [("path", path), ("files", files ? "1" : nil)])
    }
    public func share(folder: URL) async throws { try await act("POST", "/api/app/folders", body: ["path": folder.path(percentEncoded: false)]) }
    public func stopSharing(folder name: String) async throws { try await act("DELETE", "/api/app/folders/\(Request.escaped(name))") }
    public func setDrive(_ on: Bool) async throws { try await act("POST", "/api/app/drive", body: ["on": on]) }
    public func driveOutbox() async throws -> [Outgoing] { try await call("GET", "/api/app/drive/outbox") }
    /// retry, save (to Downloads) or discard
    public func settleDrive(_ id: String, _ action: String) async throws { try await act("POST", "/api/app/drive/outbox/\(Request.escaped(id))", body: ["action": action]) }
}
