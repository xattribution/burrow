import NetsplineKit
import SwiftUI

/// Choosing a folder on any device: the ones used last, a search over all of them, one level
/// at a time, and a new folder where one is needed. The same wherever a folder is asked for.
struct Choice {
    var title: String
    var action: String
    /// Stay on this device.
    var only: String?
    var bad: (Spot) -> Bool = { _ in false }
    /// Closes the sheet, if it has one to itself. On a level further down `dismiss` only goes back.
    var cancel: (() -> Void)?
    var done: (Spot) -> Void
}

enum Step: Hashable { case start, level(Spot) }

extension View {
    /// Lets a form lead to choosing a folder and back, without a second sheet over it.
    func choosing(_ c: Choice) -> some View {
        navigationDestination(for: Step.self) { s in
            switch s {
            case .start: ChooseStart(choice: c)
            case .level(let x): ChooseLevel(spot: x, choice: c).toolbar { if let end = c.cancel { ToolbarItem(placement: .cancellationAction) { Button("Cancel", systemImage: "xmark", role: .cancel, action: end) } } }
            }
        }
    }
}

/// A sheet that is only about the folder.
struct ChooseSheet: View {
    let choice: Choice
    var from: Spot?
    @State private var path: [Step] = []
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        NavigationStack(path: $path) {
            Group { if let d = choice.only { ChooseLevel(spot: Spot(device: d, path: ""), choice: mine) } else { ChooseStart(choice: mine) } }
                .toolbar { Closing() }
                .choosing(mine)
        }
        .onAppear {
            guard let from, path.isEmpty else { return }
            var s = Spot(device: from.device, path: "")
            path = (choice.only == nil ? [.level(s)] : []) + from.path.split(separator: "/").map { p in
                s = s.into(String(p))
                return .level(s)
            }
        }
    }

    private var mine: Choice {
        var c = choice
        c.cancel = { dismiss() }
        c.done = { x in
            choice.done(x)
            dismiss()
        }
        return c
    }
}

struct ChooseStart: View {
    let choice: Choice
    @Environment(Model.self) private var model
    @State private var text = ""
    @State private var found: [Found]?

    var body: some View {
        List {
            if text.isEmpty {
                let used = Used.all().filter { model.device($0.device)?.online == true }
                if !used.isEmpty { Section("Used Last") { ForEach(used, id: \.self) { s in NavigationLink(value: Step.level(s)) { FolderLabel(name: s.name, note: model.name(s.device)) } } } }
                Section("Devices") { ForEach(model.others.filter(\.online)) { d in NavigationLink(value: Step.level(Spot(device: d.id, path: ""))) { Row(d.symbol, d.name) } } }
            } else {
                ForEach(found ?? []) { f in
                    NavigationLink(value: Step.level(Spot(device: f.device, path: f.entry.path))) { FolderLabel(name: f.entry.name, note: ([model.name(f.device)] + f.entry.path.split(separator: "/").dropLast().map(String.init)).joined(separator: " / ")) }
                }
            }
        }
        .overlay { if !text.isEmpty, found?.isEmpty == true { ContentUnavailableView.search(text: text) } }
        .searchable(text: $text, prompt: "Folders")
        .task(id: text) {
            guard text.count > 1 else { return found = nil }
            try? await Task.sleep(for: .milliseconds(250))
            guard !Task.isCancelled, let r = try? await model.calls.search(text) else { return }
            found = r.results.filter { $0.entry.dir && $0.entry.name.localizedCaseInsensitiveContains(text) }
        }
        .sheetTitle(choice.title)
    }
}

struct ChooseLevel: View {
    let spot: Spot
    let choice: Choice
    @Environment(Model.self) private var model
    @State private var listing: Listing?
    @State private var why = ""
    @State private var naming = false
    @State private var named = ""

    private var now: Listing? { listing ?? model.seen[spot] ?? (spot.path.isEmpty ? model.tops[spot.device] : nil) }

