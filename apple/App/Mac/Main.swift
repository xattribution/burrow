#if os(macOS)
    import NetsplineKit
    import SwiftUI

    /// A window: the places, favorites and devices at the side, what is chosen there, and a
    /// preview beside it.
    struct Main: View {
        @Environment(Model.self) private var model
        @Environment(Desk.self) private var desk
        @AppStorage("beside") private var beside = true
        @AppStorage("setup") private var done = false
        @State private var coding = false

        var body: some View {
            @Bindable var desk = desk
            if !done, model.state?.folders.isEmpty == true || coding {
                if coding { FirstCode { done = true } } else {
                    FirstFolders { if let a = model.state?.account, a.manager, !a.recoveryExists { coding = true } else { done = true } }
                }
            } else {
                NavigationSplitView {
                    Side().navigationSplitViewColumnWidth(min: 190, ideal: 230, max: 340)
                } detail: {
                    place
                        .inspector(isPresented: Binding { beside && previews } set: { if previews { beside = $0 } }) { Beside().inspectorColumnWidth(min: 220, ideal: 290, max: 520) }
                        .toolbar {
                            ToolbarItemGroup(placement: .navigation) {
                                Button("Back", systemImage: "chevron.backward") { desk.trail.back() }.disabled(desk.trail.before.isEmpty)
                                Button("Forward", systemImage: "chevron.forward") { desk.trail.ahead() }.disabled(desk.trail.after.isEmpty)
                            }
                            if previews {
                                ToolbarSpacer(.fixed)
                                ToolbarItem { Button("Preview", systemImage: "sidebar.trailing") { beside.toggle() } }
                            }
                        }
                        .searchable(text: $desk.query, isPresented: $desk.finding, placement: .toolbar, prompt: "Search")
                }
                .environment(\.go, Go(id: desk.id) { s in
                    desk.query = ""
                    desk.trail.visit(desk.tab, s)
                })
                .sheet(item: $desk.sheet) { SheetView(sheet: $0) }
                .focusedSceneValue(\.desk, desk)
                .onChange(of: desk.trail.here) { (desk.picked, desk.query) = (Picked(), "") }
            }
        }

        private var searching: Bool { desk.query.count > 1 }
        /// Only where there are files to see.
        private var previews: Bool {
            if searching { return true }
            if case .folder = desk.trail.here.stop { return true }
            return false
        }

        @ViewBuilder private var place: some View {
            let h = desk.trail.here
            if searching { SearchPlace() } else {
                Group {
                    if let s = h.stop { StopView(stop: s) } else {
                        switch h.tab {
                        case .links: LinksPlace()
                        case .transfers: TransfersPlace()
                        case .devices: DevicesPlace()
                        case .activity: ActivityPage()
                        case .ais: AIsPage()
                        case .deleted: DeletedPage()
                        case .device(let id): if let d = model.device(id) { DeviceFiles(device: d) }
                        default: FilesPlace()
                        }
                    }
                }
                .id(h)
            }
        }
    }

    struct Side: View {
        struct Place: Hashable { var name: String; var symbol: String; var tab: Tabs }
        static let places = [
            Place(name: "Files", symbol: "folder", tab: .files), Place(name: "Links", symbol: "link", tab: .links),
            Place(name: "Transfers", symbol: "arrow.up.arrow.down", tab: .transfers), Place(name: "Devices", symbol: "laptopcomputer.and.iphone", tab: .devices),
            Place(name: "Activity", symbol: "clock", tab: .activity), Place(name: "AIs", symbol: "sparkles", tab: .ais),
            Place(name: "Recently Deleted", symbol: "trash", tab: .deleted),
        ]
        @Environment(Model.self) private var model
        @Environment(Desk.self) private var desk
        @Environment(\.undoManager) private var undo
        @Environment(\.openWindow) private var window
        @AppStorage("closed") private var closed = ""

        var body: some View {
            List(selection: Binding<Trail.Side?> { desk.trail.here.side } set: { if let s = $0 { pick(s) } }) {
                Section {
                    ForEach(Self.places, id: \.self) { p in Label(p.name, systemImage: p.symbol).badge(badge(p.tab)).tag(Trail.Side.tab(p.tab)) }
                }
                if !model.favorites.filter(\.entry.dir).isEmpty {
                    Section("Favorites") {
                        ForEach(model.favorites.filter(\.entry.dir)) { f in folder(Spot(device: f.device, path: f.entry.path), f.entry, fav: true) }
                    }
                }
                Section("Devices") {
                    ForEach(model.others) { d in
                        DisclosureGroup(isExpanded: Binding { d.online && !closed.contains(d.id) } set: { closed = $0 ? closed.replacing(d.id + " ", with: "") : closed + d.id + " " }) {
                            ForEach(model.tops[d.id]?.entries ?? []) { e in folder(Spot(device: d.id, path: e.path), e, fav: false) }
                        } label: {
                            Label(d.name, systemImage: d.symbol).foregroundStyle(d.online ? .primary : .secondary)
                        }
                        .tag(Trail.Side.tab(.device(d.id)))
                    }
                }
            }
            .task(id: model.reach) { await model.readHome() }
        }

        private func folder(_ s: Spot, _ e: Entry, fav: Bool) -> some View {
            Label { Text(e.name) } icon: { Image(systemName: "folder.fill").foregroundStyle(Color(.folder)) }
                .tag(fav ? Trail.Side.favorite(s) : .folder(s))
                .dropDestination(for: Brought.self) { all, _ in model.put(all, into: s, undo: undo) }
                .contextMenu {
                    Button("Open in New Window", systemImage: "macwindow.badge.plus") { window(id: "main", value: s) }
                    if fav { Button("Remove from Favorites", systemImage: "star.slash") { model.setFavorite(s.device, e, false) } } else { Button("Receive Files Here…", systemImage: "tray.and.arrow.down") { desk.sheet = .receive(s) } }
                }
        }

        private func pick(_ s: Trail.Side) {
            desk.query = ""
            switch s {
            case .tab(let t): desk.trail.visit(t, from: s)
            case .folder(let x), .favorite(let x): desk.trail.visit(.files, .folder(x), from: s)
            }
        }

        private func badge(_ t: Tabs) -> Int {
            switch t {
            case .transfers: model.moving
            case .devices: model.state?.joins.count ?? 0
            case .ais: model.asks.count
            default: 0
            }
        }
    }

    /// A row that is a button from edge to edge.
    struct LineStyle: ButtonStyle {
        func makeBody(configuration c: Configuration) -> some View { Line(c: c) }
        private struct Line: View {
            let c: Configuration
            @State private var over = false
            var body: some View {
                c.label
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.vertical, 4)
                    .contentShape(.rect)
                    .background { RoundedRectangle(cornerRadius: 8).fill(c.isPressed ? AnyShapeStyle(.fill.secondary) : over ? AnyShapeStyle(.fill.quaternary) : AnyShapeStyle(.clear)).padding(.horizontal, -8) }
                    .onHover { over = $0 }
            }
        }
    }
    extension ButtonStyle where Self == LineStyle { static var line: LineStyle { LineStyle() } }

    /// What of the file menu only a Mac has.
    struct MacEntryItems: View {
        let device: String
        let entries: [Entry]
        @Environment(Model.self) private var model
        @Environment(Desk.self) private var desk
        @Environment(\.openWindow) private var window

        var body: some View {
            if entries.count == 1, entries[0].dir { Button("Open in New Window", systemImage: "macwindow.badge.plus") { window(id: "main", value: Spot(device: device, path: entries[0].path)) } }
            Button("Quick Look", systemImage: "eye") { desk.look.show(model, device, entries) }
            if model.device(device)?.this == true || model.state?.drive?.on == true { Button("Show in Finder", systemImage: "finder") { model.reveal(device, entries) } }
            if model.device(device)?.this != true { Button("Download", systemImage: "arrow.down.circle") { model.download(desk, device, entries) } }
        }
    }

    extension Model {
        func reveal(_ device: String, _ es: [Entry]) {
            Task {
                var us: [URL] = []
                for e in es { if let u = await real(device, e) { us.append(u) } }
                if us.isEmpty { trouble = "It isn’t in the drive right now." } else { NSWorkspace.shared.activateFileViewerSelecting(us) }
            }
        }
    }
#endif
