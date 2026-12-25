import NetsplineKit
import SwiftUI

/// One shape for a copy between devices and for files someone sends to a link.
struct Moving: Identifiable {
    enum State { case going, waiting, paused, done, stopped, failed }
    var id: String
    var state: State
    var dir: Bool
    var name: String
    var line: String
    var note = ""
    var done: Int64
    var total: Int64
    var relay: Bool
    var ended: Date?
    var to: Spot?
    /// pause, resume, stop or forget, as far as each is possible
    var act: (String) -> Void
    var fixed = false
    var again: (() -> Void)?

    @MainActor init(_ c: Copy, _ model: Model) {
        let target = Spot(device: c.toDevice.isEmpty ? model.state?.device.id ?? "" : c.toDevice, path: c.to)
        (id, dir, name) = ("copy " + c.id, c.files > 1 || (c.to as NSString).pathExtension.isEmpty, c.name)
        let from = c.fromDevice == "file" || c.fromDevice.isEmpty ? "this device" : model.name(c.fromDevice)
        line = "From \(from) to \(target.above.name) on \(model.name(target.device))"
        (done, total, relay, ended, to) = (c.done, c.total, c.link == "relay", c.ended, target.above)
        switch c.state {
        case .done: state = c.problems.isEmpty ? .done : .failed
        case .failed: state = .failed
        case .canceled: state = .stopped
        case .paused: state = .paused
        case .waiting: state = .waiting
        default: state = .going
        }
        switch state {
        case .failed: note = c.error.isEmpty ? "\(count(c.problems.count, "file")) couldn’t be copied. \(c.problems.first?.error ?? "")" : c.error
        case .waiting: note = "Waiting for \(model.name(c.away.isEmpty ? c.toDevice : c.away))"
        default: note = Self.pace(state, c.done, c.total, c.speed, 0)
        }
        act = { a in
            model.act { n in
                switch a {
                case "pause": try await n.pauseCopy(c.id)
                case "resume": try await n.resumeCopy(c.id)
                default: try await n.endCopy(c.id)
                }
            }
        }
        if state == .failed, c.fromDevice != "file" { // what was here only to be sent is still in the outbox, but not under its own name
            again = { model.act { n in
                try await n.copy(from: c.fromDevice, c.from, to: c.toDevice, c.to, more: true)
                try await n.endCopy(c.id)
            } }
        }
    }

    @MainActor init(_ t: Arrival, _ s: Share, _ device: String, _ model: Model) {
        (id, dir) = ("got \(s.id) \(t.id)", t.files != 1)
        name = t.running || t.saved.isEmpty ? s.name : t.saved.count > 1 ? "\(t.saved[0]) and \(max(t.files, t.saved.count) - 1) more" : t.saved[0]
        line = "From \(t.who.isEmpty ? "someone" : t.who) to \(Spot(device: "", path: s.path).name) on \(model.name(device))"
        (done, total, relay, ended, to) = (t.bytesDone, t.bytes, t.link == "relay", t.running ? nil : t.updated, s.outside ? nil : Spot(device: device, path: s.path))
        state = switch t.state { case "done": .done; case "paused": .paused; case "waiting": .waiting; case "stopped", "left": .stopped; default: .going }
        note = switch t.state {
        case "stopped": "Stopped by you"
        case "left": "Stopped by the sender"
        case "waiting": "Waiting for the sender"
        case "done": t.failed > 0 ? "Done, except \(count(t.failed, "file"))" : t.bytes.bytes
        default: Self.pace(state, t.bytesDone, t.bytes, t.speed, t.left)
        }
        fixed = s.mode == "drop"
        act = { a in
            Task {
                await model.run { try await $0.setArrival(device, s.id, t.id, a) }
                await model.readReceives()
            }
        }
    }

    private static func pace(_ s: State, _ done: Int64, _ total: Int64, _ speed: Int64, _ left: Int64) -> String {
        if s == .done { return total.bytes }
        if s == .stopped { return "Stopped" }
        if s == .paused { return done > 0 ? "Paused at \(done.bytes) of \(total.bytes)" : "Paused" }
        guard total > 0 else { return "Looking at the files" }
        let sec = left > 0 ? left : speed > 0 ? (total - done) / speed : 0
        return ["\(done.bytes) of \(total.bytes)", speed > 0 ? "\(speed.bytes)/s" : "", sec > 0 ? "\(Duration.seconds(sec).formatted(.units(allowed: [.hours, .minutes, .seconds], width: .wide, maximumUnitCount: 1))) left" : ""].filter { !$0.isEmpty }.joined(separator: ", ")
    }

