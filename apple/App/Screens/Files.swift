import NetsplineKit
import PhotosUI
import QuickLook
import SwiftUI

/// Files: each device with its folders.
struct FilesPlace: View {
    @Environment(Model.self) private var model
    @State private var path: [Spot] = []

    var body: some View {
        NavigationStack(path: $path) {
            List {
                ForEach(model.others) { d in
                    Section { DeviceFolders(device: d) } header: {
                        HStack {
                            Label(d.name, systemImage: d.symbol)
                            Spacer()
                            if let f = d.free, d.online { Text("\(f.bytes) free").font(.subheadline).foregroundStyle(.secondary) } else if !d.online { Text("Off").font(.subheadline).foregroundStyle(.secondary) }
                        }
                    }
                }
            }
            .overlay { if model.others.isEmpty { ContentUnavailableView("No folders yet", systemImage: "folder") } }
            .refreshable { await model.refresh() }
            .navigationTitle("Files")
            .navigationDestination(for: Spot.self) { FolderView(spot: $0, path: $path) }
        }
    }
}

/// One device from the sidebar.
struct DevicePlace: View {
    let device: Device
    @State private var path: [Spot] = []

    var body: some View {
        NavigationStack(path: $path) {
            List { DeviceFolders(device: device) }
                .navigationTitle(device.name)
                .navigationDestination(for: Spot.self) { FolderView(spot: $0, path: $path) }
        }
    }
}

struct DeviceFolders: View {
    let device: Device
    @Environment(Model.self) private var model
    @State private var folders: [Entry]?
    @State private var why = ""

    var body: some View {
        Group {
            if let folders {
                ForEach(folders) { e in
                    NavigationLink(value: Spot(device: device.id, path: e.path)) { FolderLabel(name: e.name) }
                }
            } else if device.online {
                ForEach(0..<max(1, device.folders), id: \.self) { _ in FolderLabel(name: why.isEmpty ? "Documents" : why).redacted(reason: why.isEmpty ? .placeholder : []) }
            } else {
                Text(device.standing).foregroundStyle(.secondary)
            }
        }
        .task(id: "\(device.online) \(device.folders)") {
            guard device.online else { return }
            do { (folders, why) = (try await model.calls.list(device.id).entries, "") } catch { if folders == nil { why = error.localizedDescription } }
        }
    }
}

struct FolderLabel: View {
    let name: String
    var body: some View {
        Label { Text(name) } icon: { Image(systemName: "folder.fill").foregroundStyle(Color(.folder)) }
    }
}

// MARK: a folder

struct FolderView: View {
    let spot: Spot
    @Binding var path: [Spot]
    @Environment(Model.self) private var model
    @State private var listing: Listing?
    @State private var why = ""
    @State private var chosen: Set<String> = []
    @State private var shown: URL?
    @State private var fetching: (id: String, done: Int64)?
    @State private var fetch: Task<Void, Never>?
    @State private var asking = false
    @State private var named = ""
    @State private var renamed: Entry?
    @State private var picking = false
    @State private var pickingPhotos = false
    @State private var photos: [PhotosPickerItem] = []
    @AppStorage("sort") private var sort = Sort.name

    enum Sort: String, CaseIterable { case name = "Name", date = "Date", size = "Size" }

    private var entries: [Entry] {
        (listing?.entries ?? []).sorted { a, b in
            if a.dir != b.dir { return a.dir }
            switch sort {
            case .date where a.mtime != b.mtime: return a.mtime > b.mtime
            case .size where a.size != b.size: return a.size > b.size
            default: return a.name.localizedStandardCompare(b.name) == .orderedAscending
            }
        }
    }
    private var writable: Bool { listing?.canWrite ?? false }

