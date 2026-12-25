#if os(macOS)
    import NetsplineKit
    import SwiftUI

    /// What was found on all devices, while something is in the field above.
    struct SearchPlace: View {
        @Environment(Model.self) private var model
        @Environment(Desk.self) private var desk
        @Environment(\.go) private var go
        @State private var kind = Kind.all
        @State private var got: SearchResults?
        @State private var chosen: Set<String> = []

        var body: some View {
            List(selection: $chosen) {
                Picker("Kind", selection: $kind) { ForEach(Kind.allCases, id: \.self) { Text($0.word) } }.pickerStyle(.segmented).labelsHidden().fixedSize().listRowSeparator(.hidden).selectionDisabled()
                ForEach(model.others) { d in
                    let mine = got?.results.filter { $0.device == d.id } ?? []
                    if !mine.isEmpty {
                        Section(d.name) {
                            ForEach(mine) { f in
                                EntryRow(device: f.device, entry: f.entry, note: f.entry.path.split(separator: "/").dropLast().joined(separator: " / "))
                                    .tag(f.id)
                                    .draggable(Carried(device: f.device, entry: f.entry))
                            }
                        }
                    }
                }
                let away = model.others.filter { !$0.online || got?.missing.contains($0.id) == true }.map(\.name)
                if got != nil, !away.isEmpty { Text("\(away.formatted(.list(type: .and))) \(away.count == 1 ? "is" : "are") offline and not searched.").font(.callout).foregroundStyle(.secondary).selectionDisabled() }
            }
            .contextMenu(forSelectionType: String.self) { ids in
                let fs = found(ids)
                if fs.count == 1 { EntryMenu(device: fs[0].device, entries: [fs[0].entry], write: false, link: true, reveal: true) }
            } primaryAction: { ids in if let f = found(ids).first { f.entry.dir ? go(.folder(Spot(device: f.device, path: f.entry.path))) : desk.open(model, f.device, f.entry) } }
            .onKeyPress(.space) {
                guard let f = found(chosen).first else { return .ignored }
                desk.look.toggle(model, f.device, [f.entry])
                return .handled
            }
            .onChange(of: chosen) {
                let fs = found(chosen), one = fs.first.map { f in fs.filter { $0.device == f.device } } ?? []
                desk.picked = Picked(device: one.first?.device ?? "", entries: one.map(\.entry))
                desk.look.follow(model, desk.picked.device, desk.picked.entries)
            }
            .overlay { if let got, got.results.isEmpty { ContentUnavailableView.search(text: desk.query).allowsHitTesting(false) } }
            .navigationTitle("Search")
            .task(id: desk.query + kind.rawValue) {
                try? await Task.sleep(for: .milliseconds(250))
                guard !Task.isCancelled else { return }
                let (t, k) = (desk.query, kind.rawValue)
                await model.run { got = try await $0.search(t, kind: k) }
            }
            .beside()
            .onDisappear { desk.picked = Picked() }
        }

        private func found(_ ids: Set<String>) -> [Found] { got?.results.filter { ids.contains($0.id) } ?? [] }
    }
#endif
