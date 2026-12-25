import NetsplineKit
import SwiftUI

#if os(iOS)
    import NetsplineInside
    import UIKit

    /// iPhone and iPad: the program runs within the app, for as long as the app does.
    @MainActor final class Engine {
        let calls: Netspline?
        let problem: String
        let backup = Backup()
        let notices = Notices()
        let background = Background()
        private(set) var active = false
        private var asleep = false
        private var held = 0
        private var due = true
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
        /// Where the system gives more, `hold` says so.
        func scene(_ s: ScenePhase, _ model: Model) {
            switch s {
            case .background:
                active = false
                background.plan(backup: backup.plan.on)
                guard held == 0 else { return }
                guard model.sending else { return rest() }
                more = UIApplication.shared.beginBackgroundTask { [weak self] in self?.rest() }
            case .active:
                active = true
                over()
                wake()
                notices.seen()
                due = true
                catchUp(model)
            default: break
            }
        }

        func hold() {
            held += 1
            wake()
        }

        func release() {
            held -= 1
            if held == 0, !active { rest() }
        }

        func sending(_ model: Model) { background.sending(model) }

        func heard(_ model: Model) {
            notices.look(model)
            Inbox.tell(model)
            backup.tidy(model)
            catchUp(model)
        }

        /// What waited while the app was away: files from other apps and new photos. Right
        /// after the start it isn't known yet whether anyone is signed in.
        private func catchUp(_ model: Model) {
            guard due, active, model.state?.phase == .ready else { return }
            due = false
            Task {
                await Inbox.send(model)
                await backup.run(model)
            }
        }

        private func wake() {
            if asleep { calls?.wake() }
            asleep = false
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
#endif
