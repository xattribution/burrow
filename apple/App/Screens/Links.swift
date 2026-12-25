import NetsplineKit
import SwiftUI

/// Every link on every device, and who opened it.
struct LinksPlace: View {
    struct One: Identifiable, Hashable { var device: String; var share: Share; var id: String { device + share.id } }
    enum Only: String, CaseIterable { case all = "All", out = "Sharing", into = "Receiving" }

    @Environment(\.model) private var model
    @Environment(\.desk) private var desk
    @Environment(\.horizontalSizeClass) private var width
    @State private var all: [One]?
    @State private var visits: [String: [LinkEvent]] = [:]
    @State private var failed: [String] = []
    @State private var only = Only.all

    var body: some View {
        let some = (all ?? []).filter { only == .all || ($0.share.takes == (only == .into)) }
        let on = some.filter(\.share.on), over = some.filter { !$0.share.on }.prefix(30)
        List {
            if all?.contains(where: \.share.takes) == true {
                Picker("Show", selection: $only) { ForEach(Only.allCases, id: \.self) { Text($0.rawValue) } }
                    .pickerStyle(.segmented).labelsHidden().listRowBackground(Color.clear).listRowInsets(EdgeInsets()).listRowSeparator(.hidden)
            }
            if all == nil { ForEach(0..<6, id: \.self) { _ in Row("link", "The name of a link", "From a folder on a device").redacted(reason: .placeholder) } }
            if !on.isEmpty { Section(over.isEmpty ? "" : "On") { ForEach(on) { line($0) } } }
            if !over.isEmpty { Section("Off") { ForEach(over) { line($0) } } }
            let away = model.others.filter { !$0.online }.map(\.name) + failed
            if all != nil, !away.isEmpty, away.count < model.others.count { Section { Text("\(away.formatted(.list(type: .and))) \(away.count == 1 ? "is offline, so its links don’t" : "are offline, so their links don’t") open.").font(.footnote).foregroundStyle(.secondary).listRowBackground(Color.clear) } }
        }
        .overlay { if all?.isEmpty == true { if model.others.contains(where: \.online) || model.others.isEmpty { ContentUnavailableView("No links", systemImage: "link") } else { NoDevice() } } }
        .navigationTitle("Links")
        .toolbar { ToolbarItem { Button("Receive Files", systemImage: "tray.and.arrow.down") { desk.sheet = .receive(nil) } } }
        .refreshable { await read() }
        .task(id: "\(model.reach) \(desk.sheet == nil)") { await read() }
    }

    private func line(_ x: One) -> some View {
        Lead(Stop.link(x.device, x.share.id)) {
            HStack(spacing: 12) {
                LinkPicture(device: x.device, share: x.share)
                VStack(alignment: .leading, spacing: 2) {
                    Text(x.share.name).lineLimit(2).truncationMode(.middle)
                    let from = x.share.from(model.name(x.device))
                    if !x.share.only.isEmpty { Text(x.share.only).font(.subheadline).foregroundStyle(.secondary) }
                    if width != .compact { Text(from).font(.subheadline).foregroundStyle(.secondary).lineLimit(1) } else {
                        Text(x.share.takes && x.share.on && x.share.received == 0 ? from : standing(x)).font(.subheadline).foregroundStyle(.secondary)
                    }
                }
                Spacer(minLength: 0)
                if width != .compact { Text(standing(x)).foregroundStyle(.secondary).lineLimit(1) }
            }
        }
        .swipeActions {
            if x.share.on { Button("Turn Off", systemImage: "xmark.circle") { turn(x, on: false) } } else if x.share.state == "revoked" { Button("Turn On", systemImage: "checkmark.circle") { turn(x, on: true) }.tint(.accentColor) }
        }
        .contextMenu { if x.share.on, let u = URL(string: x.share.url) { ShareLink(item: u) } }
    }

    private func standing(_ x: One) -> String { x.share.on ? used(x) : x.share.standing }

