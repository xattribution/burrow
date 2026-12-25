import Foundation

/// What the AIs of this person hand to each other on a server, and what they ask for.
public struct AIs: Codable, Sendable {
    public struct Who: Codable, Hashable, Sendable {
        @Or public var id: String
        @Or public var name: String
    }
    /// An AI that may hand files to the others.
    public struct Agent: Codable, Hashable, Identifiable, Sendable {
        public var id: String
        @Or public var name: String
        /// on, off or waiting
        @Or public var state: String
        public var lastUsed: Date?
        @Or public var sent: Int64
        @Or public var got: Int64
        @Or public var user: String
    }
    /// An AI that signed in, to read files or to hand them on.
    public struct Connection: Codable, Hashable, Identifiable, Sendable {
        public struct Scope: Codable, Hashable, Sendable {
            @Many public var folders: [String]
            public var devices: [String: [String]]?
            public var tools: [String: String]?
            @Or public var noneHere: Bool
        }
        public var id: Int64
        /// files or share
        @Or public var server: String
        @Or public var client: String
        @Or public var host: String
        @Or public var name: String
        public var scope: Scope?
        public var lastUsed: Date?
    }
    @Many public var agents: [Agent]
    @Many public var connections: [Connection]
    @Many public var requests: [AIRequest]
}

/// More time that an AI wants for something it handed on.
public struct AIRequest: Codable, Hashable, Identifiable, Sendable {
    public var id: String { "\(share)/\(Int64(asked.timeIntervalSince1970))" }
    public var share: String
    @Or public var title: String
    @Or public var bytes: Int64
    public var from: AIs.Who
    public var by: AIs.Who
    @Or public var why: String
    @Or public var hours: Double
    public var asked: Date
    public var ends: Date
}

/// Files that one AI handed to others.
public struct AIShare: Codable, Hashable, Identifiable, Sendable {
    public struct To: Codable, Hashable, Sendable {
        @Or public var name: String
        @Or public var got: Bool
        enum CodingKeys: CodingKey { case name, got }
        public init(from d: any Decoder) throws {
            let c = try d.container(keyedBy: CodingKeys.self)
            name = try c.decodeIfPresent(String.self, forKey: .name) ?? ""
            got = (try? c.decode(Bool.self, forKey: .got)) ?? ((try? c.decode(Int64.self, forKey: .got)) ?? 0 > 0) // when, on newer servers
        }
    }
    public struct File: Codable, Hashable, Sendable {
        @Or public var name: String
        @Or public var bytes: Int64
    }
    public var id: String
    @Or public var title: String
    @Or public var note: String
    public var from: AIs.Who
    @Many public var to: [To]
    @Many public var files: [File]
    @Or public var bytes: Int64
    @Or public var state: String
    @Or public var why: String
    public var created: Date
    public var ends: Date
    public var ended: Date?
    @Or public var endWhenReceived: Bool
    public var live: Bool { (ended?.timeIntervalSince1970 ?? 0) == 0 && ends > .now }
}

extension Netspline {
    public func aiRequests(_ server: String) async throws -> [AIRequest] {
        struct Said: Codable { @Many var requests: [AIRequest] }
        return try await call("GET", on(server, "ai/requests"), as: Said.self).requests
    }
    public func answerAI(_ server: String, _ r: AIRequest, allow: Bool) async throws {
        struct In: Codable { var hours: Double?; var refuse: Bool? }
        try await act("PATCH", on(server, "ai/shares/\(r.share)"), body: allow ? In(hours: r.hours) : In(refuse: true))
    }
    /// Servers with an older version don't tell a device: 404.
    public func ais(_ server: String) async throws -> AIs { try await call("GET", on(server, "ai")) }
    public func aiShares(_ server: String) async throws -> [AIShare] { try await call("GET", on(server, "ai/shares"), as: [AIShare]?.self) ?? [] }
}
