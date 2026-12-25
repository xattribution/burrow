import Foundation

/// What the app and its share extension leave for each other in the folder both can open.
/// The extension can't send by itself: the program runs in the app, and only once.
nonisolated enum Handover {
    static let group = "group.com.netspline.app"
    static var folder: URL? { FileManager.default.containerURL(forSecurityApplicationGroupIdentifier: group) }
    static var parcels: URL? { folder?.appending(path: "Parcels", directoryHint: .isDirectory) }
    private static var list: URL? { folder?.appending(path: "places.json") }

    /// Where files can go, as the app knew it last.
    struct Places: Codable, Equatable {
        struct Folder: Codable, Hashable { var device: String; var path: String; var name: String; var on: String }
        struct Device: Codable, Equatable, Identifiable { var id: String; var name: String; var symbol: String; var folders: [Folder] }
        var used: [Folder] = []
        var devices: [Device] = []
    }

    static func places() -> Places? { list.flatMap { try? Data(contentsOf: $0) }.flatMap { try? JSONDecoder().decode(Places.self, from: $0) } }
    static func save(_ p: Places?) {
        guard let list else { return }
        if let p, let d = try? JSONEncoder().encode(p) { try? d.write(to: list, options: [.atomic, .completeFileProtectionUntilFirstUserAuthentication]) } else { try? FileManager.default.removeItem(at: list) }
    }

    /// A folder of its own for each time something is shared. It counts once `to.json` is in it.
    struct Parcel {
        var at: URL
        var to: Places.Folder?
        var files: URL { at.appending(path: "Files", directoryHint: .isDirectory) }

        static func new() throws -> Parcel {
            guard let parcels else { throw CocoaError(.fileNoSuchFile) }
            let p = Parcel(at: parcels.appending(path: UUID().uuidString, directoryHint: .isDirectory))
            try FileManager.default.createDirectory(at: p.files, withIntermediateDirectories: true)
            return p
        }

        static func all() -> [Parcel] {
            (parcels.flatMap { try? FileManager.default.contentsOfDirectory(at: $0, includingPropertiesForKeys: nil) } ?? []).compactMap { u in
                guard let d = try? Data(contentsOf: u.appending(path: "to.json")), let f = try? JSONDecoder().decode(Places.Folder.self, from: d) else { return nil }
                return Parcel(at: u, to: f)
            }
        }

        func seal(_ f: Places.Folder) throws { try JSONEncoder().encode(f).write(to: at.appending(path: "to.json"), options: .atomic) }
        func drop() { try? FileManager.default.removeItem(at: at) }
    }
}
