import Foundation

/// A copy between devices, or files on their way from here.
public struct Copy: Codable, Hashable, Identifiable, Sendable {
    public enum State: String, Codable, Sendable {
        case queued, counting, copying, waiting, paused, done, failed, canceled, other
        public init(from d: any Decoder) throws { self = Self(rawValue: try d.singleValueContainer().decode(String.self)) ?? .other }
    }
    public struct Problem: Codable, Hashable, Sendable {
        @Or public var path: String
        @Or public var error: String
    }
    public var id: String
    @Or public var from: String
    @Or public var to: String
    /// Empty for this device, "file" for one of its own files outside the shared folders.
    @Or public var fromDevice: String
    @Or public var toDevice: String
    public var state: State
    /// The device it waits for.
    @Or public var away: String
    @Or public var total: Int64
    @Or public var done: Int64
    @Or public var files: Int
    @Or public var filesDone: Int
    @Or public var speed: Int64
    @Or public var link: String
    @Or public var error: String
    @Many public var problems: [Problem]
    public var started: Date
    public var ended: Date?

    public var name: String { String(to.split(separator: "/").last ?? "") }
    public var running: Bool { ended == nil && state != .paused }
}

/// Files sent to someone else's code.
public struct Sending: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    @Many public var names: [String]
    @Or public var count: Int
    @Or public var who: String
    @Or public var to: String
    @Or public var phase: String
    @Or public var files: Int
    @Or public var filesDone: Int
    @Or public var bytes: Int64
    @Or public var bytesDone: Int64
    @Or public var speed: Double
    @Or public var left: Int64
    @Or public var paused: String
    @Or public var waiting: String
    @Or public var error: String
    public var began: Date
    public var ended: Date
}

extension Netspline {
    private struct At: Codable { var device: String; var path: String }
    private struct Start: Codable { var from: At; var to: At; var more = false }

    private func start(_ from: At, _ to: At, more: Bool) async throws -> String {
        try await call("POST", "/api/app/copy", body: Start(from: from, to: to, more: more), as: [String: String].self)["id"] ?? ""
    }

    /// Copies a file or folder from one device to another. to is the new path itself. A folder
    /// that is there already is refused, unless more: then it gets what it lacks.
    @discardableResult
    public func copy(from: String, _ path: String, to: String, _ target: String, more: Bool = false) async throws -> String {
        try await start(At(device: from, path: path), At(device: to, path: target), more: more)
    }

    /// Sends a file or folder of this device into a folder of another. The program does the
    /// work and goes on after a pause, a lost line or a restart; `copies()` has the progress.
    /// When the name is taken, the new one gets a number.
    @discardableResult
    public func send(_ file: URL, to device: String, folder: String, as name: String? = nil) async throws -> String {
        var from = file.path(percentEncoded: false)
        while from.count > 1, from.hasSuffix("/") { from.removeLast() }
        var mine: URL?
        if let outbox = wire.outbox {
            let dir = UUID().uuidString, box = outbox.appending(path: dir)
            try FileManager.default.createDirectory(at: box, withIntermediateDirectories: true)
            try FileManager.default.copyItem(at: file, to: box.appending(path: file.lastPathComponent)) // on the same disk this takes no room
            (from, mine) = (dir + "/" + file.lastPathComponent, box)
        }
        let whole = name ?? file.lastPathComponent
        let ext = (whole as NSString).pathExtension, stem = (whole as NSString).deletingPathExtension
        for n in 1... {
            let to = n == 1 ? whole : "\(stem) \(n)" + (ext.isEmpty ? "" : ".\(ext)")
            do { return try await start(At(device: "file", path: from), At(device: device, path: folder + "/" + to), more: false) } catch let e as NetsplineError where e.exists && n < 100 {
                continue
            } catch {
                if let mine { try? FileManager.default.removeItem(at: mine) }
                throw error
            }
        }
        fatalError()
    }

    public func copies() async throws -> [Copy] { try await call("GET", "/api/app/copy", as: [Copy]?.self) ?? [] }
    public func pauseCopy(_ id: String) async throws { try await act("POST", "/api/app/copy/\(id)", body: ["action": "pause"]) }
    public func resumeCopy(_ id: String) async throws { try await act("POST", "/api/app/copy/\(id)", body: ["action": "resume"]) }
    /// Ends one, or takes one that has ended off the list.
    public func endCopy(_ id: String) async throws { try await act("DELETE", "/api/app/copy/\(id)") }

    // MARK: to someone with a code

    public func sendings() async throws -> [Sending] {
        struct Said: Codable { @Many var sends: [Sending] }
        return try await call("GET", "/api/app/sends", as: Said.self).sends
    }
    public func send(_ files: [URL], toCode code: String, from who: String) async throws {
        struct In: Codable { var code: String; var paths: [String]; var who: String }
        try await act("POST", "/api/app/sends", body: In(code: code, paths: files.map { $0.path(percentEncoded: false) }, who: who))
    }
    /// pause, resume, retry, stop or forget
    public func setSending(_ id: String, _ action: String) async throws { try await act("POST", "/api/app/sends/\(id)", body: ["action": action]) }
}
