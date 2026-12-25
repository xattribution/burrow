import NetsplineKit
import SwiftUI

/// The entries of a folder in the order they are shown. A folder may hold thousands, so they
/// are put in order once, away from the screen, and not each time something is drawn.
@MainActor @Observable final class Sorted {
    private(set) var all: [Entry] = []
    /// Whether there is anything to show yet, if only that the folder is empty.
    private(set) var known = false
    @ObservationIgnored private var turn = 0

    func take(_ new: [Entry], _ order: @escaping @Sendable (Entry, Entry) -> Bool) {
        turn += 1
        let mine = turn
        if new.count < 300 { return set(Self.sort(new, order)) }
        Task {
            let done = await Self.away(new, order)
            if mine == turn { set(done) }
        }
    }

    /// Gone from the screen at once; what the device says comes after.
    func drop(_ gone: Set<String>) { all.removeAll { gone.contains($0.id) } }

    private func set(_ s: [Entry]) {
        if s != all { all = s }
        if !known { known = true }
    }

    nonisolated private static func sort(_ es: [Entry], _ order: (Entry, Entry) -> Bool) -> [Entry] {
        es.sorted { a, b in a.dir == b.dir ? order(a, b) : a.dir }
    }
    @concurrent private static func away(_ es: [Entry], _ order: @escaping @Sendable (Entry, Entry) -> Bool) async -> [Entry] { sort(es, order) }
}
