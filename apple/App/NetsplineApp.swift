import NetsplineKit
import SwiftUI

#if os(iOS)
@main
struct NetsplineApp: App {
    @State private var model: Model
    @Environment(\.scenePhase) private var scene

    init() {
        let m = Model(engine: Engine())
        _model = State(initialValue: m)
        m.follow()
        m.engine.background.register(m)
        m.engine.notices.start(m)
        m.engine.backup.start(m)
    }

    var body: some Scene {
        WindowGroup {
            Root()
                .environment(\.model, model)
                .onOpenURL { model.came($0) }
        }
        .onChange(of: scene) { model.engine.scene(scene, model) }
        .commands {
            SidebarCommands()
            FileCommands()
        }
    }
}
#endif

extension Model {
    /// A join code that the camera read. Anything else means only that the app is to open.
    func came(_ u: URL) {
        guard u.scheme == "netspline", u.host() == "join", let c = URLComponents(url: u, resolvingAgainstBaseURL: false)?.queryItems?.first(where: { $0.name == "code" })?.value else { return }
        offered = c
    }
}
