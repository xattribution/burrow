#if os(macOS)
    import NetsplineKit
    import SwiftUI

    /// Where a window is, was, and can go forward to again.
    @MainActor @Observable final class Trail {
        /// A line of the sidebar.
        enum Side: Hashable { case tab(Tabs), folder(Spot), favorite(Spot) }
        struct Here: Hashable { var tab = Tabs.files; var stop: Stop?; var side = Side.tab(.files) }

        private(set) var here = Here()
        private(set) var before: [Here] = []
        private(set) var after: [Here] = []

        func visit(_ tab: Tabs, _ stop: Stop? = nil, from side: Side? = nil) {
            let n = Here(tab: tab, stop: stop, side: side ?? self.side(tab, stop))
            guard n != here else { return }
            before.append(here)
            (here, after) = (n, [])
        }

        /// A window for one folder starts there, with nothing to go back to.
        func begin(_ s: Spot) { here = Here(tab: .files, stop: .folder(s), side: side(.files, .folder(s))) }

        func back() {
            guard let l = before.popLast() else { return }
            after.append(here)
            here = l
        }

        func ahead() {
            guard let n = after.popLast() else { return }
            before.append(here)
            here = n
        }

        /// What was clicked there stays chosen while one goes deeper from it.
        private func side(_ tab: Tabs, _ stop: Stop?) -> Side {
            switch stop {
            case .folder(let s):
                switch here.side {
                case .favorite(let t) where s.within(t), .folder(let t) where s.within(t): return here.side
                default: return .folder(s.top)
                }
            case .link: return .tab(.links)
            case .device: return .tab(.devices)
            case .deleted: return .tab(.deleted)
            case .activity: return .tab(.activity)
            case .ais, .handed: return .tab(.ais)
            default: return .tab(tab)
            }
        }
    }

    /// What is chosen in a list.
    struct Picked: Equatable {
        var device = ""
        var entries: [Entry] = []
        /// The folder they are in, shown when nothing is chosen.
        var folder: Spot?
    }

    extension Spot {
        var top: Spot { Spot(device: device, path: path.split(separator: "/").first.map(String.init) ?? "") }
        func within(_ s: Spot) -> Bool { device == s.device && (path == s.path || path.hasPrefix(s.path + "/")) }
    }

    extension Model {
        /// The file itself, where this Mac has it. With the drive that is any device's.
        func real(_ device: String, _ e: Entry) async -> URL? {
            if let u = own(device, e.path) { return u }
            guard let d = state?.drive, d.on, !d.path.isEmpty, let n = self.device(device), n.online, devices.count(where: { $0.name == n.name }) == 1 else { return nil }
            let u = URL(filePath: d.path).appending(path: n.name).appending(path: e.path)
            return await Task.detached { FileManager.default.fileExists(atPath: u.path) }.value ? u : nil // a slow device mustn't stop the window
        }

        /// A file in one of this Mac's own folders.
        func own(_ device: String, _ path: String) -> URL? {
            guard self.device(device)?.this == true else { return nil }
            let p = path.split(separator: "/", maxSplits: 1).map(String.init)
            guard let f = state?.folders.first(where: { $0.name == p.first }) else { return nil }
            let u = URL(filePath: f.path, directoryHint: .isDirectory)
            return p.count > 1 ? u.appending(path: p[1]) : u
        }
    }
#endif
