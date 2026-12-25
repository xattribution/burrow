#if os(macOS)
    import NetsplineKit
    import SwiftUI
    import UserNotifications

    struct SettingsWindow: View {
        @Environment(Model.self) private var model
        @State var tab = 0

        var body: some View {
            Group {
                if model.state?.phase == .ready {
                    TabView(selection: $tab) {
                        Tab("General", systemImage: "gear", value: 0) { General() }
                        Tab("Folders", systemImage: "folder", value: 1) { FolderSettings() }
                        Tab("Account", systemImage: "person.crop.circle", value: 2) { AccountSettings() }
                    }
                } else { ContentUnavailableView("Not signed in", systemImage: "person.crop.circle") }
            }
            .frame(width: 560)
            .frame(minHeight: 380)
            .alert(model.trouble ?? "", isPresented: Binding { model.trouble != nil } set: { if !$0 { model.trouble = nil } }) {}
        }
    }

    private struct General: View {
        @Environment(Model.self) private var model
        @Environment(\.openURL) private var openURL
        @State private var name = ""
        @State private var login = Login.on
        @State private var notes = false
        @State private var kept: Int64 = 0
        @State private var waiting = false

        var body: some View {
            if let s = model.state {
                Form {
                    Section {
                        TextField("Name of This Mac", text: $name).onSubmit { if !name.isEmpty, name != s.device.name { model.act { try await $0.rename(to: name) } } }
                        LoginToggle(on: $login)
                        LabeledContent("Notifications") {
                            HStack {
                                Text(notes ? "On" : "Off")
                                Button("Change…") { note() }
                            }
                        }
                    }
                    if let d = s.drive {
                        Section {
                            Toggle("Drive in Finder", isOn: Binding { d.on } set: { on in model.act { try await $0.setDrive(on) } }).disabled(!d.available)
                            if d.on, !d.path.isEmpty {
                                LabeledContent("Folder") {
                                    HStack {
                                        Text((d.path as NSString).abbreviatingWithTildeInPath)
                                        Button("Show in Finder") { NSWorkspace.shared.open(URL(filePath: d.path)) }
                                    }
                                }
                            }
                            if d.pending + d.failed > 0 {
                                LabeledContent(d.failed > 0 ? "\(count(d.failed, "change")) couldn’t be saved on the other device" : "\(count(d.pending, "change")) still to send") { Button("Show…") { waiting = true } }
                            }
                        } footer: { if !d.error.isEmpty { Text(d.error).foregroundStyle(.red) } }
                    }
                    Section {
                        LabeledContent("Opened Files") {
                            HStack {
                                Text(kept.bytes)
                                Button("Remove") {
                                    Opened.clear()
                                    kept = 0
                                }
                                .disabled(kept == 0)
                            }
                        }
                        LabeledContent("Version", value: s.version)
                    }
                }
                .formStyle(.grouped)
                .task {
                    (name, login) = (s.device.name, Login.on)
                    kept = await Task.detached { await Opened.size() }.value
                    notes = await allowed()
                }
                .onReceive(NotificationCenter.default.publisher(for: NSApplication.didBecomeActiveNotification)) { _ in
                    login = Login.on
                    Task { notes = await allowed() }
                }
                .sheet(isPresented: $waiting) { DriveChanges() }
            }
        }

        private func allowed() async -> Bool { await [.authorized, .provisional].contains(model.engine.notices.allowed()) }

        private func note() {
            Task {
                if await model.engine.notices.allowed() == .notDetermined { await model.engine.notices.ask() } else { openURL(URL(string: "x-apple.systempreferences:com.apple.Notifications-Settings.extension?id=com.netspline.desktop")!) }
                notes = await allowed()
            }
        }
    }

    struct LoginToggle: View {
        @Binding var on: Bool
        @Environment(Model.self) private var model
        var body: some View {
            Toggle("Open at Login", isOn: Binding { on } set: { new in
                do { try Login.set(new) } catch { model.trouble = error.localizedDescription }
                on = Login.on
            })
        }
    }

    /// The folders of this Mac that the other devices see.
    private struct FolderSettings: View {
        @Environment(Model.self) private var model
        @State private var chosen: String?
        @State private var ending: String?

        var body: some View {
            let all = model.state?.folders ?? []
            Form {
                Section {
                    ForEach(all) { f in
                        LabeledContent {
                            Button("Stop Sharing…") { ending = f.name }
                        } label: {
                            FolderLabel(name: f.name, note: f.ok ? (f.path as NSString).abbreviatingWithTildeInPath + (f.files > 0 ? "\n\(count(Int(f.files), "file")), \(f.bytes.bytes)" : "") : "Not found. Its disk may be disconnected.")
                        }
                    }
                    if all.isEmpty { Text("No folders are shared").foregroundStyle(.secondary) }
                } header: { Text("Shared with Your Other Devices") } footer: { HStack { Spacer(); Button("Add Folder…") { model.addFolders() } } }
            }
            .formStyle(.grouped)
            .dropDestination(for: URL.self) { us, _ in
                model.share(us)
                return true
            }
            .confirmationDialog("Stop sharing \(ending ?? "")?", isPresented: Binding { ending != nil } set: { if !$0 { ending = nil } }, presenting: ending) { n in
                Button("Stop Sharing") { model.act { try await $0.stopSharing(folder: n) } }
            } message: { _ in Text("Your other devices stop seeing it, and links to its files stop working. The folder and its files stay on this Mac.") }
        }
    }

    extension Model {
        func addFolders() {
            let p = NSOpenPanel()
            (p.canChooseFiles, p.canChooseDirectories, p.allowsMultipleSelection, p.prompt) = (false, true, true, "Share")
            if p.runModal() == .OK { share(p.urls) }
        }
        func share(_ us: [URL]) { act { n in for u in us where u.hasDirectoryPath { try await n.share(folder: u) } } }
    }

    private struct AccountSettings: View {
        @Environment(Model.self) private var model
        @Environment(\.openURL) private var openURL
        @State private var code = false

        var body: some View {
            if let s = model.state {
                let a = s.account
                Form {
                    Section {
                        LabeledContent { if let u = URL(string: a.url), !a.url.isEmpty { Button("Account Page") { openURL(u) } } } label: {
                            Text(a.email.isEmpty ? "Signed in" : a.email)
                            if !a.way.isEmpty { Text(a.way) }
                        }
                        if s.server.own { LabeledContent("Server", value: s.server.address) }
                        if let p = a.plan, let w = p.line { LabeledContent("Plan", value: w) }
                        if let r = a.relay, r.used > 0 || r.limit > 0 { LabeledContent("Through Netspline Connect", value: r.line) }
                        LabeledContent("Recovery Code") {
                            HStack {
                                Text(a.code)
                                Button("Change…") { code = true }
                            }
                        }
                    }
                    Section {
                        HStack {
                            SignOut()
                            Spacer()
                            if let u = URL(string: a.url + "#delete"), !a.url.isEmpty { Button("Delete Account…", role: .destructive) { openURL(u) }.foregroundStyle(.red) }
                        }
                    }
                }
                .formStyle(.grouped)
                .sheet(isPresented: $code) { RecoverySheet() }
            }
        }
    }

    struct RecoverySheet: View {
        var body: some View {
            NavigationStack { RecoveryPage().toolbar { Closing(done: true) } }.frame(width: 440, height: 340)
        }
    }

    /// Edits made in the drive that the other device doesn't have yet.
    private struct DriveChanges: View {
        @Environment(Model.self) private var model
        @State private var all: [Outgoing]?

        var body: some View {
            NavigationStack {
                List(all ?? []) { o in
                    VStack(alignment: .leading, spacing: 6) {
                        Row("document", o.name, "\(o.place)\n\(o.size.bytes), changed \(o.changed.plain)")
                        if o.state == "failed" { Text(o.error.isEmpty ? "It couldn’t be saved" : o.error.capped).foregroundStyle(.red) } else if o.state == "sending" { ProgressView(value: Double(min(o.sent, o.size)), total: Double(max(o.size, 1))) } else { Text(o.state == "writing" ? "Still being written by another app" : "Waiting for \(o.device)").foregroundStyle(.secondary) }
                        if o.state != "writing" {
                            HStack {
                                Spacer()
                                Button("Discard", role: .destructive) { settle(o, "discard") }
                                Button("Save to Downloads") { settle(o, "save") }
                                if o.state == "failed" { Button("Try Again") { settle(o, "retry") } }
                            }
                        }
                    }
                    .padding(.vertical, 4)
                }
                .overlay { if all?.isEmpty == true { ContentUnavailableView("Everything is saved", systemImage: "checkmark") } }
                .navigationTitle("Changes from the Drive")
                .toolbar { Closing(done: true) }
            }
            .frame(width: 520, height: 400)
            .task {
                while !Task.isCancelled {
                    await read()
                    try? await Task.sleep(for: .seconds(2))
                }
            }
        }

        private func read() async { if let l = try? await model.calls.driveOutbox() { all = l } }
        private func settle(_ o: Outgoing, _ what: String) {
            Task {
                await model.run { try await $0.settleDrive(o.id, what) }
                await read()
            }
        }
    }
#endif
