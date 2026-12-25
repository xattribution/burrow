import SwiftUI

@main
struct NetsplineApp: App {
    @State private var model = Model(engine: Engine())
    @Environment(\.scenePhase) private var scene
    #if os(macOS)
        @NSApplicationDelegateAdaptor private var quitting: Quitting
    #endif

    var body: some Scene {
        WindowGroup {
            Root()
                .environment(model)
                .frame(minWidth: minimum.width, minHeight: minimum.height)
                .task { await model.follow() }
            #if os(macOS)
                .onAppear { quitting.engine = model.engine }
            #endif
        }
        .onChange(of: scene) { model.engine.scene(scene, busy: model.sending) }
        .commands {
            SidebarCommands()
            FileCommands()
        }
        #if os(macOS)
        .defaultSize(width: 1120, height: 760)
        #endif
    }

    #if os(macOS)
        private let minimum = CGSize(width: 640, height: 440)
    #else
        private let minimum = CGSize(width: 0, height: 0)
    #endif
}
