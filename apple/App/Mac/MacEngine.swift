#if os(macOS)
    import AppKit
    import NetsplineKit
    import Quartz
    import ServiceManagement
    import SwiftUI

    /// The Mac: the program is a process of its own in the app's bundle, with the folders and
    /// the drive in Finder.
    @MainActor final class Engine {
        let calls: Netspline?
        let problem = ""
        let notices = Notices()
        /// Set by the menu bar item, which is there when no window is.
        var open: OpenWindowAction?
        private let program: Program

        init() {
            program = Program(Program.bundled) { what, on in
                guard what == "autostart" else { throw NetsplineError("Not known here") }
                if let on { try Login.set(on) }
                return Login.on
            }
            calls = Netspline(program)
        }

        var active: Bool { NSApp.isActive }

        func scene(_: ScenePhase, _: Model) {}
        func hold() {}
        func release() {}
        func sending(_: Model) {}
        func heard(_ model: Model) { notices.look(model) }
        func stop() { program.stop() }

        /// What nothing tells of by itself: files that came through a link, and what AIs ask.
        func watch(_ model: Model) {
            notices.start(model)
            Task {
                while true {
                    try? await Task.sleep(for: .seconds(60))
                    guard model.state?.phase == .ready else { continue }
                    await model.readReceives()
                    await model.readAsks()
                    notices.look(model)
                }
            }
        }

        /// Brings a window to the front, or a new one where none is.
        func show() {
            NSApp.setActivationPolicy(.regular)
            NSApp.activate()
            if let w = NSApp.windows.first(where: { $0.identifier?.rawValue.hasPrefix("main") == true && ($0.isVisible || $0.isMiniaturized) }) {
                w.isMiniaturized ? w.deminiaturize(nil) : w.makeKeyAndOrderFront(nil)
            } else { open?(id: "main") }
        }
    }

    nonisolated enum Login {
        static var on: Bool { SMAppService.mainApp.status == .enabled }
        static func set(_ on: Bool) throws {
            if on { try SMAppService.mainApp.register() } else { try SMAppService.mainApp.unregister() }
        }
    }

    final class Delegate: NSObject, NSApplicationDelegate {
        var model: Model?

        /// Started with the Mac: only the menu bar item, until someone wants a window.
        func applicationDidFinishLaunching(_: Notification) {
            let e = NSAppleEventManager.shared().currentAppleEvent
            let login = e?.eventID == kAEOpenApplication && e?.paramDescriptor(forKeyword: keyAEPropData)?.enumCodeValue == keyAELaunchedAsLogInItem
            guard login || CommandLine.arguments.contains("--hidden") else { return }
            NSApp.setActivationPolicy(.accessory)
            for w in NSApp.windows where w.identifier?.rawValue.hasPrefix("main") == true { w.close() }
        }

        func applicationShouldTerminateAfterLastWindowClosed(_: NSApplication) -> Bool { false }
        func applicationShouldHandleReopen(_: NSApplication, hasVisibleWindows: Bool) -> Bool {
            if !hasVisibleWindows { model?.engine.show() }
            return hasVisibleWindows
        }
        func applicationDidBecomeActive(_: Notification) { model?.engine.notices.seen() }
        func applicationWillTerminate(_: Notification) { model?.engine.stop() }

        // the system looks along the responders for whoever fills the Quick Look panel
        nonisolated override func acceptsPreviewPanelControl(_: QLPreviewPanel!) -> Bool { MainActor.assumeIsolated { Look.now != nil } }
        nonisolated override func beginPreviewPanelControl(_ panel: QLPreviewPanel!) {
            let p = panel!
            MainActor.assumeIsolated { (p.dataSource, p.delegate) = (Look.now, Look.now) }
        }
        nonisolated override func endPreviewPanelControl(_: QLPreviewPanel!) { MainActor.assumeIsolated { Look.now?.stop() } }
    }
#endif
