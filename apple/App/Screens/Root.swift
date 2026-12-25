import NetsplineKit
import SwiftUI

struct Root: View {
    @Environment(\.model) private var model
    /// The folder a window was opened for.
    var start: Spot?
    @State private var desk: Desk
    #if os(macOS)
        @Environment(\.appearsActive) private var active
    #endif

    init(start: Spot? = nil, desk: Desk? = nil) {
        self.start = start
        _desk = State(initialValue: desk ?? Desk())
    }

    var body: some View {
        @Bindable var model = model
        Group {
            if !model.problem.isEmpty {
                ContentUnavailableView("Netspline didn’t start", systemImage: "exclamationmark.triangle", description: Text(model.problem))
            } else if let s = model.state {
                if s.phase == .ready { Main() } else { Welcome(state: s) }
            } else {
                Color.clear
            }
        }
        .environment(\.desk, desk)
        .onAppear { Desk.front = desk }
        #if os(macOS)
            .onChange(of: active) { if active { Desk.front = desk } }
            .onAppear { if let start, desk.trail.before.isEmpty { desk.trail.begin(start) } }
        #endif
        .alert(model.trouble ?? "", isPresented: Binding { model.trouble != nil } set: { if !$0 { model.trouble = nil } }) {}
        .onChange(of: model.wanted, initial: true) {
            guard let w = model.wanted, model.state?.phase == .ready else { return }
            desk.go(w)
            model.wanted = nil
        }
    }
}

#if os(iOS)
/// The places. The system decides how they look: a bar at the foot of an iPhone, that or a
/// sidebar on an iPad. Mac/Main.swift is the Mac's.
struct Main: View {
    @Environment(\.model) private var model
    @Environment(\.desk) private var desk
    @Environment(\.horizontalSizeClass) private var width
    /// An open iPhone Duo is wide too, but its bar stands at the side and there is no sidebar.
    private var wide: Bool { width == .regular && UIDevice.current.userInterfaceIdiom == .pad }

    var body: some View {
        @Bindable var desk = desk
        TabView(selection: $desk.tab) {
            Tab("Files", systemImage: "folder", value: Tabs.files) { Place(tab: .files) { FilesPlace() } }
                .badge(wide ? 0 : model.asks.count)
            Tab("Links", systemImage: "link", value: Tabs.links) { Place(tab: .links) { LinksPlace() } }
            Tab("Transfers", systemImage: "arrow.up.arrow.down", value: Tabs.transfers) { Place(tab: .transfers) { TransfersPlace() } }
                .badge(model.moving)
            Tab("Devices", systemImage: "laptopcomputer.and.iphone", value: Tabs.devices) { Place(tab: .devices) { DevicesPlace() } }
                .badge(model.state?.joins.count ?? 0)
            Tab(value: Tabs.search, role: .search) { Place(tab: .search) { SearchPlace() } }
            if wide { // in a bar the menu of Files leads to them, so they need no room in it, nor a More
                TabSection("Devices") {
                    ForEach(model.others) { d in
                        Tab(d.name, systemImage: d.symbol, value: Tabs.device(d.id)) { Place(tab: .device(d.id)) { DeviceFiles(device: d) } }
                            .tabPlacement(.sidebarOnly)
                    }
                }
                .tabPlacement(.sidebarOnly)
                TabSection("More") {
                    Tab("Activity", systemImage: "clock", value: Tabs.activity) { Place(tab: .activity) { ActivityPage() } }.tabPlacement(.sidebarOnly)
                    Tab("AIs", systemImage: "sparkles", value: Tabs.ais) { Place(tab: .ais) { AIsPage() } }.badge(model.asks.count).tabPlacement(.sidebarOnly)
                    Tab("Recently Deleted", systemImage: "trash", value: Tabs.deleted) { Place(tab: .deleted) { DeletedPage() } }.tabPlacement(.sidebarOnly)
                    Tab("Settings", systemImage: "gear", value: Tabs.settings) { Place(tab: .settings) { SettingsPage() } }.tabPlacement(.sidebarOnly)
                }
                .tabPlacement(.sidebarOnly)
            }
        }
        .tabViewStyle(.sidebarAdaptable)
        .tabBarMinimizeBehavior(.onScrollDown)
        .background(Anchor(show: desk.show))
            .sheet(item: $desk.sheet) { SheetView(sheet: $0) }
            .focusedSceneValue(\.desk, desk)
            .onChange(of: wide) {
                // what only the sidebar has is reached another way in a narrow window
                guard !wide else { return }
                switch desk.tab {
                case .activity: desk.go(Wanted(tab: .files, stop: .activity))
                case .ais: desk.go(Wanted(tab: .files, stop: .ais))
                case .deleted: desk.go(Wanted(tab: .files, stop: .deleted))
                case .settings: desk.go(Wanted(tab: .files, stop: .settings))
                case .device: desk.tab = .files
                default: break
                }
            }
    }
}

#endif

struct SheetView: View {
    let sheet: Desk.Sheet
    var body: some View {
        switch sheet {
        case .share(let d, let e): ShareSheet(device: d, entry: e)
        case .receive(let s): ReceiveSheet(start: s)
        case .approve(let j): ApproveSheet(join: j)
        case .addDevice: AddDeviceSheet()
        case .move(let d, let es): MoveSheet(device: d, entries: es)
        case .copy(let d, let es): CopySheet(device: d, entries: es)
        case .send(let u): SendSheet(files: u)
        case .info(let d, let e): InfoSheet(device: d, entry: e)
        }
    }
}

extension Device {
    var symbol: String { kindSymbol(kind.rawValue) }
    var word: String { kindWord(kind.rawValue) }
    /// How it is reached, or since when it isn't.
    var standing: String {
        switch link {
        case .this: return "This device"
        case .home: return "On this network"
        case .direct: return "Direct"
        case .relay: return "Through Netspline Connect"
        case .ready: return "On"
        case .offline:
            guard let t = lastSeen, t.timeIntervalSince1970 > 0 else { return "Offline" }
            return "Offline since \(t.plain)"
        }
    }
}

nonisolated func kindSymbol(_ k: String) -> String {
    switch k {
    case "mac": "macbook"
    case "nas": "xserve"
    case "android": "smartphone"
    case "ios": "iphone"
    case "web": "globe"
    default: "desktopcomputer"
    }
}

nonisolated func kindWord(_ k: String) -> String {
    switch k {
    case "windows": "Windows PC"
    case "linux": "Linux computer"
    case "mac": "Mac"
    case "nas": "NAS"
    case "android": "Android phone"
    case "ios": "iPhone or iPad"
    case "web": "Browser"
    default: "Device"
    }
}