    var body: some View {
        let dirs = now?.entries.filter(\.dir).sorted { $0.name.localizedStandardCompare($1.name) == .orderedAscending } ?? []
        List(dirs) { e in
            NavigationLink(value: Step.level(Spot(device: spot.device, path: e.path))) { FolderLabel(name: e.name) }
                .listRowSeparator(e.id == dirs.first?.id ? .hidden : .automatic, edges: .top)
        }
        .listStyle(.plain)
        .overlay {
            if !why.isEmpty { ContentUnavailableView("Can’t open this folder", systemImage: "folder.badge.questionmark", description: Text(why)) } else if now != nil, dirs.isEmpty { ContentUnavailableView("No folders in here", systemImage: "folder") }
        }
        .sheetTitle(spot.path.isEmpty ? model.name(spot.device) : spot.name)
        .toolbar {
            ToolbarItem(placement: .confirmationAction) {
                Button(choice.action) {
                    Used.add(spot)
                    choice.done(spot)
                }
                .buttonStyle(.borderedProminent)
                .disabled(spot.path.isEmpty || now?.canWrite == false || choice.bad(spot))
            }
            ToolbarItem(placement: bottom) { Button("New Folder", systemImage: "folder.badge.plus") { (named, naming) = ("", true) }.disabled(spot.path.isEmpty || now?.canWrite == false) }
        }
        .alert("New Folder", isPresented: $naming) {
            TextField("Name", text: $named)
            Button("Cancel", role: .cancel) {}
            Button("Create") {
                let s = spot, n = named.trimmingCharacters(in: .whitespaces)
                Task {
                    do {
                        try await model.calls.makeFolder(s.device, s.into(n).path)
                        await read()
                    } catch { why = error.localizedDescription }
                }
            }
            .disabled(named.trimmingCharacters(in: .whitespaces).isEmpty)
        }
        .task { await read() }
    }

    #if os(iOS)
        private let bottom = ToolbarItemPlacement.bottomBar
    #else
        private let bottom = ToolbarItemPlacement.automatic
    #endif

    private func read() async {
        do {
            let l = try await model.calls.list(spot.device, spot.path)
            (listing, model.seen[spot], why) = (l, l, "")
        } catch is CancellationError {} catch { if now == nil { why = error.localizedDescription } }
    }
}

/// The folder something goes to, as a line of a form that leads to choosing another.
struct FolderField: View {
    let spot: Spot?
    @Environment(Model.self) private var model

    var body: some View {
        NavigationLink(value: spot.map { $0.path.isEmpty ? Step.start : .level($0) } ?? .start) {
            if let spot, !spot.path.isEmpty { FolderLabel(name: spot.name, note: ([model.name(spot.device)] + spot.path.split(separator: "/").dropLast().map(String.init)).joined(separator: " / ")) } else { Row("folder", "Choose a folder") }
        }
    }
}

struct MoveSheet: View {
    let device: String
    let entries: [Entry]
    @Environment(Model.self) private var model

    var body: some View {
        let from = Spot(device: device, path: entries[0].path).above
        ChooseSheet(choice: Choice(title: "Move", action: "Move", only: device, bad: { s in s == from || entries.contains { s.path == $0.path || s.path.hasPrefix($0.path + "/") } }) { to in
            let es = entries, d = device
            model.act { n in for e in es { try await n.move(d, from: e.path, to: to.into(e.name).path) } }
        }, from: from.above)
    }
}

struct CopySheet: View {
    let device: String
    let entries: [Entry]
    @Environment(Model.self) private var model

    var body: some View {
        ChooseSheet(choice: Choice(title: "Copy To", action: "Copy") { to in
            let es = entries, d = device
            Task {
                for e in es { await model.run { try await $0.copy(from: d, e.path, to: to.device, to.into(e.name).path) } }
                await model.refresh()
                model.engine.sending(model)
            }
        })
    }
}

/// Files that came from outside and need a folder.
struct SendSheet: View {
    let files: [URL]
    @Environment(Model.self) private var model

    var body: some View {
        ChooseSheet(choice: Choice(title: files.count == 1 ? files[0].lastPathComponent : count(files.count, "file"), action: "Send") { to in Task { await model.send(files, to: to) } })
    }
}
