import XCTest

/// What needs more than the app and the server: the library of photos, other apps, and a
/// second device. more.sh runs them where someone is signed in.
@MainActor final class MoreTests: XCTestCase {
    private let app = XCUIApplication()
    private let spring = XCUIApplication(bundleIdentifier: "com.apple.springboard")
    private let env = ProcessInfo.processInfo.environment

    override func setUp() async throws { continueAfterFailure = false }

    private func see(_ e: XCUIElement, _ seconds: Double = 20, file: StaticString = #filePath, line: UInt = #line) -> XCUIElement {
        if !e.waitForExistence(timeout: seconds) {
            picture("99 lost")
            XCTFail("never seen: \(e)", file: file, line: line)
        }
        return e
    }

    private func picture(_ name: String) {
        usleep(600_000)
        let a = XCTAttachment(screenshot: XCUIDevice.shared.hinge == nil ? XCUIScreen.main.screenshot() : app.screenshot())
        a.name = name
        a.lifetime = .keepAlways
        add(a)
    }

    private func row(_ s: String, in a: XCUIApplication? = nil) -> XCUIElement { (a ?? app).cells.containing(NSPredicate(format: "label CONTAINS %@", s)).firstMatch }

    private func go(_ name: String) {
        app.launch()
        _ = see(app.collectionViews.cells.firstMatch)
        if app.buttons["More"].firstMatch.exists { app.buttons["More"].firstMatch.tap() }
        see(app.buttons[name].firstMatch).tap()
    }

    /// PHOTOS is the folder on this Mac where they arrive.
    private func arrived() -> Int { ((try? FileManager.default.contentsOfDirectory(atPath: env["PHOTOS"]!)) ?? []).count { !$0.hasPrefix(".") && $0 != "List.txt" && $0 != "Christmas" } }

    func testPhotoBackup() {
        go("Settings")
        sleep(3) // something from other apps may still be on its way
        let before = arrived()
        see(row("Photo Backup")).tap()
        see(app.switches["Photo Backup"].firstMatch).switches.firstMatch.tap()
        if !spring.buttons["Allow Full Access"].firstMatch.waitForExistence(timeout: 5) { // else the folder of the last time is kept
            if !row("Family").exists { see(row("Atlas")).tap() } // else it was used last
            see(row("Family")).tap()
            picture("60 backup folder")
            see(app.buttons["Save Here"].firstMatch).tap()
        }
        see(spring.buttons["Allow Full Access"].firstMatch, 10).tap()
        _ = see(app.switches["Earlier Photos Too"].firstMatch)
        sleep(3)
        XCTAssertEqual(arrived(), before, "what was there before isn't sent")
        picture("60 backup on")
        see(row("Albums")).tap()
        sleep(1)
        picture("61 albums")
        app.buttons["BackButton"].firstMatch.tap()
        see(app.switches["Earlier Photos Too"].firstMatch).switches.firstMatch.tap()
        sleep(1)
        picture("62 backup sending")
        for _ in 0..<60 where arrived() < before + 6 { sleep(1) }
        XCTAssertGreaterThanOrEqual(arrived(), before + 6)
        sleep(2)
        picture("63 backup done")
        app.buttons["Transfers"].firstMatch.tap()
        sleep(1)
        picture("64 transfers")
    }

    func testShareFromPhotos() {
        let photos = XCUIApplication(bundleIdentifier: "com.apple.mobileslideshow")
        photos.launch()
        for n in ["Continue", "Not Now"] where photos.buttons[n].waitForExistence(timeout: 3) { photos.buttons[n].tap() }
        sleep(4) // it shows its library, or the picture of the last time
        for _ in 0..<3 where !photos.buttons["Share"].firstMatch.waitForExistence(timeout: 3) { photos.coordinate(withNormalizedOffset: CGVector(dx: 0.16, dy: 0.23)).tap() }
        see(photos.buttons["Share"].firstMatch).tap()
        sleep(2)
        picture("70 share sheet")
        let us = photos.cells.matching(NSPredicate(format: "label == 'Netspline'")).firstMatch
        if !us.exists { // not among the first ones
            photos.cells.matching(NSPredicate(format: "label CONTAINS 'More'")).firstMatch.tap()
            sleep(1)
            picture("71 more apps")
        }
        see(photos.descendants(matching: .any).matching(NSPredicate(format: "label == 'Netspline'")).firstMatch).tap()
        sleep(2)
        picture("72 our sheet")
        let family = photos.buttons.matching(NSPredicate(format: "label CONTAINS 'Family'")).firstMatch
        see(family).tap()
        let before = arrived()
        see(photos.buttons["Send"].firstMatch).tap()
        sleep(3)
        picture("73 handed over")
        app.launch()
        for _ in 0..<30 where arrived() <= before { sleep(1) }
        XCTAssertGreaterThan(arrived(), before)
    }

    /// Another simulator asks to join and leaves its digits in DIGITS.
    func testApprove() throws {
        app.launch()
        let r = see(app.cells.containing(NSPredicate(format: "label CONTAINS 'wants to join'")).firstMatch, 120)
        picture("80 wants to join")
        r.tap()
        _ = see(app.textFields.firstMatch)
        picture("81 approve")
        var d = ""
        for _ in 0..<60 where d.isEmpty {
            d = (try? String(contentsOfFile: env["DIGITS"]!, encoding: .utf8)) ?? ""
            sleep(1)
        }
        app.textFields.firstMatch.typeText(d)
        picture("82 digits")
        see(app.buttons["Approve"].firstMatch).tap()
        XCTAssertTrue(app.textFields.firstMatch.waitForNonExistence(timeout: 20))
    }
}
