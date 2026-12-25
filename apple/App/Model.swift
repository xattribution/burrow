import NetsplineKit
import SwiftUI

/// What the screens know: the program's state, kept current by what it says.
@MainActor @Observable final class Model {
    let engine: Engine
    private(set) var state: AppState?
    private(set) var problem: String
    /// Counts up when something may have changed; lists read themselves again then.
    private(set) var news = 0
    private(set) var copies: [Copy] = []
    /// A sentence for the person about something that didn't work.
    var trouble: String?

    init(engine: Engine) {
        self.engine = engine
        problem = engine.problem
    }

    var calls: Netspline { engine.calls! } // without one, only `problem` is shown
    var devices: [Device] { state?.devices ?? [] }
    var others: [Device] { devices.filter { $0.kind.hasFiles && !($0.this && $0.folders == 0 && (state?.folders ?? []).isEmpty) } }
    var sending: Bool { copies.contains(where: \.running) }
    func device(_ id: String) -> Device? { devices.first { $0.id == id } }

    func follow() async {
        guard let calls = engine.calls else { return }
        for await _ in calls.changes() {
            await refresh()
            news += 1
        }
    }

    func refresh() async {
        do {
            state = try await calls.state()
            problem = ""
            if state?.phase == .ready { copies = (try? await calls.copies()) ?? copies }
        } catch { if state == nil, !(error is CancellationError) { problem = error.localizedDescription } }
    }

    /// Runs something the person asked for, and shows what went wrong with it.
    @discardableResult
    func run(_ f: @escaping @MainActor (Netspline) async throws -> Void) async -> Bool {
        do {
            try await f(calls)
            return true
        } catch is CancellationError { return false } catch {
            trouble = error.localizedDescription
            return false
        }
    }

    func act(_ f: @escaping @MainActor (Netspline) async throws -> Void) { Task { await run(f); await refresh() } }
}

struct Spot: Hashable {
    var device: String
    var path: String
    var name: String { path.split(separator: "/").last.map(String.init) ?? "" }
    func into(_ name: String) -> Spot { Spot(device: device, path: path.isEmpty ? name : path + "/" + name) }
}

/// Files that were opened, for as long as the system keeps the folder.
enum Opened {
    static func file(_ device: String, _ e: Entry) -> URL {
        let mark = "\(device)/\(e.path)/\(Int64(e.mtime.timeIntervalSince1970))/\(e.size)"
        var h: UInt64 = 0xCBF2_9CE4_8422_2325
        for b in mark.utf8 { h = (h ^ UInt64(b)) &* 0x100_0000_01B3 }
        let dir = URL.cachesDirectory.appending(path: "Opened/" + String(h, radix: 36), directoryHint: .isDirectory)
        return dir.appending(path: e.name)
    }

    static func fetch(_ calls: Netspline, _ device: String, _ e: Entry, progress: @escaping @Sendable (Int64) -> Void) async throws -> URL {
        let at = file(device, e)
        if FileManager.default.fileExists(atPath: at.path) { return at }
        try FileManager.default.createDirectory(at: at.deletingLastPathComponent(), withIntermediateDirectories: true)
        try await calls.fetch(device, e.path, to: at, progress: progress)
        return at
    }
}