    var live: Bool { [.going, .waiting, .paused].contains(state) }
}

struct MovingRow: View {
    let x: Moving

    var body: some View {
        HStack(spacing: 12) {
            Image(systemName: x.dir ? "folder.fill" : "document").font(.title2).foregroundStyle(x.dir ? AnyShapeStyle(Color(.folder)) : AnyShapeStyle(.secondary)).frame(width: 36).accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 3) {
                Text(x.name).lineLimit(1).truncationMode(.middle)
                Text(x.line).font(.subheadline).foregroundStyle(.secondary).lineLimit(2)
                if x.live { ProgressView(value: Double(min(x.done, x.total)), total: Double(max(x.total, 1))).accessibilityLabel(x.name) }
                Text(x.note).font(.subheadline.monospacedDigit()).foregroundStyle(x.state == .failed ? AnyShapeStyle(.red) : AnyShapeStyle(.secondary))
                if x.live, x.relay { Text("Through Netspline Connect, no direct way was found").font(.footnote).foregroundStyle(.secondary) }
                if let again = x.again { Button("Try Again", action: again).buttonStyle(.bordered).padding(.top, 4) }
            }
            if x.live, !x.fixed {
                Button(x.state == .paused ? "Resume" : "Pause", systemImage: x.state == .paused ? "play.circle" : "pause.circle") { x.act(x.state == .paused ? "resume" : "pause") }
                    .labelStyle(.iconOnly).font(.title2).buttonStyle(.borderless)
            }
        }
        .swipeActions { if !x.fixed { Button(x.live ? "Stop" : "Remove", systemImage: "xmark", role: .destructive) { x.act(x.live ? "stop" : "forget") } } }
        .contextMenu {
            if !x.fixed {
                if x.live { Button(x.state == .paused ? "Resume" : "Pause", systemImage: x.state == .paused ? "play" : "pause") { x.act(x.state == .paused ? "resume" : "pause") } }
                Button(x.live ? "Stop" : "Remove from List", systemImage: "xmark", role: .destructive) { x.act(x.live ? "stop" : "forget") }
            }
        }
    }
}

/// What is on its way, what waits for files to arrive, and what is done.
struct TransfersPlace: View {
    @Environment(Model.self) private var model
    @Environment(Desk.self) private var desk
    @Environment(\.go) private var go

    var body: some View {
        let all = model.copies.map { Moving($0, model) } + model.receives.flatMap { r in (r.transfers ?? []).map { Moving($0, r, r.device ?? "", model) } }
        let now = all.filter(\.live), over = all.filter { !$0.live }.sorted { ($0.ended ?? .distantPast) > ($1.ended ?? .distantPast) }
        let open = model.receives.filter(\.on)
        List {
            if !now.isEmpty { Section("On the Way") { ForEach(now) { MovingRow(x: $0) } } }
            if !open.isEmpty {
                Section("Waiting for Files") {
                    ForEach(open) { r in NavigationLink(value: Stop.link(r.device ?? "", r.id)) { Row("tray.and.arrow.down", r.name, "\(r.from(model.name(r.device ?? ""))), \(r.ends.map { "until \($0.day)" } ?? "no end")") } }
                }
            }
            if !over.isEmpty {
                Section("Done") {
                    ForEach(over) { x in
                        Button { if let to = x.to { go(.folder(to)) } } label: { MovingRow(x: x) }.tint(.primary)
                    }
                }
            }
            if !model.missing.isEmpty { Section { Text("\(model.missing.map(model.name).formatted(.list(type: .and))) didn’t answer, so what comes in there isn’t listed.").font(.footnote).foregroundStyle(.secondary).listRowBackground(Color.clear) } }
        }
        .overlay { if all.isEmpty, open.isEmpty { ContentUnavailableView("Nothing is on its way", systemImage: "arrow.up.arrow.down") } }
        .navigationTitle("Transfers")
        .toolbar { ToolbarItem { Button("Receive Files", systemImage: "tray.and.arrow.down") { desk.sheet = .receive(nil) } } }
        .refreshable {
            await model.refresh()
            await model.readReceives()
        }
        .task(id: desk.tab == .transfers) {
            guard desk.tab == .transfers else { return }
            while !Task.isCancelled {
                await model.readReceives()
                for _ in 0..<(model.moving > 0 ? 3 : 10) {
                    if model.sending { await model.refresh() }
                    try? await Task.sleep(for: .seconds(1))
                    if Task.isCancelled { return }
                }
            }
        }
    }
}
