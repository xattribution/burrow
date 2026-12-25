#if os(iOS)
    import NetsplineKit
    import SwiftUI

    /// The app's side of the share extension.
    @MainActor enum Inbox {
        private static var told: Handover.Places?
        private static var busy = false

        /// Tells the extension where files can go.
        static func tell(_ model: Model) {
            guard let s = model.state else { return }
            guard s.phase == .ready else {
                if s.phase != .check { (told, _) = (nil, Handover.save(nil)) }
                return
            }
            let devices = model.others.map { d in
                Handover.Places.Device(id: d.id, name: d.name, symbol: d.symbol, folders: (model.tops[d.id]?.entries ?? []).map { .init(device: d.id, path: $0.path, name: $0.name, on: d.name) })
            }
            let used = Used.all().compactMap { u in model.device(u.device).map { Handover.Places.Folder(device: u.device, path: u.path, name: u.name, on: $0.name) } }
            let now = Handover.Places(used: used, devices: devices.filter { !$0.folders.isEmpty })
            guard now != told, !now.devices.isEmpty else { return }
            (told, _) = (now, Handover.save(now))
        }

        /// Sends what the extension left.
        static func send(_ model: Model) async {
            guard !busy, model.state?.phase == .ready else { return }
            busy = true
            defer { busy = false }
            var some = false
            for p in Handover.Parcel.all() {
                guard let to = p.to else { continue }
                let files = (try? FileManager.default.contentsOfDirectory(at: p.files, includingPropertiesForKeys: nil)) ?? []
                for f in files {
                    guard await model.run({ try await $0.send(f, to: to.device, folder: to.path) }) else { return } // it stays for the next time
                    try? FileManager.default.removeItem(at: f)
                    some = true
                }
                Used.add(Spot(device: to.device, path: to.path))
                p.drop()
            }
            guard some else { return }
            await model.refresh()
            model.engine.sending(model)
        }
    }
#endif
