import XCTest

/// Goes to every screen and takes a picture of each, for looking at them. tour.sh runs it
/// on a simulator where test1SignIn has signed in, against the scene.
/// TOUR is put before the names of the pictures, HINGE is the angle of an iPhone Duo.
@MainActor final class TourTests: XCTestCase {
    private let app = XCUIApplication()
    private let env = ProcessInfo.processInfo.environment
    private var wide: Bool { !app.tabBars.firstMatch.exists }

    override func setUp() async throws { continueAfterFailure = true }

    private func shot(_ name: String) {
        usleep(700_000)
        let a = XCTAttachment(screenshot: XCUIDevice.shared.hinge == nil ? XCUIScreen.main.screenshot() : app.screenshot()) // a Duo has two screens, and only one is on
        a.name = (env["TOUR"] ?? "") + " " + name
        a.lifetime = .keepAlways
        add(a)
    }

    private func labeled(_ s: String) -> NSPredicate { NSPredicate(format: "label CONTAINS %@", s) }
    private func row(_ s: String) -> XCUIElement { app.collectionViews.cells.containing(labeled(s)).firstMatch }
    /// A folder of Files, which has them side by side on a wide screen.
    private func folder(_ s: String) -> XCUIElement { app.collectionViews.buttons[s].firstMatch.exists ? app.collectionViews.buttons[s].firstMatch : row(s) }

    /// A cell that is about to come has no place yet, and asking where to touch it fails.
    private func there(_ e: XCUIElement) -> Bool {
        guard e.exists, let f = try? e.snapshot().frame, f.minY.isFinite, !f.isEmpty else { return false }
        return e.isHittable
    }

    @discardableResult private func tap(_ e: XCUIElement, _ t: Double = 8) -> Bool {
        guard e.waitForExistence(timeout: t) else {
            XCTFail("never seen: \(e)")
            return false
        }
        for i in 0..<8 where !there(e) { // it can also be above
            if let f = try? e.snapshot().frame, f.minY.isFinite ? f.minY < 60 : i > 4 { app.swipeDown() } else { app.swipeUp() }
        }
        e.tap()
        return true
    }

    private func place(_ name: String) {
        if UIDevice.current.userInterfaceIdiom == .pad, there(app.cells.containing(labeled(name)).firstMatch), !app.buttons[name].firstMatch.exists { return app.cells.containing(labeled(name)).firstMatch.tap() } // the sidebar
        for _ in 0..<3 where !app.buttons[name].firstMatch.exists { app.swipeDown() } // the bar is small after scrolling
        let b = app.buttons.matching(NSPredicate(format: "label == %@", name)).allElementsBoundByIndex.first(where: \.isHittable)
        if let b { b.tap() } else { tap(app.buttons[name].firstMatch) }
        sleep(1)
    }

