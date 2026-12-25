#if os(iOS)
    import Network
    import NetsplineKit
    import Photos
    import SwiftUI

    /// Sends new photos and videos to a folder. New is what came into the chosen albums after
    /// the backup was turned on; nothing is ever deleted, on neither side.
    @MainActor @Observable final class Backup: NSObject, PHPhotoLibraryChangeObserver {
        struct Plan: Codable, Equatable {
            var on = false
            var to: Spot?
            /// Empty for the whole library.
            var albums: [String] = []
            var wifi = true
            /// Also what was there before.
            var earlier = false
        }

        enum Now: Equatable { case idle, noAccess, noWiFi, away, sending(left: Int) }

        private(set) var plan: Plan
        private(set) var now = Now.idle
        private(set) var last: Date?
        /// What isn't to be sent: what was sent, and what was there before.
        @ObservationIgnored private var sent: Set<UInt64>
        @ObservationIgnored private var before: Set<UInt64>
        @ObservationIgnored private var mine = Set(UserDefaults.standard.stringArray(forKey: "backup copies") ?? [])
        @ObservationIgnored private var busy = false
        @ObservationIgnored private var again = false
        @ObservationIgnored private weak var model: Model?
        @ObservationIgnored private let net = NWPathMonitor()

        override init() {
            let d = UserDefaults.standard
            plan = d.data(forKey: "backup").flatMap { try? JSONDecoder().decode(Plan.self, from: $0) } ?? Plan()
            last = d.object(forKey: "backup last") as? Date
            (sent, before) = (Self.load("sent"), Self.load("before"))
            super.init()
            net.start(queue: .main)
        }

        func start(_ model: Model) {
            self.model = model
            if plan.on, allowed { PHPhotoLibrary.shared().register(self) }
        }

        nonisolated func photoLibraryDidChange(_: PHChange) { Task { @MainActor in if let model { await run(model) } } }

        var allowed: Bool { [.authorized, .limited].contains(PHPhotoLibrary.authorizationStatus(for: .readWrite)) }

        // MARK: what the person chooses

        func turn(on: Bool, to: Spot? = nil) async {
            guard on else { return change { $0.on = false } }
            guard await PHPhotoLibrary.requestAuthorization(for: .readWrite) != .denied, allowed else { return now = .noAccess }
            now = .idle
            before = Set(assets(plan.albums).map(\.localIdentifier.hashed)).subtracting(sent)
            Self.save(before, "before")
            change { ($0.on, $0.to) = (true, to ?? $0.to) }
            PHPhotoLibrary.shared().register(self)
        }

        func change(_ f: (inout Plan) -> Void) {
            var p = plan
            f(&p)
            for a in p.albums where !plan.albums.contains(a) && p.on { // what is in it by now was there before
                before.formUnion(Set(assets([a]).map(\.localIdentifier.hashed)).subtracting(sent))
                Self.save(before, "before")
            }
            plan = p
            UserDefaults.standard.set(try? JSONEncoder().encode(p), forKey: "backup")
            if p.on, let model { Task { await run(model) } }
        }

        func forget() {
            (plan, sent, before, last, now) = (Plan(), [], [], nil, .idle)
            for k in ["backup", "backup last"] { UserDefaults.standard.removeObject(forKey: k) }
            Self.save([], "sent")
            Self.save([], "before")
        }

        // MARK: sending

        private func assets(_ albums: [String]) -> [PHAsset] {
            let o = PHFetchOptions()
            o.sortDescriptors = [NSSortDescriptor(key: "creationDate", ascending: true)]
            var out: [PHAsset] = [], had: Set<String> = []
            func take(_ r: PHFetchResult<PHAsset>) { r.enumerateObjects { a, _, _ in if had.insert(a.localIdentifier).inserted { out.append(a) } } }
            if albums.isEmpty { take(PHAsset.fetchAssets(with: o)) } else {
                PHAssetCollection.fetchAssetCollections(withLocalIdentifiers: albums, options: nil).enumerateObjects { c, _, _ in take(PHAsset.fetchAssets(in: c, options: o)) }
            }
            return out
        }

        func run(_ model: Model) async {
            guard plan.on, let to = plan.to, model.state?.phase == .ready else { return }
            guard !busy else { return again = true }
            guard allowed else { return now = .noAccess }
            busy = true
            defer { busy = false }
            repeat {
                again = false
                let todo = assets(plan.albums).filter { let h = $0.localIdentifier.hashed; return !sent.contains(h) && (plan.earlier || !before.contains(h)) }
                for (i, a) in todo.enumerated() {
                    guard plan.on, plan.to == to, !Task.isCancelled else { return now = .idle }
                    if plan.wifi, net.currentPath.isExpensive || net.currentPath.usesInterfaceType(.cellular) { return now = .noWiFi }
                    guard model.device(to.device)?.online == true else { return now = .away }
                    now = .sending(left: todo.count - i)
                    // a few at a time: each is on this phone twice until it has arrived
                    while !Task.isCancelled, model.copies.count(where: \.running) > 3 {
                        try? await Task.sleep(for: .seconds(1))
                        await model.refresh()
                    }
                    do { try await send(a, to, model.calls) } catch let e as NetsplineError where e.away { return now = .away } catch { continue } // the next time again
                    sent.insert(a.localIdentifier.hashed)
                    Self.add(a.localIdentifier.hashed, "sent")
                }
                if !todo.isEmpty { await model.refresh() }
            } while again
            now = .idle
            last = .now
            UserDefaults.standard.set(last, forKey: "backup last")
        }

        /// The picture as it looks now, also when it was edited, and the film of a Live Photo.
        private func send(_ a: PHAsset, _ to: Spot, _ calls: Netspline) async throws {
            let all = PHAssetResource.assetResources(for: a)
            func first(_ t: PHAssetResourceType...) -> PHAssetResource? { t.lazy.compactMap { t in all.first { $0.type == t } }.first }
            let main = a.mediaType == .video ? first(.fullSizeVideo, .video) : first(.fullSizePhoto, .photo)
            let name = first(.photo, .video)?.originalFilename ?? main?.originalFilename ?? "Photo"
            let dir = URL.temporaryDirectory.appending(path: UUID().uuidString)
            try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
            defer { try? FileManager.default.removeItem(at: dir) }
            for r in [main, a.mediaType == .video ? nil : first(.fullSizePairedVideo, .pairedVideo)].compactMap(\.self) {
                let ext = (r.originalFilename as NSString).pathExtension
                let file = dir.appending(path: (name as NSString).deletingPathExtension + (ext.isEmpty ? "" : "." + ext))
                let o = PHAssetResourceRequestOptions()
                o.isNetworkAccessAllowed = !plan.wifi || !net.currentPath.isExpensive
                try await PHAssetResourceManager.default().writeData(for: r, toFile: file, options: o)
                if let d = a.creationDate { try? FileManager.default.setAttributes([.modificationDate: d], ofItemAtPath: file.path) }
                mine.insert(try await calls.send(file, to: to.device, folder: to.path))
                UserDefaults.standard.set(Array(mine), forKey: "backup copies")
            }
        }

        /// Photos that have arrived would fill the list of transfers, so they leave it.
        func tidy(_ model: Model) {
            let done = model.copies.filter { $0.state == .done && mine.contains($0.id) }.map(\.id)
            guard !done.isEmpty else { return }
            mine.subtract(done)
            UserDefaults.standard.set(Array(mine), forKey: "backup copies")
            Task { for id in done { try? await model.calls.endCopy(id) } }
        }

        // MARK: what it remembers

        private static func file(_ name: String) -> URL { URL.applicationSupportDirectory.appending(path: "Netspline/Photos " + name) }
        private static func load(_ name: String) -> Set<UInt64> {
            guard let d = try? Data(contentsOf: file(name)) else { return [] }
            return Set((0..<d.count / 8).map { i in d.withUnsafeBytes { $0.loadUnaligned(fromByteOffset: i * 8, as: UInt64.self) } })
        }
        private static func add(_ h: UInt64, _ name: String) {
            guard let f = try? FileHandle(forWritingTo: file(name)) else { return save([h], name) }
            defer { try? f.close() }
            _ = try? f.seekToEnd()
            try? f.write(contentsOf: withUnsafeBytes(of: h) { Data($0) })
        }
        private static func save(_ s: Set<UInt64>, _ name: String) { try? Array(s).withUnsafeBytes { try Data($0).write(to: file(name), options: .atomic) } }
    }
#endif
