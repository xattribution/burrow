import NetsplineKit
import SwiftUI
#if os(iOS)
    import UserNotifications
#endif

#if os(iOS)
struct SettingsPage: View {
    @Environment(Model.self) private var model
    @Environment(\.openURL) private var open
    @State private var naming = false
    @State private var named = ""
    @State private var kept: Int64 = 0
    #if os(iOS)
        @State private var notes = UNAuthorizationStatus.notDetermined
        @Environment(\.scenePhase) private var scene
    #endif

    var body: some View {
        List {
            if let s = model.state {
                let a = s.account
                Section("Account") {
                    Row("person.crop.circle", a.email.isEmpty ? "Signed in" : a.email, a.way)
                    if s.server.own { LabeledContent("Server", value: s.server.address) }
                    if let p = a.plan, let w = p.line { LabeledContent("Plan", value: w) }
                    if let r = a.relay, r.used > 0 || r.limit > 0 { LabeledContent("Through Netspline Connect", value: r.line) }
                    NavigationLink(value: Stop.recovery) { LabeledContent("Recovery Code", value: a.code) }
                    if let u = URL(string: a.url) { Button("Account Page") { open(u) } }
                }
                #if os(iOS)
                    Section {
                        NavigationLink(value: Stop.backup) { LabeledContent { Text(model.engine.backup.plan.on ? "On" : "Off") } label: { Text("Photo Backup") } }
                        Button { note() } label: {
                            LabeledContent { Text(notes == .authorized || notes == .provisional ? "On" : "Off") } label: { Text("Notifications") }
                        }
                        .tint(.primary)
                    }
                #endif
                Section(s.device.kind == "ios" ? "This \(thing)" : "This Computer") {
                    Button { (named, naming) = (s.device.name, true) } label: { LabeledContent("Name", value: s.device.name) }.tint(.primary)
                    LabeledContent("Opened Files", value: kept.bytes)
                    if kept > 0 {
                        Button("Remove Opened Files") {
                            Opened.clear()
                            kept = 0
                        }
                    }
                }
                Section {
                    if let u = URL(string: s.server.help), !s.server.help.isEmpty { Button("Help") { open(u) } }
                    LabeledContent("Version", value: s.version)
                }
                Section {
                    SignOut()
                    if let u = URL(string: a.url + "#delete"), !a.url.isEmpty { Grave("Delete Account") { open(u) } }
                }
            }
        }
        .navigationTitle("Settings")
        .task { kept = await Task.detached { await Opened.size() }.value }
        #if os(iOS)
            .task(id: scene) { notes = await model.engine.notices.allowed() }
        #endif
            .alert("Name of This Device", isPresented: $naming) {
                TextField("Name", text: $named)
                Button("Cancel", role: .cancel) {}
                Button("Rename") { model.act { try await $0.rename(to: named) } }
            }
    }

    #if os(iOS)
        private var thing: String { UIDevice.current.userInterfaceIdiom == .pad ? "iPad" : "iPhone" }

        private func note() {
            Task {
                if notes == .notDetermined { await model.engine.notices.ask() } else { open(URL(string: UIApplication.openNotificationSettingsURLString)!) }
                notes = await model.engine.notices.allowed()
            }
        }
    #endif
}
#endif

extension AppState.Plan {
    var line: String? {
        let u = until.flatMap { $0.timeIntervalSince1970 > 0 ? $0.day : nil }
        return switch state {
        case "trial": "Free trial" + (u.map { ", until \($0)" } ?? "")
        case "active": "Paid" + (u.map { ", renews \($0)" } ?? "")
        case "past_due": "Payment didn’t go through"
        case "ended": "Ended" + (u.map { " \($0)" } ?? "")
        default: nil
        }
    }
}

extension AppState.Relay {
    var line: String { limit > 0 ? "\(used.bytes) of \(limit.bytes) this month" : "\(used.bytes) this month" }
}

extension AppState.Account {
    var way: String { ["google": "Signed in with Google", "apple": "Signed in with Apple", "password": "Signed in with a password"][provider] ?? "" }
    var code: String { newCode.isEmpty ? recoverySaved ? "Saved" : recoveryExists ? "Made elsewhere" : "None" : "Make a new one" }
}

/// Signing out, with what it costs said first.
struct SignOut: View {
    @Environment(Model.self) private var model
    @State private var leaving = false

    var body: some View {
        Grave("Sign Out") { leaving = true }
            .confirmationDialog("Sign out on this device?", isPresented: $leaving, titleVisibility: .visible) {
                Button(stuck ? "Sign Out Anyway" : "Sign Out", role: .destructive, action: signOut)
            } message: { Text(cost) }
    }

    private var stuck: Bool { model.state?.account.lastManager == true && model.state?.account.recoveryExists != true }

    private var cost: String {
        let base = "This device leaves the account. No file on the other devices is moved or deleted."
        if stuck { return base + " None of the devices that stay can approve a new one, and you have no recovery code, so you’d have no way back into this account." }
        if model.state?.account.lastManager == true { return base + " None of the devices that stay can approve a new one. Your recovery code is the only way back." }
        return base
    }

    private func signOut() {
        let last = model.state?.account.lastManager == true
        Task {
            if await model.run({ try await $0.signOut(evenIfLast: last) }) {
                #if os(iOS)
                    model.engine.backup.forget()
                #endif
                Opened.clear()
                for k in ["used", "latest"] { UserDefaults.standard.removeObject(forKey: k) }
            }
            await model.refresh()
        }
    }
}

struct RecoveryPage: View {
    @Environment(Model.self) private var model
    @Environment(\.dismiss) private var dismiss
    @State private var code = ""
    @State private var busy = false
    @State private var sure = false

    var body: some View {
        let a = model.state?.account
        Details {
            if code.isEmpty {
                Section {
                    LabeledContent("Status", value: a?.newCode.isEmpty == false ? "Time for a new one" : a?.recoverySaved == true ? "Saved" : a?.recoveryExists == true ? "Made on another device" : "None")
                    Button(a?.recoveryExists == true ? "Make a New Code" : "Make Recovery Code") { if asks { sure = true } else { make() } }.disabled(busy)
                } footer: { Text(!asks && ends ? "The code you saved before stops working." : "Gets you back into your account when every device is lost.") }
            } else {
                Section {
                    Text(code).font(.title3.monospaced().weight(.semibold)).textSelection(.enabled).frame(maxWidth: .infinity).padding(.vertical, 8)
                    CopyButton(title: "Copy", text: code)
                    ShareLink(item: code) { Label("Share…", systemImage: "square.and.arrow.up") }
                } footer: { Text("Keep it on paper or in a password manager, not only on this device. It isn’t shown again.") }
                Section { Button("I Saved It") { Task { if await model.run({ try await $0.recoveryCodeSaved() }) { await model.refresh(); dismiss() } } } }
            }
        }
        .navigationTitle("Recovery Code")
        .privacySensitive()
        .confirmationDialog("The code you saved before stops working.", isPresented: $sure, titleVisibility: .visible) { Button("Make New Code") { make() } }
    }

    private var ends: Bool { model.state?.account.recoveryExists == true && model.state?.account.newCode.isEmpty == true }
    #if os(iOS)
        private var asks: Bool { ends }
    #else // it is a sheet there, and nothing opens over a sheet
        private let asks = false
    #endif

    private func make() {
        busy = true
        Task {
            await model.run { code = try await $0.newRecoveryCode() }
            busy = false
        }
    }
}
