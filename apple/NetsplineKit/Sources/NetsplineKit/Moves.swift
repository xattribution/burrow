import Foundation
import Network
import Synchronization

/// Hears from the system when this device gets onto another network, such as when Wi-Fi or a
/// VPN comes or goes. Asking for that all the time would cost battery.
public final class Moves: Sendable {
    /// What of a network makes it another one.
    public struct Place: Equatable, Sendable {
        public var on: Bool
        /// In the order the system prefers them.
        public var ways: [String]
        public var gateways: Set<String>

        public init(on: Bool, ways: [String], gateways: Set<String>) { (self.on, self.ways, self.gateways) = (on, ways, gateways) }
        init(_ p: NWPath) { self.init(on: p.status == .satisfied, ways: p.availableInterfaces.map(\.name), gateways: Set(p.gateways.map { "\($0)" })) }
    }

    private let monitor = NWPathMonitor()
    private let last = Mutex<Place?>(nil)

    public init(_ moved: @escaping @Sendable () -> Void) {
        monitor.pathUpdateHandler = { [weak self] p in if self?.other(Place(p)) == true { moved() } }
        monitor.start(queue: .global(qos: .utility))
    }

    deinit { monitor.cancel() }

    /// The first one is where it was all along.
    public func other(_ p: Place) -> Bool {
        last.withLock { was in
            defer { was = p }
            return was != nil && was != p
        }
    }
}
