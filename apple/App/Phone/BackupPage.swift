#if os(iOS)
    import NetsplineKit
    import Photos
    import SwiftUI

    struct BackupPage: View {
        @Environment(Model.self) private var model
        @Environment(\.openURL) private var open
        @State private var choosing = false

        private var backup: Backup { model.engine.backup }

        var body: some View {
            let p = backup.plan
            List {
                Section {
                    Toggle("Photo Backup", isOn: Binding { p.on } set: { on in
                        if on, p.to == nil { choosing = true } else { Task { await backup.turn(on: on) } }
                    })
                    if p.on || p.to != nil {
                        Button { choosing = true } label: {
                            if let t = p.to { FolderLabel(name: t.name, note: ([model.name(t.device)] + t.path.split(separator: "/").dropLast().map(String.init)).joined(separator: " / ")) } else { Row("folder", "Choose a folder") }
                        }
                        .tint(.primary)
                    }
                } footer: { Text(status) }
                if backup.now == .noAccess { Section { Button("Allow Access to Photos") { open(URL(string: UIApplication.openSettingsURLString)!) } } }
                if p.on {
                    Section {
                        NavigationLink(value: Stop.albums) { LabeledContent("Albums", value: p.albums.isEmpty ? "All photos" : p.albums.count.formatted()) }
                        Toggle("Only on Wi-Fi", isOn: Binding { p.wifi } set: { v in backup.change { $0.wifi = v } })
                        Toggle("Earlier Photos Too", isOn: Binding { p.earlier } set: { v in backup.change { $0.earlier = v } })
                    }
                }
            }
            .navigationTitle("Photo Backup")
            .sheet(isPresented: $choosing) {
                ChooseSheet(choice: Choice(title: "Save In", action: "Save Here") { s in
                    Task { if p.on { backup.change { $0.to = s } } else { await backup.turn(on: true, to: s) } }
                })
            }
        }

        private var status: String {
            switch backup.now {
            case .sending(let n): "\(count(n, "item")) to send"
            case .noWiFi: "Waiting for Wi-Fi"
            case .away: "Waiting for \(model.name(backup.plan.to?.device ?? ""))"
            case .noAccess: "Netspline may not open your photos."
            case .idle: backup.plan.on ? backup.last.map { "Up to date, \($0.plain)" } ?? "New photos and videos are sent" : ""
            }
        }
    }

    struct AlbumsPage: View {
        struct Album: Identifiable { var id: String; var name: String; var n: Int }
        @Environment(Model.self) private var model
        @State private var albums: [Album] = []

        var body: some View {
            let backup = model.engine.backup, p = backup.plan
            List {
                Section { pick("All photos", nil, p.albums.isEmpty) { backup.change { $0.albums = [] } } }
                Section("Albums") {
                    ForEach(albums) { a in
                        pick(a.name, a.n, p.albums.contains(a.id)) { backup.change { if let i = $0.albums.firstIndex(of: a.id) { $0.albums.remove(at: i) } else { $0.albums.append(a.id) } } }
                    }
                }
            }
            .navigationTitle("Albums")
            .task {
                var got: [Album] = []
                for (t, s) in [(PHAssetCollectionType.smartAlbum, PHAssetCollectionSubtype.smartAlbumFavorites), (.smartAlbum, .smartAlbumVideos), (.smartAlbum, .smartAlbumScreenshots), (.album, .any)] {
                    PHAssetCollection.fetchAssetCollections(with: t, subtype: s, options: nil).enumerateObjects { c, _, _ in got.append(Album(id: c.localIdentifier, name: c.localizedTitle ?? "Album", n: PHAsset.fetchAssets(in: c, options: nil).count)) }
                }
                albums = got
            }
        }

        private func pick(_ name: String, _ n: Int?, _ on: Bool, _ f: @escaping () -> Void) -> some View {
            Button(action: f) {
                HStack {
                    Text(name)
                    Spacer()
                    if let n { Text(n.formatted()).foregroundStyle(.secondary) }
                    Image(systemName: "checkmark").foregroundStyle(.tint).opacity(on ? 1 : 0)
                }
            }
            .tint(.primary)
            .accessibilityAddTraits(on ? .isSelected : [])
        }
    }
#endif