    var body: some View {
        List(selection: $chosen) {
            ForEach(entries) { e in
                EntryRow(device: spot.device, entry: e, done: fetching?.id == e.id ? fetching?.done : nil)
                    .tag(e.id)
                    .swipeActions { if writable { Button("Delete", systemImage: "trash", role: .destructive) { delete([e.id]) } } }
            }
        }
        .contextMenu(forSelectionType: String.self) { ids in menu(ids) } primaryAction: { open($0) }
        .overlay {
            if !why.isEmpty { ContentUnavailableView("Can’t open this folder", systemImage: "folder.badge.questionmark", description: Text(why)) } else if listing?.entries.isEmpty == true { ContentUnavailableView("Empty", systemImage: "folder") }
        }
        .navigationTitle(spot.name)
        #if os(iOS)
        .navigationBarTitleDisplayMode(.inline)
        #endif
        .toolbar {
            ToolbarItem {
                Menu("Sort", systemImage: "arrow.up.arrow.down") { Picker("Sort", selection: $sort) { ForEach(Sort.allCases, id: \.self) { Text($0.rawValue) } } }
            }
            ToolbarItem {
                Menu("New", systemImage: "plus") {
                    Button("New Folder", systemImage: "folder.badge.plus") { newFolder() }
                    Button("Upload Files", systemImage: "doc.badge.arrow.up") { picking = true }
                    Button("Upload Photos", systemImage: "photo.badge.arrow.down") { pickingPhotos = true }
                }
                .disabled(!writable)
            }
        }
        .refreshable { await read() }
        .task(id: model.news) { await read() }
        .quickLookPreview($shown)
        .onKeyPress(.space) { chosen.isEmpty ? .ignored : (open(chosen), .handled).1 }
        .dropDestination(for: URL.self) { urls, _ in if writable { upload(urls) } }
        .alert(renamed == nil ? "New Folder" : "Rename", isPresented: $asking) {
            TextField("Name", text: $named)
            Button("Cancel", role: .cancel) {}
            Button(renamed == nil ? "Create" : "Rename") { name() }.disabled(named.trimmingCharacters(in: .whitespaces).isEmpty)
        }
        .fileImporter(isPresented: $picking, allowedContentTypes: [.item, .folder], allowsMultipleSelection: true) { if case .success(let u) = $0 { upload(u) } }
        .photosPicker(isPresented: $pickingPhotos, selection: $photos, preferredItemEncoding: .current)
        .onChange(of: photos) { sendPhotos() }
        .focusedSceneValue(\.folder, FolderActions(newFolder: writable ? { newFolder() } : nil, upload: writable ? { picking = true } : nil, delete: writable && !chosen.isEmpty ? { delete(chosen) } : nil, open: chosen.isEmpty ? nil : { open(chosen) }))
        .onDisappear { fetch?.cancel() }
    }

    @ViewBuilder private func menu(_ ids: Set<String>) -> some View {
        if let id = ids.first, ids.count == 1, let e = listing?.entries.first(where: { $0.id == id }) {
            Button("Open", systemImage: e.dir ? "folder" : "eye") { open(ids) }
            if writable { Button("Rename", systemImage: "pencil") { (renamed, named, asking) = (e, e.name, true) } }
        }
        if writable, !ids.isEmpty { Button("Delete", systemImage: "trash", role: .destructive) { delete(ids) } }
    }

    private func read() async {
        do { (listing, why) = (try await model.calls.list(spot.device, spot.path), "") } catch is CancellationError {} catch { if listing == nil { why = error.localizedDescription } }
    }

    private func open(_ ids: Set<String>) {
        guard let id = ids.first, ids.count == 1, let e = listing?.entries.first(where: { $0.id == id }) else { return }
        if e.dir {
            path.append(Spot(device: spot.device, path: e.path))
            return
        }
        fetch?.cancel()
        fetching = (e.id, 0)
        fetch = Task {
            let calls = model.calls, device = spot.device
            await model.run { _ in
                let u = try await Opened.fetch(calls, device, e) { n in Task { @MainActor in if fetching?.id == e.id { fetching = (e.id, n) } } }
                try Task.checkCancellation()
                shown = u
            }
            if fetching?.id == e.id { fetching = nil }
        }
    }

    private func newFolder() { (renamed, named, asking) = (nil, "", true) }

    private func name() {
        let e = renamed, to = spot.into(named.trimmingCharacters(in: .whitespaces)).path, d = spot.device
        Task {
            await model.run { n in if let e { try await n.move(d, from: e.path, to: to) } else { try await n.makeFolder(d, to) } }
            await read()
        }
    }

    private func delete(_ ids: Set<String>) {
        let d = spot.device
        Task {
            await model.run { n in if let bad = try await n.delete(d, Array(ids)).first(where: { !$0.ok }) { throw NetsplineError(bad.error) } }
            chosen = []
            await read()
        }
    }

    private func upload(_ urls: [URL]) {
        let s = spot
        Task {
            for u in urls {
                let mine = u.startAccessingSecurityScopedResource()
                await model.run { try await $0.send(u, to: s.device, folder: s.path) }
                if mine { u.stopAccessingSecurityScopedResource() }
            }
            await model.refresh()
        }
    }

    private func sendPhotos() {
        let items = photos, s = spot
        photos = []
        Task {
            for i in items {
                await model.run { n in
                    guard let f = try await i.loadTransferable(type: Picked.self) else { return }
                    defer { try? FileManager.default.removeItem(at: f.url.deletingLastPathComponent()) }
                    try await n.send(f.url, to: s.device, folder: s.path)
                }
            }
            await model.refresh()
        }
    }
}

