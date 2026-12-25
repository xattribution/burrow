import NetsplineKit
import SwiftUI

/// What can be set about a link.
struct LinkOptions: Equatable {
    enum Ends: Hashable { case hours(Int), date, never }
    /// Only for these people.
    var only = false
    var people: [String] = []
    var address = ""
    var mail = false
    var ends = Ends.hours(168)
    var date = Date(timeIntervalSinceNow: 7 * 86400)
    var password = false
    var word = ""
    var limited = false
    var limit = ""
    var said = false
    var note = ""
    var own = false
    var slug = ""

    init() {}
    init(_ s: Share) {
        if let e = s.ends {
            let h = Int((e.timeIntervalSince(s.created) / 3600).rounded())
            (ends, date) = ([24, 168, 720].contains(h) ? .hours(h) : .date, e)
        } else { ends = .never }
        (only, people) = (s.limited, s.people)
        password = s.hasPassword
        let n = s.takes ? s.maxBytes >> 30 : s.maxDownloads
        (limited, limit) = (n > 0, n > 0 ? String(n) : "")
        (said, note) = (!s.note.isEmpty, s.note)
    }

    func fill(_ c: inout ShareChange, takes: Bool) {
        end(&c)
        if only { (c.people, c.mailPeople) = (everyone, mail ? true : nil) }
        if password, !word.isEmpty { c.password = word }
        if limited, let n = Int64(limit), n > 0 { if takes { c.maxBytes = n << 30 } else { c.maxDownloads = n } }
        if said, !note.isEmpty { c.note = note }
        if own, !slug.isEmpty { c.slug = slug.trimmingCharacters(in: .whitespaces) }
    }

    func end(_ c: inout ShareChange) {
        switch ends {
        case .hours(let h): c.expiresHours = Double(h)
        case .date: c.expiresAt = date
        case .never: c.expiresHours = -1
        }
    }

    /// With the address that is typed and not added yet.
    var everyone: [String]? { try? LinkPeople.adding(address, to: people) }
    var complete: Bool { (!only || everyone?.isEmpty == false) && (!password || !word.isEmpty) && (!limited || Int64(limit) ?? 0 > 0) && (!own || slug.count >= 6) }
}

/// The lines of a form for them. With `save` each change counts at once.
struct LinkFields: View {
    @Binding var o: LinkOptions
    let takes: Bool
    /// A code to send with is its own password.
    var code = false
    var new = false
    var had = false
    /// What the device can do about links for certain people.
    var can: LinkPeople?
    var save: ((ShareChange) -> Void)?
    @State private var wrong = ""
    @FocusState private var on: Field?
    private enum Field { case address, word, limit, note, slug }

    var body: some View {
        if !code, can != nil || o.only { who }
        Section {
            Picker("Ends After", selection: $o.ends) {
                Text("1 day").tag(LinkOptions.Ends.hours(24))
                Text("7 days").tag(LinkOptions.Ends.hours(168))
                Text("30 days").tag(LinkOptions.Ends.hours(720))
                Text("Date").tag(LinkOptions.Ends.date)
                Text("Never").tag(LinkOptions.Ends.never)
            }
            .onChange(of: o.ends) { send { o.end(&$0) } }
            if o.ends == .date { DatePicker("Date", selection: $o.date, in: Date.now..., displayedComponents: [.date]).onChange(of: o.date) { send { o.end(&$0) } } }
        }
        Section {
            if !code {
                toggle("Password", $o.password, .word) { $0.password = "" }
                if o.password { Blank(had ? "New password" : "Password", text: $o.word).plainText().focused($on, equals: .word).onSubmit { if !o.word.isEmpty { send { $0.password = o.word } } } }
            }
            toggle(takes ? "Size Limit" : "Download Limit", $o.limited, .limit) { if takes { $0.maxBytes = 0 } else { $0.maxDownloads = 0 } }
            if o.limited {
                HStack {
                    Blank(takes ? "50" : "10", text: $o.limit).focused($on, equals: .limit).onSubmit(limit)
                    #if os(iOS)
                        .keyboardType(.numberPad)
                    #endif
                        .accessibilityLabel(takes ? "Size limit in GB" : "Number of downloads")
                    Text(takes ? "GB" : "downloads").foregroundStyle(.secondary)
                }
            }
            toggle("Message", $o.said, .note) { $0.note = "" }
            if o.said { Blank(takes ? "All the ones from the lake, please" : "The photos from our week at the lake", text: $o.note, axis: .vertical).focused($on, equals: .note) }
            if new, !takes {
                toggle("Address", $o.own, .slug) { _ in }
                if o.own { Blank("lake-photos", text: $o.slug).plainText().focused($on, equals: .slug) }
            }
        }
        .onChange(of: on) { was, _ in // a number pad and a message have no return key
            if was == .address, save != nil { add() }
            if was == .limit { limit() }
            if was == .note { send { $0.note = o.note } }
            if was == .word, !o.word.isEmpty { send { $0.password = o.word } }
        }
    }

