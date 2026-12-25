import NetsplineKit
import SwiftUI

/// What changed in the folders and who opened the links, day by day. Changes that belong
/// together are one line.
struct ActivityPage: View {
    struct One: Identifiable {
        var id: String
        var at: Date
        var last: Date
        var device: String
        var entries: [Entry] = []
        var kind = ""
        var folder = ""
        var link: Share?
        var did: [String] = []
        var from = ""
        var who: [String] = []
        var detail = ""
    }
    enum Only: String, CaseIterable { case all = "All", files = "Files", links = "Links" }

    @Environment(\.model) private var model
    @Environment(\.go) private var go
    @State private var all: [One]?
    @State private var only = Only.all
    @State private var days = 7
    @State private var place_ = ""
    @ScaledMetric private var side = 40.0
    @Environment(\.dynamicTypeSize) private var type

    var body: some View {
        let some = (all ?? []).filter { (only == .all || ($0.link != nil) == (only == .links)) && (place_.isEmpty || $0.device == place_) }
        let byDay = Dictionary(grouping: some) { Calendar.current.startOfDay(for: $0.at) }.sorted { $0.key > $1.key }
        List {
            Picker("Show", selection: $only) { ForEach(Only.allCases, id: \.self) { Text($0.rawValue) } }
                .pickerStyle(.segmented).labelsHidden().listRowBackground(Color.clear).listRowInsets(EdgeInsets()).listRowSeparator(.hidden)
            if all == nil { ForEach(0..<7, id: \.self) { _ in Row("folder", "Some files were added", "In a folder on a device").redacted(reason: .placeholder) } }
            ForEach(byDay, id: \.key) { d, xs in
                Section(title(d)) { ForEach(xs) { x in Button { open(x) } label: { line(x) }.lineButton() } }
            }
        }
        .overlay { if !model.others.isEmpty, !model.others.contains(where: \.online) { NoDevice() } else if all != nil, some.isEmpty { ContentUnavailableView("Nothing happened in this time", systemImage: "clock") } }
        .navigationTitle("Activity")
        .toolbar {
            ToolbarItem {
                Menu("Filter", systemImage: "line.3.horizontal.decrease") {
                    Picker("Time", selection: $days) {
                        Text("Last 24 Hours").tag(1)
                        Text("Last 7 Days").tag(7)
                        Text("Last 30 Days").tag(30)
                        Text("Last 180 Days").tag(180)
                    }
                    .pickerStyle(.inline)
                    if model.others.count > 1 {
                        Picker("Device", selection: $place_) {
                            Text("All Devices").tag("")
                            ForEach(model.others) { Text($0.name).tag($0.id) }
                        }
                        .pickerStyle(.inline)
                    }
                }
                .menuIndicator(.hidden)
            }
        }
        .refreshable { await read() }
        .task(id: "\(days) \(model.reach)") { await read() }
    }

    private func title(_ d: Date) -> String {
        let f = DateFormatter()
        (f.dateStyle, f.timeStyle, f.doesRelativeDateFormatting) = (.long, .none, true)
        return f.string(from: d)
    }

    private func line(_ x: One) -> some View {
        HStack(alignment: .top, spacing: 12) {
            if let s = x.link {
                Image(systemName: x.did == ["password-fail"] || x.did == ["refused"] ? "lock" : s.takes ? "tray.and.arrow.down" : "link").font(.title3).foregroundStyle(.secondary).frame(width: side, height: side).accessibilityHidden(true)
            } else { Picture(device: x.device, entry: x.entries.count > 1 ? Entry(path: x.folder, dir: true, mtime: x.at) : x.kind == "deleted" ? gone(x.entries[0]) : x.entries[0]) }
            VStack(alignment: .leading, spacing: 2) {
                Text(what(x)).lineLimit(type.isAccessibilitySize ? nil : 3)
                Text(x.link == nil ? place(x) : by(x)).font(.subheadline).foregroundStyle(.secondary)
                if type.isAccessibilitySize { time(x) }
                let pics = x.entries.count > 1 && x.kind != "deleted" ? x.entries.filter { $0.kind == "image" }.prefix(4) : []
                if pics.count > 1 { HStack(spacing: 8) { ForEach(pics) { Picture(device: x.device, entry: $0) } }.padding(.top, 6) }
            }
            Spacer(minLength: 0)
            if !type.isAccessibilitySize { time(x) }
        }
        .accessibilityElement(children: .combine)
    }

    private func time(_ x: One) -> some View { Text(x.at, format: .dateTime.hour().minute()).font(.subheadline).foregroundStyle(.secondary).fixedSize() }

