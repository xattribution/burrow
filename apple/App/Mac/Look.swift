#if os(macOS)
    import NetsplineKit
    import Quartz
    import SwiftUI

    /// The Quick Look panel over what is chosen, as Finder has it: Space opens and closes it,
    /// and the arrow keys move in the list behind it.
    @MainActor final class Look: NSObject, @preconcurrency QLPreviewPanelDataSource, @preconcurrency QLPreviewPanelDelegate {
        static private(set) var now: Look?
        private var model: Model?
        private var device = ""
        private var files: [Entry] = []
        private weak var window: NSWindow?
        private var coming: [String: Task<Void, Never>] = [:]

        var on: Bool { Self.now === self && QLPreviewPanel.sharedPreviewPanelExists() && QLPreviewPanel.shared().isVisible }

        func toggle(_ model: Model, _ device: String, _ es: [Entry]) {
            if on { QLPreviewPanel.shared().orderOut(nil) } else { show(model, device, es) }
        }

        func show(_ model: Model, _ device: String, _ es: [Entry]) {
            guard !es.isEmpty else { return }
            if !on { window = NSApp.mainWindow }
            (self.model, self.device, files) = (model, device, es)
            Self.now = self
            let p = QLPreviewPanel.shared()!
            if p.isVisible {
                (p.dataSource, p.delegate) = (self, self)
                p.reloadData()
            } else {
                p.updateController()
                p.makeKeyAndOrderFront(nil)
            }
            fetch(p.currentPreviewItemIndex)
        }

        /// What is chosen changed while the panel is open.
        func follow(_ model: Model, _ device: String, _ es: [Entry]) { if on, !es.isEmpty { show(model, device, es) } }

        func stop() {
            coming.values.forEach { $0.cancel() }
            coming = [:]
            if Self.now === self { Self.now = nil }
        }

        private func fetch(_ i: Int) {
            guard let model, files.indices.contains(i) else { return }
            let e = files[i], d = device
            guard !e.dir, model.own(d, e.path) == nil, Opened.here(d, e) == nil, coming[e.path] == nil else { return }
            coming[e.path] = Task { [weak self] in
                _ = try? await Opened.fetch(model.calls, d, e)
                guard let self else { return }
                coming[e.path] = nil
                if on, let p = QLPreviewPanel.shared(), files.indices.contains(p.currentPreviewItemIndex), files[p.currentPreviewItemIndex] == e { p.refreshCurrentPreviewItem() }
            }
        }

        func numberOfPreviewItems(in _: QLPreviewPanel!) -> Int { files.count }
        func previewPanel(_: QLPreviewPanel!, previewItemAt i: Int) -> (any QLPreviewItem)! {
            fetch(i)
            let e = files[i]
            return Item(model?.own(device, e.path) ?? (e.dir ? nil : Opened.file(device, e)), e.name)
        }
        func previewPanel(_: QLPreviewPanel!, handle e: NSEvent!) -> Bool {
            guard e.type == .keyDown, files.count == 1, [123, 124, 125, 126].contains(e.keyCode), let w = window else { return false }
            w.firstResponder?.keyDown(with: e)
            return true
        }

        private final class Item: NSObject, QLPreviewItem {
            let previewItemURL: URL?
            let previewItemTitle: String?
            init(_ u: URL?, _ t: String) { (previewItemURL, previewItemTitle) = (u, t) }
        }
    }

    /// The system's share menu, where the pointer is.
    enum Sharing {
        @MainActor static func show(_ urls: [URL]) {
            guard let v = NSApp.keyWindow?.contentView, let w = v.window else { return }
            let p = v.convert(w.mouseLocationOutsideOfEventStream, from: nil)
            NSSharingServicePicker(items: urls).show(relativeTo: NSRect(origin: p, size: CGSize(width: 1, height: 1)), of: v, preferredEdge: .minY)
        }
    }
#endif
