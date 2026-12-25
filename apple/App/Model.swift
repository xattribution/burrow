import NetsplineKit
import SwiftUI

/// What the screens know: the program's state, kept current by what it says.
@MainActor @Observable final class Model {
    private(set) static var only: Model?
    let engine: Engine
    private(set) var state: AppState?
    private(set) var problem: String
    /// Counts up when something may have changed; lists read themselves again then.
    private(set) var news = 0
    private(set) var copies: [Copy] = []
    /// Links that take files, with what came through them.
    private(set) var receives: [Share] = []
    private(set) var missing: [String] = []
    /// What AIs ask for.
    private(set) var asks: [Ask] = []
    /// A sentence for the person about something that didn't work.
    var trouble: String?
    /// Where a tapped notification or a link leads.
    var wanted: Wanted?
    /// A join code from outside. The person is asked before it is used.
    var offered: String?
    /// What each device shares, what was added last on all of them, and the favorites.
    private(set) var tops: [String: Listing] = [:]
    private(set) var silent: [String: String] = [:]
    private(set) var latest: [Found]? = UserDefaults.standard.data(forKey: "latest").flatMap { try? JSONDecoder().decode([Found].self, from: $0) }
    private(set) var favorites: [Found] = []
    /// The devices whose links can be for certain people.
    private(set) var limits: [String: LinkPeople] = [:]
    /// Folders seen before are there at once.
    @ObservationIgnored var seen: [Spot: Listing] = [:]
    @ObservationIgnored private var heard: [String: Device] = [:]
    @ObservationIgnored private var writing: Task<Void, Never>?
    @ObservationIgnored private var asked = Date.distantPast

    init(engine: Engine) {
        self.engine = engine
        problem = engine.problem
        Self.only = self
        let m = Memory.load()
        (heard, tops, seen) = (m.devices, m.tops, Dictionary(m.seen.map { ($0.at, $0.what) }) { a, _ in a })
        Task { await Small.tidy() }
    }

    /// Keeps a folder that was looked at. The last ones are there after the next start too.
    func saw(_ s: Spot, _ l: Listing) {
        if seen.count > 200 { seen = [:] }
        seen[s] = l
        remember()
    }

    private func remember() {
        writing?.cancel()
        writing = Task {
            try? await Task.sleep(for: .seconds(2)) // not for every folder one passes
            guard !Task.isCancelled else { return }
            await Memory(devices: heard, tops: tops, seen: seen.filter { $0.value.entries.count <= 1000 }.prefix(60).map { .init(at: $0.key, what: $0.value) }).save()
        }
    }

    /// Nobody tells the name of a device before it was heard once, so it is the one from before.
    private func named(_ s: AppState) -> AppState {
        var s = s, new = heard
        for (i, d) in s.devices.enumerated() where !d.this {
            if d.online || (d.lastSeen ?? .distantPast).timeIntervalSince1970 > 0 { new[d.id] = d } else if let h = heard[d.id] {
                (s.devices[i].name, s.devices[i].lastSeen, s.devices[i].folders) = (h.name, h.online ? nil : h.lastSeen, h.folders)
            }
        }
        if new != heard {
            heard = new
            remember()
        }
        return s
    }

    var calls: Netspline { engine.calls! } // without one, only `problem` is shown
    var devices: [Device] { state?.devices ?? [] }
    var others: [Device] { devices.filter { $0.kind.hasFiles && !($0.this && $0.folders == 0 && (state?.folders ?? []).isEmpty) } }
    var servers: [Device] { devices.filter { $0.kind == .nas && $0.online } }
    var sending: Bool { copies.contains(where: \.running) }
    var moving: Int { copies.count(where: \.running) + receives.reduce(0) { n, r in n + (r.transfers ?? []).count { ["looking", "sending"].contains($0.state) } } }
    var waiting: Int { (state?.joins.count ?? 0) + asks.count }
    func device(_ id: String) -> Device? { devices.first { $0.id == id } }
    func name(_ id: String) -> String { device(id)?.name ?? "this device" }

    /// Once for the app, however many windows it has.
    func follow() {
        guard let calls = engine.calls else { return }
        Task {
            for await _ in calls.changes() {
                await refresh()
                news += 1
            }
        }
    }

