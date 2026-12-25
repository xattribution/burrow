#if os(macOS) && DEBUG
    import AppKit
    import NetsplineKit
    import SwiftUI

    /// Walks through the screens and takes a picture of each, also over SSH, where nobody is
    /// signed in at the screen (apple/mac-tour.sh). The views draw themselves, so glass is
    /// missing: it is the window server that makes it.
    @MainActor enum Tour {
        /// The menus of the real app, with their keys: Netspline --menus
        static func menus() {
            func say(_ m: NSMenu, _ depth: Int) {
                for i in m.items where !i.isSeparatorItem {
                    let f = i.keyEquivalentModifierMask, k = i.keyEquivalent.isEmpty ? "" : "   " + [(NSEvent.ModifierFlags.control, "⌃"), (.option, "⌥"), (.shift, "⇧"), (.command, "⌘")].filter { f.contains($0.0) }.map(\.1).joined() + i.keyEquivalent.unicodeScalars.map { $0.value < 33 || $0.value > 126 ? "<\($0.value)>" : String($0) }.joined()
                    print(String(repeating: "  ", count: depth) + i.title + k)
                    if let s = i.submenu { s.update(); say(s, depth + 1) }
                }
            }
            if let m = NSApp.mainMenu { say(m, 0) }
        }

        /// Nothing limits its size, and it acts as the one in front.
        private final class Plain: NSWindow {
            override func constrainFrameRect(_ r: NSRect, to _: NSScreen?) -> NSRect { r }
            override var isKeyWindow: Bool { true }
            override var isMainWindow: Bool { true }
        }

        private static var out = URL.temporaryDirectory
        private static var look = ""

        static func run(_ to: URL) {
            out = to
            setlinebuf(stdout)
            let app = NSApplication.shared, m = Model(engine: Engine())
            Carried.calls = m.engine.calls
            m.follow()
            Task {
                do { try await walk(m) } catch { print("TOUR FAILED", error) }
                m.engine.stop()
                exit(0)
            }
            app.run()
        }

        private static func window(_ v: some View, _ w: Double = 1180, _ h: Double = 760) -> NSWindow {
            let c = NSHostingController(rootView: v.environment(\.appearsActive, true))
            (c.sizingOptions, c.sceneBridgingOptions) = ([], .all)
            let x = Plain(contentRect: NSRect(x: 0, y: 0, width: w, height: h), styleMask: [.titled, .closable, .miniaturizable, .resizable, .fullSizeContentView], backing: .buffered, defer: false)
            x.isReleasedWhenClosed = false
            x.contentViewController = c
            x.setFrame(NSRect(x: 0, y: 0, width: w, height: h), display: true)
            x.makeKeyAndOrderFront(nil)
            return x
        }

        private static func wait(_ s: Double = 1.2) async { try? await Task.sleep(for: .seconds(s)) }

        private static func picture(_ v: NSView, _ size: NSSize? = nil) -> NSImage {
            let i = NSImage(size: v.bounds.size)
            let r = v.bitmapImageRepForCachingDisplay(in: v.bounds)!
            v.cacheDisplay(in: v.bounds, to: r)
            i.addRepresentation(r)
            return i
        }

        private static func all<T: NSView>(_ v: NSView, _: T.Type) -> [T] { (v as? T).map { [$0] } ?? v.subviews.flatMap { all($0, T.self) } }

        private static func shot(_ name: String, _ w: NSWindow) async throws {
            for (i, x) in ([w] + NSApp.windows.filter { $0 !== w && $0.isVisible && $0.className.contains("Sheet") }).enumerated() {
                all(x.contentView!, NSTableView.self).forEach { $0.tile(); $0.sizeLastColumnToFit() }
                x.displayIfNeeded()
                let top = x.contentView!.superview!, s = top.bounds.size
                let rep = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: Int(s.width * 2), pixelsHigh: Int(s.height * 2), bitsPerSample: 8, samplesPerPixel: 4, hasAlpha: true, isPlanar: false, colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0)!
                rep.size = s
                NSGraphicsContext.saveGraphicsState()
                NSGraphicsContext.current = NSGraphicsContext(bitmapImageRep: rep)
                NSApp.effectiveAppearance.performAsCurrentDrawingAppearance {
                    NSColor.windowBackgroundColor.setFill()
                    NSRect(origin: .zero, size: s).fill()
                    picture(top).draw(in: NSRect(origin: .zero, size: s))
                    for o in all(top, NSOutlineView.self) { // what lies on glass; what is chosen would be black without it
                        guard let c = o.enclosingScrollView, o.style == .sourceList || c.bounds.width < 400, s.width > 600 else { continue } // the sidebar
                        let f = c.convert(c.bounds, to: top)
                        NSColor.underPageBackgroundColor.blended(withFraction: 0.75, of: .windowBackgroundColor)?.setFill()
                        f.fill()
                        let had = o.selectionHighlightStyle, y = f.maxY - c.contentInsets.top - o.bounds.height
                        if o.selectedRow >= 0 {
                            let r = o.rect(ofRow: o.selectedRow)
                            NSColor.unemphasizedSelectedContentBackgroundColor.setFill()
                            NSBezierPath(roundedRect: NSRect(x: f.minX + 10, y: y + o.bounds.height - r.maxY, width: f.width - 20, height: r.height), xRadius: 8, yRadius: 8).fill()
                            o.selectionHighlightStyle = .none
                        }
                        defer { o.selectionHighlightStyle = had }
                        picture(o).draw(in: NSRect(x: f.minX, y: y, width: o.bounds.width, height: o.bounds.height))
                    }
                }
                NSGraphicsContext.restoreGraphicsState()
                try rep.representation(using: .png, properties: [:])!.write(to: out.appending(path: "\(name)\(i > 0 ? "-sheet" : "")-\(look).png"))
            }
            print("picture", name, look)
        }

        private static func key(_ w: NSWindow, _ c: String, _ code: UInt16, _ m: NSEvent.ModifierFlags = []) {
            for t in [NSEvent.EventType.keyDown, .keyUp] { w.sendEvent(NSEvent.keyEvent(with: t, location: .zero, modifierFlags: m, timestamp: ProcessInfo.processInfo.systemUptime, windowNumber: w.windowNumber, context: nil, characters: c, charactersIgnoringModifiers: c, isARepeat: false, keyCode: code)!) }
        }

        private static func check(_ ok: Bool, _ what: String) { print(ok ? "ok" : "WRONG", what) }

        // MARK: the way

        private static func walk(_ m: Model) async throws {
            let env = ProcessInfo.processInfo.environment, n = m.calls
            var desk = Desk(), w = window(Root(desk: desk).environment(\.model, m))
            for _ in 0..<40 where m.state == nil { await wait(0.25) }
            func both(_ name: String, _ x: NSWindow? = nil) async throws {
                for d in [false, true] {
                    look = d ? "dark" : "light"
                    NSApp.appearance = NSAppearance(named: d ? .darkAqua : .aqua)
                    await wait(0.5)
                    try await shot(name, x ?? w)
                }
            }
            if m.state?.phase == .welcome {
                try await both("01-start")
                let x = window(Welcome(state: m.state!, asking: .server).environment(\.model, m), 900, 600)
                await wait()
                for c in "127.0.0.1:1" { key(x, String(c), 0) }
                try await both("01-server", x)
                key(x, "\r", 36)
                await wait(2)
                try await both("01-no-server", x)
                x.close()
                check(m.state?.phase == .welcome, "a wrong address opens no browser")
                try await n.useServer(env["NETSPLINE_SERVER"]!)
                await wait()
                try await both("02-sign-in")
                try await n.join(code: env["TOUR_CODE"]!)
                for _ in 0..<60 where m.state?.phase != .ready { await wait(0.5) }
                await wait(2)
                try await both("03-first-folders")
                try await n.share(folder: URL(filePath: env["HOME"]! + "/Documents"))
                try await n.share(folder: URL(filePath: env["HOME"]! + "/Pictures"))
                await m.refresh()
                w.close()
                (desk, w) = { let d = Desk(); return (d, window(Root(desk: d).environment(\.model, m))) }()
            }
            check(m.state?.phase == .ready, "signed in")
            await wait(6)
            try await both("04-files")
            guard let nas = m.devices.first(where: { $0.name == "Atlas" })?.id, let mac = m.state?.device.id else { return print("WRONG no Atlas") }

            let photos = Spot(device: nas, path: "Photos/Canada 2026")
            UserDefaults.standard.set(false, forKey: "grid")
            UserDefaults.standard.set(true, forKey: "beside")
            desk.trail.visit(.files, .folder(photos))
            await wait(3)
            try await both("05-list")
            check(all(w.contentView!, NSOutlineView.self).contains { o in (0..<o.numberOfRows).contains { o.level(forRow: $0) > 1 } }, "the sidebar opens a device and has its folders")
            key(w, "\u{F701}", 125, .function) // down
            await wait(2.5)
            check(desk.picked.entries.count == 1, "an arrow key chooses the first file")
            try await both("06-list-chosen")
            key(w, "\u{F701}", 125, [.function, .shift])
            await wait(1)
            check(desk.picked.entries.count == 2, "with shift, two")
            try await both("07-list-two")
            UserDefaults.standard.set(true, forKey: "grid")
            await wait(3)
            try await both("08-icons")
            key(w, "a", 0, .command)
            await wait(0.6)
            check(desk.picked.entries.count == 7, "⌘A chooses all icons: \(desk.picked.entries.map(\.name))")
            key(w, "\u{F703}", 124, .function)
            await wait(1.5)
            check(desk.picked.entries.count == 1, "the arrow keys work among icons")
            try await both("09-icons-chosen")
            desk.trail.visit(.files, .folder(Spot(device: nas, path: "Documents")))
            await wait(2)
            try await both("10-icons-documents")
            UserDefaults.standard.set(false, forKey: "grid")
            await wait(1)
            try await both("11-list-documents")

            // thousands of files
            let t = Date.now
            desk.trail.visit(.files, .folder(Spot(device: nas, path: "Photos/Camera uploads")))
            for _ in 0..<200 where m.seen[Spot(device: nas, path: "Photos/Camera uploads")] == nil { await wait(0.05) }
            print("5000 files are there after", Date.now.timeIntervalSince(t).formatted(.number.precision(.fractionLength(2))), "s")
            await wait(1)
            for (c, k) in zip("img_4321", [34, 46, 5, 27, 21, 20, 19, 18] as [UInt16]) { key(w, String(c), k) }
            await wait(1.5)
            check(desk.picked.entries.map(\.name) == ["IMG_4321.jpg"], "typing a name goes to it: \(desk.picked.entries.map(\.name))")
            try await both("11-many")
            UserDefaults.standard.set(true, forKey: "grid")
            await wait(2.5)
            try await both("11-many-icons")
            UserDefaults.standard.set(false, forKey: "grid")
            desk.trail.visit(.files, .folder(Spot(device: nas, path: "Photos")))
            await wait(1)
            desk.query = "blue"
            await wait(2)
            try await both("11-search-near")
            desk.query = ""

            // quicker than previews can come and go
            for i in 0..<30 {
                desk.trail.visit(.files, .folder(Spot(device: i % 3 == 0 ? mac : nas, path: i % 2 == 0 ? "Documents" : "Photos/Canada 2026")))
                await wait(0.1 + Double(i % 5) * 0.12)
                for _ in 0..<(i % 4) {
                    key(w, "\u{F701}", 125, .function)
                    await wait(0.15)
                }
            }
            check(true, "going from folder to folder in haste")

            // a folder of this Mac's own, and what can be done in it
            let own = Spot(device: mac, path: "Documents")
            desk.trail.visit(.files, .folder(own))
            await wait(2)
            try await both("12-own-folder")

            for (name, tab) in [("13-links", Tabs.links), ("14-transfers", .transfers), ("15-devices", .devices), ("16-activity", .activity), ("17-ais", .ais), ("18-deleted", .deleted), ("19-device-files", .device(nas))] {
                desk.trail.visit(tab)
                await wait(3)
                try await both(name)
            }
            desk.trail.visit(.devices, .device(nas))
            await wait(1.5)
            try await both("20-device")
            if let l = try await n.shares(nas).first(where: { $0.on }) {
                desk.trail.visit(.links, .link(nas, l.id))
                await wait(2.5)
                try await both("21-link")
            }
            desk.query = "boat"
            await wait(2)
            try await both("22-search")
            desk.query = ""

            let boat = try await n.list(nas, "Photos").entries.first { !$0.dir }!
            for (name, s) in [("23-share", Desk.Sheet.share(nas, boat)), ("24-receive", .receive(nil)), ("25-copy", .copy(nas, [boat])), ("26-move", .move(nas, [boat])), ("27-info", .info(nas, boat)), ("28-add-device", .addDevice)] {
                desk.sheet = s
                await wait(2)
                try await both(name)
                desk.sheet = nil
                await wait(1)
            }
            w.setFrame(NSRect(x: 0, y: 0, width: 760, height: 440), display: true)
            desk.trail.visit(.files, .folder(photos))
            await wait(2)
            try await both("29-small-window")

            for i in 0..<3 {
                let s = window(SettingsWindow(tab: i).environment(\.model, m), 560, 520)
                await wait(2)
                try await both("3\(i)-settings", s)
                s.close()
            }
            let c = window(FirstCode {}.environment(\.model, m), 900, 620)
            await wait(2)
            try await both("33-first-code", c)
            c.close()
            try await act(m, nas, mac)
            w.setFrame(NSRect(x: 0, y: 0, width: 1180, height: 760), display: true)
            desk.trail.visit(.transfers)
            await wait(3)
            try await both("34-transfers")
            desk.sheet = .approve(try m.state?.joins.first ?? JSONDecoder().decode(AppState.Join.self, from: Data(#"{"id":"none","kind":"ios","created":800000000,"ip":"192.168.1.20"}"#.utf8)))
            await wait(2)
            try await both("35-approve")
            desk.sheet = nil
            var s = m.state!
            for (name, ask, code) in [("36-digits", "", "482913"), ("37-confirm", "confirm", "482913"), ("38-waiting", "", "")] {
                (s.phase, s.approve.ask, s.approve.code, s.approve.waiting) = (.approve, ask, code, "device")
                let x = window(Welcome(state: s).environment(\.model, m), 900, 600)
                await wait()
                try await both(name, x)
                x.close()
            }
        }

        // MARK: what can't be seen in a picture

        private static func act(_ m: Model, _ nas: String, _ mac: String) async throws {
            let n = m.calls, photos = Spot(device: nas, path: "Photos"), docs = Spot(device: nas, path: "Documents")
            func names(_ s: Spot) async -> [String] { ((try? await n.list(s.device, s.path))?.entries ?? []).map(\.name) }
            func until(_ what: String, _ f: () async -> Bool) async {
                for _ in 0..<40 { if await f() { return check(true, what) }; await wait(0.5) }
                check(false, what)
            }
            let from = URL.temporaryDirectory.appending(path: UUID().uuidString)
            try FileManager.default.createDirectory(at: from.appending(path: "Trip/Day 1"), withIntermediateDirectories: true)
            try Data("hello".utf8).write(to: from.appending(path: "Trip/Day 1/a.txt"))
            try Data("note".utf8).write(to: from.appending(path: "note.txt"))
            let undo = UndoManager()
            m.put([.file(from.appending(path: "note.txt")), .file(from.appending(path: "Trip"))], into: docs, undo: undo)
            await until("a file and a folder let go here arrive") { let l = await names(docs), d = await names(docs.into("Trip/Day 1")); return l.contains("note.txt") && d == ["a.txt"] }

            let note = try await n.list(nas, "Documents").entries.first { $0.name == "note.txt" }!
            m.put([.entry(Carried(device: nas, entry: note))], into: photos, undo: undo)
            await until("within a device it is moved") { let a = await names(photos), b = await names(docs); return a.contains("note.txt") && !b.contains("note.txt") }
            undo.undo()
            await until("and undo brings it back") { await names(docs).contains("note.txt") }
            m.put([.entry(Carried(device: nas, entry: note))], into: Spot(device: mac, path: "Documents"), undo: undo)
            await until("to another device it is copied") { let a = await names(Spot(device: mac, path: "Documents")), b = await names(docs); return a.contains("note.txt") && b.contains("note.txt") }

            let p = NSItemProvider()
            p.register(Carried(device: nas, entry: note))
            print("types offered", p.registeredTypeIdentifiers, p.suggestedName ?? "-")
            let got: String? = await withCheckedContinuation { c in _ = p.loadFileRepresentation(forTypeIdentifier: "public.data") { u, _ in c.resume(returning: u.map { "\($0.lastPathComponent) \((try? String(contentsOf: $0, encoding: .utf8)) ?? "")" }) } }
            check(got?.hasSuffix("note") == true, "a file dragged out is that file: \(got ?? "nothing")")
            let trip = try await n.list(nas, "Documents").entries.first { $0.name == "Trip" }!
            let whole = try await Opened.whole(n, nas, trip)
            check(FileManager.default.fileExists(atPath: whole.appending(path: "Day 1/a.txt").path), "a folder dragged out is a folder again: \(whole.lastPathComponent)")
            m.download(Desk(), nas, [note])
            await until("a download is in Downloads") { (try? String(contentsOf: URL.downloadsDirectory.appending(path: "note.txt"), encoding: .utf8)) == "note" }
            await m.run { try await $0.setDrive(true) }
            await m.refresh()
            await until("the drive is there") { await m.refresh(); return m.state?.drive?.path.isEmpty == false && m.state?.drive?.on == true }
            let there = await m.real(nas, note)
            check(there.flatMap { try? String(contentsOf: $0, encoding: .utf8) } == "note", "with the drive another device's file is opened in it: \(there?.path ?? "nothing")")
            await m.run { try await $0.setDrive(false) }
            let here = await m.real(mac, note)
            check(here?.path.hasSuffix("Documents/note.txt") == true, "this Mac's own file is opened where it is: \(here?.path ?? "nothing")")
        }
    }
#endif
