import Foundation
import NetsplineGo
import NetsplineKit

/// The program within the app. There is one for each process.
public final class Inside: Wire {
    public struct Settings: Sendable {
        /// Its database and lists. The key isn't there.
        public var state: URL
        public var outbox: URL
        public var kind: String
        public var name: String
        /// The server to sign in to when nobody chooses one.
        public var server: String
        public var version: String

        public init(state: URL, outbox: URL, kind: String = "ios", name: String, server: String = "", version: String) {
            self.state = state
            self.outbox = outbox
            self.kind = kind
            self.name = name
            self.server = server
            self.version = version
        }

        /// In the app's own folder. Files open only after the first unlock, and a backup or
        /// another phone doesn't get them: this device's place in the account is its own.
        public static func usual(name: String, server: String = "", version: String) throws -> Settings {
            let base = try FileManager.default.url(for: .applicationSupportDirectory, in: .userDomainMask, appropriateFor: nil, create: true)
            var dir = base.appending(path: "Netspline", directoryHint: .isDirectory)
            let out = dir.appending(path: "Outbox", directoryHint: .isDirectory)
            try FileManager.default.createDirectory(at: out, withIntermediateDirectories: true)
            var v = URLResourceValues()
            v.isExcludedFromBackup = true
            try dir.setResourceValues(v)
            #if os(iOS)
                try FileManager.default.setAttributes([.protectionKey: FileProtectionType.completeUntilFirstUserAuthentication], ofItemAtPath: dir.path)
            #endif
            return Settings(state: dir.appending(path: "State", directoryHint: .isDirectory), outbox: out, name: name, server: server, version: version)
        }
    }

    public let outbox: URL?
    private let talk: Talk
    private let running = NSLock()
    private let moves = Moves { NetsplineMoved() }
    nonisolated(unsafe) private var ended = false

    public init(_ s: Settings, keys: any KeyKeeper) throws {
        struct Config: Encodable { var state, outbox, kind, name, server, version: String; var key: Data? }
        outbox = s.outbox
        talk = Talk(keys)
        let c = Config(state: s.state.path(percentEncoded: false), outbox: s.outbox.path(percentEncoded: false), kind: s.kind, name: s.name, server: s.server, version: s.version, key: try keys.load())
        let json = String(decoding: try JSONEncoder().encode(c), as: UTF8.self)
        let me = Unmanaged.passRetained(talk).toOpaque() // for good: an answer may still be on its way after the end
        let bad = NetsplineStart(json, { me, call, what, bytes, n in
            Unmanaged<Talk>.fromOpaque(me!).takeUnretainedValue().said(call, what, bytes, Int(n))
        }, { me, seed, n in
            Unmanaged<Talk>.fromOpaque(me!).takeUnretainedValue().keep(n > 0 ? Data(bytes: seed!, count: Int(n)) : nil) ? 1 : 0
        }, me)
        if let bad {
            defer { NetsplineFree(bad) }
            throw NetsplineError(String(cString: bad))
        }
    }

    deinit { stop() }

    /// Ends the program. Copies go on at the next start.
    public func stop() {
        running.withLock {
            if !ended { NetsplineStop() }
            ended = true
        }
    }

    public func sleep() { NetsplineSleep() }
    public func wake() { NetsplineWake() }

    public func send(_ r: Request) async throws -> Answer {
        struct Call: Encodable { var method, path: String; var range: String?; var body: Data?; var into: String? }
        let json = String(decoding: try JSONEncoder().encode(Call(method: r.method, path: r.path, range: r.range, body: r.body, into: r.into?.path(percentEncoded: false))), as: UTF8.self)
        let (id, pieces) = talk.open(r.progress)
        return try await withTaskCancellationHandler {
            let head = try await talk.head(id) { NetsplineCall(id, json) != 0 }
            return Answer(status: head.status, headers: head.headers, pieces: pieces)
        } onCancel: {
            NetsplineCancel(id)
        }
    }
}

struct Head: Decodable, Sendable { var status: Int; var headers: [String: String] }

/// Hands what the program says to the call it is about.
private final class Talk: @unchecked Sendable {
    private struct Open {
        var head: CheckedContinuation<Head, any Error>?
        var pieces: AsyncThrowingStream<Data, any Error>.Continuation
        var progress: (@Sendable (Int64) -> Void)?
    }

    private let lock = NSLock()
    private var calls: [Int64: Open] = [:]
    private var last: Int64 = 0
    private let keys: any KeyKeeper

    init(_ keys: any KeyKeeper) { self.keys = keys }

    func open(_ progress: (@Sendable (Int64) -> Void)?) -> (Int64, AsyncThrowingStream<Data, any Error>) {
        let (stream, c) = AsyncThrowingStream<Data, any Error>.makeStream()
        let id = lock.withLock {
            last += 1
            calls[last] = Open(pieces: c, progress: progress)
            return last
        }
        c.onTermination = { how in if case .cancelled = how { NetsplineCancel(id) } }
        return (id, stream)
    }

    func head(_ id: Int64, start: () -> Bool) async throws -> Head {
        try await withCheckedThrowingContinuation { c in
            lock.withLock { calls[id]?.head = c }
            if !start() { end(id, NetsplineError("Netspline isn’t running")) } else if Task.isCancelled { NetsplineCancel(id) }
        }
    }

    func keep(_ seed: Data?) -> Bool {
        do {
            try keys.save(seed)
            return true
        } catch { return false }
    }

    func said(_ id: Int64, _ what: Int32, _ bytes: UnsafeRawPointer?, _ n: Int) {
        let data = n > 0 ? Data(bytes: bytes!, count: n) : Data()
        switch Int(what) {
        case NetsplineHead:
            let c = lock.withLock {
                let c = calls[id]?.head
                calls[id]?.head = nil
                return c
            }
            c?.resume(with: Result { try JSONDecoder().decode(Head.self, from: data) })
        case NetsplineBytes: lock.withLock { calls[id]?.pieces }?.yield(data)
        case NetsplineSaved: lock.withLock { calls[id]?.progress }?(Int64(String(decoding: data, as: UTF8.self)) ?? 0)
        case NetsplineEnd: end(id, nil)
        default:
            let m = String(decoding: data, as: UTF8.self)
            end(id, m == "context canceled" ? CancellationError() : NetsplineError(m))
        }
    }

    private func end(_ id: Int64, _ e: (any Error)?) {
        guard let c = lock.withLock({ calls.removeValue(forKey: id) }) else { return }
        c.head?.resume(throwing: e ?? CancellationError())
        c.pieces.finish(throwing: e)
    }
}
