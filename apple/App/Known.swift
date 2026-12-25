import SwiftUI

/// The model and the window's desk, for every screen. The usual way, by type, ends the app
/// where a view hasn't got them, and on the Mac a table or list with very many rows makes
/// some of its rows without what the place they are in knows. Those get the one model there
/// is, and the desk of the window in front.
extension EnvironmentValues {
    var model: Model {
        get { self[ModelKey.self] ?? MainActor.assumeIsolated { Model.only! } }
        set { self[ModelKey.self] = newValue }
    }
    var desk: Desk {
        get { self[DeskKey.self] ?? MainActor.assumeIsolated { Desk.front ?? Desk() } }
        set { self[DeskKey.self] = newValue }
    }
}

private nonisolated struct ModelKey: EnvironmentKey { static var defaultValue: Model? { nil } }
private nonisolated struct DeskKey: EnvironmentKey { static var defaultValue: Desk? { nil } }
