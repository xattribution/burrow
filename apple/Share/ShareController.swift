import BackgroundTasks
import SwiftUI
import UniformTypeIdentifiers
import UserNotifications

/// Netspline in the share sheet of other apps: which folder, and send. The files are handed
/// to the app, which does the sending.
@objc(ShareController) final class ShareController: UIViewController {
    override func viewDidLoad() {
        super.viewDidLoad()
        let items = (extensionContext?.inputItems as? [NSExtensionItem] ?? []).flatMap { $0.attachments ?? [] }
        let c = UIHostingController(rootView: ShareForm(items: items) { [weak self] sent in
            if sent { self?.extensionContext?.completeRequest(returningItems: nil) } else { self?.extensionContext?.cancelRequest(withError: CocoaError(.userCancelled)) }
        })
        addChild(c)
        c.view.frame = view.bounds
        c.view.autoresizingMask = [.flexibleWidth, .flexibleHeight]
        view.addSubview(c.view)
        c.didMove(toParent: self)
    }
}

struct ShareForm: View {
    let items: [NSItemProvider]
    let end: (Bool) -> Void
    private let places = Handover.places()
    @State private var to: Handover.Places.Folder?
    @State private var busy = false
    @State private var why = ""

    var body: some View {
        NavigationStack {
            List {
                if !why.isEmpty { Text(why).foregroundStyle(.red) }
                if let places {
                    if !places.used.isEmpty { Section("Used Last") { ForEach(places.used, id: \.self) { line($0, on: $0.on) } } }
                    ForEach(places.devices) { d in
                        Section { ForEach(d.folders, id: \.self) { line($0) } } header: { Label(d.name, systemImage: d.symbol) }
                    }
                }
            }
            .overlay { if places == nil { ContentUnavailableView("Sign in to Netspline first", systemImage: "folder") } }
            .navigationTitle(items.count == 1 ? "1 item" : "\(items.count) items")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Cancel", systemImage: "xmark", role: .cancel) { end(false) } }
                ToolbarItem(placement: .confirmationAction) {
                    if busy { ProgressView() } else { Button("Send", action: send).buttonStyle(.borderedProminent).tint(Color(.main)).disabled(to == nil) }
                }
            }
        }
        .onAppear { to = places?.used.first }
    }

    private func line(_ f: Handover.Places.Folder, on: String = "") -> some View {
        Button { to = f } label: {
            HStack(spacing: 12) {
                Image(systemName: "folder.fill").font(.title3).foregroundStyle(Color(.folder)).accessibilityHidden(true)
                VStack(alignment: .leading) {
                    Text(f.name)
                    if !on.isEmpty { Text(on).font(.subheadline).foregroundStyle(.secondary) }
                }
                Spacer()
                Image(systemName: "checkmark").foregroundStyle(.tint).opacity(to == f ? 1 : 0)
            }
        }
        .tint(.primary)
        .accessibilityAddTraits(to == f ? .isSelected : [])
    }

    private func send() {
        guard let to else { return }
        (busy, why) = (true, "")
        Task {
            do {
                let p = try Handover.Parcel.new()
                do {
                    for i in items {
                        nonisolated(unsafe) let i = i
                        try await Self.put(i, in: p.files)
                    }
                    try p.seal(to)
                } catch {
                    p.drop()
                    throw error
                }
                await tell(to)
                end(true)
            } catch { (busy, why) = (false, error.localizedDescription) }
        }
    }

    /// The system lets the app send in its own time; the notification is the quick way there.
    private func tell(_ to: Handover.Places.Folder) async {
        let r = BGAppRefreshTaskRequest(identifier: "com.netspline.app.look")
        try? BGTaskScheduler.shared.submit(r)
        let c = UNMutableNotificationContent()
        (c.title, c.body, c.userInfo) = ("\(items.count == 1 ? "1 item" : "\(items.count) items") for \(to.name)", "Open to send now", ["copy": "share"])
        try? await UNUserNotificationCenter.current().add(UNNotificationRequest(identifier: "share", content: c, trigger: nil))
    }

    /// A name that isn't taken yet.
    nonisolated private static func free(_ name: String, in dir: URL) -> URL {
        let n = name as NSString
        for k in 1... {
            let u = dir.appending(path: k == 1 ? name : "\(n.deletingPathExtension) \(k)" + (n.pathExtension.isEmpty ? "" : "." + n.pathExtension))
            if !FileManager.default.fileExists(atPath: u.path) { return u }
        }
        fatalError()
    }

    /// As the file it is, with its own name. A web page or some text becomes one.
    nonisolated private static func put(_ i: NSItemProvider, in dir: URL) async throws {
        nonisolated(unsafe) let i = i
        let types = i.registeredTypeIdentifiers.compactMap { UTType($0) }
        if let t = types.first(where: { !$0.conforms(to: .url) && !$0.conforms(to: .plainText) && ($0.conforms(to: .data) || $0.conforms(to: .directory) || $0.conforms(to: .package)) }) ?? types.first(where: { $0.conforms(to: .fileURL) }) {
            try await withCheckedThrowingContinuation { (done: CheckedContinuation<Void, any Error>) in
                i.loadFileRepresentation(forTypeIdentifier: t.identifier) { u, e in
                    done.resume(with: Result {
                        guard let u else { throw e ?? CocoaError(.fileReadUnknown) }
                        var name = i.suggestedName ?? u.lastPathComponent
                        if (name as NSString).pathExtension.isEmpty, !u.pathExtension.isEmpty { name += "." + u.pathExtension }
                        try FileManager.default.copyItem(at: u, to: free(name, in: dir))
                    })
                }
            }
            return
        }
        if types.contains(where: { $0.conforms(to: .url) }), let u = try await i.loadItem(forTypeIdentifier: UTType.url.identifier) as? URL {
            try Data("[InternetShortcut]\nURL=\(u.absoluteString)\n".utf8).write(to: free((i.suggestedName ?? u.host() ?? "Link").replacing("/", with: " ") + ".url", in: dir))
            return
        }
        guard let s = try await i.loadItem(forTypeIdentifier: UTType.plainText.identifier) as? String else { throw CocoaError(.fileReadUnknown) }
        try Data(s.utf8).write(to: free((i.suggestedName ?? "Text").replacing("/", with: " ") + ".txt", in: dir))
    }
}