    private func what(_ x: One) -> String {
        if let s = x.link { return about(x.did[0], s.name) ?? "\(s.name) \(x.did.map(did).formatted(.list(type: .and)))" }
        return x.entries.count == 1 ? "\(x.entries[0].name) \(verb(x.kind))" : "\(count(x.entries.count, "file")) \(verb(x.kind))"
    }

    /// What is never one line with a visit.
    private func about(_ k: String, _ name: String) -> String? {
        ["password-fail": "Wrong password for \(name)", "refused": "Someone not on the list tried \(name)", "mailed": "Emailed \(name)", "mail-failed": "Couldn’t email \(name)"][k]
    }
    private func by(_ x: One) -> String {
        let to = x.who.prefix(3).joined(separator: ", ") + (x.who.count > 3 ? " and \(x.who.count - 3) more" : "")
        let who = to.isEmpty ? x.from.isEmpty ? "Link" : "" : x.did == ["mailed"] ? "To " + to : to
        return [who, x.from.isEmpty ? "" : "\(who.isEmpty ? "Link, from" : "from") \(x.from)", x.detail].filter { !$0.isEmpty }.joined(separator: ", ")
    }
    private func gone(_ e: Entry) -> Entry { .guess(e.path + ".", dir: false, at: e.mtime) }
    private func place(_ x: One) -> String { "In \(x.folder.isEmpty ? "" : x.folder.replacing("/", with: " / ") + " on ")\(model.name(x.device))" }
    private func verb(_ k: String) -> String { k == "modified" ? "changed" : k }
    private func did(_ k: String) -> String { ["view": "opened", "download": "downloaded", "zip": "downloaded as ZIP", "upload": "got files", "incomplete": "got only a part of the files"][k] ?? k }

    private func open(_ x: One) { if let s = x.link { go(.link(x.device, s.id)) } else { go(.folder(Spot(device: x.device, path: x.folder))) } }

    private func read() async {
        let since = Date(timeIntervalSinceNow: Double(-days) * 86400)
        var got: [One] = []
        for d in model.others where d.online {
            let cs = (try? await model.calls.changes(on: d.id, since: since, limit: 1000)) ?? []
            // a folder that came with files in it is told by its files
            let full = Set(cs.filter { $0.kind == "added" }.map { Spot(device: "", path: $0.path).above.path })
            var mine: [One] = []
            for c in cs.sorted(by: { $0.ts > $1.ts }) where !(c.dir && c.kind == "added" && full.contains(c.path)) {
                let dir = Spot(device: "", path: c.path).above.path, e = Entry.guess(c.path, dir: c.dir, size: c.size, at: c.ts)
                if let i = mine.firstIndex(where: { $0.kind == c.kind && $0.folder == dir && $0.last.timeIntervalSince(c.ts) < 5400 }) {
                    if !mine[i].entries.contains(where: { $0.path == c.path }) { mine[i].entries.append(e) }
                    mine[i].last = c.ts
                } else { mine.append(One(id: "\(d.id) \(c.id)", at: c.ts, last: c.ts, device: d.id, entries: [e], kind: c.kind, folder: dir)) }
            }
            got += mine
            let ss = ((try? await model.calls.shares(d.id)) ?? []) + ((try? await model.calls.receives(d.id)) ?? [])
            for s in ss where s.lastAccess ?? .distantPast > since || s.takes && s.received > 0 {
                var visits: [One] = []
                for e in ((try? await model.calls.events(d.id, s.id)) ?? []).filter({ $0.ts > since }).sorted(by: { $0.ts > $1.ts }) {
                    if let i = visits.firstIndex(where: { $0.from == e.ip && ($0.who == [e.who].filter { !$0.isEmpty } || e.kind == "mailed") && ($0.did == [e.kind] || about($0.did[0], "") == nil && about(e.kind, "") == nil) && $0.last.timeIntervalSince(e.ts) < 5400 }) {
                        if !e.who.isEmpty, !visits[i].who.contains(e.who) { visits[i].who.append(e.who) }
                        if !visits[i].did.contains(e.kind) { visits[i].did.insert(e.kind, at: 0) }
                        visits[i].last = e.ts
                    } else { visits.append(One(id: "\(d.id) \(s.id) \(e.ts.timeIntervalSince1970) \(e.kind)", at: e.ts, last: e.ts, device: d.id, link: s, did: [e.kind], from: e.ip, who: [e.who].filter { !$0.isEmpty }, detail: e.detail)) }
                }
                got += visits
            }
        }
        guard !Task.isCancelled else { return }
        all = got.sorted { $0.at > $1.at }
    }
}
