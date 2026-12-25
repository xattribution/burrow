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

@Suite(.serialized, .enabled(if: env["NETSPLINE_SERVER"] != nil)) struct Real {
    let server = URL(string: env["NETSPLINE_SERVER"] ?? "https://localhost")!
    let tmp = FileManager.default.temporaryDirectory.appending(path: "netspline-" + UUID().uuidString)

    /// Signing in and saying on the page that the device is one's own is all: no digits, and
    /// nothing to answer.
    func getOn(_ n: Netspline) async throws {
        let e = await #expect(throws: NetsplineError.self) { try await n.useServer("127.0.0.1:1") }
        #expect(e?.message.hasPrefix("No server found at 127.0.0.1:1.") == true)
        try await n.useServer(server.absoluteString)
        #expect(try await n.state().server.providers?.contains("password") == true)
        let p = Person(server: server)
        try await p.call("POST", "/api/login", ["user": "mara", "password": env["NETSPLINE_PASSWORD"]!])
        let back = try await p.allow(try await n.signIn(with: "password"))
        if back.scheme == "netspline" { try await n.signedIn(back) } else { _ = try await URLSession.shared.data(from: back) }
        let s = try await until("being on the account") { () -> AppState? in
            let s = try await n.state()
            #expect(s.approve.code.isEmpty && s.approve.ask.isEmpty && s.approve.waiting != "device")
            return s.phase == .ready && s.online && s.devices.contains { $0.kind == .nas && $0.online } ? s : nil
        }
        #expect((try await p.call("GET", "/api/app/state") as? [String: Any])?["joins"].map { ($0 as? [Any])?.isEmpty != false } == true, "nobody is asked again")
        let nas = try #require(s.devices.first { $0.kind == .nas }).id
        _ = try await n.list(nas)
        let on = try await until("the way there") { () -> AppState? in
            let s = try await n.state()
            return s.devices.first { $0.id == nas }.map { !s.way($0).isEmpty } == true ? s : nil
        }
        print("the NAS is reached by:", on.way(on.devices.first { $0.id == nas }!))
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

        // for certain people
        #expect(await n.linkPeople(nas)?.providers.map(\.id) == ["google"])
        var who = ShareChange()
        who.people = ["mom@gmail.com"]
        let only = try await n.makeLink(nas, "Photos/Red boat.png", who)
        #expect(only.limited && only.people == ["mom@gmail.com"])
        #expect(try await n.shares(nas).first { $0.id == only.id }?.people == ["mom@gmail.com"])
        (who.people, who.anyone) = (nil, true)
        #expect(try await n.change(nas, only.id, who).limited == false)
        try await n.deleteLink(nas, only.id)
        #expect(try await n.search("boat").results.contains { $0.entry.name == "Red boat.png" })
    }

    @Test(.timeLimit(.minutes(3))) func withinTheApp() async throws {
        let keys = Pocket()
        let s = Inside.Settings(state: tmp.appending(path: "state"), outbox: tmp.appending(path: "outbox"), name: "Test phone", version: "test")
        let began = ContinuousClock.now
        let inside = try Inside(s, keys: keys)
        _ = try await Netspline(inside).state()
        let took = ContinuousClock.now - began
        print("the program was there after \(took)")
        #expect(took < .seconds(2))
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

    /// The app's own server is nobody's NAS as far as the app can know, so there another
    /// device has to say so.
    @Test(.timeLimit(.minutes(2))) func digitsOnTheAppsOwnServer() async throws {
        let inside = try Inside(.init(state: tmp.appending(path: "own"), outbox: tmp.appending(path: "own-out"), name: "Other phone", server: server.absoluteString, version: "test"), keys: Pocket())
        defer { inside.stop() }
        let n = Netspline(inside), p = Person(server: server)
        try await p.call("POST", "/api/login", ["user": "mara", "password": env["NETSPLINE_PASSWORD"]!])
        try await n.signedIn(try await p.allow(try await n.signIn(with: "password")))
        try await p.approve { let c = try await n.state().approve.code; return c.isEmpty ? nil : c }
        _ = try await until("the question") { try await n.state().approve.ask == "confirm" ? true : nil }
        try await n.answer(.yes)
        _ = try await until("being on the account") { try await n.state().phase == .ready ? true : nil }
        try await n.signOut()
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
