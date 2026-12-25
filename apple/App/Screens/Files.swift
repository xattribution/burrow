import NetsplineKit
import SwiftUI

/// Files: what is waiting for the person, what was added last, favorites, and each device
/// with its folders.
struct FilesPlace: View {
    @Environment(Model.self) private var model
    @Environment(Desk.self) private var desk
    @Environment(\.go) private var go

    var body: some View {
        List {
            WaitingSection()
            Latest()
            Favorites()
            ForEach(model.others) { d in
                Section { DeviceFolders(device: d, said: true) } header: {
                    HStack {
                        Label(d.name, systemImage: d.symbol)
                        Spacer()
                        Text(d.online ? d.free.map { "\($0.bytes) free" } ?? "" : d.standing).font(.subheadline).foregroundStyle(Color.secondary).multilineTextAlignment(.trailing)
                    }
                }
            }
        }
        .overlay { if model.others.isEmpty { ContentUnavailableView { Label("No folders yet", systemImage: "folder") } actions: { Button("Add Device") { desk.sheet = .addDevice }.mainButton() } } }
        .refreshable {
            await model.readAsks(now: true)
            await model.refresh()
            await model.readHome()
        }
        .task(id: model.reach) { await model.readHome() }
        .navigationTitle("Files")
        .toolbar {
            ToolbarItem {
                Menu("New", systemImage: "plus") {
                    Button("Receive Files", systemImage: "tray.and.arrow.down") { desk.sheet = .receive(nil) }
                    Button("Add Device", systemImage: "laptopcomputer.and.iphone") { desk.sheet = .addDevice }
                }
                .menuIndicator(.hidden)
            }
            #if os(iOS) // on the Mac the sidebar is always there
                ToolbarItem {
                    Menu("More", systemImage: "ellipsis") {
                        Button("Activity", systemImage: "clock") { go(.activity) }
                        Button("AIs", systemImage: "sparkles") { go(.ais) }
                        Button("Recently Deleted", systemImage: "trash") { go(.deleted) }
                        Divider()
                        Button("Settings", systemImage: "gear") { go(.settings) }
                    }
                }
            #endif
        }
    }
}

/// Devices that want to join and AIs that ask for more time.
struct WaitingSection: View {
    var joins = true
    @Environment(Model.self) private var model
    @Environment(Desk.self) private var desk

    var body: some View {
        let js = joins ? model.state?.joins ?? [] : []
        if !js.isEmpty || !model.asks.isEmpty {
            Section {
                ForEach(js) { j in
                    Button { desk.sheet = .approve(j) } label: { Row(kindSymbol(j.kind), "\(kindWord(j.kind)) wants to join", j.created.plain.capped) }
                        .lineButton()
                }
                ForEach(model.asks) { AskRow(ask: $0) }
            }
        }
    }
}

struct AskRow: View {
    let ask: Ask
    @Environment(Model.self) private var model
    @State private var busy = false

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            Row("sparkles", ask.title, ask.why)
            ViewThatFits(in: .horizontal) {
                HStack { buttons }
                VStack(alignment: .leading) { buttons }
            }
            .frame(maxWidth: .infinity, alignment: .trailing)
            .buttonStyle(.bordered)
            .disabled(busy)
        }
        .padding(.vertical, 4)
    }

    @ViewBuilder private var buttons: some View {
        Button("No") { say(false) }
        Button("Allow \(ask.hours)") { say(true) }
    }

    private func say(_ yes: Bool) {
        busy = true
        Task {
            await model.answer(ask, yes)
            busy = false
        }
    }
}

/// What came into the folders of all devices lately.
struct Latest: View {
    @Environment(Model.self) private var model
    @Environment(Desk.self) private var desk
    @ScaledMetric private var side = 112.0

    var body: some View {
        if model.latest?.isEmpty != true {
            #if os(iOS) // a heading is not cut off at the edge of a box, so the pictures reach that of the screen
                Section {} header: {
                    VStack(alignment: .leading, spacing: 10) {
                        Text("Latest")
                        strip.font(.body).foregroundStyle(Color.primary)
                    }
                }
            #else
                Section("Latest") { strip }
            #endif
        }
    }