    private func used(_ x: One) -> String {
        if x.share.takes { return x.share.received > 0 ? "\(count(x.share.received, "file")) arrived" : "Nothing yet" }
        guard let v = visits[x.id] else { return x.share.downloads > 0 ? count(Int(x.share.downloads), "download") : "Not opened yet" }
        let seen = v.count { $0.kind == "view" }, got = v.count { $0.kind == "download" || $0.kind == "zip" }
        return seen + got == 0 ? "Not opened yet" : [count(seen, "visit"), got > 0 ? count(got, "download") : ""].filter { !$0.isEmpty }.joined(separator: ", ")
    }

    private func turn(_ x: One, on: Bool) {
        Task {
            var c = ShareChange()
            c.revoked = !on
            await model.run { _ = try await $0.change(x.device, x.share.id, c) }
            await read()
        }
    }

    private func read() async {
        var got: [One] = [], bad: [String] = []
        for d in model.others where d.online {
            do {
                async let a = model.calls.shares(d.id)
                async let b = try? model.calls.receives(d.id) // a device with an older version has no such list
                let (mine, takes) = try await (a, b ?? [])
                var had: Set<String> = []
                got += (takes + mine).filter { had.insert($0.id).inserted }.sorted { $0.created > $1.created }.map { One(device: d.id, share: $0) }
            } catch is CancellationError { return } catch {
                bad.append(d.name)
                got += (all ?? []).filter { $0.device == d.id }
            }
        }
        (all, failed) = (got, bad)
        for x in got where x.share.on && !x.share.takes && x.share.lastAccess.map({ $0.timeIntervalSince1970 > 0 }) == true {
            guard !Task.isCancelled else { return }
            if let e = try? await model.calls.events(x.device, x.share.id, limit: 1000) { visits[x.id] = e }
        }
    }
}

struct LinkPicture: View {
    let device: String
    let share: Share
    var body: some View {
        if share.takes || share.mode == "collection" {
            Picture(device: device, entry: Entry(path: "x", dir: share.mode == "collection", mtime: share.created)).opacity(share.takes ? 0 : 1)
                .overlay { if share.takes { Image(systemName: "tray.and.arrow.down").font(.title2).foregroundStyle(.secondary) } }
        } else { Picture(device: device, entry: .guess(share.path, dir: share.dir, at: share.created)) }
    }
}

extension Share {
    var name: String { label.isEmpty ? Spot(device: "", path: path).name : label }
    func from(_ on: String) -> String {
        if mode == "collection" { return "\(count(items, "item")) on \(on)" }
        let s = Spot(device: "", path: path)
        return takes ? (outside ? "Uploads of \(on)" : "Into \(s.name) on \(on)") : "From \(s.above.path.isEmpty ? s.name : s.above.name) on \(on)"
    }
    /// Whom it is for, where that isn't whoever has it.
    var only: String { !limited ? "" : people.isEmpty ? "Nobody can open it yet" : "For \(people.count) \(people.count == 1 ? "person" : "people")" }
    var standing: String {
        switch state {
        case "active": "On"
        case "expired": "Ended"
        case "revoked": "Turned off"
        case "used-up": "Download limit reached"
        case "missing": "The file is gone"
        default: "Not available"
        }
    }
}

struct LinkPage: View {
    let device: String
    let id: String
    @Environment(\.model) private var model
    @Environment(\.dismiss) private var dismiss
    @Environment(\.desk) private var desk
    @Environment(\.go) private var go
    @State private var link: Share?
    @State private var looked = false
    @State private var visits: [LinkEvent]?
    @State private var path: [Step] = []
    @State private var naming = false
    @State private var named = ""
    @State private var ending = false

