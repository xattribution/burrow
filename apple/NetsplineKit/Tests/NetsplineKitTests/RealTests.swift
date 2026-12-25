import CryptoKit
import Foundation
import NetsplineInside
import NetsplineKit
import Testing

// The real program both ways, against a server in one container's shape on this Mac. test.sh
// starts it and says where it is.
private let env = ProcessInfo.processInfo.environment

final class Pocket: KeyKeeper, @unchecked Sendable {
    var key: Data?
    func load() throws -> Data? { key }
    func save(_ k: Data?) throws { key = k }
}

func until<T>(_ what: String, seconds: Double = 40, _ f: () async throws -> T?) async throws -> T {
    let end = Date(timeIntervalSinceNow: seconds)
    while Date() < end {
        if let v = try await f() { return v }
        try await Task.sleep(for: .milliseconds(100))
    }
    throw NetsplineError("Never happened: \(what)")
}

/// The person in the browser: signs in on the server's page, and says yes to what it asks.
final class Person: NSObject, URLSessionDelegate, URLSessionTaskDelegate, @unchecked Sendable {
    let server: URL
    private(set) var back: URL?
    private lazy var web = URLSession(configuration: .ephemeral, delegate: self, delegateQueue: nil)
    init(server: URL) { self.server = server }

    func urlSession(_: URLSession, task _: URLSessionTask, willPerformHTTPRedirection _: HTTPURLResponse, newRequest r: URLRequest) async -> URLRequest? {
        if r.url?.scheme == "netspline" || r.url?.host() == "127.0.0.1" {
            back = r.url
            return nil
        }
        return r
    }

    // the server of the tests has a certificate of its own
    func urlSession(_: URLSession, didReceive c: URLAuthenticationChallenge) async -> (URLSession.AuthChallengeDisposition, URLCredential?) {
        guard let t = c.protectionSpace.serverTrust, c.protectionSpace.host == "localhost" else { return (.performDefaultHandling, nil) }
        return (.useCredential, URLCredential(trust: t))
    }

    @discardableResult
    func call(_ method: String, _ path: String, _ body: [String: Any]? = nil) async throws -> Any {
        var r = URLRequest(url: URL(string: path, relativeTo: server)!)
        r.httpMethod = method
        r.setValue("1", forHTTPHeaderField: "X-Burrow")
        if let body {
            r.httpBody = try JSONSerialization.data(withJSONObject: body)
            r.setValue("application/json", forHTTPHeaderField: "Content-Type")
        }
        let (d, x) = try await web.data(for: r)
        guard (x as! HTTPURLResponse).statusCode < 300 else { throw NetsplineError("\(method) \(path): " + String(decoding: d, as: UTF8.self)) }
        return (try? JSONSerialization.jsonObject(with: d)) ?? [:]
    }

    /// Follows a device's sign-in to its end and gives the link it came back with.
    func allow(_ page: URL) async throws -> URL {
        let (d, x) = try await web.data(from: page)
        let html = String(decoding: d, as: UTF8.self)
        guard let action = html.firstMatch(of: /action="([^"]*)"/)?.output.1 else { throw NetsplineError("No question on \(x.url!): \(html.suffix(600))") }
        var form = URLComponents()
        form.queryItems = html.matches(of: /<input type="hidden" name="([^"]*)" value="([^"]*)"/).map { URLQueryItem(name: String($0.output.1), value: String($0.output.2)) }
        var r = URLRequest(url: URL(string: String(action), relativeTo: x.url)!)
        r.httpMethod = "POST"
        r.setValue(server.absoluteString.trimmingCharacters(in: ["/"]), forHTTPHeaderField: "Origin")
        r.httpBody = Data((form.percentEncodedQuery ?? "").utf8)
        let (d2, _) = try await web.data(for: r)
        guard let back else { throw NetsplineError("The server didn’t send it back: " + String(decoding: d2, as: UTF8.self).suffix(600)) }
        return back
    }

    /// Lets the one device in that waits, by the digits it shows.
    func approve(_ digits: () async throws -> String?) async throws {
        let id = try await until("a request on the server") { () -> String? in
            let s = try await call("GET", "/api/app/state") as? [String: Any]
            return ((s?["joins"] as? [[String: Any]])?.first)?["id"] as? String
        }
        try await call("POST", "/api/app/joins/\(id)/open", [:])
        let d = try await until("the digits", digits)
        try await call("POST", "/api/app/joins/\(id)/approve", ["code": d])
    }
}

