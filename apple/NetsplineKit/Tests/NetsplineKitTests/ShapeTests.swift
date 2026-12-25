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
        #expect(s.devices[0].kind == .other && s.devices[0].link == .offline)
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
