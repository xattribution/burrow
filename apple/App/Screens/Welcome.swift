import AuthenticationServices
import NetsplineKit
import SwiftUI

/// Everything before this device is on an account.
struct Welcome: View {
    let state: AppState
    @State var asking: Ask?
    @Environment(\.model) private var model
    @Environment(\.webAuthenticationSession) private var web
    @State private var typed = ""
    /// What is under way: the way in that was chosen, or what was typed.
    @State private var busy: String?
    @State private var work: Task<Void, Never>?
    @State private var why = ""
    @FocusState private var typing: Bool

    enum Ask: String {
        case server = "Server address", join = "Join code", recover = "Recovery code"
        var example: String { self == .server ? "netspline.example.com" : self == .join ? "BJ-" : "BR-" }
        var action: String { self == .server ? "Use This Server" : self == .join ? "Join" : "Recover Account" }
    }

    var body: some View {
        ScrollView {
            VStack(spacing: 20) { if let asking, state.phase != .check, state.approve.ask.isEmpty { field(asking) } else { content } }
                .frame(maxWidth: 380)
                .padding(24)
                .frame(maxWidth: .infinity)
        }
        .defaultScrollAnchor(.center)
        .controlSize(.large)
        .onChange(of: model.offered, initial: true) {
            guard let c = model.offered else { return }
            ask(.join)
            (typed, model.offered) = (c, nil)
        }
        #if os(macOS)
            .onChange(of: state.phase) { was, _ in if was == .signin { model.engine.show() } } // the browser is in front
        #endif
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
            wide("Try again") { try await $0.answer(.again) }.mainButton()
        case .approve where a.waiting == "connect" && a.code.isEmpty:
            title("Signing in")
            if !a.error.isEmpty { Text(a.error).foregroundStyle(.red) }
            ProgressView()
            Button("Cancel") { model.act { try await $0.cancelSignIn() } }.buttonStyle(.borderless)
        case .approve:
            if a.code.isEmpty {
                title(a.waiting == "code" ? "Use your recovery code" : a.at.isEmpty ? "Approve this device on another one" : "Approve this device")
                if a.waiting == "device" { Text(a.at.isEmpty ? "Open Devices on a device you already use." : "Open \(state.server.address) in a browser, or Devices on a device you already use.").foregroundStyle(.secondary) }
            } else {
                title(a.at.isEmpty ? "Type these digits on your other device" : "Type these digits where you approve this device")
                digits(a.code)
            }
            if !a.error.isEmpty { Text(a.error).foregroundStyle(.red) }
            if a.waiting != "code" { ProgressView() }
            others
        case .check:
            title("Are these all your devices?")
            ForEach(state.devices) { d in Label(d.name, systemImage: d.symbol).frame(maxWidth: .infinity, alignment: .leading) }
            wide("They’re all mine") { n in try await n.checked(devices: state.devices.filter { !$0.this }.map(\.id)) }.mainButton()
        #if os(macOS)
        case .signin where state.signin?.error.isEmpty != false:
            title("Finish signing in in your browser")
            ProgressView()
            if let u = state.signin.flatMap({ URL(string: $0.url) }) { Link("Open the Page Again", destination: u) }
            Button("Cancel") { model.act { try await $0.cancelSignIn() } }.buttonStyle(.borderless)
        #endif
        default:
            Mark().padding(.bottom, 4)
            title(state.phase == .removed ? "This device was removed from your account" : "Sign in")
            if let e = state.signin?.error, !e.isEmpty { Text(e).foregroundStyle(.red) }
            ways
            others
        }
    }

    @ViewBuilder private var ways: some View {
        let s = state.server, list = s.own ? s.providers : ["apple", "google"]
        if s.address.isEmpty {
            Button { ask(.server) } label: { Text("Use my own server").frame(maxWidth: .infinity) }.mainButton()
        } else {
            if s.own { Text(s.address).foregroundStyle(.secondary) }
            if !s.error.isEmpty || !why.isEmpty { Text(why.isEmpty ? s.error.capped : why).foregroundStyle(.red) }
            if let list {
                VStack(spacing: 12) {
                    ForEach(list.isEmpty ? [""] : list, id: \.self) { p in
                        Button { signIn(p) } label: {
                            HStack(spacing: 8) {
                                if p == "apple" { Image(systemName: "apple.logo") }
                                if p == "google" { Image(.google).resizable().frame(width: 18, height: 18) }
                                Text(["apple": "Continue with Apple", "google": "Continue with Google", "password": "Sign in with a password", "dev": "Continue without a password"][p] ?? "Continue in the Browser").fontWeight(.medium)
                            }
                            .opacity(busy == p ? 0 : 1)
                            .overlay { if busy == p { ProgressView() } }
                            .frame(maxWidth: .infinity)
                        }
                        .modifier(Way(provider: p))
                    }
                }
                .disabled(busy != nil)
            } else { ProgressView() }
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
        .disabled(busy != nil)
        .padding(.top, 8)
    }

    /// The one thing that is typed. What is wrong with it stands below it.
    @ViewBuilder private func field(_ a: Ask) -> some View {
        title(a.rawValue)
        VStack(alignment: .leading, spacing: 8) {
            TextField(a.example, text: $typed)
                .plainText()
                .focused($typing)
                .accessibilityLabel(a.rawValue)
                .onSubmit { give(a) }
            #if os(iOS)
                .keyboardType(a == .server ? .URL : .asciiCapable).submitLabel(.go)
                .padding(.horizontal, 16).frame(minHeight: 52).background(.fill.tertiary, in: .rect(cornerRadius: 14))
            #else
                .textFieldStyle(.plain)
                .padding(.horizontal, 12).frame(minHeight: 36).background(.fill.tertiary, in: .rect(cornerRadius: 10))
            #endif
            ZStack(alignment: .topLeading) {
                Text("\n").hidden() // room for it, so that nothing moves when it comes
                Text(why)
            }
            .font(.callout).foregroundStyle(.red)
        }
        .onChange(of: typed) { why = "" }
        .task { typing = true }
        Button { give(a) } label: {
            Text(a.action).opacity(busy == nil ? 1 : 0).overlay { if busy != nil { ProgressView() } }.frame(maxWidth: .infinity)
        }
        .mainButton()
        .disabled(busy != nil || typed.trimmingCharacters(in: .whitespaces).isEmpty)
        Button("Back") {
            work?.cancel()
            (asking, busy, why) = (nil, nil, "")
        }
        .buttonStyle(.borderless)
    }

    private func title(_ t: String) -> some View { Text(t).font(.title.bold()).multilineTextAlignment(.center).padding(.bottom, 8) }

    private func digits(_ d: String) -> some View {
        Text(d.prefix(3) + " " + d.dropFirst(3)).font(.system(.largeTitle, design: .monospaced).weight(.semibold)).accessibilityLabel(d.map(String.init).joined(separator: " "))
    }

    private func wide(_ t: String, _ f: @escaping @MainActor (Netspline) async throws -> Void) -> some View {
        Button { model.act(f) } label: { Text(t).frame(maxWidth: .infinity) }
    }

    private func ask(_ a: Ask) { (typed, why, asking) = (a == .server && state.server.own ? state.server.address : "", "", a) }

    private func give(_ a: Ask) {
        let t = typed.trimmingCharacters(in: .whitespacesAndNewlines)
        guard busy == nil, !t.isEmpty else { return }
        start(a.rawValue) { n in
            switch a {
            case .server: try await n.useServer(t)
            case .join: try await n.join(code: t)
            case .recover: try await n.recover(code: t)
            }
            try Task.checkCancellation()
            asking = nil
        }
    }

    private func signIn(_ p: String) {
        start(p) { n in
            let page = try await n.signIn(with: p) // asks the server first, so that no browser opens for nothing
            #if os(iOS)
                do { try await n.signedIn(try await web.authenticate(using: page, callbackURLScheme: "netspline", preferredBrowserSession: .shared)) } catch let e as ASWebAuthenticationSessionError where e.code == .canceledLogin { try await n.cancelSignIn() }
            #else
                _ = page // the program opened it in the person's browser and waits there itself
            #endif
        }
    }

    private func start(_ what: String, _ f: @escaping (Netspline) async throws -> Void) {
        (busy, why) = (what, "")
        work = Task {
            var bad = ""
            do { try await f(model.calls) } catch is CancellationError {} catch { bad = error.localizedDescription }
            await model.refresh()
            if !Task.isCancelled { (busy, why, typing) = (nil, bad, asking != nil) }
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
        default: content.mainButton()
        }
    }
}

/// The app's own drawing, as on its icon.
struct Mark: View {
    var body: some View {
        Image(.mark).resizable().frame(width: 72, height: 72).accessibilityHidden(true)
    }
}
