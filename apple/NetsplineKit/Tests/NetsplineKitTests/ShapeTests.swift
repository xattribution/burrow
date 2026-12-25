import Foundation
import NetsplineKit
import Testing

/// Answers from what it is given, and remembers what was asked.
final class Canned: Wire, @unchecked Sendable {
    let outbox: URL?
    var answers: [(Int, String)]
    var asked: [Request] = []
    init(_ answers: [(Int, String)], outbox: URL? = nil) { (self.answers, self.outbox) = (answers, outbox) }
    func send(_ r: Request) async throws -> Answer {
        asked.append(r)
        let (status, text) = answers.removeFirst()
        return Answer(status: status, headers: [:], pieces: AsyncThrowingStream { $0.yield(Data(text.utf8)); $0.finish() })
    }
    func sleep() {}
    func wake() {}
}

@Suite struct Shapes {
    @Test func stateWithGaps() async throws {
        let w = Canned([(200, #"{"phase":"ready","online":true,"device":{"id":"a","name":"iPhone","kind":"ios"},"server":{"address":"x.example","own":true,"providers":null},"approve":{"code":""},"account":{"email":"mara","last_manager":true},"devices":[{"id":"b","name":"Atlas","kind":"toaster","online":true,"link":"beam","last_seen":1766600000}],"joins":null}"#)])
        let s = try await Netspline(w).state()
        #expect(s.phase == .ready && s.account.lastManager && s.joins.isEmpty && s.alerts.isEmpty)
        #expect(s.server.providers == nil)
        #expect(s.devices[0].kind == .other && s.devices[0].link == .ready && s.way(s.devices[0]) == "")
    }

    @Test(arguments: [
        ("home", false, "Home network", "Home"), ("tailscale", false, "Tailscale", "Tailscale"), ("vpn", false, "VPN", "VPN"), ("direct", false, "Direct", "Direct"),
        ("relay", true, "Cloudflare", "Cloudflare"), ("relay", false, "Through nas.example", "Via server"), ("ready", false, "", ""), ("offline", false, "", ""),
    ]) func waysHaveWords(_ link: String, _ cloudflare: Bool, _ long: String, _ short: String) async throws {
        func state(own: Bool) async throws -> AppState {
            try await Netspline(Canned([(200, #"{"phase":"ready","device":{},"server":{"address":"nas.example","own":\#(own)},"approve":{},"account":{},"devices":[{"id":"b","kind":"nas","online":true,"link":"\#(link)","cloudflare":\#(cloudflare)}]}"#)])).state()
        }
        let s = try await state(own: true)
        #expect(s.way(s.devices[0]) == long && s.shortWay(s.devices[0]) == short)
        #expect(try await state(own: false).through == "Through Netspline Connect")
    }

    @Test func signingInIsSetOnTheServer() async throws {
        func state(_ manager: Bool, own: Bool = true) async throws -> AppState {
            try await Netspline(Canned([(200, #"{"phase":"ready","device":{},"server":{"own":\#(own)},"approve":{},"account":{"url":"https://nas.example/account"},"devices":[{"id":"b","name":"Atlas","kind":"nas","manager":\#(manager),"link":"home"}]}"#)])).state()
        }
        let nas = try await state(true), other = try await state(false)
        #expect(nas.page?.title == "All Settings of Atlas" && nas.page?.url.absoluteString == "https://nas.example/account" && nas.deleting == nil)
        #expect(other.page?.title == "Account Page" && other.page?.url.absoluteString == "https://nas.example/account" && other.deleting?.fragment() == "delete")
        // a NAS that was the first device of an account on Netspline Connect doesn't run it
        let connect = try await state(true, own: false)
        #expect(connect.page?.title == "Account Page" && connect.deleting != nil)
    }

    @Test func anotherNetworkIsHeardOfOnce() {
        let m = Moves {}, wifi = Moves.Place(on: true, ways: ["en0"], gateways: ["192.168.1.1:0"])
        var other = wifi
        other.gateways = ["10.0.0.1:0"] // the same card, and maybe the same address, elsewhere
        let vpn = Moves.Place(on: true, ways: ["utun4", "en0"], gateways: ["10.0.0.1:0"])
        let heard = [wifi, wifi, other, other, vpn, Moves.Place(on: false, ways: [], gateways: []), vpn].map(m.other)
        #expect(heard.suffix(5) == [true, false, true, true, true]) // the first ones race with where this Mac is
    }

    @Test func linksForCertainPeople() async throws {
        let link = #"{"id":"s1","mode":"link","created":1766600000,"expires":0,"limited":true,"people":["mom@gmail.com"]}"#
        let w = Canned([(200, #"{"providers":[{"id":"google","name":"Google"}],"mail":true}"#), (200, #"{"providers":[],"mail":false}"#), (404, #"{"error":"not found"}"#), (200, link), (200, link), (200, #"{"id":"s1","mode":"link","created":1766600000,"expires":0}"#)])
        let n = Netspline(w)
        #expect(await n.linkPeople("d1")?.mail == true && w.asked[0].path == "/api/peer/d1/api/shares/people")
        #expect(await n.linkPeople("d1") == nil)
        #expect(await n.linkPeople("d1") == nil)
        var c = ShareChange()
        (c.people, c.mailPeople) = (try LinkPeople.adding(" Mom@Gmail.com, <dad@example.com>", to: ["mom@gmail.com"]), true)
        #expect(c.people == ["mom@gmail.com", "dad@example.com"])
        let s = try await n.makeLink("d1", "Photos", c)
        #expect(s.limited && s.people == ["mom@gmail.com"])
        let sent = String(decoding: w.asked[3].body!, as: UTF8.self)
        #expect(sent.contains(#""mail_people":true"#) && sent.contains(#""people":["mom@gmail.com","dad@example.com"]"#) && !sent.contains("anyone"))
        _ = try await n.receive("d1", into: "Photos", c)
        #expect(String(decoding: w.asked[4].body!, as: UTF8.self).contains(#""mode":"drop""#), "a code to send with works for whoever has it")
        var open = ShareChange()
        open.anyone = true
        #expect(try await !n.change("d1", "s1", open).limited)
        #expect(throws: NetsplineError("“mom” isn’t an email address")) { try LinkPeople.adding("mom", to: []) }
    }

    @Test func pathsAreEscaped() async throws {
        let w = Canned([(200, #"{"path":"","entries":null}"#)])
        #expect(try await Netspline(w).list("d1", "Fotos/ü #&?+.jpg").entries.isEmpty)
        #expect(w.asked[0].path == "/api/peer/d1/api/ls?path=Fotos%2F%C3%BC%20%23%26%3F%2B.jpg")
    }

    @Test func errorsAreSentences() async throws {
        let w = Canned([(409, #"{"error":"this device is the last one","code":"last_manager"}"#), (500, "oops")])
        let n = Netspline(w)
        let e = await #expect(throws: NetsplineError.self) { try await n.signOut() }
        #expect(e?.message == "This device is the last one." && e?.code == "last_manager")
        #expect(String(decoding: w.asked[0].body!, as: UTF8.self) == #"{"last_manager":false}"#)
        await #expect(throws: NetsplineError("That didn’t work (error 500)", status: 500)) { try await n.startOver() }
    }

    @Test func sendingFindsAFreeName() async throws {
        let dir = FileManager.default.temporaryDirectory.appending(path: UUID().uuidString)
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        let f = dir.appending(path: "Red boat.jpg")
        try Data("x".utf8).write(to: f)
        let w = Canned([(409, #"{"error":"already there"}"#), (200, #"{"id":"c1"}"#), (507, #"{"error":"no room"}"#)], outbox: dir.appending(path: "out"))
        let n = Netspline(w)
        #expect(try await n.send(f, to: "d1", folder: "Photos") == "c1")
        #expect(String(decoding: w.asked[1].body!, as: UTF8.self).contains(#"Photos\/Red boat 2.jpg"#))
        #expect(FileManager.default.fileExists(atPath: f.path))
        await #expect(throws: NetsplineError.self) { try await n.send(f, to: "d1", folder: "Photos") }
        #expect(try FileManager.default.contentsOfDirectory(atPath: w.outbox!.path).count == 1, "what wasn't taken is gone again")
    }
}
