import Foundation

/// The calls of the app, the same that web/app makes. They are grouped as its places are:
/// Account.swift, Files.swift, Links.swift and Transfers.swift.
public struct Netspline: Sendable {
    public let wire: any Wire
    public init(_ wire: any Wire) { self.wire = wire }

    static let decoder: JSONDecoder = {
        let d = JSONDecoder()
        d.keyDecodingStrategy = .convertFromSnakeCase
        d.dateDecodingStrategy = .secondsSince1970
        return d
    }()

    static let encoder: JSONEncoder = {
        let e = JSONEncoder()
        e.keyEncodingStrategy = .convertToSnakeCase
        e.dateEncodingStrategy = .custom { date, to in
            var c = to.singleValueContainer()
            try c.encode(Int64(date.timeIntervalSince1970))
        }
        return e
    }()

    /// Any call, for what has no function of its own here.
    @discardableResult
    public func call<T: Decodable>(_ method: String, _ path: String, query: [(String, String?)] = [], body: (some Encodable)? = Nothing?.none, as: T.Type = T.self) async throws -> T {
        let r = Request(method, path, query: query, body: try body.map { try Self.encoder.encode($0) })
        while true {
            let a = try await wire.send(r)
            let data = try await a.data()
            if (200..<300).contains(a.status) {
                if T.self == Nothing.self { return Nothing() as! T }
                return try Self.decoder.decode(T.self, from: data)
            }
            let e = Self.error(a.status, data)
            // a server behind Cloudflare can't keep a call open for minutes, so it says when to ask again
            guard e.code == "saving" else { throw e }
            try await Task.sleep(for: .seconds(1))
        }
    }

    func act(_ method: String, _ path: String, query: [(String, String?)] = [], body: (some Encodable)? = Nothing?.none) async throws {
        try await call(method, path, query: query, body: body, as: Nothing.self)
    }

    static func error(_ status: Int, _ data: Data) -> NetsplineError {
        struct Said: Decodable { var error: String?; var code: String? }
        let s = try? decoder.decode(Said.self, from: data)
        return NetsplineError(s?.error ?? "That didn’t work (error \(status))", status: status, code: s?.code ?? "")
    }

    /// A path on another device, or on this one with "this".
    func on(_ device: String, _ path: String) -> String { "/api/peer/\(Request.escaped(device))/api/\(path)" }

    /// Says that something is new, at once and then after every change, until the task ends.
    /// What is new is in `state()` and the lists.
    public func changes() -> AsyncStream<Void> {
        AsyncStream(bufferingPolicy: .bufferingNewest(1)) { out in
            let t = Task {
                while !Task.isCancelled {
                    var r = Request("GET", "/api/app/events")
                    r.endless = true
                    if let a = try? await wire.send(r), a.status == 200 {
                        var rest = Data()
                        do {
                            for try await b in a.pieces {
                                rest.append(b)
                                while let end = rest.firstRange(of: Data("\n\n".utf8)) {
                                    if rest[..<end.lowerBound].starts(with: Data("event: state".utf8)) { out.yield() }
                                    rest = Data(rest[end.upperBound...])
                                }
                            }
                        } catch {}
                    }
                    try? await Task.sleep(for: .seconds(1)) // the program is starting again
                }
                out.finish()
            }
            out.onTermination = { _ in t.cancel() }
        }
    }

    /// To be called when the system is about to suspend the app, and when it is back.
    public func sleep() { wire.sleep() }
    public func wake() { wire.wake() }
}

public struct Nothing: Codable, Sendable { public init() {} }

/// A list that may be missing or null in an answer.
@propertyWrapper
public struct Many<T: Codable & Sendable>: Codable, Sendable {
    public var wrappedValue: [T]
    public init(wrappedValue: [T]) { self.wrappedValue = wrappedValue }
    public init(from d: any Decoder) throws {
        let c = try d.singleValueContainer()
        wrappedValue = c.decodeNil() ? [] : try c.decode([T].self)
    }
    public func encode(to e: any Encoder) throws {
        var c = e.singleValueContainer()
        try c.encode(wrappedValue)
    }
}

extension Many: Equatable where T: Equatable {}
extension Many: Hashable where T: Hashable {}

/// A value that has a natural one when it is missing.
public protocol Blank { static var blank: Self { get } }
extension String: Blank { public static var blank: String { "" } }
extension Bool: Blank { public static var blank: Bool { false } }
extension Int: Blank { public static var blank: Int { 0 } }
extension Int64: Blank { public static var blank: Int64 { 0 } }
extension Double: Blank { public static var blank: Double { 0 } }

@propertyWrapper
public struct Or<T: Codable & Sendable & Blank>: Codable, Sendable {
    public var wrappedValue: T
    public init(wrappedValue: T) { self.wrappedValue = wrappedValue }
    public init(from d: any Decoder) throws {
        let c = try d.singleValueContainer()
        wrappedValue = c.decodeNil() ? .blank : try c.decode(T.self)
    }
    public func encode(to e: any Encoder) throws {
        var c = e.singleValueContainer()
        try c.encode(wrappedValue)
    }
}

extension Or: Equatable where T: Equatable {}
extension Or: Hashable where T: Hashable {}

extension KeyedDecodingContainer {
    public func decode<T>(_: Many<T>.Type, forKey k: Key) throws -> Many<T> {
        try decodeIfPresent(Many<T>.self, forKey: k) ?? Many(wrappedValue: [])
    }
    public func decode<T>(_: Or<T>.Type, forKey k: Key) throws -> Or<T> {
        try decodeIfPresent(Or<T>.self, forKey: k) ?? Or(wrappedValue: .blank)
    }
}
