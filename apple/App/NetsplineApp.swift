import NetsplineKit
import SwiftUI

@main
struct NetsplineApp: App {
    @State private var model: Model
    @Environment(\.scenePhase) private var scene
    #if os(macOS)
        @NSApplicationDelegateAdaptor private var quitting: Quitting
    #endif

    init() {
        let m = Model(engine: Engine())
        _model = State(initialValue: m)
        #if os(iOS)
            m.engine.background.register(m)
            m.engine.notices.start(m)
            m.engine.backup.start(m)
        #endif
    }

    var body: some Scene {
        WindowGroup {
            Root()
                .environment(model)
                .frame(minWidth: minimum.width, minHeight: minimum.height)
                .task { await model.follow() }
                .onOpenURL { came($0) }
            #if os(macOS)
                .onAppear { quitting.engine = model.engine }
            #endif
        }
        .onChange(of: scene) { model.engine.scene(scene, model) }
        .commands {
            SidebarCommands()
            FileCommands()
        }
        #if os(macOS)
        .defaultSize(width: 1120, height: 760)
        #endif
    }

    /// A join code that the camera read. Anything else means only that the app is to open.
    private func came(_ u: URL) {
        guard u.scheme == "netspline", u.host() == "join", let c = URLComponents(url: u, resolvingAgainstBaseURL: false)?.queryItems?.first(where: { $0.name == "code" })?.value else { return }
        model.offered = c
    }

    #if os(macOS)
        private let minimum = CGSize(width: 640, height: 440)
    #else
        private let minimum = CGSize(width: 0, height: 0)
    #endif
}
