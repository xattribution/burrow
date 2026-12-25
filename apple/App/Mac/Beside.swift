#if os(macOS)
    import AVKit
    import NetsplineKit
    import Quartz
    import SwiftUI

    /// The preview beside the list: what is chosen, and what is to know about it.
    struct Beside: View {
        @Environment(\.model) private var model
        @Environment(\.desk) private var desk

        var body: some View {
            let p = desk.picked
            Group {
                if p.entries.count == 1 { One(device: p.device, entry: p.entries[0]).id(p.device + p.entries[0].id) } else if p.entries.count > 1 {
                    Several(entries: p.entries)
                } else if let f = p.folder {
                    One(device: f.device, entry: Entry(path: f.path, dir: true, mtime: .distantPast)).id(f)
                } else { Color.clear }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
    }

    extension View {
        /// Where there are files to look at. The last button of the toolbar shows and hides it.
        /// Each such place has its own: one for the window doesn't open when one goes from a
        /// place without files to one with them.
        func beside() -> some View { modifier(WithBeside()) }
    }

    private struct WithBeside: ViewModifier {
        @AppStorage("beside") private var on = true
        func body(content: Content) -> some View {
            content.inspector(isPresented: $on) {
                Beside().inspectorColumnWidth(min: 220, ideal: 290, max: 520)
                    .toolbar {
                        Spacer()
                        Button("Preview", systemImage: "sidebar.trailing") { on.toggle() }
                    }
            }
        }
    }

    private struct Several: View {
        let entries: [Entry]
        var body: some View {
            let files = entries.filter { !$0.dir }
            VStack(spacing: 8) {
                Image(systemName: "document.on.document").font(.system(size: 44)).foregroundStyle(.secondary)
                Text("\(entries.count) items").font(.headline)
                if !files.isEmpty { Text(files.reduce(0) { $0 + $1.size }.bytes).foregroundStyle(.secondary) }
            }
        }
    }

    private struct One: View {
        let device: String
        let entry: Entry
        @Environment(\.model) private var model
        @State private var file: URL?
        @State private var image: NSImage?
        @State private var film: Film?
        @State private var player: AVPlayer?
        @State private var holds: (items: Int64, bytes: Int64)?

        var body: some View {
            VStack(alignment: .leading, spacing: 12) {
                Group {
                    if let image { Image(nsImage: image).resizable().scaledToFit().clipShape(.rect(cornerRadius: 10)) } else if let player { Player(player: player).clipShape(.rect(cornerRadius: 10)) } else if let file { Preview(url: file).clipShape(.rect(cornerRadius: 10)) } else {
                        Picture(device: device, entry: entry, large: true).aspectRatio(4 / 3, contentMode: .fit)
                    }
                }
                .frame(maxWidth: .infinity)
                VStack(alignment: .leading, spacing: 2) {
                    Text(entry.name).font(.headline).lineLimit(3).truncationMode(.middle).textSelection(.enabled)
                    Text(entry.dir ? holds.map { "\($0.items.formatted()) items, \($0.bytes.bytes)" } ?? " " : "\(entry.word), \(entry.size.bytes)").foregroundStyle(.secondary)
                    if entry.mtime > .distantPast { Text("Changed \(entry.mtime.plain)").foregroundStyle(.secondary) }
                }
                .font(.callout)
                .fixedSize(horizontal: false, vertical: true)
                if file == nil || image != nil { Spacer(minLength: 0) }
            }
            .padding(16)
            .task {
                if entry.dir { return holds = try? await model.calls.holds(device, entry.path) }
                try? await Task.sleep(for: .milliseconds(200)) // not for everything one passes with the arrow keys
                guard !Task.isCancelled else { return }
                if let u = model.own(device, entry.path) { file = u } else if Film.plays(entry) {
                    let f = Film(model.calls, device, entry)
                    (film, player) = (f, AVPlayer(playerItem: AVPlayerItem(asset: f.asset)))
                } else if entry.size < 60 << 20 { file = try? await Opened.fetch(model.calls, device, entry) }
                if entry.kind == "image", let file { image = await Self.small(file) }
            }
            .onDisappear { player?.pause() }
        }

        /// As large as it can get here, and turned as the camera was.
        @concurrent private static func small(_ u: URL) async -> NSImage? {
            let o = [kCGImageSourceCreateThumbnailFromImageAlways: true, kCGImageSourceCreateThumbnailWithTransform: true, kCGImageSourceThumbnailMaxPixelSize: 1600] as CFDictionary
            guard let s = CGImageSourceCreateWithURL(u as CFURL, nil), CGImageSourceGetCount(s) == 1, let i = CGImageSourceCreateThumbnailAtIndex(s, 0, o) else { return nil } // more than one moves
            return NSImage(cgImage: i, size: .zero)
        }
    }

    private struct Preview: NSViewRepresentable {
        let url: URL
        func makeNSView(context _: Context) -> QLPreviewView {
            let v = QLPreviewView(frame: .zero, style: .compact)!
            v.autostarts = false
            return v
        }
        func updateNSView(_ v: QLPreviewView, context _: Context) { if (v.previewItem as? NSURL) as URL? != url { v.previewItem = url as NSURL } }
        static func dismantleNSView(_ v: QLPreviewView, coordinator _: ()) { v.previewItem = nil } // close() ends the app when it hasn't begun to show anything yet
    }

    private struct Player: NSViewRepresentable {
        let player: AVPlayer
        func makeNSView(context _: Context) -> AVPlayerView {
            let v = AVPlayerView()
            (v.player, v.controlsStyle) = (player, .inline)
            return v
        }
        func updateNSView(_: AVPlayerView, context _: Context) {}
    }
#endif