@Suite(.serialized, .enabled(if: env["NETSPLINE_SERVER"] != nil)) struct Real {
    let server = URL(string: env["NETSPLINE_SERVER"] ?? "https://localhost")!
    let tmp = FileManager.default.temporaryDirectory.appending(path: "netspline-" + UUID().uuidString)

    func getOn(_ n: Netspline) async throws {
        try await n.useServer(server.absoluteString)
        #expect(try await n.state().server.providers?.contains("password") == true)
        let p = Person(server: server)
        try await p.call("POST", "/api/login", ["user": "mara", "password": env["NETSPLINE_PASSWORD"]!])
        let back = try await p.allow(try await n.signIn(with: "password"))
        if back.scheme == "netspline" { try await n.signedIn(back) } else { _ = try await URLSession.shared.data(from: back) }
        try await p.approve { let c = try await n.state().approve.code; return c.isEmpty ? nil : c }
        _ = try await until("the question") { try await n.state().approve.ask == "confirm" ? true : nil }
        try await n.answer(.yes)
        _ = try await until("being on the account") { () -> Bool? in
            let s = try await n.state()
            return s.phase == .ready && s.online && s.devices.contains { $0.kind == .nas && $0.online } ? true : nil
        }
    }

    func tryFiles(_ n: Netspline) async throws {
        let nas = try #require(try await n.state().devices.first { $0.kind == .nas }).id
        #expect(try await n.list(nas).entries.map(\.name).contains("Photos"))
        let e = try #require(try await n.list(nas, "Photos").entries.first { $0.name == "Red boat.png" })
        #expect(e.kind == "image")
        #expect(try await n.thumbnail(nas, e)?.isEmpty == false)
        try FileManager.default.createDirectory(at: tmp, withIntermediateDirectories: true)

        // a large file there and back
        let big = tmp.appending(path: "clip \(UUID().uuidString.prefix(6)).mov")
        var g = SystemRandomNumberGenerator()
        try Data((0..<(24 << 17)).flatMap { _ in withUnsafeBytes(of: g.next()) { Array($0) } }).write(to: big)
        let id = try await n.send(big, to: nas, folder: "Photos")
        let c = try await until("the copy") { try await n.copies().first { $0.id == id && $0.ended != nil } }
        #expect(c.state == .done, "\(c.error)")
        let back = tmp.appending(path: "back.mov"), seen = Counter()
        try await n.fetch(nas, "Photos/" + big.lastPathComponent, to: back) { seen.last($0) }
        #expect(SHA256.hash(data: try Data(contentsOf: back)) == SHA256.hash(data: try Data(contentsOf: big)))
        #expect(seen.n == 24 << 20)
        let part = try await n.part(nas, "Photos/" + big.lastPathComponent, 1000...1999)
        #expect(part.data == (try Data(contentsOf: big))[1000..<2000] && part.total == 24 << 20)

        // a change is heard of; deleting, and undoing it
        let news = Task { var k = 0; for await _ in n.changes() { k += 1; if k == 2 { return true } }; return false }
        try await n.rename(to: "Renamed")
        #expect(await news.value)
        let gone = try await n.delete(nas, ["Photos/" + big.lastPathComponent])
        #expect(gone.first?.ok == true)
        try await n.restore(nas, gone[0].trashId)
        _ = try await n.delete(nas, ["Photos/" + big.lastPathComponent])
        await #expect(throws: NetsplineError.self) { try await n.fetch(nas, "Photos/nothing", to: back) }

        let link = try await n.makeLink(nas, "Photos/Red boat.png")
        #expect(link.url.hasPrefix("https://") && link.state == "active")
        #expect(try await n.qrCode(nas, link.id).starts(with: [0x89, 0x50]))
        try await n.deleteLink(nas, link.id)
        #expect(try await n.search("boat").results.contains { $0.entry.name == "Red boat.png" })
    }

    @Test(.timeLimit(.minutes(3))) func withinTheApp() async throws {
        let keys = Pocket()
        let s = Inside.Settings(state: tmp.appending(path: "state"), outbox: tmp.appending(path: "outbox"), name: "Test phone", version: "test")
        let inside = try Inside(s, keys: keys)
        try await getOn(Netspline(inside))
        try await tryFiles(Netspline(inside))
        #expect(keys.key?.isEmpty == false)

        // suspended and back
        inside.sleep()
        try await Task.sleep(for: .seconds(1))
        inside.wake()
        let n = Netspline(inside)
        let nas = try #require(try await n.state().devices.first { $0.kind == .nas }).id
        #expect(try await n.list(nas).entries.isEmpty == false)

        // ended and started again with the key from the Keychain
        inside.stop()
        let second = try Inside(s, keys: keys)
        let again = Netspline(second)
        #expect(try await again.list(nas, "Photos").entries.isEmpty == false)
        #expect(try await again.state().device.name == "Renamed")
        try await again.signOut()
        #expect(keys.key == nil)
        second.stop()
    }

    @Test(.timeLimit(.minutes(3)), .enabled(if: env["NETSPLINE_NODE"] != nil)) func nextToTheApp() async throws {
        let state = tmp.appending(path: "node").path
        let p = Program(URL(filePath: env["NETSPLINE_NODE"]!), environment: ["BURROW_STATE": state, "BURROW_ADDR": "127.0.0.1:0"]) { what, on in what == "autostart" && on != false }
        defer { p.stop() }
        let n = Netspline(p)
        #expect(try await n.state().phase == .welcome)
        try await getOn(n)
        try await tryFiles(n)
        #expect(try await n.call("GET", "/api/app/autostart", as: [String: Bool].self)["on"] == true)
        try await n.signOut()
    }
}

final class Counter: @unchecked Sendable {
    private let lock = NSLock()
    private var v: Int64 = 0
    func last(_ x: Int64) { lock.withLock { v = max(v, x) } }
    var n: Int64 { lock.withLock { v } }
}