    private var who: some View {
        Section {
            Picker("Who Can Open It", selection: Binding { o.only } set: { v in
                withAnimation { o.only = v }
                if v { on = .address }
                send { if v { $0.people = o.people } else { $0.anyone = true } }
            }) {
                Text("Anyone with the link").tag(false)
                Text("Only these people").tag(true)
            }
            if o.only {
                ForEach(o.people, id: \.self) { a in
                    HStack {
                        Text(a).lineLimit(1).truncationMode(.middle)
                        Spacer()
                        Button("Remove \(a)", systemImage: "xmark") { keep(o.people.filter { $0 != a }) }.labelStyle(.iconOnly).buttonStyle(.borderless).foregroundStyle(.secondary)
                    }
                }
                Blank("mom@gmail.com", text: $o.address).plainText().focused($on, equals: .address).accessibilityLabel("Email address")
                #if os(iOS)
                    .keyboardType(.emailAddress).textContentType(.emailAddress).submitLabel(.done)
                #endif
                    .onSubmit { add(); Task { on = .address } } // the next one follows
                    .onChange(of: o.address) { if o.address.dropFirst().contains(where: { $0.isWhitespace || ",;".contains($0) }) { add() } else { wrong = "" } }
                if new, can?.mail == true { Toggle("Email Them the Link", isOn: $o.mail) }
            }
        } footer: { if !wrong.isEmpty { Text(wrong).foregroundStyle(.red) } }
        .onDisappear { if save != nil, !o.address.isEmpty { add() } }
    }

    @discardableResult private func add() -> Bool {
        do {
            let all = try LinkPeople.adding(o.address, to: o.people)
            (wrong, o.address) = ("", "")
            if all != o.people { keep(all) }
            return true
        } catch {
            wrong = error.message
            return false
        }
    }

    private func keep(_ all: [String]) {
        withAnimation { o.people = all }
        send { $0.people = all }
    }

    private func toggle(_ t: String, _ b: Binding<Bool>, _ f: Field, off: @escaping (inout ShareChange) -> Void) -> some View {
        Toggle(t, isOn: Binding { b.wrappedValue } set: { v in
            withAnimation { b.wrappedValue = v }
            if v { on = f } else { send(off) }
        })
    }

    private func limit() { if let n = Int64(o.limit), n > 0 { send { if takes { $0.maxBytes = n << 30 } else { $0.maxDownloads = n } } } }

    private func send(_ f: (inout ShareChange) -> Void) {
        guard let save else { return }
        var c = ShareChange()
        f(&c)
        save(c)
    }
}

extension View {
    func plainText() -> some View {
        autocorrectionDisabled()
        #if os(iOS)
            .textInputAutocapitalization(.never)
        #endif
    }
}