    func refresh() async {
        do {
            let s = named(try await calls.state())
            if s != state { state = s }
            problem = ""
            if s.phase == .ready {
                let c = (try? await calls.copies()) ?? copies
                if c != copies { copies = c }
                await readAsks()
            } else if s.phase != .check {
                (copies, receives, asks, seen, tops, latest, favorites, heard, limits) = ([], [], [], [:], [:], nil, [], [:], [:])
                writing?.cancel()
                Memory.drop()
            }
            engine.heard(self)
        } catch { if state == nil, !(error is CancellationError) { problem = error.localizedDescription } }
    }

    /// Asking wakes the connection to each server, so it isn't done after every change.
    func readAsks(now: Bool = false) async {
        guard now || Date.now.timeIntervalSince(asked) > 120, !servers.isEmpty else { return }
        asked = .now
        var got: [Ask] = []
        for d in servers {
            do { got += try await calls.aiRequests(d.id).map { Ask(server: d.id, request: $0) } } catch {
                got += asks.filter { $0.server == d.id }
                if (error as? NetsplineError)?.away != false { asked = .now - 110 } // it was only just connecting
            }
        }
        if got != asks { asks = got }
    }

    func answer(_ a: Ask, _ allow: Bool) async {
        await run { try await $0.answerAI(a.server, a.request, allow: allow) }
        asks.removeAll { $0.id == a.id }
        await readAsks(now: true)
    }

    var reach: String { "\(news) " + others.map { "\($0.id)\($0.online)" }.joined() }

    /// The first screen: each device by itself, so that a slow one holds up no other.
    func readHome() async {
        let on = others.filter(\.online), calls = calls
        await withTaskGroup(of: Void.self) { g in
            for d in on { g.addTask { await self.readTop(d.id) } }
            for d in on where d.kind == .nas { g.addTask { await self.readLimits(d.id) } }
            g.addTask {
                var all: [Found] = [], heard = false
                for d in on {
                    guard let cs = try? await calls.changes(on: d.id, since: .now - 30 * 86400, limit: 200) else { continue }
                    heard = true
                    var known: Set<String> = [] // only the last thing that happened to a file counts
                    all += cs.sorted { $0.ts > $1.ts }.filter { known.insert($0.path).inserted && $0.kind != "deleted" && !$0.dir }.map { Found(device: d.id, entry: .guess($0.path, dir: false, size: $0.size, at: $0.ts)) }
                }
                guard heard, !Task.isCancelled else { return }
                var had: Set<String> = []
                let new = Array(all.sorted { $0.entry.mtime > $1.entry.mtime }.filter { had.insert($0.id).inserted }.prefix(12))
                await self.keep(latest: new)
            }
            g.addTask {
                var all: [Found] = []
                for d in on { all += ((try? await calls.favorites(d.id)) ?? []).map { Found(device: d.id, entry: $0) } }
                if !Task.isCancelled { await self.keep(favorites: all) }
            }
        }
        engine.heard(self)
    }

    func readTop(_ id: String) async {
        do {
            let l = try await calls.list(id)
            if tops[id] != l {
                tops[id] = l
                remember()
            }
            silent[id] = nil
        } catch is CancellationError {} catch { silent[id] = error.localizedDescription }
    }

    func readLimits(_ id: String) async {
        let p = await calls.linkPeople(id)
        if p != limits[id], !Task.isCancelled { limits[id] = p }
    }

    private func keep(latest: [Found]) {
        if latest != self.latest { self.latest = latest }
        UserDefaults.standard.set(try? JSONEncoder().encode(latest), forKey: "latest")
    }
    private func keep(favorites: [Found]) { if favorites != self.favorites { self.favorites = favorites } }

    func setFavorite(_ device: String, _ e: Entry, _ on: Bool) {
        if on { favorites.append(Found(device: device, entry: e)) } else { favorites.removeAll { $0.device == device && $0.entry.path == e.path } }
        act { try await $0.setFavorite(device, e.path, on) }
    }