    private var strip: some View {
        ScrollView(.horizontal) {
            LazyHStack(alignment: .top, spacing: 12) {
                ForEach(model.latest ?? []) { x in
                    Button { desk.open(model, x.device, x.entry) } label: {
                        VStack(alignment: .leading, spacing: 2) {
                            Picture(device: x.device, entry: x.entry, large: true).frame(width: side, height: side * 0.75)
                            Text(x.entry.name).font(.subheadline).lineLimit(1).truncationMode(.middle)
                            Text(x.entry.mtime, format: .relative(presentation: .named)).font(.footnote).foregroundStyle(Color.secondary).lineLimit(1)
                        }
                        .frame(width: side)
                    }
                    .buttonStyle(.plain)
                    .contextMenu { EntryMenu(device: x.device, entries: [x.entry], write: false, link: true) }
                }
            }
        }
        .scrollIndicators(.hidden)
        .scrollClipDisabled()
        .frame(minHeight: side * 0.75 + 46)
    }
}

struct Favorites: View {
    @Environment(Model.self) private var model
    @Environment(Desk.self) private var desk

    #if os(iOS)
        private var all: [Found] { model.favorites }
    #else // folders are in the sidebar
        private var all: [Found] { model.favorites.filter { !$0.entry.dir } }
    #endif

    var body: some View {
        if !all.isEmpty {
            Section("Favorites") {
                ForEach(all) { f in
                    Group {
                        if f.entry.dir { Lead(Stop.folder(Spot(device: f.device, path: f.entry.path))) { FolderLabel(name: f.entry.name, note: model.name(f.device)) } } else {
                            Button { desk.open(model, f.device, f.entry) } label: { Row(f.entry.symbol, f.entry.name, model.name(f.device)) }.lineButton()
                        }
                    }
                    .swipeActions { Button("Remove", systemImage: "star.slash") { model.setFavorite(f.device, f.entry, false) } }
                    .contextMenu { EntryMenu(device: f.device, entries: [f.entry], write: false, link: true) }
                }
            }
        }
    }
}

/// One device from the sidebar.
struct DeviceFiles: View {
    let device: Device
    @Environment(Model.self) private var model
    @Environment(\.go) private var go

    var body: some View {
        List { DeviceFolders(device: device) }
            .navigationTitle(device.name)
            .toolbar { ToolbarItem { Button("Details", systemImage: "info.circle") { go(.device(device.id)) } } }
            .refreshable { await model.readTop(device.id) }
            .task(id: model.reach) { if device.online { await model.readTop(device.id) } }
    }
}

struct DeviceFolders: View {
    let device: Device
    /// The heading above says already that it is off. That is on Files, where the folders of
    /// all devices are, side by side where there is room.
    var said = false
    @Environment(\.horizontalSizeClass) private var width
    @Environment(\.go) private var go
    @Environment(Model.self) private var model

    var body: some View {
        if let l = model.tops[device.id] {
            if l.entries.isEmpty { Text("No folders are shared").foregroundStyle(.secondary) } else if said, width != .compact {
                LazyVGrid(columns: [GridItem(.adaptive(minimum: 190), spacing: 20, alignment: .leading)], spacing: 8) {
                    ForEach(l.entries) { e in
                        Button { go(.folder(Spot(device: device.id, path: e.path))) } label: {
                            FolderLabel(name: e.name, gray: !device.online).frame(minHeight: 36).contentShape(.rect)
                        }
                        #if os(iOS)
                            .buttonStyle(.plain).hoverEffect()
                        #else
                            .buttonStyle(.line)
                        #endif
                        .contextMenu { menu(e, l) }
                    }
                }
                .listRowSeparator(.hidden)
            } else { ForEach(l.entries) { e in
                Lead(Stop.folder(Spot(device: device.id, path: e.path))) { FolderLabel(name: e.name, gray: !device.online) }
                    .contextMenu { menu(e, l) }
            } }
        } else if !device.online {
            if !said { Text(device.standing).foregroundStyle(.secondary) }
        } else if let why = model.silent[device.id] {
            Text(why).foregroundStyle(.secondary)
        } else {
            ForEach(0..<max(1, device.folders), id: \.self) { _ in FolderLabel(name: "Documents").redacted(reason: .placeholder) }
        }
    }
}

private extension DeviceFolders {
    @ViewBuilder func menu(_ e: Entry, _ l: Listing) -> some View { if device.online { EntryMenu(device: device.id, entries: [e], write: false, link: l.canShare, top: true) } }
}

struct FolderLabel: View {
    let name: String
    var note = ""
    var gray = false
    var body: some View { Row("folder.fill", name, note, color: Color(.folder), gray: gray) }
}
