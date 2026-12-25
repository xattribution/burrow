import Foundation

/// How a call reaches the program: within the app, or over loopback on the Mac.
public protocol Wire: Sendable {
    func send(_ request: Request) async throws -> Answer
    /// Where files are put that the program is to send. Nil where it can read them in place.
    var outbox: URL? { get }
    func sleep()
    func wake()
}

public struct Request: Sendable {
    public var method: String
    public var path: String
    public var body: Data?
    /// Bytes of a file, such as "bytes=0-1023".
    public var range: String?
    /// A file for the answer, so that a large one is never in memory.
    public var into: URL?
    /// Told how much of that file is there.
    public var progress: (@Sendable (Int64) -> Void)?
    /// The answer goes on for as long as someone reads it.
    public var endless = false

    public init(_ method: String, _ path: String, query: [(String, String?)] = [], body: Data? = nil) {
        self.method = method
        self.body = body
        let q = query.compactMap { k, v in v.map { "\(k)=\(Self.escaped($0))" } }.joined(separator: "&")
        self.path = q.isEmpty ? path : path + "?" + q
    }

    private static let plain = CharacterSet(charactersIn: "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-._~")
    public static func escaped(_ s: String) -> String { s.addingPercentEncoding(withAllowedCharacters: plain) ?? "" }
}

public struct Answer: Sendable {
    public var status: Int
    public var headers: [String: String]
    public var pieces: AsyncThrowingStream<Data, any Error>

    public init(status: Int, headers: [String: String], pieces: AsyncThrowingStream<Data, any Error>) {
        self.status = status
        self.headers = headers
        self.pieces = pieces
    }

    public func data() async throws -> Data {
        var all = Data()
        for try await b in pieces { all.append(b) }
        try Task.checkCancellation() // a stream that is cancelled ends without a word
        return all
    }
}

/// What went wrong, as a sentence for the person.
public struct NetsplineError: LocalizedError, Equatable, Sendable {
    public var message: String
    public var status: Int
    public var code: String

    public init(_ message: String, status: Int = 0, code: String = "") {
        let m = message.trimmingCharacters(in: .whitespacesAndNewlines)
        self.message = m.prefix(1).uppercased() + m.dropFirst() + (m.hasSuffix(".") || m.hasSuffix("?") ? "" : ".")
        self.status = status
        self.code = code
    }

    public var errorDescription: String? { message }
    /// The device it was for didn't answer.
    public var away: Bool { [502, 503, 504].contains(status) }
    public var exists: Bool { status == 409 }
}