    func readReceives() async {
        guard let r = try? await calls.receives() else { return }
        if r.receives != receives { receives = r.receives }
        if r.missing != missing { missing = r.missing }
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

    /// Sends files of this device into a folder of another, and stays awake for it.
    func send(_ urls: [URL], to s: Spot) async {
        for u in urls {
            let mine = u.startAccessingSecurityScopedResource()
            await run { try await $0.send(u, to: s.device, folder: s.path) }
            if mine { u.stopAccessingSecurityScopedResource() }
        }
        await refresh()
        engine.sending(self)
    }
}

struct Ask: Hashable, Identifiable {
    var server: String
    var request: AIRequest
    var id: String { server + request.id }
    var title: String { "\(request.by.name.isEmpty ? "An AI" : request.by.name) wants \(hours) for \(request.title)" }
    var hours: String { "\(request.hours.formatted()) more \(request.hours == 1 ? "hour" : "hours")" }
    var why: String {
        let w = request.why.trimmingCharacters(in: CharacterSet(charactersIn: ". \n"))
        return (w.isEmpty ? "" : "“\(w).” ") + "Ends \(request.ends.plain)."
    }
}

struct Spot: Hashable, Codable {
    var device: String
    var path: String
    var name: String { path.split(separator: "/").last.map(String.init) ?? "" }
    var above: Spot { Spot(device: device, path: path.split(separator: "/").dropLast().joined(separator: "/")) }
    func into(_ name: String) -> Spot { Spot(device: device, path: path.isEmpty ? name : path + "/" + name) }
}

/// Folders that were chosen lately, newest first.
enum Used {
    static func all() -> [Spot] { (UserDefaults.standard.data(forKey: "used")).flatMap { try? JSONDecoder().decode([Spot].self, from: $0) } ?? [] }
    static func add(_ s: Spot) { UserDefaults.standard.set(try? JSONEncoder().encode(Array(([s] + all().filter { $0 != s }).prefix(4))), forKey: "used") }
}

/// Files that were opened, for as long as the system keeps the folder.
enum Opened {
    static let folder = URL.cachesDirectory.appending(path: "Opened", directoryHint: .isDirectory)

    /// A folder comes as a zip.
    static func file(_ device: String, _ e: Entry) -> URL {
        let mark = "\(device)/\(e.path)/\(Int64(e.mtime.timeIntervalSince1970))/\(e.size)"
        return folder.appending(path: String(mark.hashed, radix: 36), directoryHint: .isDirectory).appending(path: e.dir ? e.name + ".zip" : e.name)
    }

    static func here(_ device: String, _ e: Entry) -> URL? {
        let at = file(device, e)
        return !e.dir && FileManager.default.fileExists(atPath: at.path) ? at : nil
    }

    static func fetch(_ calls: Netspline, _ device: String, _ e: Entry, progress: (@Sendable (Int64) -> Void)? = nil) async throws -> URL {
        if let at = here(device, e) { return at }
        let at = file(device, e)
        try FileManager.default.createDirectory(at: at.deletingLastPathComponent(), withIntermediateDirectories: true)
        try await calls.fetch(device, e.path, folder: e.dir, to: at, progress: progress)
        return at
    }

    static func size() -> Int64 {
        let all = FileManager.default.enumerator(at: folder, includingPropertiesForKeys: [.totalFileAllocatedSizeKey])
        var n: Int64 = 0
        while let u = all?.nextObject() as? URL { n += Int64((try? u.resourceValues(forKeys: [.totalFileAllocatedSizeKey]))?.totalFileAllocatedSize ?? 0) }
        return n
    }

    static func clear() { try? FileManager.default.removeItem(at: folder) }
}

nonisolated extension String {
    /// The same in every run, unlike hashValue.
    var hashed: UInt64 { utf8.reduce(0xCBF2_9CE4_8422_2325) { ($0 ^ UInt64($1)) &* 0x100_0000_01B3 } }
}

nonisolated extension Int64 { var bytes: String { ByteCountFormatter.string(fromByteCount: self, countStyle: .file) } }

nonisolated extension Date {
    /// One for all, because making one takes longer than a whole list of dates.
    private static let near: DateFormatter = {
        let f = DateFormatter()
        (f.dateStyle, f.timeStyle, f.doesRelativeDateFormatting) = (.medium, .short, true)
        return f
    }()
    /// Today at 4:12 PM, or Dec 25 at 4:12 PM.
    var plain: String {
        let s = Self.near.string(from: self)
        return Calendar.current.isDateInToday(self) || Calendar.current.isDateInYesterday(self) || Calendar.current.isDateInTomorrow(self) ? s.prefix(1).lowercased() + s.dropFirst() : s
    }
    var day: String { formatted(Calendar.current.isDate(self, equalTo: .now, toGranularity: .year) ? .dateTime.month(.abbreviated).day() : .dateTime.year().month(.abbreviated).day()) }
}

nonisolated extension String {
    var capped: String { prefix(1).uppercased() + dropFirst() }
    var nilled: String? { isEmpty ? nil : self }
}

func count(_ n: Int, _ one: String) -> String { "\(n.formatted()) \(n == 1 ? one : one + "s")" }
