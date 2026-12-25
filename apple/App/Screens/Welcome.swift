import AuthenticationServices
import NetsplineKit
import SwiftUI

/// Everything before this device is on an account.
struct Welcome: View {
    let state: AppState
    @Environment(Model.self) private var model
    @Environment(\.webAuthenticationSession) private var web
    @State private var asking: Ask?
    @State private var typed = ""
    @State private var busy = false

    enum Ask: String, Identifiable {
        case server = "Server address", join = "Join code", recover = "Recovery code"
        var id: Self { self }
        var example: String { self == .server ? "connect.example.com" : self == .join ? "BJ-" : "BR-" }
    }

    var body: some View {
        ScrollView {
            VStack(spacing: 20) { content }
                .frame(maxWidth: 380)
                .padding(24)
                .frame(maxWidth: .infinity)
        }
        .defaultScrollAnchor(.center)
        .controlSize(.large)
        .alert(asking?.rawValue ?? "", isPresented: Binding { asking != nil } set: { if !$0 { asking = nil } }, presenting: asking) { a in
            TextField(a.example, text: $typed)
                .autocorrectionDisabled()
            #if os(iOS)
                .textInputAutocapitalization(.never)
            #endif
            Button("Cancel", role: .cancel) {}
            Button("Continue") { give(a) }
        }
        .onChange(of: model.offered, initial: true) {
            guard let c = model.offered else { return }
            (typed, asking, model.offered) = (c, .join, nil)
        }
    }

    @ViewBuilder private var content: some View {
        let a = state.approve
        switch state.phase {
        case .approve where a.ask == "confirm":
            title("Does your other device say “Approved” with these digits?")
            digits(a.code)
            HStack {
                wide("No") { try await $0.answer(.no) }
                wide("Yes, the same") { try await $0.answer(.yes) }
            }
            .buttonStyle(.bordered)
        case .approve where a.ask == "again":
            title("This device wasn’t added")
            Text(a.error)
            wide("Try again") { try await $0.answer(.again) }.buttonStyle(.borderedProminent)
        case .approve:
            if a.code.isEmpty {
                title(a.waiting == "code" ? "Use your recovery code" : a.waiting == "connect" ? "Signing in" : "Approve this device on another one")
                if a.waiting == "device" { Text("Open Devices on a device you already use.").foregroundStyle(.secondary) }
            } else {
                title("Type these digits on your other device")
                digits(a.code)
            }
            if !a.error.isEmpty { Text(a.error).foregroundStyle(.red) }
            if a.waiting != "code" { ProgressView() }
            others
        case .check:
            title("Are these all your devices?")
            ForEach(state.devices) { d in Label(d.name, systemImage: d.symbol).frame(maxWidth: .infinity, alignment: .leading) }
            wide("They’re all mine") { n in try await n.checked(devices: state.devices.filter { !$0.this }.map(\.id)) }.buttonStyle(.borderedProminent)
        default:
            Mark().padding(.bottom, 4)
            title(state.phase == .removed ? "This device was removed from your account" : "Sign in")
            if let e = state.signin?.error, !e.isEmpty { Text(e).foregroundStyle(.red) }
            ways
            others
        }
    }

    @ViewBuilder private var ways: some View {
        let s = state.server
        if s.address.isEmpty {
            Button { ask(.server) } label: { Text("Use my own server").frame(maxWidth: .infinity) }.buttonStyle(.borderedProminent)
        } else {
            if s.own { Text(s.address).foregroundStyle(.secondary) }
            if !s.error.isEmpty { Text(s.error).foregroundStyle(.red) }
            VStack(spacing: 12) {
                ForEach(s.own ? s.providers ?? [] : ["apple", "google"], id: \.self) { p in
                    Button { signIn(p) } label: {
                        HStack(spacing: 8) {
                            if p == "apple" { Image(systemName: "apple.logo") }
                            if p == "google" { Image(.google).resizable().frame(width: 18, height: 18) }
                            Text(p == "apple" ? "Continue with Apple" : p == "google" ? "Continue with Google" : "Sign in with a password").fontWeight(.medium)
                        }
                        .frame(maxWidth: .infinity)
                    }
                    .modifier(Way(provider: p))
                }
            }
            .disabled(busy)
        }
    }

    private var others: some View {
        VStack(spacing: 12) {
            Button("Use a join code") { ask(.join) }
            if state.phase == .approve || !state.server.address.isEmpty { Button("Use a recovery code") { ask(.recover) } }
            if state.phase == .approve || state.phase == .signin {
                Button("Cancel") { model.act { try await $0.cancelSignIn() } }
            } else if !state.server.address.isEmpty {
                Button(state.server.own ? "Change server" : "Use my own server") { ask(.server) }
            }
        }
        .buttonStyle(.borderless)
        .padding(.top, 8)
    }

    private func title(_ t: String) -> some View { Text(t).font(.title.bold()).multilineTextAlignment(.center).padding(.bottom, 8) }

    private func digits(_ d: String) -> some View {
        Text(d.prefix(3) + " " + d.dropFirst(3)).font(.system(.largeTitle, design: .monospaced).weight(.semibold)).accessibilityLabel(d.map(String.init).joined(separator: " "))
    }

    private func wide(_ t: String, _ f: @escaping @MainActor (Netspline) async throws -> Void) -> some View {
        Button { model.act(f) } label: { Text(t).frame(maxWidth: .infinity) }
    }

    private func ask(_ a: Ask) { (typed, asking) = (a == .server && state.server.own ? state.server.address : "", a) }

    private func give(_ a: Ask) {
        let t = typed.trimmingCharacters(in: .whitespacesAndNewlines)
        model.act { n in
            switch a {
            case .server: try await n.useServer(t)
            case .join: try await n.join(code: t)
            case .recover: try await n.recover(code: t)
            }
        }
    }

    private func signIn(_ p: String) {
        busy = true
        Task {
            await model.run { n in
                let page = try await n.signIn(with: p)
                #if os(iOS)
                    do { try await n.signedIn(try await web.authenticate(using: page, callbackURLScheme: "netspline", preferredBrowserSession: .shared)) } catch let e as ASWebAuthenticationSessionError where e.code == .canceledLogin { try await n.cancelSignIn() }
                #else
                    _ = page // the program opened it in the person's browser and waits there itself
                #endif
            }
            await model.refresh()
            busy = false
        }
    }
}

/// Apple and Google both say how their button looks.
private struct Way: ViewModifier {
    let provider: String
    @Environment(\.colorScheme) private var scheme
    func body(content: Content) -> some View {
        switch provider {
        case "apple": content.buttonStyle(.borderedProminent).tint(scheme == .dark ? .white : .black).foregroundStyle(scheme == .dark ? .black : .white)
        case "google": content.buttonStyle(.bordered).tint(.primary)
        default: content.buttonStyle(.borderedProminent)
        }
    }
}

/// The app's own drawing, as on its icon.
struct Mark: View {
    var body: some View {
        Image(.mark).resizable().frame(width: 72, height: 72).accessibilityHidden(true)
    }
}