/// A link to a file or folder: the one that is there already, or a new one.
struct ShareSheet: View {
    let device: String
    let entry: Entry
    @Environment(\.model) private var model
    @State private var link: Share?
    @State private var looked = false
    @State private var o = LinkOptions()
    @State private var why = ""
    @State private var busy = false

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    HStack(spacing: 12) {
                        Picture(device: device, entry: entry)
                        VStack(alignment: .leading, spacing: 2) {
                            Text(entry.name).font(.headline)
                            Text(([model.name(device)] + entry.path.split(separator: "/").dropLast().map(String.init)).joined(separator: " / ")).font(.subheadline).foregroundStyle(.secondary)
                        }
                    }
                } footer: { if !why.isEmpty { Text(why).foregroundStyle(.red) } }
                if let link { LinkSections(device: device, link: $link, share: link) { self.link = nil } } else { LinkFields(o: $o, takes: false, new: true, can: model.limits[device]).disabled(!looked) } // what is chosen now would be gone when a link is found
            }
            .formStyle(.grouped)
            .sheetTitle("Share Link")
            .toolbar {
                if link == nil {
                    Closing()
                    ToolbarItem(placement: .confirmationAction) { Button("Make Link", action: make).mainButton().disabled(busy || !looked || !o.complete) }
                } else {
                    Closing(done: true)
                    ToolbarItem(placement: .secondaryAction) { Button("Make Another Link", systemImage: "plus") { (link, o) = (nil, LinkOptions()) } }
                }
            }
        }
        .presentationDetents([.large])
        .task {
            async let limits: Void = model.readLimits(device)
            link = try? await model.calls.shares(device, of: entry.path).first { $0.mode == "link" && $0.on }
            await limits
            looked = true
        }
    }

    private func make() {
        (busy, why) = (true, "")
        Task {
            var c = ShareChange()
            o.fill(&c, takes: false)
            do { link = try await model.calls.makeLink(device, entry.path, c) } catch let e as NetsplineError where e.away { why = "\(model.name(device)) didn’t answer. Links are made on the device that has the file." } catch { why = error.localizedDescription }
            busy = false
        }
    }
}

/// A link through which others send files into a folder.
struct ReceiveSheet: View {
    var start: Spot?
    @Environment(\.model) private var model
    @State private var path: [Step] = []
    @State private var to: Spot?
    @State private var name = ""
    @State private var sort = ""
    @State private var o = LinkOptions()
    @State private var link: Share?
    @State private var why = ""
    @State private var busy = false

    var body: some View {
        NavigationStack(path: $path) {
            Form {
                if let link, let to { LinkSections(device: to.device, link: $link, share: link) { self.link = nil } } else {
                    Section("Name") { Blank("Photos from Mom", text: $name) }
                    Section {
                        FolderField(spot: to)
                        Picker("Sort into Folders", selection: $sort) {
                            Text("No").tag("")
                            Text("By sender").tag("sender")
                            Text("By day").tag("day")
                        }
                    } header: { Text("Save In") } footer: { if !why.isEmpty { Text(why).foregroundStyle(.red) } }
                    LinkFields(o: $o, takes: true, new: true, can: to.flatMap { model.limits[$0.device] })
                }
            }
            .formStyle(.grouped)
            .sheetTitle("Receive Files")
            .choosing(Choice(title: "Save In", action: "Save Here") { x in (to, path) = (x, []) })
            .toolbar {
                if link == nil {
                    Closing()
                    ToolbarItem(placement: .confirmationAction) { Button("Make Link", action: make).mainButton().disabled(busy || to == nil || !o.complete) }
                } else { Closing(done: true) }
            }
        }
        .task(id: to?.device) { if let to { await model.readLimits(to.device) } }
        .onAppear { if to == nil { to = start ?? Used.all().first { model.device($0.device)?.online == true } } }
    }

