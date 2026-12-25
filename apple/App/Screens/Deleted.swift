import NetsplineKit
import SwiftUI

struct DeletedPage: View {
    @Environment(Model.self) private var model
    @State private var got: [String: [Deleted]] = [:]
    @State private var looked = false
    @State private var ending: (device: String, item: Deleted)?

    var body: some View {
        List {
            if !looked { ForEach(0..<5, id: \.self) { _ in Row("document", "A file that was deleted", "From a folder").redacted(reason: .placeholder) } }
            ForEach(model.others) { d in
                if let l = got[d.id], !l.isEmpty {
                    Section(d.name) {
                        ForEach(l) { x in
                            Row(symbol: Entry.guess(x.path, dir: x.dir, at: x.deleted).symbol, color: x.dir ? Color(.folder) : nil, title: x.name, note: "\(Spot(device: "", path: x.path).above.path.replacing("/", with: " / ")), deleted \(x.deleted.plain)") {
                                Button("Put Back") { back(d.id, x) }.buttonStyle(.bordered)
                            }
                            .swipeActions { Button("Delete", systemImage: "trash", role: .destructive) { ending = (d.id, x) } }
                            .contextMenu {
                                Button("Put Back", systemImage: "arrow.uturn.backward") { back(d.id, x) }
                                Button("Delete Now", systemImage: "trash", role: .destructive) { ending = (d.id, x) }
                            }
                        }
                    }
                }
            }
        }
        .overlay { if !model.others.isEmpty, !model.others.contains(where: \.online) { NoDevice() } else if looked, got.values.allSatisfy(\.isEmpty) { ContentUnavailableView("Nothing was deleted", systemImage: "trash") } }
        .navigationTitle("Recently Deleted")
        .refreshable { await read() }
        .task(id: model.reach) { await read() }
        .confirmationDialog("\(ending?.item.name ?? "") can’t be brought back then.", isPresented: Binding { ending != nil } set: { if !$0 { ending = nil } }, titleVisibility: .visible, presenting: ending) { e in
            Button("Delete Now", role: .destructive) {
                Task {
                    await model.run { try await $0.deleteForGood(e.device, e.item.id) }
                    await read()
                }
            }
        }
    }

    private func back(_ d: String, _ x: Deleted) {
        Task {
            if await model.run({ try await $0.restore(d, x.id) }) { got[d]?.removeAll { $0.id == x.id } }
            await read()
        }
    }

    private func read() async {
        for d in model.others where d.online { if let l = try? await model.calls.deleted(d.id) { got[d.id] = l.sorted { $0.deleted > $1.deleted } } }
        looked = true
    }
}
