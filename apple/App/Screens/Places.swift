import NetsplineKit
import SwiftUI

struct TransfersPlace: View {
    @Environment(Model.self) private var model

    var body: some View {
        NavigationStack {
            List(model.copies) { c in
                VStack(alignment: .leading, spacing: 4) {
                    Text(c.name).lineLimit(1).truncationMode(.middle)
                    if c.running || c.state == .paused { ProgressView(value: Double(min(c.done, c.total)), total: Double(max(c.total, 1))) }
                    Text(line(c)).font(.subheadline).foregroundStyle(c.state == .failed ? AnyShapeStyle(.red) : AnyShapeStyle(.secondary))
                }
                .swipeActions { Button(c.running ? "Stop" : "Remove", role: .destructive) { model.act { try await $0.endCopy(c.id) } } }
                .contextMenu { Button(c.running ? "Stop" : "Remove", systemImage: "xmark", role: .destructive) { model.act { try await $0.endCopy(c.id) } } }
            }
            .overlay { if model.copies.isEmpty { ContentUnavailableView("No transfers", systemImage: "arrow.up.arrow.down") } }
            .navigationTitle("Transfers")
            .task(id: model.sending) {
                while !Task.isCancelled, model.sending {
                    try? await Task.sleep(for: .seconds(1))
                    await model.refresh()
                }
            }
        }
    }

    private func line(_ c: Copy) -> String {
        let to = model.device(c.toDevice)?.name ?? "this device"
        switch c.state {
        case .done: return "\(c.total.bytes) to \(to)"
        case .failed: return c.error
        case .canceled: return "Stopped"
        case .paused: return "Paused, \(c.done.bytes) of \(c.total.bytes)"
        case .waiting: return "Waiting for \(model.device(c.away)?.name ?? to)"
        default: return "\(c.done.bytes) of \(c.total.bytes) to \(to)" + (c.speed > 0 ? ", \(c.speed.bytes)/s" : "")
        }
    }
}

struct DevicesPlace: View {
    @Environment(Model.self) private var model
    @State private var join: AppState.Join?

    var body: some View {
        NavigationStack {
            List {
                if let js = model.state?.joins, !js.isEmpty {
                    Section("Wants to join") {
                        ForEach(js) { j in
                            Button { join = j } label: { LabeledContent(word(j.kind), value: j.created.formatted(date: .omitted, time: .shortened)) }
                        }
                    }
                }
                Section {
                    ForEach(model.devices) { d in
                        HStack(spacing: 12) {
                            Image(systemName: d.symbol).font(.title3).foregroundStyle(.secondary).frame(width: 32).accessibilityHidden(true)
                            VStack(alignment: .leading, spacing: 2) {
                                Text(d.name)
                                Text(d.standing).font(.subheadline).foregroundStyle(.secondary)
                            }
                        }
                        .accessibilityElement(children: .combine)
                    }
                }
            }
            .refreshable { await model.refresh() }
            .navigationTitle("Devices")
            .sheet(item: $join) { ApproveSheet(join: $0, word: word($0.kind)) }
        }
    }

    private func word(_ kind: String) -> String {
        switch kind {
        case "windows": "Windows PC"
        case "mac": "Mac"
        case "ios": "iPhone"
        case "android": "Android phone"
        case "nas": "NAS"
        case "linux": "Linux computer"
        default: "Device"
        }
    }
}

/// Letting another device in: it shows six digits, they are typed here.
struct ApproveSheet: View {
    let join: AppState.Join
    let word: String
    @Environment(Model.self) private var model
    @Environment(\.dismiss) private var dismiss
    @State private var digits = ""
    @State private var why = ""
    @State private var busy = false

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    TextField("000000", text: $digits).font(.title2.monospacedDigit())
                    #if os(iOS)
                        .keyboardType(.numberPad)
                    #endif
                } header: { Text("Digits on the \(word)") } footer: { Text(why).foregroundStyle(.red) }
                Button("Don’t let it in", role: .destructive) { answer { try await $0.deny(join.id) } }
            }
            .formStyle(.grouped)
            .navigationTitle("Approve \(word)")
            #if os(iOS)
                .navigationBarTitleDisplayMode(.inline)
            #endif
                .toolbar {
                    ToolbarItem(placement: .cancellationAction) { Button("Cancel", role: .cancel) { dismiss() } }
                    ToolbarItem(placement: .confirmationAction) { Button("Approve") { answer { try await $0.approve(join.id, digits: digits) } }.disabled(digits.filter(\.isNumber).count != 6 || busy) }
                }
        }
        .frame(minWidth: 320, minHeight: 260)
        .task { do { try await model.calls.openJoin(join.id) } catch { why = error.localizedDescription } }
    }

    private func answer(_ f: @escaping (Netspline) async throws -> Void) {
        busy = true
        Task {
            do {
                try await f(model.calls)
                await model.refresh()
                dismiss()
            } catch { why = error.localizedDescription }
            busy = false
        }
    }
}

struct SearchPlace: View {
    @Environment(Model.self) private var model
    @State private var text = ""
    @State private var results: SearchResults?
    @State private var path: [Spot] = []

    var body: some View {
        NavigationStack(path: $path) {
            List(results?.results ?? []) { f in
                NavigationLink(value: Spot(device: f.device, path: f.entry.dir ? f.entry.path : f.entry.path.split(separator: "/").dropLast().joined(separator: "/"))) {
                    HStack(spacing: 12) {
                        Picture(device: f.device, entry: f.entry)
                        VStack(alignment: .leading, spacing: 2) {
                            Text(f.entry.name).lineLimit(1).truncationMode(.middle)
                            Text(((model.device(f.device).map { [$0.name] } ?? []) + f.entry.path.split(separator: "/").dropLast().map(String.init)).joined(separator: ", ")).font(.subheadline).foregroundStyle(.secondary).lineLimit(1)
                        }
                    }
                }
            }
            .overlay { if let results, results.results.isEmpty, !text.isEmpty { ContentUnavailableView.search(text: text) } }
            .navigationTitle("Search")
            .navigationDestination(for: Spot.self) { FolderView(spot: $0, path: $path) }
        }
        .searchable(text: $text, prompt: "All devices")
        .task(id: text) {
            guard text.count > 1 else { return results = nil }
            try? await Task.sleep(for: .milliseconds(250))
            guard !Task.isCancelled else { return }
            let t = text
            await model.run { results = try await $0.search(t) }
        }
    }
}
