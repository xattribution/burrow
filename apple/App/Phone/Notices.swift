#if os(iOS)
    import NetsplineKit
    import UserNotifications

    /// Notifications for what needs the person or has arrived. They come from the app itself,
    /// so only while it runs or when the system lets it look; there is no push service.
    @MainActor final class Notices: NSObject, UNUserNotificationCenterDelegate {
        private var center: UNUserNotificationCenter { .current() }
        private var model: Model?
        private var told = Set(UserDefaults.standard.stringArray(forKey: "told") ?? [])

        func start(_ model: Model) {
            self.model = model
            center.delegate = self
            center.setNotificationCategories([
                UNNotificationCategory(identifier: "ask", actions: [UNNotificationAction(identifier: "yes", title: "Allow", options: .authenticationRequired), UNNotificationAction(identifier: "no", title: "No", options: .authenticationRequired)], intentIdentifiers: []),
            ])
        }

        /// The system asks once; after that only its settings change it.
        @discardableResult func ask() async -> Bool { (try? await center.requestAuthorization(options: [.alert, .sound, .badge])) ?? false }
        func allowed() async -> UNAuthorizationStatus { await center.notificationSettings().authorizationStatus }

        func seen() {
            center.removeAllDeliveredNotifications()
            center.setBadgeCount(0)
        }

        func look(_ model: Model) {
            var new = false
            func say(_ id: String, _ title: String, _ body: String, kind: String = "", _ more: [String: String]) {
                guard told.insert(id).inserted else { return }
                new = true
                guard !model.engine.active else { return } // it is on the screen
                let c = UNMutableNotificationContent()
                (c.title, c.body, c.categoryIdentifier, c.userInfo, c.sound) = (title, body, kind, more, .default)
                c.badge = NSNumber(value: model.waiting)
                center.add(UNNotificationRequest(identifier: id, content: c, trigger: nil))
            }
            guard model.state?.phase == .ready else { return }
            for j in model.state?.joins ?? [] { say("join " + j.id, "\(kindWord(j.kind)) wants to join", "Approve it with the digits it shows.", ["join": j.id]) }
            for a in model.asks { say("ask " + a.id, a.title, a.why, kind: "ask", ["ask": a.id]) }
            for r in model.receives {
                for t in r.transfers ?? [] where t.state == "done" {
                    say("got \(r.id) \(t.id)", "\(count(t.files, "file")) from \(t.who.isEmpty ? "someone" : t.who)", "In \(Spot(device: "", path: r.path).name) on \(model.name(r.device ?? ""))", ["device": r.device ?? "", "path": r.outside ? "" : r.path])
                }
            }
            for c in model.copies where c.state == .failed { say("copy " + c.id, "\(c.name) wasn’t sent", c.error, ["copy": c.id]) }
            if new { UserDefaults.standard.set(Array(told.suffix(2000)), forKey: "told") }
        }

        nonisolated func userNotificationCenter(_: UNUserNotificationCenter, willPresent _: UNNotification) async -> UNNotificationPresentationOptions { [] }

        nonisolated func userNotificationCenter(_: UNUserNotificationCenter, didReceive r: UNNotificationResponse) async {
            let info = r.notification.request.content.userInfo as? [String: String] ?? [:], what = r.actionIdentifier
            await answered(info, what)
        }

        private func answered(_ info: [String: String], _ what: String) async {
            guard let model else { return }
            if let id = info["ask"], what == "yes" || what == "no" {
                model.engine.hold()
                await model.refresh()
                await model.readAsks(now: true)
                if let a = model.asks.first(where: { $0.id == id }) { await model.answer(a, what == "yes") }
                return model.engine.release()
            }
            if let id = info["join"] {
                await model.refresh()
                model.wanted = Wanted(tab: .devices, sheet: model.state?.joins.first { $0.id == id }.map { .approve($0) })
            } else if info["ask"] != nil { model.wanted = Wanted(tab: .files, stop: .ais) } else if let p = info["path"], let d = info["device"], !p.isEmpty { model.wanted = Wanted(tab: .files, stop: .folder(Spot(device: d, path: p))) } else { model.wanted = Wanted(tab: .transfers) }
        }
    }
#endif
