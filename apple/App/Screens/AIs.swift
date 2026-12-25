import NetsplineKit
import SwiftUI

/// The AIs of this person on each server: what they ask for, which there are, and what they
/// hand to each other. New ones are let in on the server's own page.
struct AIsPage: View {
    @Environment(Model.self) private var model
    @State private var got: [(server: Device, ais: AIs, shares: [AIShare])]?

    var body: some View {
        List {
            WaitingSection(joins: false)
            if got == nil { ForEach(0..<3, id: \.self) { _ in Row("sparkles", "The name of an AI", "Last used today").redacted(reason: .placeholder) } }
            ForEach(got ?? [], id: \.server.id) { s in
                let suffix = (got?.count ?? 0) > 1 ? " on \(s.server.name)" : ""
                let files = s.ais.connections.filter { $0.server == "files" }
                if !files.isEmpty { Section("Reads Files\(suffix)") { ForEach(files) { c in Row("sparkles", c.name, [folders(c.scope), used(c.lastUsed)].filter { !$0.isEmpty }.joined(separator: "\n")) } } }
                if !s.ais.agents.isEmpty {
                    Section("Hands Files to Other AIs\(suffix)") {
                        ForEach(s.ais.agents) { a in Row("sparkles", a.name, a.state == "waiting" ? "Waits for an admin" : a.state == "off" ? "Off" : used(a.lastUsed), gray: a.state != "on") }
                    }
                }
                let live = s.shares.filter(\.live)
                if !live.isEmpty {
                    Section("On Its Way Between AIs\(suffix)") {
                        ForEach(live) { h in NavigationLink(value: Stop.handed(s.server.id, h)) { Row("shippingbox", h.title, "From \(h.from.name), \(h.bytes.bytes)\nEnds \(h.ends.plain)") } }
                    }
                }
            }
        }
        .overlay {
            if let got, model.asks.isEmpty, got.allSatisfy({ $0.ais.agents.isEmpty && $0.ais.connections.isEmpty && $0.shares.filter(\.live).isEmpty }) { ContentUnavailableView("No AI can open your files", systemImage: "sparkles") }
        }
        .navigationTitle("AIs")
        .refreshable { await read() }
        .task(id: model.reach) { await read() }
    }

    private func used(_ d: Date?) -> String { d.map { $0.timeIntervalSince1970 > 0 ? "Last used \($0.plain)" : "Not used yet" } ?? "Not used yet" }

    private func folders(_ s: AIs.Connection.Scope?) -> String {
        guard let s else { return "" }
        let here = s.noneHere ? [] : s.folders.isEmpty ? ["Every folder"] : s.folders
        return (here + (s.devices ?? [:]).flatMap { d, l in l.map { "\($0) on \(model.name(d))" } }).joined(separator: ", ")
    }

    private func read() async {
        await model.readAsks(now: true)
        var all: [(Device, AIs, [AIShare])] = []
        for d in model.servers {
            do {
                let a = try await model.calls.ais(d.id)
                all.append((d, a, (try? await model.calls.aiShares(d.id)) ?? []))
            } catch { if Task.isCancelled { return } } // most devices have no place for AIs
        }
        got = all
    }
}

struct HandedPage: View {
    let server: String
    let share: AIShare
    @Environment(Model.self) private var model

    var body: some View {
        List {
            ForEach(model.asks.filter { $0.server == server && $0.request.share == share.id }) { AskRow(ask: $0) }
            Section {
                LabeledContent("From", value: share.from.name)
                LabeledContent("To", value: share.to.map { $0.name + ($0.got ? "" : ", hasn’t got it yet") }.formatted(.list(type: .and)))
                LabeledContent("Ends", value: share.ends.plain.capped + (share.endWhenReceived ? ", or when everyone has it" : ""))
            }
            if !share.note.isEmpty { Section("Message from \(share.from.name)") { Text(share.note) } }
            Section("Files") { ForEach(share.files, id: \.self) { f in LabeledContent(f.name, value: f.bytes.bytes) } }
        }
        .navigationTitle(share.title)
        #if os(iOS)
            .navigationBarTitleDisplayMode(.inline)
        #endif
    }
}
