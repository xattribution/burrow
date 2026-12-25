import Foundation

public struct Entry: Codable, Hashable, Identifiable, Sendable {
    public var id: String { path }
    public var path: String
    @Or public var name: String
    @Or public var dir: Bool
    @Or public var size: Int64
    public var mtime: Date
    /// image, video, audio, doc, archive, code, 3d or other. Empty for a folder.
    @Or public var kind: String
    @Or public var ext: String
    /// How many links to it work.
    @Or public var shared: Int
    @Or public var fav: Bool
    @Or public var remote: String

    /// For something known only by its path, like a change.
    public init(path: String, dir: Bool = false, size: Int64 = 0, mtime: Date, kind: String = "") {
        let last = String(path.split(separator: "/").last ?? "")
        self.path = path
        self.mtime = mtime
        _name = Or(wrappedValue: last)
        _dir = Or(wrappedValue: dir)
        _size = Or(wrappedValue: size)
        _kind = Or(wrappedValue: kind)
        _ext = Or(wrappedValue: dir ? "" : (last as NSString).pathExtension.lowercased())
        _shared = Or(wrappedValue: 0)
        _fav = Or(wrappedValue: false)
        _remote = Or(wrappedValue: "")
    }
}

public struct Listing: Codable, Equatable, Sendable {
    @Or public var path: String
    @Many public var entries: [Entry]
    @Or public var canShare: Bool
    @Or public var canWrite: Bool
}

public struct Found: Codable, Hashable, Identifiable, Sendable {
    public var id: String { device + "/" + entry.path }
    public var device: String
    public var entry: Entry
    enum CodingKeys: CodingKey { case device }
    public init(device: String, entry: Entry) { self.device = device; self.entry = entry }
    public init(from d: any Decoder) throws {
        device = try d.container(keyedBy: CodingKeys.self).decode(String.self, forKey: .device)
        entry = try Entry(from: d)
    }
    public func encode(to e: any Encoder) throws {
        var c = e.container(keyedBy: CodingKeys.self)
        try c.encode(device, forKey: .device)
        try entry.encode(to: e)
    }
}

public struct SearchResults: Codable, Sendable {
    @Many public var results: [Found]
    /// Devices that didn't answer.
    @Many public var missing: [String]
}

public struct Change: Codable, Hashable, Identifiable, Sendable {
    public var id: Int64
    public var ts: Date
    /// added, modified or deleted
    public var kind: String
    public var path: String
    @Or public var dir: Bool
    @Or public var size: Int64
}

public struct Deleted: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var path: String
    public var name: String
    @Or public var dir: Bool
    @Or public var size: Int64
    public var deleted: Date
}

public struct Deletion: Codable, Sendable {
    public var path: String
    @Or public var ok: Bool
    /// For `restore`, to undo it.
    @Or public var trashId: String
    @Or public var error: String

    init(path: String, error: String) {
        self.path = path
        (_ok, _trashId, _error) = (Or(wrappedValue: false), Or(wrappedValue: ""), Or(wrappedValue: error))
    }
}

extension Netspline {
    /// The folder at path, or with "" what the device shares.
    public func list(_ device: String, _ path: String = "") async throws -> Listing { try await call("GET", on(device, "ls"), query: [("path", path)]) }
    public func search(_ text: String, kind: String = "") async throws -> SearchResults { try await call("GET", "/api/app/search", query: [("q", text), ("kind", kind)]) }
    public func changes(on device: String, since: Date, kind: String = "", limit: Int = 60) async throws -> [Change] {
        try await call("GET", on(device, "changes"), query: [("since", String(Int64(since.timeIntervalSince1970))), ("kind", kind), ("limit", String(limit))])
    }