    private func make() {
        guard let to else { return }
        if o.only, model.limits[to.device] == nil { return why = "Links on that device can’t be for certain people. Choose Anyone with the link, or another device." }
        (busy, why) = (true, "")
        Task {
            var c = ShareChange()
            o.fill(&c, takes: true)
            (c.label, c.sort) = (name.trimmingCharacters(in: .whitespaces), sort)
            do {
                link = try await model.calls.receive(to.device, into: to.path, c)
                Used.add(to)
                await model.readReceives()
                await model.engine.notices.ask() // so that one hears when something arrives
            } catch let e as NetsplineError where e.away { why = "\(model.name(to.device)) didn’t answer." } catch { why = error.localizedDescription }
            busy = false
        }
    }
}

/// A link that exists: its address, what is set about it, its code.
struct LinkSections: View {
    let device: String
    @Binding var link: Share?
    let share: Share
    let off: () -> Void
    @Environment(\.model) private var model
    @State private var o: LinkOptions
    @State private var png: Data?
    @State private var why = ""
    @State private var turn: Task<Void, Never>?

    init(device: String, link: Binding<Share?>, share: Share, off: @escaping () -> Void) {
        (self.device, _link, self.share, self.off) = (device, link, share, off)
        _o = State(initialValue: LinkOptions(share)) // from the start: a line that isn't on screen yet does nothing
    }

    var body: some View {
        Section {
            Text(share.url.replacing(/^https:\/\//, with: "")).font(.callout.monospaced()).textSelection(.enabled)
            #if os(iOS)
                buttons
            #else
                HStack { buttons }
            #endif
        } footer: {
            if !why.isEmpty { Text(why).foregroundStyle(.red) } else if let r = reach { Text(r) }
        }
        LinkFields(o: $o, takes: share.takes, code: share.mode == "receive", had: share.hasPassword, can: model.limits[device]) { c in
            turn = Task { [turn] in // one after the other, each has all of the list
                await turn?.value
                if await !save(c), c.people != nil || c.anyone != nil, let link { (o.only, o.people) = (link.limited, link.people) }
            }
        }
        Section { Code(png: png).frame(maxWidth: .infinity) }
            .listRowBackground(Color.clear)
            .task(id: share.id) { png = try? await model.calls.qrCode(device, share.id) }
    }

    @ViewBuilder private var buttons: some View {
        CopyButton(title: "Copy Link", text: share.url)
        if let u = URL(string: share.url) { ShareLink(item: u) { Label("Share…", systemImage: "square.and.arrow.up") } }
        Button("Turn Off", systemImage: "xmark.circle") {
            Task {
                var c = ShareChange()
                c.revoked = true
                if await save(c) { off() }
            }
        }
    }

    /// Links are only as good as the address the device could give them.
    private var reach: String? {
        let on = model.name(device)
        if share.reach == "offline" { return "\(on) isn’t connected to the server right now, so the link doesn’t work yet." }
        if share.reach == "old" { return "\(on) has an older version that can’t receive files. Update it first." }
        guard let h = URL(string: share.url)?.host() else { return nil }
        if h == "localhost" || h == "::1" || h.hasPrefix("127.") { return "This link only opens on \(on) itself. It has no address other people can reach right now." }
        if h.hasPrefix("10.") || h.hasPrefix("192.168.") || h.contains(/^172\.(1[6-9]|2\d|3[01])\./) || h.contains(/^f[cde]/) && h.contains(":") { return "This link only opens on your own network." }
        if share.limited, share.people.isEmpty { return "Nobody can open it yet." }
        return model.device(device)?.kind == .nas ? nil : "\(share.takes ? "Takes files" : "Opens") while \(on) is on."
    }

    @discardableResult
    private func save(_ c: ShareChange) async -> Bool {
        do {
            var s = try await model.calls.change(device, share.id, c)
            if s.url.isEmpty { s.url = share.url }
            (link, why) = (s, "")
            return true
        } catch let e as NetsplineError where e.away { why = "\(model.name(device)) didn’t answer, so that wasn’t saved." } catch { why = error.localizedDescription }
        return false
    }
}