    var body: some View {
        Details {
            if let s = link {
                if s.on {
                    LinkSections(device: device, link: $link, share: s) { Task { await read() } }
                } else {
                    Section {
                        LabeledContent("Status", value: s.standing)
                        if ["revoked", "expired", "used-up"].contains(s.state) { Button(s.state == "expired" ? "Turn On for 7 Days" : "Turn On Again") { again(s) } }
                    }
                }
                Section {
                    Button { go(.folder(s.takes || s.dir ? Spot(device: device, path: s.path) : Spot(device: device, path: s.path).above)) } label: { Row("folder", "Show in Folder", s.from(model.name(device))) }.lineButton().disabled(s.outside || s.mode == "collection")
                }
                let came = model.receives.first { $0.id == s.id && $0.device == device }?.transfers ?? []
                if !came.isEmpty { Section("Transfers") { ForEach(came) { MovingRow(x: Moving($0, s, device, model)) } } }
                Section(s.takes ? "" : "Visits") {
                    if !s.takes || visits?.isEmpty == false {
                        ForEach(Array((visits ?? []).prefix(50).enumerated()), id: \.offset) { _, v in
                            Row(v.symbol, v.word, [v.by, v.ts.plain.capped].filter { !$0.isEmpty }.joined(separator: "\n"))
                        }
                        if visits?.isEmpty == true { Text("Nobody has opened it yet").foregroundStyle(.secondary) }
                    }
                }
                Section { Grave("Delete Link") { ending = true } }
            } else if looked { ContentUnavailableView("This link isn’t here any more", systemImage: "link") }
        }
        .navigationTitle(link?.name ?? "")
        #if os(iOS)
            .navigationBarTitleDisplayMode(.inline)
        #endif
            .toolbar { if link?.mode != "link", link != nil { ToolbarItem { Button("Rename", systemImage: "pencil") { (named, naming) = (link?.name ?? "", true) } } } }
            .alert("Rename", isPresented: $naming) {
                TextField("Name", text: $named)
                Button("Cancel", role: .cancel) {}
                Button("Rename") {
                    var c = ShareChange()
                    c.label = named.trimmingCharacters(in: .whitespaces)
                    Task { await model.run { link = try await $0.change(device, id, c) } }
                }
            }
            .confirmationDialog("Its address never works again.", isPresented: $ending, titleVisibility: .visible) {
                if link?.mode == "collection" || link?.outside == true {
                    Button("Delete Link and Uploads", role: .destructive) { end(uploads: true) }
                    Button("Delete Link, Keep Uploads", role: .destructive) { end(uploads: false) }
                } else { Button("Delete Link", role: .destructive) { end(uploads: false) } }
            }
            .task { await read() }
    }

    private func read() async {
        async let a = try? model.calls.shares(device)
        async let b = try? model.calls.receives(device)
        link = await ((a ?? []) + (b ?? [])).first { $0.id == id }
        looked = true
        visits = try? await model.calls.events(device, id)
        await model.readReceives()
    }

    private func again(_ s: Share) {
        var c = ShareChange()
        if s.state == "expired" { c.expiresHours = 168 } else if s.state == "used-up" { c.maxDownloads = 0 } else { c.revoked = false }
        Task {
            await model.run { _ = try await $0.change(device, id, c) }
            await read()
        }
    }

    private func end(uploads: Bool) {
        Task { if await model.run({ try await $0.deleteLink(device, id, uploads: uploads) }) { desk.leave(dismiss) } }
    }
}

extension LinkEvent {
    /// Who it was and from where.
    var by: String { [who, ip.isEmpty ? "" : "\(who.isEmpty ? "From" : "from") \(ip)", detail].filter { !$0.isEmpty }.joined(separator: ", ") }
    var word: String {
        switch kind {
        case "view": "Opened"
        case "download": "Downloaded"
        case "zip": "Downloaded as ZIP"
        case "upload": "Added files"
        case "incomplete": "Files arrived incomplete"
        case "password-fail": "Wrong password"
        case "refused": "Not on the list"
        case "mailed": "Link emailed"
        case "mail-failed": "Email not sent"
        default: kind.prefix(1).uppercased() + kind.dropFirst()
        }
    }
    var symbol: String {
        switch kind {
        case "view": "eye"
        case "download", "zip": "arrow.down.circle"
        case "password-fail", "refused": "lock"
        case "mailed", "mail-failed": "envelope"
        default: "tray.and.arrow.down"
        }
    }
}
