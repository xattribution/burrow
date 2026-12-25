import NetsplineKit
import SwiftUI

struct DevicesPlace: View {
    @Environment(\.model) private var model
    @Environment(\.desk) private var desk

    var body: some View {
        List {
            if let js = model.state?.joins, !js.isEmpty {
                Section("Wants to Join") {
                    ForEach(js) { j in Button { desk.sheet = .approve(j) } label: { Row(kindSymbol(j.kind), kindWord(j.kind), j.created.plain.capped) }.lineButton() }
                }
            }
            Section {
                ForEach(model.devices) { d in
                    Lead(Stop.device(d.id)) { Row(d.symbol, d.name, model.standing(d), gray: !d.online) }
                }
            }
        }
        .refreshable { await model.refresh() }
        .navigationTitle("Devices")
        .toolbar { ToolbarItem { Button("Add Device", systemImage: "plus") { desk.sheet = .addDevice } } }
    }
}

struct DevicePage: View {
    let id: String
    @Environment(\.model) private var model
    @Environment(\.dismiss) private var dismiss
    @Environment(\.desk) private var desk
    @State private var naming = false
    @State private var named = ""
    @State private var ending = false

    var body: some View {
        Details {
            if let d = model.device(id) {
                Section {
                    LabeledContent("Kind", value: d.word)
                    LabeledContent("Connection", value: model.standing(d))
                    if let f = d.free, let t = d.total { LabeledContent("Space", value: "\(f.bytes) free of \(t.bytes)") }
                    LabeledContent("Can Add Devices", value: d.manager ? "Yes" : "No")
                    if d.this { Button("Rename") { (named, naming) = (d.name, true) } }
                }
                if d.kind.hasFiles { Section("Folders") { DeviceFolders(device: d) } }
                if !d.this { Section { Grave("Remove from Account") { ending = true } } }
            } else { ContentUnavailableView("This device isn’t on your account any more", systemImage: "desktopcomputer") }
        }
        .navigationTitle(model.device(id)?.name ?? "")
        .task(id: model.reach) { if let d = model.device(id), d.online, d.kind.hasFiles { await model.readTop(id) } }
        .alert("Name of This Device", isPresented: $naming) {
            TextField("Name", text: $named)
            Button("Cancel", role: .cancel) {}
            Button("Rename") { model.act { try await $0.rename(to: named) } }
        }
        .confirmationDialog("Remove \(model.name(id))? It can’t open your files any more, and its folders disappear from your other devices. No file is deleted.", isPresented: $ending, titleVisibility: .visible) {
            Button("Remove", role: .destructive) {
                Task {
                    if await model.run({ try await $0.removeDevice(id) }) { desk.leave(dismiss) }
                    await model.refresh()
                }
            }
        }
    }
}

/// Letting another device in: it shows six digits, they are typed here.
struct ApproveSheet: View {
    let join: AppState.Join
    @Environment(\.model) private var model
    @Environment(\.dismiss) private var dismiss
    @State private var digits = ""
    @State private var why = ""
    @State private var busy = false
    @FocusState private var typing: Bool

    var body: some View {
        let word = kindWord(join.kind)
        NavigationStack {
            Form {
                Section {
                    Blank("000000", text: $digits).font(.largeTitle.monospacedDigit().weight(.semibold)).multilineTextAlignment(.center).focused($typing)
                    #if os(iOS)
                        .keyboardType(.numberPad).textContentType(.oneTimeCode)
                    #endif
                        .onChange(of: digits) { digits = String(digits.filter(\.isNumber).prefix(6)) }
                } header: { Text("Digits on the \(word)") } footer: { Text(why).foregroundStyle(.red) }
                Section {
                    LabeledContent("Asked", value: join.created.plain.capped)
                    if !join.ip.isEmpty { LabeledContent("From", value: join.ip) }
                }
                Section { Grave("Don’t Let It In", asks: false) { answer { try await $0.deny(join.id) } } }
            }
            .formStyle(.grouped)
            .sheetTitle("Approve \(word)")
            .toolbar {
                Closing()
                ToolbarItem(placement: .confirmationAction) { Button("Approve") { answer { try await $0.approve(join.id, digits: digits) } }.mainButton().disabled(digits.count != 6 || busy) }
            }
        }
        .presentationDetents([.medium, .large])
        .task {
            typing = true
            do { try await model.calls.openJoin(join.id) } catch { why = error.localizedDescription }
        }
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

struct AddDeviceSheet: View {
    @Environment(\.model) private var model
    @State private var made: Invitation?
    @State private var why = ""

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    if let s = model.state?.server, s.own { LabeledContent("Server", value: s.address) }
                    if let e = model.state?.account.email, !e.isEmpty { LabeledContent("Account", value: e) }
                } header: { Text("Sign in on the new device") } footer: { Text(model.state?.server.own == true ? "Choose Use my own server there. If this device asks about it, approve it here." : "Then approve it here.") }
                Section {
                    if let made {
                        Code(png: Data(base64Encoded: String(made.qr.split(separator: ",").last ?? ""))).frame(maxWidth: .infinity).listRowSeparator(.hidden)
                        Text(made.code).font(.callout.monospaced()).textSelection(.enabled).frame(maxWidth: .infinity)
                        CopyButton(title: "Copy Code", text: made.code)
                    } else {
                        Button("Show Code") { Task { do { made = try await model.calls.invite() } catch { why = error.localizedDescription } } }
                    }
                } header: { Text("Or use a code") } footer: { if why.isEmpty { Text("Works once, for an hour. Whoever uses it can open all your folders.") } else { Text(why).foregroundStyle(.red) } }
            }
            .formStyle(.grouped)
            .sheetTitle("Add Device")
            .toolbar { Closing(done: true) }
        }
    }
}
