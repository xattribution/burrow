import NetsplineKit
import SwiftUI

enum Tabs: Hashable { case files, links, transfers, devices, search, activity, ais, deleted, settings, device(String) }

/// A screen one can go to from anywhere.
enum Stop: Hashable { case folder(Spot), link(String, String), device(String), deleted, activity, ais, handed(String, AIShare), settings, recovery, backup, albums }

struct Wanted: Equatable { var tab: Tabs; var stop: Stop?; var sheet: Desk.Sheet? }

/// What one window shows and does. An iPad can have several.
@MainActor @Observable final class Desk {
    enum Sheet: Identifiable, Equatable {
        case share(String, Entry), receive(Spot?), approve(AppState.Join), addDevice
        case move(String, [Entry]), copy(String, [Entry]), send([URL]), info(String, Entry)
        var id: String {
            switch self {
            case .share(let d, let e): "share \(d) \(e.path)"
            case .receive: "receive"
            case .approve(let j): "approve \(j.id)"
            case .addDevice: "add"
            case .move: "move"
            case .copy: "copy"
            case .send: "send"
            case .info(let d, let e): "info \(d) \(e.path)"
            }
        }
    }

    var tab = Tabs.files
    /// Taken by the place of the tab, once it is on screen.
    var next: Stop?
    var sheet: Sheet?
    /// What is being fetched to be shown, and how much of it has come.
    private(set) var fetching: (id: String, done: Int64)?
    /// On the Mac the system shows it over the window.
    var shown: URL?
    @ObservationIgnored private var work: Task<Void, Never>?
    #if os(iOS)
        @ObservationIgnored let show = Show()
    #endif

    func go(_ w: Wanted) { (tab, next, sheet) = (w.tab, w.stop, w.sheet) }

    /// Opens a file. The others around it can be reached from there by swiping.
    func open(_ model: Model, _ device: String, _ e: Entry, among: [Entry] = []) {
        #if os(iOS)
            if Film.plays(e), Opened.here(device, e) == nil { return show.film(model, device, e) }
        #endif
        get(model, device, [e]) { [weak self] urls in
            #if os(iOS)
                self?.show.look(model, device, among.contains(e) ? among.filter { !$0.dir && !Film.plays($0) || $0 == e } : [e], e)
            #else
                self?.shown = urls.first
            #endif
        }
    }

    /// Fetches files and hands them to the system's share sheet.
    func export(_ model: Model, _ device: String, _ es: [Entry]) {
        get(model, device, es) { [weak self] urls in
            #if os(iOS)
                self?.show.share(urls)
            #else
                self?.shown = urls.first
            #endif
        }
    }

    func stop() {
        work?.cancel()
        fetching = nil
    }

    private func get(_ model: Model, _ device: String, _ es: [Entry], then: @escaping ([URL]) -> Void) {
        stop()
        work = Task {
            let calls = model.calls
            var urls: [URL] = []
            for e in es {
                let id = device + "/" + e.path
                if Opened.here(device, e) == nil { fetching = (id, 0) }
                guard await model.run({ _ in
                    urls.append(try await Opened.fetch(calls, device, e) { n in Task { @MainActor in if self.fetching?.id == id { self.fetching = (id, n) } } })
                    try Task.checkCancellation()
                }) else { break }
            }
            if Task.isCancelled { return }
            fetching = nil
            if urls.count == es.count { then(urls) }
        }
    }
}

/// Goes to a screen from wherever one is.
struct Go: Equatable {
    var id = UUID()
    var way: @MainActor (Stop) -> Void = { _ in }
    func callAsFunction(_ s: Stop) { way(s) }
    static func == (a: Go, b: Go) -> Bool { a.id == b.id }
}

extension EnvironmentValues { @Entry var go = Go() }

/// One of the places, with the way one went from it.
struct Place<Root: View>: View {
    let tab: Tabs
    @ViewBuilder let root: Root
    @State private var path: [Stop] = []
    @State private var id = UUID()
    @Environment(Desk.self) private var desk

    var body: some View {
        NavigationStack(path: $path) {
            root.navigationDestination(for: Stop.self) { StopView(stop: $0) }
        }
        .environment(\.go, Go(id: id) { path.append($0) })
        .focusedSceneValue(\.back, path.isEmpty ? nil : Back(depth: path.count) { path.removeLast() })
        .onChange(of: desk.next, initial: true) { take() }
        .onChange(of: desk.tab) { take() }
    }

    private func take() {
        guard desk.tab == tab, let n = desk.next else { return }
        (path, desk.next) = ([n], nil)
    }
}

struct StopView: View {
    let stop: Stop
    var body: some View {
        switch stop {
        case .folder(let s): FolderView(spot: s)
        case .link(let d, let id): LinkPage(device: d, id: id)
        case .device(let id): DevicePage(id: id)
        case .deleted: DeletedPage()
        case .activity: ActivityPage()
        case .ais: AIsPage()
        case .handed(let d, let s): HandedPage(server: d, share: s)
        case .settings: SettingsPage()
        case .recovery: RecoveryPage()
        case .backup:
            #if os(iOS)
                BackupPage()
            #endif
        case .albums:
            #if os(iOS)
                AlbumsPage()
            #endif
        }
    }
}
