import NetsplineKit
import PhotosUI
import SwiftUI

#if os(iOS)
struct FolderView: View {
    let spot: Spot
    @Environment(Model.self) private var model
    @Environment(Desk.self) private var desk
    @Environment(\.go) private var go
    @Environment(\.undoManager) private var undo
    @State private var listing: Listing?
    @State private var sorted = Sorted()
    /// Narrows the folder down to names with this in them.
    @State private var part = ""
    @State private var why = ""
    @State private var chosen: Set<String> = []
    @State private var choosing = false
    @State private var asking = false
    @State private var named = ""
    @State private var renamed: Entry?
    @State private var picking = false
    @State private var pickingPhotos = false
    @State private var photos: [PhotosPickerItem] = []
    @AppStorage("sort") private var sort = Sort.name
    @AppStorage("grid") private var grid = false
    @ScaledMetric private var cell = 150.0

    enum Sort: String, CaseIterable, Sendable {
        case name = "Name", date = "Date", size = "Size", kind = "Kind"
        nonisolated func before(_ a: Entry, _ b: Entry) -> Bool {
            switch self {
            case .date where a.mtime != b.mtime: a.mtime > b.mtime
            case .size where a.size != b.size: a.size > b.size
            case .kind where a.ext != b.ext: a.ext < b.ext
            default: a.name.localizedStandardCompare(b.name) == .orderedAscending
            }
        }
    }

    private var entries: [Entry] { sorted.all }
    private var known: Bool { sorted.known }
    private var writable: Bool { (listing ?? model.seen[spot])?.canWrite ?? false }
    private var links: Bool { (listing ?? model.seen[spot])?.canShare ?? false }

    var body: some View {
        content
            .overlay {
                if !why.isEmpty {
                    ContentUnavailableView { Label("Can’t open this folder", systemImage: "folder.badge.questionmark") } description: { Text(why) } actions: { Button("Try Again") { Task { await read() } } }
                } else if known, entries.isEmpty { if part.isEmpty { ContentUnavailableView("Empty", systemImage: "folder") } else { ContentUnavailableView.search(text: part) } }
            }
            .navigationTitle(choosing && !chosen.isEmpty ? "\(chosen.count) Selected" : spot.name)
            #if os(iOS)
                .navigationBarTitleDisplayMode(.inline)
                .toolbarVisibility(choosing ? .hidden : .automatic, for: .tabBar)
                .navigationBarBackButtonHidden(choosing)
            #endif
                .toolbar { tools }
                .searchable(text: $part, placement: .navigationBarDrawer, prompt: "In \(spot.name)")
                .autocorrectionDisabled()
                .refreshable { await read() }
                .onAppear { if listing == nil, let l = model.seen[spot] { arrange(l) } }
                .task(id: model.news) { await read() }
                .task { await patience() }
                .onChange(of: sort) { arrange() }
                .onChange(of: part) { arrange() }
                .dropDestination(for: URL.self) { urls, _ in if writable { Task { await model.send(urls, to: spot) } } }
                .alert(renamed == nil ? "New Folder" : "Rename", isPresented: $asking) {
                    TextField("Name", text: $named)
                    Button("Cancel", role: .cancel) {}
                    Button(renamed == nil ? "Create" : "Rename") { name() }.disabled(named.trimmingCharacters(in: .whitespaces).isEmpty)
                }
                .fileImporter(isPresented: $picking, allowedContentTypes: [.item, .folder], allowsMultipleSelection: true) { if case .success(let u) = $0 { Task { await model.send(u, to: spot) } } }
                .photosPicker(isPresented: $pickingPhotos, selection: $photos, preferredItemEncoding: .current)
                .onChange(of: photos) { sendPhotos() }
                .focusedSceneValue(\.folder, FolderActions(newFolder: writable ? { newFolder() } : nil, upload: writable ? { picking = true } : nil, delete: writable && !chosen.isEmpty ? { delete(picked) } : nil, open: chosen.count == 1 ? { open(picked[0]) } : nil, link: links && chosen.count == 1 ? { desk.sheet = .share(spot.device, picked[0]) } : nil, rename: writable && chosen.count == 1 ? { rename(picked[0]) } : nil))
                .environment(\.changing, Changing(rename: rename, delete: delete))
    }

    private var picked: [Entry] { entries.filter { chosen.contains($0.id) } }

