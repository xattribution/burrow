#if os(iOS)
    import AVKit
    import NetsplineKit
    import QuickLook
    import SwiftUI

    /// What the system itself shows over the window: Quick Look, its player and its share sheet.
    @MainActor final class Show: NSObject, QLPreviewControllerDataSource, QLPreviewControllerDelegate {
        fileprivate weak var under: UIViewController?
        private var model: Model?
        private var device = ""
        private var files: [Entry] = []
        private var watch: NSKeyValueObservation?
        private var coming: [Int: Task<Void, Never>] = [:]
        /// Asked for before they were here. Quick Look keeps what it got then until it is told.
        private var early: Set<Int> = []
        private var film: Film?

        private var top: UIViewController? {
            var v = under?.view.window?.rootViewController
            while let p = v?.presentedViewController, !p.isBeingDismissed { v = p }
            return v
        }

        // MARK: Quick Look

        /// The first file is here already; the ones beside it are fetched while one looks.
        func look(_ model: Model, _ device: String, _ files: [Entry], _ first: Entry) {
            (self.model, self.device, self.files) = (model, device, files)
            let c = QLPreviewController()
            (c.dataSource, c.delegate) = (self, self)
            c.currentPreviewItemIndex = files.firstIndex(of: first) ?? 0
            watch = c.observe(\.currentPreviewItemIndex, options: [.initial, .new]) { [weak self] c, _ in
                MainActor.assumeIsolated { self?.around(c) }
            }
            top?.present(c, animated: true)
        }

        private func around(_ c: QLPreviewController) {
            let i = c.currentPreviewItemIndex
            guard files.indices.contains(i) else { return } // it has none before it is on screen
            if early.contains(i), Opened.here(device, files[i]) != nil { again(c, i) }
            for n in [i, i + 1, i - 1] where files.indices.contains(n) && Opened.here(device, files[n]) == nil && coming[n] == nil && (n == i || files[n].size < 40 << 20) {
                let e = files[n], d = device
                coming[n] = Task { [weak self, weak c] in
                    guard let calls = self?.model?.calls else { return }
                    _ = try? await Opened.fetch(calls, d, e)
                    self?.coming[n] = nil
                    if let c, c.currentPreviewItemIndex == n { self?.again(c, n) }
                }
            }
        }

        private func again(_ c: QLPreviewController, _ i: Int) {
            early.remove(i)
            DispatchQueue.main.async { c.refreshCurrentPreviewItem() } // not while it is still turning the page
        }

        func numberOfPreviewItems(in _: QLPreviewController) -> Int { files.count }
        func previewController(_: QLPreviewController, previewItemAt i: Int) -> any QLPreviewItem {
            if Opened.here(device, files[i]) == nil { early.insert(i) }
            return Item(Opened.file(device, files[i]), files[i].name)
        }
        func previewController(_: QLPreviewController, editingModeFor _: any QLPreviewItem) -> QLPreviewItemEditingMode { .disabled }
        func previewControllerDidDismiss(_: QLPreviewController) {
            coming.values.forEach { $0.cancel() }
            (watch, coming, early) = (nil, [:], [])
        }

        private final class Item: NSObject, QLPreviewItem {
            let previewItemURL: URL?
            let previewItemTitle: String?
            init(_ u: URL, _ t: String) { (previewItemURL, previewItemTitle) = (u, t) }
        }

        // MARK: films and music, while they come

        func film(_ model: Model, _ device: String, _ e: Entry) {
            let f = Film(model.calls, device, e), c = AVPlayerViewController()
            film = f
            let item = AVPlayerItem(asset: f.asset), title = AVMutableMetadataItem()
            (title.identifier, title.value, title.extendedLanguageTag) = (.commonIdentifierTitle, e.name as NSString, "und")
            item.externalMetadata = [title]
            c.player = AVPlayer(playerItem: item)
            try? AVAudioSession.sharedInstance().setCategory(.playback)
            top?.present(c, animated: true) { c.player?.play() }
        }

        // MARK: sharing

        func share(_ urls: [URL]) {
            guard let top else { return }
            let c = UIActivityViewController(activityItems: urls, applicationActivities: nil)
            if let p = c.popoverPresentationController { // an iPad wants to know from where
                (p.sourceView, p.sourceRect, p.permittedArrowDirections) = (top.view, CGRect(x: top.view.bounds.midX, y: top.view.bounds.midY, width: 1, height: 1), [])
            }
            top.present(c, animated: true)
        }
    }

    /// Lets Show find the window it belongs to.
    struct Anchor: UIViewControllerRepresentable {
        let show: Show
        func makeUIViewController(context _: Context) -> UIViewController {
            let c = UIViewController()
            c.view.isUserInteractionEnabled = false
            show.under = c
            return c
        }
        func updateUIViewController(_: UIViewController, context _: Context) {}
    }

    /// Gives the system's player the parts of a file it asks for.
    final class Film: NSObject, AVAssetResourceLoaderDelegate, @unchecked Sendable {
        static func plays(_ e: Entry) -> Bool { !e.dir && ["mp4", "mov", "m4v", "mp3", "m4a", "aac", "wav", "aif", "aiff", "flac"].contains(e.ext) }

        let asset: AVURLAsset
        private let calls: Netspline
        private let device: String
        private let path: String
        private let size: Int64
        private let type: String?
        private let line = DispatchQueue(label: "com.netspline.film")
        nonisolated(unsafe) private var work: [ObjectIdentifier: Task<Void, Never>] = [:] // on line

        init(_ calls: Netspline, _ device: String, _ e: Entry) {
            (self.calls, self.device, path, size) = (calls, device, e.path, e.size)
            type = UTType(filenameExtension: e.ext)?.identifier
            asset = AVURLAsset(url: URL(string: "netspline-file:///file." + e.ext)!)
            super.init()
            asset.resourceLoader.setDelegate(self, queue: line)
        }

        nonisolated func resourceLoader(_: AVAssetResourceLoader, shouldWaitForLoadingOfRequestedResource r: AVAssetResourceLoadingRequest) -> Bool {
            if let i = r.contentInformationRequest { (i.contentType, i.contentLength, i.isByteRangeAccessSupported) = (type, size, true) }
            guard let d = r.dataRequest else {
                r.finishLoading()
                return true
            }
            work[ObjectIdentifier(r)] = Task.detached { [calls, device, path, size, line] in
                let end = d.requestsAllDataToEndOfResource ? size : min(size, d.requestedOffset + Int64(d.requestedLength))
                var at = d.currentOffset
                do {
                    while at < end, !Task.isCancelled {
                        let part = try await calls.part(device, path, at...(min(end, at + 1 << 20) - 1)).data
                        if part.isEmpty { break }
                        at += Int64(part.count)
                        line.sync { if !r.isCancelled { d.respond(with: part) } }
                    }
                    line.sync { if !r.isCancelled { r.finishLoading() } }
                } catch { line.sync { if !r.isCancelled { r.finishLoading(with: error) } } }
            }
            return true
        }

        nonisolated func resourceLoader(_: AVAssetResourceLoader, didCancel r: AVAssetResourceLoadingRequest) { work.removeValue(forKey: ObjectIdentifier(r))?.cancel() }
    }
#endif
