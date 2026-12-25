#if os(iOS)
    import BackgroundTasks
    import NetsplineKit
    import SwiftUI

    /// The time iOS gives the app when it isn't on screen.
    @MainActor final class Background {
        private static let look = "com.netspline.app.look", photos = "com.netspline.app.photos", send = "com.netspline.app.send."
        private var going = false

        /// Has to be called before the app has started.
        func register(_ model: Model) {
            let s = BGTaskScheduler.shared
            s.register(forTaskWithIdentifier: Self.look, using: .main) { t in self.give(t, model) { await model.readReceives() } }
            s.register(forTaskWithIdentifier: Self.photos, using: .main) { t in
                self.give(t, model) {
                    await model.engine.backup.run(model)
                    await self.watch(model, nil)
                }
            }
        }

        /// Asks for the next time: every now and then to hear what is new, and at night for photos.
        func plan(backup: Bool) {
            let r = BGAppRefreshTaskRequest(identifier: Self.look)
            r.earliestBeginDate = Date(timeIntervalSinceNow: 15 * 60)
            try? BGTaskScheduler.shared.submit(r)
            guard backup else { return BGTaskScheduler.shared.cancel(taskRequestWithIdentifier: Self.photos) }
            let p = BGProcessingTaskRequest(identifier: Self.photos)
            (p.requiresNetworkConnectivity, p.earliestBeginDate) = (true, Date(timeIntervalSinceNow: 30 * 60))
            try? BGTaskScheduler.shared.submit(p)
        }

        nonisolated private func give(_ task: BGTask, _ model: Model, _ f: @escaping @MainActor () async -> Void) {
            nonisolated(unsafe) let task = task
            MainActor.assumeIsolated {
                model.engine.hold()
                let work = Task {
                    await model.refresh()
                    await Inbox.send(model)
                    await f()
                    self.plan(backup: model.engine.backup.plan.on)
                    model.engine.release()
                    task.setTaskCompleted(success: !Task.isCancelled)
                }
                task.expirationHandler = { work.cancel() }
            }
        }

        /// Lets what the person just sent go on when they leave the app. The system shows its
        /// progress then, and a way to stop it.
        func sending(_ model: Model) {
            guard model.engine.active, model.sending, !going else { return }
            let id = Self.send + UUID().uuidString
            let ok = BGTaskScheduler.shared.register(forTaskWithIdentifier: id, using: .main) { task in
                nonisolated(unsafe) let task = task
                MainActor.assumeIsolated {
                    self.going = true
                    model.engine.hold()
                    let work = Task {
                        await self.watch(model, task as? BGContinuedProcessingTask)
                        self.going = false
                        model.engine.release()
                        task.setTaskCompleted(success: !Task.isCancelled)
                    }
                    task.expirationHandler = { work.cancel() }
                }
            }
            guard ok else { return }
            let r = BGContinuedProcessingTaskRequest(identifier: id, title: "Sending files", subtitle: words(model))
            r.strategy = .fail // later is of no use: the app may be suspended by then
            try? BGTaskScheduler.shared.submit(r)
        }

        private func words(_ model: Model) -> String {
            let c = model.copies.filter(\.running)
            return c.count == 1 ? "\(c[0].name) to \(model.name(c[0].toDevice))" : "\(c.count) items"
        }

        private func watch(_ model: Model, _ task: BGContinuedProcessingTask?) async {
            while !Task.isCancelled, model.sending {
                let c = model.copies.filter { $0.running || $0.state == .done }
                task?.progress.totalUnitCount = max(1, c.reduce(0) { $0 + $1.total })
                task?.progress.completedUnitCount = c.reduce(0) { $0 + min($1.done, $1.total) }
                task?.updateTitle("Sending files", subtitle: words(model))
                try? await Task.sleep(for: .seconds(1))
                await model.refresh()
            }
        }
    }
#endif