    @ViewBuilder private var content: some View {
        if grid {
            ScrollView {
                LazyVGrid(columns: [GridItem(.adaptive(minimum: cell), spacing: 16, alignment: .top)], spacing: 20) {
                    ForEach(entries) { e in
                        Button { choosing ? flip(e) : open(e) } label: { GridCell(device: spot.device, entry: e, chosen: choosing ? chosen.contains(e.id) : nil) }
                            .buttonStyle(.plain)
                            .contextMenu { if !choosing { EntryMenu(device: spot.device, entries: [e], write: writable, link: links) } }
                            .onDrag { carry(e) }
                    }
                }
                .padding(.horizontal)
                .padding(.vertical, 8)
                if !known, why.isEmpty { waiting }
            }
        } else {
            List(selection: $chosen) {
                ForEach(entries) { e in
                    EntryRow(device: spot.device, entry: e)
                        .tag(e.id)
                        .swipeActions { if writable { Button("Delete", systemImage: "trash", role: .destructive) { delete([e]) } } }
                        .swipeActions(edge: .leading) { if links { Button("Share Link", systemImage: "link") { desk.sheet = .share(spot.device, e) }.tint(.accentColor) } }
                        .onDrag { carry(e) }
                        .listRowSeparator(e.id == entries.first?.id ? .hidden : .automatic, edges: .top)
                }
                if !known, why.isEmpty { waiting }
            }
            .listStyle(.plain)
            .contextMenu(forSelectionType: String.self) { ids in
                let es = entries.filter { ids.contains($0.id) }
                if !es.isEmpty { EntryMenu(device: spot.device, entries: es, write: writable, link: links) }
            } primaryAction: { ids in if let e = entries.first(where: { ids.contains($0.id) }), ids.count == 1 { open(e) } }
            .onKeyPress(.space) { picked.count == 1 ? (open(picked[0]), .handled).1 : .ignored }
            #if os(iOS)
                .environment(\.editMode, Binding { choosing ? .active : .inactive } set: { choosing = $0.isEditing })
            #endif
        }
    }

    private var waiting: some View {
        ForEach(0..<8, id: \.self) { _ in EntryRow(device: "", entry: Entry(path: "A name of some length", dir: true, mtime: .now)).redacted(reason: .placeholder).listRowSeparator(.hidden, edges: .top) }
    }

    @ToolbarContentBuilder private var tools: some ToolbarContent {
        if choosing {
            #if os(iOS)
                ToolbarItem(placement: .topBarLeading) {
                    Button(chosen.count == entries.count ? "Deselect All" : "Select All") { chosen = chosen.count == entries.count ? [] : Set(entries.map(\.id)) }
                }
                ToolbarItem(placement: .confirmationAction) { Button("Done", systemImage: "checkmark", role: .confirm) { (choosing, chosen) = (false, []) }.tint(Color(.main)) }
                ToolbarItemGroup(placement: .bottomBar) {
                    let es = picked
                    Button("Share", systemImage: "square.and.arrow.up") { desk.export(model, spot.device, es) }.disabled(es.isEmpty)
                    Spacer()
                    Button("Copy", systemImage: "document.on.document") { desk.sheet = .copy(spot.device, es) }.disabled(es.isEmpty)
                    Button("Move", systemImage: "folder") { desk.sheet = .move(spot.device, es) }.disabled(es.isEmpty || !writable)
                    Spacer()
                    Button("Delete", systemImage: "trash") { delete(es) }.disabled(es.isEmpty || !writable)
                }
            #else // there one chooses without a mode for it
                ToolbarItem { EmptyView() }
            #endif
        } else {
            ToolbarItem {
                Menu("New", systemImage: "plus") {
                    Button("Upload Photos", systemImage: "photo.badge.plus") { pickingPhotos = true }
                    Button("Upload Files", systemImage: "document.badge.arrow.up") { picking = true }
                    Button("New Folder", systemImage: "folder.badge.plus") { newFolder() }
                    Divider()
                    Button("Receive Files Here", systemImage: "tray.and.arrow.down") { desk.sheet = .receive(spot) }
                }
                .disabled(!writable)
            }
            ToolbarItem {
                Menu("More", systemImage: "ellipsis") {
                    #if os(iOS)
                        Button("Select", systemImage: "checkmark.circle") { (choosing, chosen) = (true, []) }.disabled(entries.isEmpty)
                    #endif
                    if links { Button("Share Link", systemImage: "link") { desk.sheet = .share(spot.device, Entry(path: spot.path, dir: true, mtime: .now)) } }
                    Divider()
                    Picker("View", selection: $grid) {
                        Label("Icons", systemImage: "square.grid.2x2").tag(true)
                        Label("List", systemImage: "list.bullet").tag(false)
                    }
                    .pickerStyle(.inline).labelsHidden()
                    Picker("Sort By", selection: $sort) { ForEach(Sort.allCases, id: \.self) { Text($0.rawValue) } }.pickerStyle(.inline)
                }
            }
        }
    }