    /// Its bars come and go with a tap on the picture.
    private func leaveQuickLook() {
        let b = app.buttons.matching(NSPredicate(format: "label IN {'Done', 'Close', 'close'}")).firstMatch
        for _ in 0..<3 where !b.waitForExistence(timeout: 1) || !b.isHittable { app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5)).tap() }
        if b.exists { b.tap() } else { app.swipeDown(velocity: .fast) }
        sleep(1)
    }

    private func back() { app.buttons["BackButton"].firstMatch.tap() }
    private func close() {
        for n in ["Cancel", "Done"] where app.buttons[n].firstMatch.exists { return app.buttons[n].firstMatch.tap() }
    }
    private func more(_ name: String) {
        if app.buttons["More"].firstMatch.exists, !app.buttons[name].firstMatch.exists { app.buttons["More"].firstMatch.tap() }
        tap(app.buttons[name].firstMatch)
        sleep(2)
    }

    func testTour() {
        if let h = env["HINGE"].flatMap(Double.init) {
            XCUIDevice.shared.hinge?.angle = h * .pi / 180
            sleep(2)
        }
        app.launch()
        XCTAssertTrue(app.collectionViews.cells.firstMatch.waitForExistence(timeout: 30))
        sleep(4)
        shot("01 home")
        if row("wants to join").waitForExistence(timeout: 10) { shot("01 home") }
        let quick = XCUIDevice.shared.hinge == nil && UIDevice.current.userInterfaceIdiom == .phone // elsewhere each step after the keyboard was there waits a minute
        if quick { approve() }
        app.swipeUp()
        shot("02 home below")
        app.swipeDown()
        tap(app.buttons["New"].firstMatch)
        shot("03 new")
        app.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.95)).tap()

        // a folder
        for _ in 0..<12 where !there(folder("Photos")) { app.swipeUp(velocity: .slow) }
        tap(folder("Photos"))
        if !row("Canada 2026").waitForExistence(timeout: 5) { // the last tour ended in the grid
            tap(app.buttons["More"].firstMatch)
            tap(app.buttons["List"].firstMatch)
        }
        tap(row("Canada 2026"))
        sleep(2)
        shot("04 folder")
        tap(app.buttons["More"].firstMatch)
        shot("05 folder menu")
        tap(app.buttons["Icons"].firstMatch)
        sleep(2)
        shot("06 grid")
        tap(app.buttons["More"].firstMatch)
        tap(app.buttons["Select"].firstMatch)
        app.buttons.matching(labeled("Mac Blue")).firstMatch.tap()
        app.buttons.matching(labeled("iMac Orange")).firstMatch.tap()
        shot("07 selected")
        tap(app.buttons["Move"].firstMatch)
        sleep(1)
        shot("08 move")
        close()
        tap(app.buttons["Done"].firstMatch)
        app.buttons.matching(labeled("Mac Blue")).firstMatch.press(forDuration: 1.2)
        shot("09 file menu")
        tap(app.buttons["Get Info"].firstMatch)
        shot("10 info")
        close()
        tap(app.buttons["More"].firstMatch)
        tap(app.buttons["List"].firstMatch)
        sleep(1)
        row("Mac Blue.jpg").tap()
        usleep(1_200_000)
        shot("11 opening a picture")
        sleep(2)
        shot("11 picture")
        app.swipeLeft()
        sleep(3)
        shot("12 next picture")
        leaveQuickLook()
        sleep(1)
        row("Mac Blue.jpg").press(forDuration: 1.2)
        tap(app.buttons["Share Link"].firstMatch)
        sleep(1)
        if app.buttons["Turn Off"].firstMatch.waitForExistence(timeout: 2) { // the link of the last tour
            app.buttons["Turn Off"].firstMatch.tap()
            sleep(1)
        }
        shot("13 share")
        if quick {
            app.switches["Password"].firstMatch.switches.firstMatch.tap()
            app.typeText("red boat")
            shot("14 share with a password")
        }
        tap(app.buttons["Make Link"].firstMatch)
        sleep(2)
        shot("15 link made")
        app.swipeUp()
        shot("16 link made below")
        close()
        sleep(1)

        // links
        place("Links")
        sleep(2)
        shot("20 links")
        tap(app.buttons["Receive Files"].firstMatch)
        sleep(1)
        shot("21 receive")
        tap(app.cells.containing(labeled("folder")).firstMatch.exists ? app.cells.containing(labeled("folder")).firstMatch : app.cells.element(boundBy: 1))
        sleep(1)
        shot("22 save in")
        if app.buttons["BackButton"].firstMatch.exists { back() }
        close()
        tap(row("Canada 2026"))
        sleep(2)
        shot("23 a link")
        back()

        place("Transfers")
        sleep(1)
        shot("30 transfers")
        place("Devices")
        sleep(1)
        shot("31 devices")
        tap(row("Studio"))
        sleep(1)
        shot("32 a device")
        back()
        tap(app.buttons["Add Device"].firstMatch)
        tap(app.buttons["Show Code"].firstMatch)
        sleep(1)
        shot("33 add a device")
        close()

        // the rest
        place("Files")
        if app.buttons["BackButton"].firstMatch.exists { place("Files") }
        for (n, k) in [("Activity", "40 activity"), ("AIs", "41 ais"), ("Recently Deleted", "43 deleted"), ("Settings", "44 settings")] {
            more(n)
            shot(k)
            if n == "AIs", row("Kitchen render").exists {
                let r = app.cells.containing(labeled("From Claude Code")).firstMatch
                if r.exists { r.tap(); sleep(1); shot("42 handed on"); back() }
            }
            if n == "Settings" {
                tap(row("Photo Backup"))
                sleep(1)
                shot("45 photo backup")
                back()
                tap(row("Recovery Code"))
                shot("46 recovery")
                back()
            }
            if app.buttons["BackButton"].firstMatch.exists { back() }
        }
        rest(quick)
    }

    /// Only the end of it: tour.sh ... rest-light rest-dark
    func testRest() {
        app.launch()
        _ = app.collectionViews.cells.firstMatch.waitForExistence(timeout: 30)
        sleep(3)
        rest(false)
    }

    private func rest(_ quick: Bool) {
        if UIDevice.current.userInterfaceIdiom == .pad {
            place("Files")
            let bar = app.buttons.matching(NSPredicate(format: "label CONTAINS[c] 'sidebar'")).firstMatch
            tap(bar)
            sleep(1)
            shot("51 sidebar")
            XCUIDevice.shared.orientation = .landscapeLeft
            sleep(2)
            shot("52 sidebar across")
            tap(app.cells.containing(labeled("Settings")).firstMatch)
            sleep(1)
            shot("53 settings across")
            XCUIDevice.shared.orientation = .portrait
            sleep(1)
            tap(app.buttons.matching(NSPredicate(format: "label CONTAINS[c] 'sidebar'")).firstMatch)
        }
        place("Search")
        let f = app.searchFields.firstMatch
        if f.waitForExistence(timeout: 5) {
            f.tap()
            f.typeText("blue")
            sleep(2)
        } else { XCTFail("no field to search in") }
        shot("50 search")
        if !quick {
            app.terminate()
            app.launch()
            approve()
        }
    }

    private func approve() {
        guard row("wants to join").waitForExistence(timeout: 15) else { return }
        row("wants to join").tap()
        sleep(2)
        shot("60 approve")
        close()
        sleep(1)
    }
}