    public func makeFolder(_ device: String, _ path: String) async throws { try await act("POST", on(device, "fs/mkdir"), body: ["path": path]) }
    /// Moves or renames. to is the new path itself. From one disk to another that takes a
    /// while, and is waited for.
    public func move(_ device: String, from: String, to: String) async throws {
        struct Said: Codable { @Or var job: String }
        struct Job: Codable { @Or var state: String; @Or var error: String }
        let id = try await call("POST", on(device, "fs/move"), body: ["from": from, "to": to], as: Said.self).job
        while !id.isEmpty {
            let j = try await call("GET", on(device, "jobs/\(id)"), as: Job.self)
            if j.state == "failed" { throw NetsplineError(j.error.isEmpty ? "It couldn’t be moved" : j.error) }
            if j.state == "done" { return }
            try await Task.sleep(for: .milliseconds(800))
        }
    }
    /// What a folder holds, with everything below it.
    public func holds(_ device: String, _ path: String) async throws -> (items: Int64, bytes: Int64) {
        struct Said: Codable { @Or var items: Int64; @Or var totalSize: Int64 }
        let s = try await call("GET", on(device, "info"), query: [("path", path)], as: Said.self)
        return (s.items, s.totalSize)
    }
    /// To Recently deleted. A device takes at most 1000 at once, so more go in turns.
    public func delete(_ device: String, _ paths: [String]) async throws -> [Deletion] {
        var out: [Deletion] = []
        for i in stride(from: 0, to: paths.count, by: 1000) {
            do { out += try await call("POST", on(device, "fs/delete"), body: ["paths": Array(paths[i..<min(i + 1000, paths.count)])], as: [Deletion].self) } catch {
                guard i > 0 else { throw error }
                out.append(Deletion(path: paths[i], error: error.localizedDescription)) // what is gone already can still be brought back
                break
            }
        }
        return out
    }
    public func deleted(_ device: String) async throws -> [Deleted] { try await call("GET", on(device, "trash"), as: [Deleted]?.self) ?? [] }
    public func restore(_ device: String, _ id: String) async throws { try await act("POST", on(device, "trash/\(id)/restore")) }
    public func deleteForGood(_ device: String, _ id: String) async throws { try await act("DELETE", on(device, "trash/\(id)")) }

    public func favorites(_ device: String) async throws -> [Entry] { try await call("GET", on(device, "favorites"), as: [Entry]?.self) ?? [] }
    public func setFavorite(_ device: String, _ path: String, _ on: Bool) async throws {
        if on { try await act("POST", self.on(device, "favorites"), body: ["path": path]) } else { try await act("DELETE", self.on(device, "favorites"), query: [("path", path)]) }
    }

    /// A small picture of an image, or nil if there is none.
    public func thumbnail(_ device: String, _ entry: Entry) async throws -> Data? {
        let a = try await wire.send(Request("GET", on(device, "thumb"), query: [("path", entry.path), ("v", String(Int64(entry.mtime.timeIntervalSince1970)))]))
        let d = try await a.data()
        return a.status == 200 ? d : nil
    }

    /// Part of a file, for playing it while it comes. range is in bytes, both ends included.
    public func part(_ device: String, _ path: String, _ range: ClosedRange<Int64>) async throws -> (data: Data, total: Int64) {
        var r = Request("GET", on(device, "raw"), query: [("path", path)])
        r.range = "bytes=\(range.lowerBound)-\(range.upperBound)"
        let a = try await wire.send(r)
        let d = try await a.data()
        guard a.status == 206 || a.status == 200 else { throw Self.error(a.status, d) }
        let total = a.headers.first { $0.key.lowercased() == "content-range" }?.value.split(separator: "/").last.flatMap { Int64($0) }
        return (d, total ?? Int64(d.count))
    }

    /// Fetches a file, or a folder as a zip, into a file here. What is at `to` stays until
    /// all of it has come.
    public func fetch(_ device: String, _ path: String, folder: Bool = false, to: URL, progress: (@Sendable (Int64) -> Void)? = nil) async throws {
        let part = to.deletingLastPathComponent().appending(path: ".part-" + UUID().uuidString)
        var r = Request("GET", on(device, folder ? "zip" : "raw"), query: [("path", path)])
        (r.into, r.progress) = (part, progress)
        defer { try? FileManager.default.removeItem(at: part) }
        let a = try await wire.send(r)
        let rest = try await a.data()
        guard a.status == 200 else { throw Self.error(a.status, rest) }
        _ = try FileManager.default.replaceItemAt(to, withItemAt: part)
    }
}