    private func read() async {
        do {
            let l = try await model.calls.list(spot.device, spot.path)
            if !why.isEmpty { why = "" }
            if l == listing, known { return }
            listing = l
            model.saw(spot, l)
            arrange(l)
        } catch is CancellationError {} catch { if !known { why = error.localizedDescription } }
    }

    /// Says so when a device takes long, and goes on waiting for it.
    private func patience() async {
        try? await Task.sleep(for: .seconds(8))
        if !Task.isCancelled, !known { why = "\(model.name(spot.device)) isn’t answering." }
    }

    private func arrange(_ l: Listing? = nil) {
        guard let l = l ?? listing ?? model.seen[spot] else { return }
        let s = sort, p = part.trimmingCharacters(in: .whitespaces)
        sorted.take(p.isEmpty ? l.entries : l.entries.filter { $0.name.localizedStandardContains(p) }) { s.before($0, $1) }
    }

    private func flip(_ e: Entry) { if chosen.remove(e.id) == nil { chosen.insert(e.id) } }

    private func open(_ e: Entry) { e.dir ? go(.folder(Spot(device: spot.device, path: e.path))) : desk.open(model, spot.device, e, among: entries) }

    private func newFolder() { (renamed, named, asking) = (nil, "", true) }
    private func rename(_ e: Entry) { (renamed, named, asking) = (e, e.name, true) }

    private func name() {
        let e = renamed, to = spot.into(named.trimmingCharacters(in: .whitespaces)).path, d = spot.device
        Task {
            await model.run { n in if let e { try await n.move(d, from: e.path, to: to) } else { try await n.makeFolder(d, to) } }
            await read()
        }
    }

    private func delete(_ es: [Entry]) {
        let d = spot.device, ids = Set(es.map(\.id))
        listing?.entries.removeAll { ids.contains($0.id) }
        sorted.drop(ids)
        (choosing, chosen) = (false, [])
        Task {
            await model.run { n in
                let r = try await n.delete(d, es.map(\.path)), gone = r.filter(\.ok).map(\.trashId).filter { !$0.isEmpty }
                if !gone.isEmpty {
                    undo?.registerUndo(withTarget: model) { m in m.act { n in for g in gone { try await n.restore(d, g) } } }
                    undo?.setActionName("Delete")
                }
                if let bad = r.first(where: { !$0.ok }) { throw NetsplineError(bad.error) }
            }
            await read()
        }
    }

    /// A file on its way to another app; it is fetched when it is let go there.
    private func carry(_ e: Entry) -> NSItemProvider {
        let p = NSItemProvider(), calls = model.calls, d = spot.device
        p.suggestedName = (e.name as NSString).deletingPathExtension
        let type = e.dir ? UTType.zip : UTType(filenameExtension: e.ext) ?? .data
        p.registerFileRepresentation(forTypeIdentifier: type.identifier, visibility: .all) { done in
            Task { do { done(try await Opened.fetch(calls, d, e), false, nil) } catch { done(nil, false, error) } }
            return nil
        }
        return p
    }

    private func sendPhotos() {
        let items = photos, s = spot
        guard !items.isEmpty else { return }
        photos = []
        Task {
            for i in items {
                await model.run { n in
                    guard let f = try await i.loadTransferable(type: Taken.self) else { return }
                    defer { try? FileManager.default.removeItem(at: f.url.deletingLastPathComponent()) }
                    try await n.send(f.url, to: s.device, folder: s.path)
                }
            }
            await model.refresh()
            model.engine.sending(model)
        }
    }
}

/// A photo or video as the file it is, with its own name.
struct Taken: Transferable {
    let url: URL
    static var transferRepresentation: some TransferRepresentation {
        FileRepresentation(importedContentType: .item) { got in
            let dir = URL.temporaryDirectory.appending(path: UUID().uuidString)
            try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
            let to = dir.appending(path: got.file.lastPathComponent)
            try FileManager.default.copyItem(at: got.file, to: to)
            return Taken(url: to)
        }
    }
}

#endif

struct EntryRow: View {
    let device: String
    let entry: Entry
    var note = ""

