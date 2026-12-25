#if os(macOS)
    import NetsplineKit
    import SwiftUI

    /// The first start after signing in: which folders the other devices get to see.
    struct FirstFolders: View {
        let done: () -> Void
        @Environment(Model.self) private var model
        @State private var places: [Place] = []
        @State private var wanted: [String] = []
        @State private var login = true
        @State private var busy = false

        var body: some View {
            VStack(spacing: 0) {
                Text("Choose folders for your other devices").font(.title.bold()).padding(.top, 32).padding(.bottom, 8)
                Form {
                    Section {
                        ForEach(places) { p in
                            Toggle(isOn: Binding { wanted.contains(p.path) } set: { on in if on { wanted.append(p.path) } else { wanted.removeAll { $0 == p.path } } }) {
                                FolderLabel(name: p.name, note: (p.path as NSString).abbreviatingWithTildeInPath)
                            }
                        }
                    } footer: { HStack { Spacer(); Button("Other Folder…") { add() } } }
                    Section { Toggle(isOn: $login) { Text("Open at Login"); Text("The folders are only reachable while Netspline runs.") } }
                }
                .formStyle(.grouped)
                .scrollBounceBehavior(.basedOnSize)
                HStack {
                    Spacer()
                    Button("Not Now") { finish([]) }
                    Button("Share") { finish(wanted) }.mainButton().keyboardShortcut(.defaultAction).disabled(wanted.isEmpty)
                }
                .controlSize(.large)
                .disabled(busy)
                .padding(20)
            }
            .frame(maxWidth: 560)
            .frame(maxWidth: .infinity)
            .dropDestination(for: URL.self) { us, _ in
                us.filter(\.hasDirectoryPath).forEach(take)
                return true
            }
            .task { if places.isEmpty { places = ((try? await model.calls.browse())?.places ?? []).filter(\.usual) } }
        }

        private func add() {
            let p = NSOpenPanel()
            (p.canChooseFiles, p.canChooseDirectories, p.allowsMultipleSelection, p.prompt) = (false, true, true, "Choose")
            if p.runModal() == .OK { p.urls.forEach(take) }
        }

        private func take(_ u: URL) {
            let p = u.path(percentEncoded: false).replacing(/\/$/, with: "")
            if !places.contains(where: { $0.path == p }) { places.append(Place(name: u.lastPathComponent, path: p)) }
            if !wanted.contains(p) { wanted.append(p) }
        }

        private func finish(_ paths: [String]) {
            busy = true
            Task {
                var fine = true
                for p in paths { if await !model.run({ try await $0.share(folder: URL(filePath: p)) }) { fine = false } }
                await model.refresh()
                busy = false
                guard fine else { return }
                if login { try? Login.set(true) }
                await model.engine.notices.ask()
                done()
            }
        }
    }

    private extension Place {
        /// Not the system's own disk, nor a disk image.
        var usual: Bool {
            guard path.hasPrefix("/Volumes/") else { return true }
            let v = try? URL(filePath: path).resourceValues(forKeys: [.volumeIsBrowsableKey, .volumeIsReadOnlyKey, .volumeIsRootFileSystemKey])
            return v?.volumeIsBrowsable == true && v?.volumeIsReadOnly == false && v?.volumeIsRootFileSystem == false
        }
    }

    /// The first device of an account makes the code that brings one back into it.
    struct FirstCode: View {
        let done: () -> Void
        @Environment(Model.self) private var model
        @State private var code = ""

        var body: some View {
            VStack(spacing: 20) {
                Text("Save your recovery code").font(.title.bold())
                Text("It’s the only way back in if you lose every device.").foregroundStyle(.secondary)
                Text(code.isEmpty ? " " : code).font(.title3.monospaced().weight(.semibold)).textSelection(.enabled).multilineTextAlignment(.center)
                    .padding(20).frame(maxWidth: .infinity).background(.fill.quaternary, in: .rect(cornerRadius: 12))
                HStack {
                    CopyButton(title: "Copy", text: code)
                    ShareLink(item: code) { Label("Share…", systemImage: "square.and.arrow.up") }
                }
                .disabled(code.isEmpty)
                HStack {
                    Button("Later", action: done)
                    Button("I Saved It") { Task { if await model.run({ try await $0.recoveryCodeSaved() }) { await model.refresh(); done() } } }.mainButton().keyboardShortcut(.defaultAction).disabled(code.isEmpty)
                }
                .padding(.top, 12)
            }
            .controlSize(.large)
            .frame(maxWidth: 440)
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .privacySensitive()
            .task { if code.isEmpty { await model.run { code = try await $0.newRecoveryCode() } } }
        }
    }
#endif
