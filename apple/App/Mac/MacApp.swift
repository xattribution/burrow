#if os(macOS)
    import NetsplineKit
    import SwiftUI

    @main
    enum Start {
        @MainActor static func main() {
            #if DEBUG
                if let i = CommandLine.arguments.firstIndex(of: "--tour") { return Tour.run(URL(filePath: CommandLine.arguments[i + 1])) }
                if CommandLine.arguments.contains("--menus") {
                    Task {
                        NSApp.finishLaunching()
                        try? await Task.sleep(for: .seconds(4))
                        Tour.menus()
                        exit(0)
                    }
                }
            #endif
            NetsplineApp.main()
        }
    }

    struct NetsplineApp: App {
        @State private var model: Model
        @NSApplicationDelegateAdaptor private var delegate: Delegate

        init() {
            let m = Model(engine: Engine())
            _model = State(initialValue: m)
            Carried.calls = m.engine.calls
            m.follow()
            m.engine.watch(m)
            delegate.model = m
        }

        var body: some Scene {
            WindowGroup(id: "main", for: Spot.self) { $spot in
                Root(start: spot)
                    .environment(\.model, model)
                    .frame(minWidth: 760, minHeight: 440)
                    .onOpenURL { model.came($0) }
                    .handlesExternalEvents(preferring: ["*"], allowing: ["*"])
            }
            .defaultSize(width: 1180, height: 760)
            .commands { MacCommands(model: model) }

            Settings { SettingsWindow().environment(\.model, model) }

            MenuBarExtra { StatusMenu().environment(\.model, model) } label: { StatusMark(model: model) }
        }
    }

    // MARK: the menu bar item

    private struct StatusMark: View {
        let model: Model
        @Environment(\.openWindow) private var open
        var body: some View {
            Image(.menuBar).accessibilityLabel("Netspline").onAppear { model.engine.open = open }
        }
    }

    private struct StatusMenu: View {
        @Environment(\.model) private var model
        @Environment(\.openSettings) private var settings

        var body: some View {
            Button("Open Netspline") { model.engine.show() }
            if model.state?.phase == .ready {
                if let d = model.state?.drive, d.on, !d.path.isEmpty { Button("Show Drive in Finder") { NSWorkspace.shared.open(URL(filePath: d.path)) } }
                let now = model.copies.filter(\.running)
                if !model.unanswered.isEmpty || !now.isEmpty { Divider() }
                ForEach(model.unanswered, id: \.self) { w in Button(w.title) { lead(w.to) } }
                ForEach(now.prefix(5)) { c in
                    Button("\(c.name), \(c.total > 0 ? (Double(c.done) / Double(c.total)).formatted(.percent.precision(.fractionLength(0))) : "starting")") { lead(Wanted(tab: .transfers)) }
                }
                Divider()
                Button("Receive Files…") { lead(Wanted(tab: .links, sheet: .receive(nil))) }
            }
            Divider()
            Button("Settings…") {
                NSApp.activate()
                settings()
            }
            Button("Quit Netspline") { NSApp.terminate(nil) }
        }

        private func lead(_ w: Wanted) {
            model.wanted = w
            model.engine.show()
        }
    }

    struct Waits: Hashable {
        var title: String
        var id: String
        var to: Wanted
        static func == (a: Waits, b: Waits) -> Bool { a.id == b.id }
        func hash(into h: inout Hasher) { h.combine(id) }
    }

    extension Model {
        /// What the person has to answer.
        var unanswered: [Waits] {
            (state?.joins ?? []).map { Waits(title: "\(kindWord($0.kind)) wants to join…", id: $0.id, to: Wanted(tab: .devices, sheet: .approve($0))) }
                + asks.map { Waits(title: $0.title + "…", id: $0.id, to: Wanted(tab: .ais)) }
        }
    }

    // MARK: menus

    struct MacCommands: Commands {
        let model: Model
        @FocusedValue(\.folder) private var folder
        @FocusedValue(\.desk) private var desk
        @AppStorage("grid") private var grid = false
        @AppStorage("beside") private var beside = true
        @Environment(\.openURL) private var openURL

        var body: some Commands {
            SidebarCommands()
            ToolbarCommands()
            CommandGroup(after: .newItem) {
                item("New Folder", folder?.newFolder).keyboardShortcut("n", modifiers: [.shift, .command])
                Divider()
                item("Open", folder?.open).keyboardShortcut("o")
                item("Quick Look", folder?.look).keyboardShortcut("y")
                item("Get Info", folder?.info).keyboardShortcut("i")
                item("Rename", folder?.rename)
                item("Show in Finder", folder?.finder).keyboardShortcut("r", modifiers: [.option, .command])
                Divider()
                item("Upload Files…", folder?.upload).keyboardShortcut("u")
                item("Share Link…", folder?.link).keyboardShortcut("l", modifiers: [.shift, .command])
                item("Receive Files…", desk.map { d in { d.sheet = .receive(nil) } }).keyboardShortcut("r", modifiers: [.shift, .command])
                item("Add Device…", desk.map { d in { d.sheet = .addDevice } })
                Divider()
                item("Delete", folder?.delete).keyboardShortcut(.delete)
            }
            CommandGroup(after: .textEditing) { item("Find", desk.map { d in { d.finding = true } }).keyboardShortcut("f") }
            CommandGroup(before: .sidebar) {
                Picker("View", selection: $grid) {
                    Text("as Icons").tag(true).keyboardShortcut("1")
                    Text("as List").tag(false).keyboardShortcut("2")
                }
                .pickerStyle(.inline).labelsHidden()
                Divider()
                Button(beside ? "Hide Preview" : "Show Preview") { beside.toggle() }.keyboardShortcut("p", modifiers: [.shift, .command])
            }
            CommandMenu("Go") {
                item("Back", desk.flatMap { d in d.trail.before.isEmpty ? nil : { d.trail.back() } }).keyboardShortcut("[")
                item("Forward", desk.flatMap { d in d.trail.after.isEmpty ? nil : { d.trail.ahead() } }).keyboardShortcut("]")
                item("Enclosing Folder", folder?.above).keyboardShortcut(.upArrow)
                Divider()
                ForEach(Array(Side.places.enumerated()), id: \.offset) { i, p in
                    item(p.name, desk.map { d in { d.trail.visit(p.tab) } }).keyboardShortcut(KeyEquivalent(Character("\(i + 1)")), modifiers: [.option, .command])
                }
            }
            CommandGroup(replacing: .help) {
                if let h = model.state?.server.help, let u = URL(string: h) { Button("Netspline Help") { openURL(u) } }
            }
        }

        private func item(_ title: String, _ f: (() -> Void)?) -> some View { Button(title) { f?() }.disabled(f == nil) }
    }
#endif
