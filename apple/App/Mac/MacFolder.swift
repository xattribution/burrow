#if os(macOS)
    import NetsplineKit
    import SwiftUI
    import UniformTypeIdentifiers

    /// A folder, as Finder shows one: a table or icons, chosen with a click, opened with two,
    /// renamed in place.
    struct FolderView: View {
        let spot: Spot
        @Environment(\.model) private var model
        @Environment(\.desk) private var desk
        @Environment(\.go) private var go
        @Environment(\.undoManager) private var undo
        @State private var listing: Listing?
        @State private var sorted = Sorted()
        /// What was typed to jump to a name, and when.
        @State private var typed = (text: "", at: Date.distantPast)
        @State private var why = ""
        @State private var chosen: Set<String> = []
        @State private var order = [KeyPathComparator(\Entry.name, comparator: .localizedStandard)]
        @State private var renaming: String?
        @State private var picking = false
        @State private var over = false
        @State private var ending: [Entry]?
        @FocusState private var focus: Bool
        @AppStorage("grid") private var grid = false

        private var now: Listing? { listing ?? model.seen[spot] }
        private var entries: [Entry] { sorted.all }
        private var picked: [Entry] { entries.filter { chosen.contains($0.id) } }
        private var writable: Bool { now?.canWrite ?? false }
        private var links: Bool { now?.canShare ?? false }

        // In three parts: the compiler gives up on one as long as this.
        var body: some View {
            keyed
                .onCopyCommand { picked.map(provider) }
                .onPasteCommand(of: [.fileURL]) { paste($0) }
                .fileImporter(isPresented: $picking, allowedContentTypes: [.item, .folder], allowsMultipleSelection: true) { if case .success(let u) = $0 { Task { await model.send(u, to: spot) } } }
                .confirmationDialog(question, isPresented: Binding { ending != nil } set: { if !$0 { ending = nil } }, presenting: ending) { es in
                    Button("Delete", role: .destructive) { delete(es) }
                }
                .beside()
                .focusedSceneValue(\.folder, actions)
                .environment(\.changing, Changing(rename: { renaming = $0.id }, delete: delete))
        }

        private var question: String {
            guard let es = ending else { return "" }
            return "Delete \(es.count == 1 ? es[0].name : count(es.count, "item"))?"
        }

        private var above: String {
            let folders = spot.path.split(separator: "/").dropLast().map(String.init)
            return ([model.name(spot.device)] + folders).joined(separator: " / ")
        }

        private func paste(_ ps: [NSItemProvider]) {
            guard writable else { return }
            Task {
                var us: [URL] = []
                for p in ps { if let u = await p.url() { us.append(u) } }
                await model.send(us, to: spot)
            }
        }

        private var keyed: some View {
            shown
                .onKeyPress(.space) {
                    guard renaming == nil, !chosen.isEmpty else { return .ignored }
                    desk.look.toggle(model, spot.device, picked)
                    return .handled
                }
                .onKeyPress(characters: .alphanumerics.union(.punctuationCharacters)) { jump($0) }
                .onKeyPress(.return) {
                    guard renaming == nil, writable, chosen.count == 1 else { return .ignored }
                    renaming = chosen.first
                    return .handled
                }
                .onKeyPress(keys: [.downArrow]) { k in
                    guard k.modifiers.contains(.command), let e = picked.first else { return .ignored }
                    open(e)
                    return .handled
                }
        }

        private var shown: some View {
            Group { if grid { icons } else { table } }
                .focused($focus)
                .overlay {
                    if !why.isEmpty {
                        ContentUnavailableView { Label("Can’t open this folder", systemImage: "folder.badge.questionmark") } description: { Text(why) } actions: { Button("Try Again") { Task { await read() } } }
                    } else if sorted.known, entries.isEmpty { ContentUnavailableView("Empty", systemImage: "folder").allowsHitTesting(false) }
                }
                .overlay { if over { RoundedRectangle(cornerRadius: 10).strokeBorder(.tint, lineWidth: 3).padding(4).allowsHitTesting(false) } }
                .dropDestination(for: Brought.self) { all, _ in
                    guard writable else { return false }
                    model.put(all, into: spot, undo: undo)
                    return true
                } isTargeted: { over = $0 && writable }
                .navigationTitle(spot.name)
                .navigationSubtitle(above)
                .toolbar { tools }
                .onAppear { if listing == nil, let l = model.seen[spot] { arrange(l) } }
                .task(id: model.news) { await read() }
                .task { await patience() }
                .onChange(of: order) { arrange() }
                .task(id: grid) { // the view that takes the keys is another one then
                    try? await Task.sleep(for: .milliseconds(50))
                    focus = true
                }
                .onChange(of: chosen, initial: true) { tell() }
                .onChange(of: entries) { tell() }
        }

        private var actions: FolderActions {
            let es = picked, one = es.count == 1 ? es[0] : nil
            var a = FolderActions()
            if writable { (a.newFolder, a.upload) = ({ newFolder() }, { picking = true }) }
            if writable, !es.isEmpty, renaming == nil { a.delete = { delete(es) } }
            if let one {
                a.open = { open(one) }
                a.info = { desk.sheet = .info(spot.device, one) }
                if links { a.link = { desk.sheet = .share(spot.device, one) } }
                if writable { a.rename = { renaming = one.id } }
            }
            if !es.isEmpty { a.look = { desk.look.toggle(model, spot.device, es) } }
            if model.device(spot.device)?.this == true || model.state?.drive?.on == true { a.finder = { model.reveal(spot.device, es.isEmpty ? [Entry(path: spot.path, dir: true, mtime: .now)] : es) } }
            a.above = { spot.path.contains("/") ? go(.folder(spot.above)) : desk.trail.visit(.device(spot.device)) }
            return a
        }

        // MARK: the table

        private var table: some View {
            Table(of: Entry.self, selection: $chosen, sortOrder: $order) {
                TableColumn("Name", value: \.name, comparator: .localizedStandard) { e in
                    NameCell(device: spot.device, entry: e, renaming: $renaming) { rename(e, $0) }
                }
                .width(min: 180, ideal: 380)
                TableColumn("Date Modified", value: \.mtime) { Text($0.mtime.plain.capped).foregroundStyle(.secondary) }.width(min: 90, ideal: 170)
                TableColumn("Size", value: \.size) { Text($0.dir ? "--" : $0.size.bytes).foregroundStyle(.secondary).monospacedDigit() }.width(min: 60, ideal: 80).alignment(.numeric)
                TableColumn("Kind", value: \.ext) { Text($0.word).foregroundStyle(.secondary) }.width(min: 70, ideal: 120)
            } rows: {
                ForEach(entries) { e in
                    if e.dir, writable {
                        TableRow(e).draggable(Carried(device: spot.device, entry: e)).dropDestination(for: Brought.self) { model.put($0, into: Spot(device: spot.device, path: e.path), undo: undo) }
                    } else { TableRow(e).draggable(Carried(device: spot.device, entry: e)) }
                }
            }
            .contextMenu(forSelectionType: String.self) { menu($0) } primaryAction: { ids in if let e = entries.first(where: { ids.contains($0.id) }), ids.count == 1 { open(e) } }
        }

        @ViewBuilder private func menu(_ ids: Set<String>) -> some View {
            let es = entries.filter { ids.contains($0.id) }
            if es.isEmpty {
                Button("New Folder", systemImage: "folder.badge.plus") { newFolder() }.disabled(!writable)
                Button("Upload Files…", systemImage: "document.badge.arrow.up") { picking = true }.disabled(!writable)
            } else { EntryMenu(device: spot.device, entries: es, write: writable, link: links) }
        }

        // MARK: icons

        @State private var width = 0.0
        @State private var last: String?
        private let cell = 128.0
        private var columns: Int { max(1, Int((width - 40 + 14) / (cell + 14))) }

        private var icons: some View {
            ScrollViewReader { scroll in
                ScrollView {
                    LazyVGrid(columns: Array(repeating: GridItem(.flexible(minimum: 60), spacing: 14, alignment: .top), count: columns), spacing: 18) {
                        ForEach(entries) { e in
                            IconCell(device: spot.device, entry: e, chosen: chosen.contains(e.id), renaming: $renaming) { rename(e, $0) }
                                .draggable(containerItemID: e.id)
                                .modifier(Into(on: e.dir && writable) { model.put($0, into: Spot(device: spot.device, path: e.path), undo: undo) })
                                .onTapGesture(count: 2) { open(e) }
                                .simultaneousGesture(TapGesture().onEnded { click(e) })
                                .contextMenu { menu(chosen.contains(e.id) ? chosen : [e.id]) }
                                .id(e.id)
                        }
                    }
                    .frame(maxWidth: .infinity, alignment: .top)
                    .background { Color.clear.contentShape(.rect).onTapGesture { (chosen, renaming, focus) = ([], nil, true) }.contextMenu { menu([]) } }
                }
                .contentMargins(20, for: .scrollContent)
                .dragContainer(for: Carried.self) { ids in entries.filter { ids.contains($0.id) }.map { Carried(device: spot.device, entry: $0) } }
                .dragContainerSelection(Array(chosen))
                .onGeometryChange(for: Double.self) { $0.size.width } action: { width = $0 }
                .onChange(of: typed.text) { if let last, !typed.text.isEmpty { scroll.scrollTo(last) } }
                .focusable()
                .focusEffectDisabled()
                .onMoveCommand { d in
                    move(d)
                    if let last { scroll.scrollTo(last) }
                }
                .onKeyPress(characters: ["a"]) { k in
                    guard k.modifiers == .command else { return .ignored }
                    chosen = Set(entries.map(\.id))
                    return .handled
                }
            }
        }

        private func click(_ e: Entry) {
            focus = true
            if renaming != e.id { renaming = nil }
            let m = NSEvent.modifierFlags
            if m.contains(.command) { if chosen.remove(e.id) == nil { chosen.insert(e.id) } } else if m.contains(.shift), let l = last, let a = entries.firstIndex(where: { $0.id == l }), let b = entries.firstIndex(of: e) {
                return chosen.formUnion(entries[min(a, b)...max(a, b)].map(\.id))
            } else { chosen = [e.id] }
            last = e.id
        }

        private func move(_ d: MoveCommandDirection) {
            let es = entries
            guard !es.isEmpty, renaming == nil else { return }
            let step = switch d { case .left: -1; case .right: 1; case .up: -columns; default: columns }
            guard let l = last, chosen.contains(l), let i = es.firstIndex(where: { $0.id == l }) else { return choose(es[0]) }
            if es.indices.contains(i + step) { choose(es[i + step]) } else if d == .down, i / columns < (es.count - 1) / columns { choose(es[es.count - 1]) }
        }
        private func choose(_ e: Entry) { (chosen, last) = ([e.id], e.id) }

        /// Typing a name goes to it, as in Finder.
        private func jump(_ k: KeyPress) -> KeyPress.Result {
            guard renaming == nil, k.modifiers.isDisjoint(with: [.command, .control, .option]) else { return .ignored }
            let t = (Date.now.timeIntervalSince(typed.at) < 1 ? typed.text : "") + k.characters
            if let i = entries.firstIndex(where: { $0.name.range(of: t, options: [.anchored, .caseInsensitive, .diacriticInsensitive]) != nil }) {
                choose(entries[i])
                (NSApp.windows.first(where: \.isKeyWindow)?.firstResponder as? NSTableView)?.scrollRowToVisible(i)
            }
            typed = (t, .now)
            return .handled
        }

        // MARK: the toolbar

        @ToolbarContentBuilder private var tools: some ToolbarContent {
            ToolbarItem {
                Picker("View", selection: $grid) {
                    Label("Icons", systemImage: "square.grid.2x2").tag(true)
                    Label("List", systemImage: "list.bullet").tag(false)
                }
                .pickerStyle(.segmented)
            }
            ToolbarSpacer(.fixed)
            ToolbarItemGroup {
                Menu("New", systemImage: "plus") {
                    Button("New Folder", systemImage: "folder.badge.plus") { newFolder() }.disabled(!writable)
                    Button("Upload Files…", systemImage: "document.badge.arrow.up") { picking = true }.disabled(!writable)
                    Divider()
                    Button("Receive Files Here…", systemImage: "tray.and.arrow.down") { desk.sheet = .receive(spot) }.disabled(!writable)
                }
                .menuIndicator(.hidden)
                Button("Share Link", systemImage: "link") { desk.sheet = .share(spot.device, picked.first ?? Entry(path: spot.path, dir: true, mtime: .now)) }.disabled(!links || chosen.count > 1)
                Button("Delete", systemImage: "trash") { delete(picked) }.disabled(!writable || chosen.isEmpty)
            }
        }

        // MARK: what is done

        private func tell() {
            chosen.formIntersection(entries.map(\.id))
            desk.picked = Picked(device: spot.device, entries: picked, folder: spot)
            desk.look.follow(model, spot.device, picked)
        }

        private func read() async {
            do {
                let l = try await model.calls.list(spot.device, spot.path)
                if !why.isEmpty { why = "" }
                if l == listing, sorted.known { return }
                listing = l
                model.saw(spot, l)
                arrange(l)
            } catch is CancellationError {} catch { if now == nil { why = error.localizedDescription } }
        }

        /// Says so when a device takes long, and goes on waiting for it.
        private func patience() async {
            try? await Task.sleep(for: .seconds(8))
            if !Task.isCancelled, !sorted.known { why = "\(model.name(spot.device)) isn’t answering." }
        }

        private func arrange(_ l: Listing? = nil) {
            guard let l = l ?? now else { return }
            let by = order
            sorted.take(l.entries) { a, b in
                for c in by { switch c.compare(a, b) { case .orderedAscending: return true; case .orderedDescending: return false; default: continue } }
                return a.name.localizedStandardCompare(b.name) == .orderedAscending
            }
        }

        private func open(_ e: Entry) { e.dir ? go(.folder(Spot(device: spot.device, path: e.path))) : desk.open(model, spot.device, e) }

        private func newFolder() {
            let names = Set(entries.map { $0.name.lowercased() })
            var n = "untitled folder", i = 2
            while names.contains(n) { (n, i) = ("untitled folder \(i)", i + 1) }
            let p = spot.into(n).path
            Task {
                guard await model.run({ try await $0.makeFolder(spot.device, p) }) else { return }
                await read()
                (chosen, last, renaming) = ([p], p, p)
            }
        }

        private func rename(_ e: Entry, _ name: String) {
            renaming = nil
            focus = true
            let n = name.trimmingCharacters(in: .whitespaces), to = spot.into(n).path
            guard !n.isEmpty, n != e.name else { return }
            Task {
                if await model.run({ try await $0.move(spot.device, from: e.path, to: to) }) {
                    let d = spot.device
                    undo?.registerUndo(withTarget: model) { m in m.act { try await $0.move(d, from: to, to: e.path) } }
                    undo?.setActionName("Rename")
                }
                await read()
                chosen = [to]
            }
        }

        private func delete(_ es: [Entry]) {
            let d = spot.device, ids = Set(es.map(\.id))
            listing?.entries.removeAll { ids.contains($0.id) }
            sorted.drop(ids)
            Task {
                await model.run { n in
                    let r = try await n.delete(d, es.map(\.path)), gone = r.filter(\.ok).map(\.trashId).filter { !$0.isEmpty }
                    if !gone.isEmpty {
                        undo?.registerUndo(withTarget: model) { m in m.act { n in for g in gone { try await n.restore(d, g) } } }
                        undo?.setActionName("Delete")
                    }
                    if let bad = r.first(where: { !$0.ok }) { throw NetsplineError(bad.error) }
                }
                await read()
            }
        }

        private func provider(_ e: Entry) -> NSItemProvider {
            let p = NSItemProvider()
            p.register(Carried(device: spot.device, entry: e))
            return p
        }
    }

    /// Takes what is let go over it, if it can.
    private struct Into: ViewModifier {
        let on: Bool
        let put: ([Brought]) -> Void
        @State private var over = false
        func body(content: Content) -> some View {
            if on {
                content.background { if over { RoundedRectangle(cornerRadius: 12).fill(.tint.opacity(0.25)).padding(-6) } }
                    .dropDestination(for: Brought.self) { all, _ in (put(all), true).1 } isTargeted: { over = $0 }
            } else { content }
        }
    }

    private struct NameCell: View {
        let device: String
        let entry: Entry
        @Binding var renaming: String?
        let done: (String) -> Void

        var body: some View {
            HStack(spacing: 6) {
                Picture(device: device, entry: entry, small: true)
                if renaming == entry.id { NameField(name: entry.name, dir: entry.dir, done: done) { renaming = nil } } else {
                    Text(entry.name).lineLimit(1).truncationMode(.middle)
                    if entry.shared > 0 { Image(systemName: "link").font(.footnote).foregroundStyle(.secondary).accessibilityLabel("Has a link") }
                    Spacer(minLength: 0)
                    Coming(device: device, entry: entry).controlSize(.small)
                }
            }
        }
    }

    private struct NameField: View {
        let name: String
        let dir: Bool
        let done: (String) -> Void
        let cancel: () -> Void
        @State private var text = ""
        @State private var part: TextSelection?
        @State private var over = false
        @FocusState private var on: Bool

        var body: some View {
            TextField("Name", text: $text, selection: $part)
                .labelsHidden()
                .textFieldStyle(.roundedBorder)
                .focused($on)
                .onSubmit { end { done(text) } }
                .onExitCommand { end(cancel) }
                .onChange(of: on) { if !on { end { done(text) } } }
                .task {
                    text = name
                    on = true
                    try? await Task.sleep(for: .milliseconds(50))
                    let stem = dir ? name : (name as NSString).deletingPathExtension
                    part = TextSelection(range: text.startIndex..<(text.index(text.startIndex, offsetBy: stem.count, limitedBy: text.endIndex) ?? text.endIndex))
                }
        }

        private func end(_ f: () -> Void) {
            guard !over else { return }
            over = true
            f()
        }
    }

    private struct IconCell: View {
        let device: String
        let entry: Entry
        let chosen: Bool
        @Binding var renaming: String?
        let done: (String) -> Void

        var body: some View {
            VStack(spacing: 6) {
                Picture(device: device, entry: entry, large: true)
                    .aspectRatio(4 / 3, contentMode: .fit)
                    .padding(4)
                    .background { if chosen { RoundedRectangle(cornerRadius: 14).fill(.fill.secondary) } }
                    .overlay(alignment: .bottomTrailing) { Coming(device: device, entry: entry).padding(8) }
                if renaming == entry.id { NameField(name: entry.name, dir: entry.dir, done: done) { renaming = nil } } else {
                    HStack(spacing: 4) {
                        Text(entry.name).lineLimit(2).truncationMode(.middle).multilineTextAlignment(.center)
                        if entry.shared > 0 { Image(systemName: "link").font(.footnote).accessibilityLabel("Has a link") }
                    }
                    .font(.callout)
                    .padding(.horizontal, 6).padding(.vertical, 2)
                    .foregroundStyle(chosen ? AnyShapeStyle(.white) : AnyShapeStyle(.primary))
                    .background { if chosen { RoundedRectangle(cornerRadius: 6).fill(Color(.main)) } }
                }
            }
            .contentShape(.rect)
            .accessibilityElement(children: .combine)
            .accessibilityAddTraits(chosen ? [.isButton, .isSelected] : .isButton)
        }
    }

    extension Entry {
        /// JPEG image, Folder, and so on, in the system's words.
        var word: String { dir ? "Folder" : (UTType(filenameExtension: ext)?.localizedDescription ?? (ext.isEmpty ? "Document" : ext.uppercased() + " file")).capped }
    }

    extension NSItemProvider {
        func url() async -> URL? { await withCheckedContinuation { c in _ = loadObject(ofClass: URL.self) { u, _ in c.resume(returning: u) } } }
    }
#endif
