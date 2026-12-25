import NetsplineKit
import SwiftUI

struct Root: View {
    @Environment(Model.self) private var model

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
        .alert(model.trouble ?? "", isPresented: Binding { model.trouble != nil } set: { if !$0 { model.trouble = nil } }) {}
    }
}

enum Tabs: Hashable { case files, transfers, devices, search, device(String) }

/// The places. The system decides how they look: a bar at the foot of an iPhone, a sidebar on
/// the Mac, either on an iPad.
struct Main: View {
    @Environment(Model.self) private var model
    @State private var tab = Tabs.files
    #if os(iOS)
        @Environment(\.horizontalSizeClass) private var width
        private var sidebar: Bool { width == .regular }
    #else
        private let sidebar = true
    #endif

    var body: some View {
        TabView(selection: $tab) {
            Tab("Files", systemImage: "folder", value: Tabs.files) { FilesPlace() }
            Tab("Transfers", systemImage: "arrow.up.arrow.down", value: Tabs.transfers) { TransfersPlace() }
                .badge(model.copies.count(where: \.running))
            Tab("Devices", systemImage: "laptopcomputer.and.iphone", value: Tabs.devices) { DevicesPlace() }
                .badge(model.state?.joins.count ?? 0)
            Tab(value: Tabs.search, role: .search) { SearchPlace() }
            if sidebar { // Files lists them all, so they need no room in a bar, nor a More in it
                TabSection("Devices") {
                    ForEach(model.others) { d in
                        Tab(d.name, systemImage: d.symbol, value: Tabs.device(d.id)) { DevicePlace(device: d) }
                            .tabPlacement(.sidebarOnly)
                    }
                }
                .tabPlacement(.sidebarOnly)
            }
        }
        .tabViewStyle(.sidebarAdaptable)
        #if os(iOS)
        .tabBarMinimizeBehavior(.onScrollDown)
        #endif
    }
}

extension Device {
    var symbol: String {
        switch kind {
        case .windows, .linux: "desktopcomputer"
        case .mac: "macbook"
        case .nas: "externaldrive.connected.to.line.below"
        case .android: "smartphone"
        case .ios: "iphone"
        case .web: "globe"
        case .other: "desktopcomputer"
        }
    }
    var word: String {
        switch kind {
        case .windows: "Windows PC"
        case .linux: "Linux computer"
        case .mac: "Mac"
        case .nas: "NAS"
        case .android: "Android phone"
        case .ios: "iPhone"
        case .web: "Browser"
        case .other: "Device"
        }
    }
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
            return "Offline since " + t.formatted(date: Calendar.current.isDateInToday(t) ? .omitted : .abbreviated, time: .shortened)
        }
    }
}

extension Int64 { var bytes: String { formatted(.byteCount(style: .file)) } }