    var body: some View {
        HStack(spacing: 12) {
            Picture(device: device, entry: entry)
            VStack(alignment: .leading, spacing: 2) {
                Text(entry.name).lineLimit(2).truncationMode(.middle)
                HStack(spacing: 6) {
                    Text(note.isEmpty ? entry.mtime.day + (entry.dir ? "" : ", " + entry.size.bytes) : note).lineLimit(1)
                    if entry.shared > 0 { Image(systemName: "link").accessibilityLabel("Has a link") }
                }
                .font(.subheadline).foregroundStyle(.secondary)
            }
            Spacer(minLength: 0)
            Coming(device: device, entry: entry)
            #if os(iOS)
                if entry.dir, !device.isEmpty { Image(systemName: "chevron.forward").font(.footnote.weight(.semibold)).foregroundStyle(.tertiary).accessibilityHidden(true) }
            #endif
        }
        .contentShape(.rect)
        .accessibilityElement(children: .combine)
    }
}

/// How much of a file has come, while it is being opened.
struct Coming: View {
    let device: String
    let entry: Entry
    @Environment(Desk.self) private var desk

    var body: some View {
        if let f = desk.fetching, f.id == device + "/" + entry.path {
            Button { desk.stop() } label: {
                ProgressView(value: Double(min(f.done, entry.size)), total: Double(max(entry.size, 1))).progressViewStyle(.circular)
            }
            .buttonStyle(.plain)
            .accessibilityLabel("Stop")
        }
    }
}

struct GridCell: View {
    let device: String
    let entry: Entry
    /// Whether it is chosen, while one chooses.
    var chosen: Bool?

    var body: some View {
        VStack(spacing: 6) {
            Picture(device: device, entry: entry, large: true)
                .aspectRatio(4 / 3, contentMode: .fit)
                .overlay { if chosen == true { RoundedRectangle(cornerRadius: 12).strokeBorder(.tint, lineWidth: 3) } }
                .overlay(alignment: .bottomTrailing) {
                    if let chosen {
                        Image(systemName: chosen ? "checkmark.circle.fill" : "circle").font(.title2)
                            .symbolRenderingMode(.palette).foregroundStyle(.white, chosen ? AnyShapeStyle(.tint) : AnyShapeStyle(.white.opacity(0.8)))
                            .shadow(radius: 2).padding(8)
                    } else { Coming(device: device, entry: entry).padding(8) }
                }
            HStack(spacing: 4) {
                Text(entry.name).lineLimit(2).truncationMode(.middle).multilineTextAlignment(.center)
                if entry.shared > 0 { Image(systemName: "link").font(.footnote).foregroundStyle(.secondary).accessibilityLabel("Has a link") }
            }
            .font(.subheadline)
        }
        .contentShape(.rect)
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(chosen == true ? .isSelected : [])
    }
}

// MARK: what can be done with files

struct Changing {
    var rename: (Entry) -> Void
    var delete: ([Entry]) -> Void
}

extension EnvironmentValues { @Entry var changing: Changing? }

/// The same menu wherever a file is.
struct EntryMenu: View {
    let device: String
    let entries: [Entry]
    let write: Bool
    let link: Bool
    /// A folder the device shares, which can't be renamed or deleted from here.
    var top = false
    /// In a search the folder isn't on screen.
    var reveal = false
    @Environment(Model.self) private var model
    @Environment(Desk.self) private var desk
    @Environment(\.go) private var go
    @Environment(\.changing) private var changing

    var body: some View {
        let e = entries.count == 1 ? entries.first : nil
        if let e {
            Button("Open", systemImage: e.dir ? "folder" : "eye") { e.dir ? go(.folder(Spot(device: device, path: e.path))) : desk.open(model, device, e) }
            if reveal { Button("Show in Folder", systemImage: "folder") { go(.folder(Spot(device: device, path: e.path).above)) } }
            if link { Button("Share Link", systemImage: "link") { desk.sheet = .share(device, e) } }
        }
        #if os(macOS)
            MacEntryItems(device: device, entries: entries)
        #endif
        Button(e?.dir == true ? "Share as ZIP…" : "Share…", systemImage: "square.and.arrow.up") { desk.export(model, device, entries) }
        if let e {
            if e.dir, link { Button("Receive Files Here", systemImage: "tray.and.arrow.down") { desk.sheet = .receive(Spot(device: device, path: e.path)) } }
            let fav = model.favorites.contains { $0.device == device && $0.entry.path == e.path }
            Button(fav ? "Remove from Favorites" : "Add to Favorites", systemImage: fav ? "star.slash" : "star") { model.setFavorite(device, e, !fav) }
            Button("Get Info", systemImage: "info.circle") { desk.sheet = .info(device, e) }
        }
        if !top {
            Divider()
            if let e, write, let changing { Button("Rename", systemImage: "pencil") { changing.rename(e) } }
            Button("Copy…", systemImage: "document.on.document") { desk.sheet = .copy(device, entries) }
            if write {
                Button("Move…", systemImage: "folder") { desk.sheet = .move(device, entries) }
                if let changing { Button("Delete", systemImage: "trash", role: .destructive) { changing.delete(entries) } }
            }
        }
    }
}

