#if os(macOS)
    import NetsplineKit
    import SwiftUI
    import UniformTypeIdentifiers

    extension UTType { nonisolated static let entry = UTType(exportedAs: "com.netspline.entry") }

    /// A file or folder of a device on its way with the pointer. Finder and other apps get
    /// it as a file, which is fetched once it is let go there.
    nonisolated struct Carried: Codable, Transferable, Identifiable, Hashable {
        var device: String
        var entry: Entry
        var id: String { entry.id }

        @MainActor static var calls: Netspline?

        static var transferRepresentation: some TransferRepresentation {
            CodableRepresentation(contentType: .entry).visibility(.ownProcess)
            file(.folder) { $0.entry.dir }
            file(.jpeg) { ["jpg", "jpeg"].contains($0.entry.ext) }
            file(.png) { $0.entry.ext == "png" }
            file(.pdf) { $0.entry.ext == "pdf" }
            file(.data) { !$0.entry.dir }
        }

        private static func file(_ t: UTType, _ fits: @escaping @Sendable (Carried) -> Bool) -> some TransferRepresentation<Carried> {
            FileRepresentation(exportedContentType: t) { SentTransferredFile(try await $0.here()) }
                .exportingCondition(fits)
                .suggestedFileName { $0.entry.name }
        }

        private func here() async throws -> URL {
            guard let calls = await Self.calls else { throw NetsplineError("Netspline isn’t running") }
            return try await Opened.whole(calls, device, entry)
        }
    }

    /// What is let go over a folder: files from Finder, or some of another folder here.
    nonisolated enum Brought: Transferable {
        case file(URL), entry(Carried)
        static var transferRepresentation: some TransferRepresentation {
            DataRepresentation(importedContentType: .entry) { .entry(try JSONDecoder().decode(Carried.self, from: $0)) }
            ProxyRepresentation(importing: { (u: URL) in .file(u) })
        }
    }

    extension Model {
        /// As Finder does it: within a device things are moved, to another one they are copied.
        func put(_ all: [Brought], into s: Spot, undo: UndoManager?) {
            let urls = all.compactMap { if case .file(let u) = $0, u.isFileURL { u } else { nil } }
            let es = all.compactMap { if case .entry(let c) = $0 { c } else { nil } }.filter { $0.device != s.device || Spot(device: $0.device, path: $0.entry.path).above != s && !s.within(Spot(device: $0.device, path: $0.entry.path)) }
            if !urls.isEmpty { Task { await send(urls, to: s) } }
            guard !es.isEmpty else { return }
            act { n in
                var moved: [(String, String)] = []
                for c in es {
                    let to = s.into(c.entry.name).path
                    if c.device == s.device {
                        try await n.move(c.device, from: c.entry.path, to: to)
                        moved.append((c.entry.path, to))
                    } else { try await n.copy(from: c.device, c.entry.path, to: s.device, to) }
                }
                guard !moved.isEmpty else { return }
                undo?.registerUndo(withTarget: self) { m in m.act { n in for (a, b) in moved { try await n.move(s.device, from: b, to: a) } } }
                undo?.setActionName("Move")
            }
        }

        /// To this Mac's Downloads folder, with another name where there is one already.
        func download(_ desk: Desk, _ device: String, _ es: [Entry]) {
            Task {
                for e in es {
                    await run { n in
                        let got = try await Opened.whole(n, device, e), to = try URL(for: .downloadsDirectory, in: .userDomainMask).free(e.name)
                        try await Task.detached { try FileManager.default.copyItem(at: got, to: to) }.value
                        DistributedNotificationCenter.default().post(name: .init("com.apple.DownloadFileFinished"), object: to.path) // its stack in the Dock jumps
                    }
                }
            }
        }
    }

    nonisolated extension URL {
        /// name in this folder, or "name 2" and so on.
        func free(_ name: String) -> URL {
            let n = name as NSString
            var u = appending(path: name), i = 2
            while FileManager.default.fileExists(atPath: u.path) {
                u = appending(path: n.deletingPathExtension + " \(i)" + (n.pathExtension.isEmpty ? "" : "." + n.pathExtension))
                i += 1
            }
            return u
        }
    }

    extension Opened {
        /// A file, or a folder as a folder again: it comes as a zip.
        nonisolated static func whole(_ calls: Netspline, _ device: String, _ e: Entry) async throws -> URL {
            let got = try await fetch(calls, device, e)
            guard e.dir else { return got }
            let into = got.deletingLastPathComponent().appending(path: UUID().uuidString)
            try await withCheckedThrowingContinuation { (c: CheckedContinuation<Void, any Error>) in
                let p = Process()
                (p.executableURL, p.arguments) = (URL(filePath: "/usr/bin/ditto"), ["-xk", got.path, into.path])
                p.terminationHandler = { $0.terminationStatus == 0 ? c.resume() : c.resume(throwing: NetsplineError("\(e.name) couldn’t be unpacked")) }
                do { try p.run() } catch { c.resume(throwing: error) }
            }
            try? FileManager.default.removeItem(at: got)
            let inner = into.appending(path: e.name)
            return FileManager.default.fileExists(atPath: inner.path) ? inner : into
        }
    }
#endif