/// A photo or video as the file it is, with its own name.
struct Picked: Transferable {
    let url: URL
    static var transferRepresentation: some TransferRepresentation {
        FileRepresentation(importedContentType: .item) { got in
            let dir = URL.temporaryDirectory.appending(path: UUID().uuidString)
            try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
            let to = dir.appending(path: got.file.lastPathComponent)
            try FileManager.default.copyItem(at: got.file, to: to)
            return Picked(url: to)
        }
    }
}

struct EntryRow: View {
    let device: String
    let entry: Entry
    /// Bytes that have come, while it is being opened.
    var done: Int64?

    var body: some View {
        HStack(spacing: 12) {
            Picture(device: device, entry: entry)
            VStack(alignment: .leading, spacing: 2) {
                Text(entry.name).lineLimit(1).truncationMode(.middle)
                HStack(spacing: 4) {
                    Text(entry.mtime, format: .dateTime.year().month(.abbreviated).day())
                    if !entry.dir { Text("·").accessibilityHidden(true); Text(entry.size.bytes) }
                }
                .font(.subheadline).foregroundStyle(.secondary)
            }
            Spacer(minLength: 0)
            if let done { ProgressView(value: Double(min(done, entry.size)), total: Double(max(entry.size, 1))).progressViewStyle(.circular).controlSize(.small) }
            #if os(iOS)
                if entry.dir { Image(systemName: "chevron.forward").font(.footnote.weight(.semibold)).foregroundStyle(.tertiary).accessibilityHidden(true) }
            #endif
        }
        .contentShape(.rect)
        .accessibilityElement(children: .combine)
    }
}

/// The small picture of a file, or its symbol until there is one.
struct Picture: View {
    let device: String
    let entry: Entry
    @Environment(Model.self) private var model
    @State private var image: Image?
    @ScaledMetric private var side = 40.0

    var body: some View {
        Group {
            if let image {
                image.resizable().scaledToFill().frame(width: side, height: side).clipShape(.rect(cornerRadius: 6))
            } else {
                Image(systemName: symbol).font(entry.dir ? .title : .title2).foregroundStyle(entry.dir ? AnyShapeStyle(Color(.folder)) : AnyShapeStyle(.secondary)).frame(width: side, height: side)
            }
        }
        .accessibilityHidden(true)
        .task(id: entry) {
            guard ["image", "video"].contains(entry.kind) else { return }
            image = await Pictures.shared.get(model.calls, device, entry)
        }
    }

    private var symbol: String {
        if entry.dir { return "folder.fill" }
        return switch entry.kind {
        case "image": "photo"
        case "video": "film"
        case "audio": "music.note"
        case "archive": "zipper.page"
        case "code": "chevron.left.forwardslash.chevron.right"
        case "3d": "cube"
        case "doc": "text.document"
        default: "document"
        }
    }
}

@MainActor final class Pictures {
    static let shared = Pictures()
    private final class Kept { let image: Image?; init(_ i: Image?) { image = i } }
    private let kept = NSCache<NSString, Kept>()

    func get(_ calls: Netspline, _ device: String, _ e: Entry) async -> Image? {
        let key = "\(device)/\(e.path)/\(e.mtime.timeIntervalSince1970)" as NSString
        if let k = kept.object(forKey: key) { return k.image }
        guard let d = try? await calls.thumbnail(device, e) else { return nil }
        #if os(iOS)
            let i = await UIImage(data: d)?.byPreparingForDisplay().map { Image(uiImage: $0) }
        #else
            let i = NSImage(data: d).map { Image(nsImage: $0) }
        #endif
        kept.setObject(Kept(i), forKey: key)
        return i
    }
}

// MARK: the menus

struct FolderActions {
    var newFolder: (() -> Void)?
    var upload: (() -> Void)?
    var delete: (() -> Void)?
    var open: (() -> Void)?
}

extension FocusedValues { @Entry var folder: FolderActions? }

struct FileCommands: Commands {
    @FocusedValue(\.folder) private var folder

    var body: some Commands {
        CommandGroup(after: .newItem) {
            item("New Folder", folder?.newFolder).keyboardShortcut("n", modifiers: [.shift, .command])
            item("Upload Files…", folder?.upload).keyboardShortcut("u")
            Divider()
            item("Open", folder?.open).keyboardShortcut("o")
            item("Delete", folder?.delete).keyboardShortcut(.delete)
        }
    }

    private func item(_ title: String, _ f: (() -> Void)?) -> some View { Button(title) { f?() }.disabled(f == nil) }
}