struct InfoSheet: View {
    let device: String
    let entry: Entry
    @Environment(Model.self) private var model
    @State private var holds: (items: Int64, bytes: Int64)?

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    HStack(spacing: 12) {
                        Picture(device: device, entry: entry)
                        Text(entry.name).font(.headline)
                    }
                }
                Section {
                    LabeledContent("On", value: model.name(device))
                    LabeledContent("Folder", value: entry.path.contains("/") ? Spot(device: device, path: entry.path).above.path.replacing("/", with: " / ") : entry.name)
                    LabeledContent("Changed", value: entry.mtime.plain.capped)
                    if entry.dir { LabeledContent("Holds", value: holds.map { "\($0.items.formatted()) items, \($0.bytes.bytes)" } ?? " ") } else { LabeledContent("Size", value: entry.size.bytes) }
                    if entry.shared > 0 { LabeledContent("Links", value: entry.shared.formatted()) }
                }
                Section { CopyButton(title: "Copy Path", text: entry.path) }
            }
            .formStyle(.grouped)
            .sheetTitle("Info")
            .toolbar { Closing(done: true) }
        }
        .presentationDetents([.medium, .large])
        .task { if entry.dir { holds = try? await model.calls.holds(device, entry.path) } }
    }
}

// MARK: menus

struct FolderActions {
    var newFolder: (() -> Void)?
    var upload: (() -> Void)?
    var delete: (() -> Void)?
    var open: (() -> Void)?
    var link: (() -> Void)?
    var rename: (() -> Void)?
    var above: (() -> Void)?
    var look: (() -> Void)?
    var info: (() -> Void)?
    var finder: (() -> Void)?
}

#if os(iOS)
/// The way back, as deep as one is.
struct Back: Equatable {
    var depth: Int
    var way: () -> Void
    static func == (a: Back, b: Back) -> Bool { a.depth == b.depth }
}

extension FocusedValues { @Entry var back: Back? }
#endif

extension FocusedValues {
    @Entry var folder: FolderActions?
    @Entry var desk: Desk?
}

#if os(iOS)
struct FileCommands: Commands {
    @FocusedValue(\.folder) private var folder
    @FocusedValue(\.desk) private var desk
    @FocusedValue(\.back) private var back

    var body: some Commands {
        CommandGroup(after: .newItem) {
            item("New Folder", folder?.newFolder).keyboardShortcut("n", modifiers: [.shift, .command])
            item("Upload Files…", folder?.upload).keyboardShortcut("u")
            Divider()
            item("Open", folder?.open).keyboardShortcut("o")
            item("Share Link…", folder?.link).keyboardShortcut("l", modifiers: [.shift, .command])
            item("Receive Files…", desk.map { d in { d.sheet = .receive(nil) } }).keyboardShortcut("r", modifiers: [.shift, .command])
            Divider()
            item("Rename", folder?.rename)
            item("Delete", folder?.delete).keyboardShortcut(.delete)
        }
        CommandGroup(after: .textEditing) { item("Find", desk.map { d in { d.tab = .search } }).keyboardShortcut("f") }
        CommandMenu("Go") {
            item("Back", back?.way).keyboardShortcut("[")
            Divider()
            ForEach([("Files", Tabs.files, "1"), ("Links", .links, "2"), ("Transfers", .transfers, "3"), ("Devices", .devices, "4")], id: \.0) { t in
                item(t.0, desk.map { d in { d.tab = t.1 } }).keyboardShortcut(KeyEquivalent(t.2.first!))
            }
        }
            CommandGroup(replacing: .appSettings) { item("Settings…", desk.map { d in { d.go(Wanted(tab: .files, stop: .settings)) } }).keyboardShortcut(",") }
    }

    private func item(_ title: String, _ f: (() -> Void)?) -> some View { Button(title) { f?() }.disabled(f == nil) }
}
#endif
