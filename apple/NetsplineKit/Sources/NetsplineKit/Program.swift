#if os(macOS)
    import Foundation

    /// The program next to the app, which has the folders and the drive in Finder. The app
    /// starts it, holds its input open for as long as it is wanted, and calls it over loopback
    /// (`burrow app --shell`, app.go). If the program ends it is started again.
    public final class Program: Wire, @unchecked Sendable {
        public let outbox: URL? = nil
        private let path: URL
        private let environment: [String: String]
        /// Answers what the program asks of the app, such as whether it starts at login.
        private let asked: @Sendable (_ what: String, _ on: Bool?) throws -> Bool

        private let lock = NSLock()
        private var process: Process?
        private var input: FileHandle?
        private var base: URL? // the running one's, once its address was opened
        private var waiting: [CheckedContinuation<URL, any Error>] = []
        private var ended = false
        private var moves: Moves?
        private let web: URLSession = {
            let c = URLSessionConfiguration.ephemeral
            c.timeoutIntervalForRequest = 150
            c.timeoutIntervalForResource = 7 * 24 * 3600
            c.httpMaximumConnectionsPerHost = 32
            c.connectionProxyDictionary = [:]
            return URLSession(configuration: c)
        }()

        public init(_ path: URL, environment: [String: String] = [:], asked: @escaping @Sendable (_ what: String, _ on: Bool?) throws -> Bool = { _, _ in throw NetsplineError("Not known here") }) {
            self.path = path
            self.environment = environment
            self.asked = asked
            moves = Moves { [weak self] in self?.tell(["cmd": "moved"]) }
            Thread.detachNewThread { [self] in keep() }
        }

        /// The program inside the app's bundle.
        public static var bundled: URL { Bundle.main.bundleURL.appending(path: "Contents/MacOS/netspline-node") }

        /// Ends it, which this object lives until, and gives the drive time to go away cleanly.
        public func stop() {
            let p = lock.withLock {
                ended = true
                try? input?.close()
                input = nil
                return process
            }
            guard let p else { return }
            for _ in 0..<80 where p.isRunning { usleep(100_000) }
            if p.isRunning { p.terminate() }
        }

        public func sleep() {}
        public func wake() {}

        // MARK: the process

        private func keep() {
            var wait: UInt32 = 1
            while true {
                let began = Date()
                guard let out = start() else {
                    if lock.withLock({ ended }) { return }
                    fail(NetsplineError("Part of Netspline is missing. Install it again"))
                    Foundation.sleep(5)
                    continue
                }
                var rest = Data()
                while case let b = out.availableData, !b.isEmpty {
                    rest.append(b)
                    while let i = rest.firstIndex(of: 10) {
                        line(rest[..<i])
                        rest = Data(rest[(i + 1)...])
                    }
                }
                if gone() { return }
                wait = Date().timeIntervalSince(began) > 60 ? 1 : min(wait * 2, 60)
                if wait > 4 { fail(NetsplineError("Netspline keeps stopping. Restart the Mac, or install it again. Your files aren’t affected")) }
                Foundation.sleep(wait)
            }
        }

        private func start() -> FileHandle? {
            let p = Process(), i = Pipe(), o = Pipe()
            p.executableURL = path
            p.arguments = ["app", "--shell"]
            p.environment = ProcessInfo.processInfo.environment.merging(environment) { $1 }
            p.standardInput = i
            p.standardOutput = o
            if let l = Self.log() { p.standardError = l }
            return lock.withLock {
                guard !ended, (try? p.run()) != nil else { return nil }
                (process, input) = (p, i.fileHandleForWriting)
                return o.fileHandleForReading
            }
        }

        /// Where the program's own messages go, started over once it gets long.
        private static func log() -> FileHandle? {
            let dir = URL.cachesDirectory.appending(path: "Netspline", directoryHint: .isDirectory), f = dir.appending(path: "netspline.log"), m = FileManager.default
            try? m.createDirectory(at: dir, withIntermediateDirectories: true, attributes: [.posixPermissions: 0o700])
            if let n = (try? m.attributesOfItem(atPath: f.path))?[.size] as? Int, n > 5 << 20 { _ = try? m.replaceItemAt(dir.appending(path: "netspline.log.old"), withItemAt: f) }
            if !m.fileExists(atPath: f.path) { m.createFile(atPath: f.path, contents: nil, attributes: [.posixPermissions: 0o600]) }
            guard let h = try? FileHandle(forWritingTo: f) else { return nil }
            _ = try? h.seekToEnd()
            return h
        }

        private func gone() -> Bool {
            lock.withLock {
                (base, input, process) = (nil, nil, nil)
                return ended
            }
        }

        private func fail(_ e: any Error) {
            let w = lock.withLock {
                defer { waiting = [] }
                return waiting
            }
            w.forEach { $0.resume(throwing: e) }
        }

        private func line(_ l: Data) {
            struct Said: Decodable { var url: URL?; var ask: String?; var id: Int?; var on: Bool? }
            guard let m = try? JSONDecoder().decode(Said.self, from: l) else { return }
            if let ask = m.ask, let id = m.id {
                do { tell(["cmd": "answer", "id": id, "value": try asked(ask, m.on)]) } catch { tell(["cmd": "answer", "id": id, "error": error.localizedDescription]) }
            } else if let u = m.url {
                tell(["cmd": "watching"])
                Task { // the address opens a session, once
                    do {
                        _ = try await web.data(from: u)
                        let b = URL(string: "/", relativeTo: u)!.absoluteURL
                        let w = lock.withLock {
                            base = b
                            defer { waiting = [] }
                            return waiting
                        }
                        w.forEach { $0.resume(returning: b) }
                    } catch { fail(NetsplineError("Netspline didn’t answer")) }
                }
            }
        }

        private func tell(_ v: [String: Any]) {
            guard let d = try? JSONSerialization.data(withJSONObject: v) else { return }
            lock.withLock { try? input?.write(contentsOf: d + Data([10])) }
        }

        private func address() async throws -> URL {
            try await withCheckedThrowingContinuation { c in
                let now = lock.withLock {
                    if base == nil { waiting.append(c) }
                    return base
                }
                if let now { c.resume(returning: now) }
            }
        }

        // MARK: calls

        public func send(_ r: Request) async throws -> Answer {
            for fresh in [false, true] {
                let at = try await address()
                var q = URLRequest(url: URL(string: r.path, relativeTo: at)!)
                q.httpMethod = r.method
                q.setValue("1", forHTTPHeaderField: "X-Burrow")
                q.setValue(r.range, forHTTPHeaderField: "Range")
                if let b = r.body {
                    q.httpBody = b
                    q.setValue("application/json", forHTTPHeaderField: "Content-Type")
                }
                let a: Answer
                do { a = try await ask(q, r) } catch let e as URLError where e.code != .cancelled { throw NetsplineError("Netspline isn’t running on this Mac") }
                if a.status == 401, !fresh { // the session ended: ask for another address
                    lock.withLock { base = nil }
                    tell(["cmd": "url", "go": ""])
                    continue
                }
                return a
            }
            throw NetsplineError("Netspline didn’t answer")
        }

        private func ask(_ q: URLRequest, _ r: Request) async throws -> Answer {
            func answer(_ x: URLResponse, _ s: AsyncThrowingStream<Data, any Error>) -> Answer {
                let h = x as! HTTPURLResponse
                return Answer(status: h.statusCode, headers: Dictionary(uniqueKeysWithValues: h.allHeaderFields.map { ("\($0.key)", "\($0.value)") }), pieces: s)
            }
            if r.endless {
                let (bytes, x) = try await web.bytes(for: q)
                return answer(x, AsyncThrowingStream { out in
                    let t = Task {
                        do {
                            for try await l in bytes.lines where l.hasPrefix("event:") { out.yield(Data((l + "\n\n").utf8)) }
                            out.finish()
                        } catch { out.finish(throwing: error) }
                    }
                    out.onTermination = { _ in t.cancel() }
                })
            }
            if let into = r.into {
                let (f, x) = try await web.download(for: q, delegate: Watch(r.progress))
                guard (x as! HTTPURLResponse).statusCode < 300 else { return answer(x, once(try Data(contentsOf: f))) }
                try FileManager.default.moveItem(at: f, to: into)
                return answer(x, once(Data()))
            }
            let (d, x) = try await web.data(for: q)
            return answer(x, once(d))
        }

        private func once(_ d: Data) -> AsyncThrowingStream<Data, any Error> {
            AsyncThrowingStream { $0.yield(d); $0.finish() }
        }

        private final class Watch: NSObject, URLSessionTaskDelegate, @unchecked Sendable {
            private let progress: (@Sendable (Int64) -> Void)?
            private var watching: NSKeyValueObservation?
            init(_ progress: (@Sendable (Int64) -> Void)?) { self.progress = progress }
            func urlSession(_: URLSession, didCreateTask task: URLSessionTask) {
                guard let progress else { return }
                watching = task.observe(\.countOfBytesReceived) { t, _ in progress(t.countOfBytesReceived) }
            }
        }
    }
#endif
