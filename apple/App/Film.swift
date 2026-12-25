import AVFoundation
import NetsplineKit
import UniformTypeIdentifiers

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
