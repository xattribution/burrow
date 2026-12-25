import NetsplineKit
import SwiftUI

enum Kind: String, CaseIterable {
    case all = "", image, video, doc, audio
    var word: String { switch self { case .all: "All"; case .image: "Pictures"; case .video: "Videos"; case .doc: "Docs"; case .audio: "Music" } }
}

#if os(iOS)
struct SearchPlace: View {
    @Environment(\.model) private var model
    @Environment(\.desk) private var desk
    @Environment(\.go) private var go
    @State private var text = ""
    @State private var kind = Kind.all
    @State private var got: SearchResults?
    @State private var typing = false
    private let pad = UIDevice.current.userInterfaceIdiom == .pad

    var body: some View {
        List {
            if text.isEmpty { Latest() }
            ForEach(model.others) { d in
                let mine = got?.results.filter { $0.device == d.id } ?? []
                if !mine.isEmpty {
                    Section(d.name) {
                        ForEach(mine) { f in
                            Button { f.entry.dir ? go(.folder(Spot(device: f.device, path: f.entry.path))) : desk.open(model, f.device, f.entry, among: mine.map(\.entry)) } label: {
                                EntryRow(device: f.device, entry: f.entry, note: f.entry.path.split(separator: "/").dropLast().joined(separator: " / "))
                            }
                            .tint(.primary)
                            .contextMenu { EntryMenu(device: f.device, entries: [f.entry], write: false, link: true, reveal: true) }
                        }
                    }
                }
            }
            let away = model.others.filter { !$0.online || got?.missing.contains($0.id) == true }.map(\.name)
            if got != nil, !away.isEmpty { Section { Text("\(away.formatted(.list(type: .and))) \(away.count == 1 ? "is" : "are") offline and not searched.").font(.footnote).foregroundStyle(.secondary).listRowBackground(Color.clear) } }
        }
        .overlay { if let got, got.results.isEmpty, text.count > 1 { ContentUnavailableView.search(text: text) } }
        .navigationTitle("Search")
        .searchable(text: $text, isPresented: $typing, placement: pad ? .navigationBarDrawer(displayMode: .always) : .automatic, prompt: "All devices")
        .searchPresentationToolbarBehavior(pad ? .avoidHidingContent : .automatic) // on an iPad the way to the other places stays there
        .onAppear { if pad, text.isEmpty { typing = true } } // an iPhone's bar becomes the field by itself
        .searchScopes($kind) { ForEach(Kind.allCases, id: \.self) { Text($0.word).tag($0) } }
        .task(id: text + kind.rawValue) {
            guard text.count > 1 else { return got = nil }
            try? await Task.sleep(for: .milliseconds(250))
            guard !Task.isCancelled else { return }
            let (t, k) = (text, kind.rawValue)
            if let r = try? await model.calls.search(t, kind: k), !Task.isCancelled { got = r } // no message over what one is typing
        }
    }
}
#endif
