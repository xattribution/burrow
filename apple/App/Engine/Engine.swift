import NetsplineKit
import SwiftUI

#if os(iOS)
    import NetsplineInside
    import UIKit

    /// iPhone and iPad: the program runs within the app, for as long as the app does.
    @MainActor final class Engine {
        let calls: Netspline?
        let problem: String
        private var asleep = false
        private var more = UIBackgroundTaskIdentifier.invalid

        init() {
            let v = Bundle.main.infoDictionary?["CFBundleShortVersionString"] as? String ?? ""
            do {
                calls = Netspline(try Inside(.usual(name: UIDevice.current.name, server: Bundle.main.infoDictionary?["NetsplineServer"] as? String ?? "", version: v), keys: Keychain()))
                problem = ""
            } catch { (calls, problem) = (nil, error.localizedDescription) }
        }

        /// The system suspends the app soon after it leaves the screen. What is on its way to
        /// another device gets the half minute there is, and goes on when the app is back.
        func scene(_ s: ScenePhase, busy: Bool) {
            switch s {
            case .background:
                guard busy else { return rest() }
                more = UIApplication.shared.beginBackgroundTask { [weak self] in self?.rest() }
            case .active:
                over()
                if asleep { calls?.wake() }
                asleep = false
            default: break
            }
        }

        private func rest() {
            calls?.sleep()
            asleep = true
            over()
        }

        private func over() {
            guard more != .invalid else { return }
            UIApplication.shared.endBackgroundTask(more)
            more = .invalid
        }
    }
#else
    import AppKit
    import ServiceManagement

    /// The Mac: the program is a process of its own in the app's bundle, with the folders and
    /// the drive in Finder.
    @MainActor final class Engine {
        let calls: Netspline?
        let problem = ""
        private let program: Program

        init() {
            program = Program(Program.bundled) { what, on in
                guard what == "autostart" else { throw NetsplineError("Not known here") }
                if let on { if on { try SMAppService.mainApp.register() } else { try SMAppService.mainApp.unregister() } }
                return SMAppService.mainApp.status == .enabled
            }
            calls = Netspline(program)
        }

        func scene(_: ScenePhase, busy _: Bool) {}
        func stop() { program.stop() }
    }

    final class Quitting: NSObject, NSApplicationDelegate {
        var engine: Engine?
        func applicationWillTerminate(_: Notification) { engine?.stop() }
    }
#endif
