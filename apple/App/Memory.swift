import NetsplineKit
import SwiftUI

/// What was on the screens the last time, so that without a connection the app shows the
/// devices by name and the folders one was in, and with one it starts with something.
nonisolated struct Memory: Codable, Sendable {
    var devices: [String: Device] = [:]
    var tops: [String: Listing] = [:]
    var seen: [Seen] = []
    struct Seen: Codable, Sendable { var at: Spot; var what: Listing }

    private static let file = URL.cachesDirectory.appending(path: "Memory.json")

    static func load() -> Memory { (try? Data(contentsOf: file)).flatMap { try? JSONDecoder().decode(Memory.self, from: $0) } ?? Memory() }
    @concurrent func save() async { try? JSONEncoder().encode(self).write(to: Self.file, options: .atomic) }
    static func drop() {
        try? FileManager.default.removeItem(at: file)
        try? FileManager.default.removeItem(at: Small.folder)
    }
}

/// Small pictures of files, on disk too, so that a list has them at once and offline.
nonisolated enum Small {
    static let folder = URL.cachesDirectory.appending(path: "Small", directoryHint: .isDirectory)
    private static func file(_ key: String) -> URL { folder.appending(path: String(key.hashed, radix: 36)) }

    @concurrent static func get(_ key: String) async -> Data? { try? Data(contentsOf: file(key)) }
    @concurrent static func put(_ key: String, _ d: Data) async {
        try? FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        try? d.write(to: file(key))
    }
    /// The system may empty the folder whenever it needs room. This only keeps it from growing for years.
    @concurrent static func tidy() async {
        let all = (try? FileManager.default.contentsOfDirectory(at: folder, includingPropertiesForKeys: [.contentModificationDateKey])) ?? []
        guard all.count > 8000 else { return }
        let old = all.map { ($0, (try? $0.resourceValues(forKeys: [.contentModificationDateKey]))?.contentModificationDate ?? .distantPast) }.sorted { $0.1 < $1.1 }
        for (u, _) in old.prefix(all.count - 4000) { try? FileManager.default.removeItem(at: u) }
    }
}
