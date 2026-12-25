import XCTest

/// The app on a simulator against the server of test-server.sh, as a person uses it.
/// simulator.sh starts both. Each test goes on where the one before stopped.
@MainActor final class PhoneTests: XCTestCase {
    private let server = URL(string: "https://localhost:48824")!
    private let password = "correct horse battery"
    private let app = XCUIApplication()

    override func setUp() async throws { continueAfterFailure = false }

    private func see(_ e: XCUIElement, _ seconds: Double = 20, file: StaticString = #filePath, line: UInt = #line) -> XCUIElement {
        XCTAssertTrue(e.waitForExistence(timeout: seconds), "never seen: \(e)", file: file, line: line)
        return e
    }

    private func picture(_ name: String) {
        let a = XCTAttachment(screenshot: XCUIDevice.shared.hinge == nil ? XCUIScreen.main.screenshot() : app.screenshot()) // a Duo has two screens, and only one is on
        a.name = name
        a.lifetime = .keepAlways
        add(a)
    }

    private func row(_ name: String) -> XCUIElement { app.collectionViews.cells.containing(NSPredicate(format: "label CONTAINS %@", name)).firstMatch }

    private func says(_ e: XCUIElement, _ any: [String]) -> XCUIElement {
        e.descendants(matching: .any).matching(NSCompoundPredicate(orPredicateWithSubpredicates: any.map { NSPredicate(format: "label CONTAINS %@", $0) })).firstMatch
    }

    /// A list only has the rows near the screen.
    private func find(_ name: String) -> XCUIElement {
        _ = app.collectionViews.cells.firstMatch.waitForExistence(timeout: 20)
        let one = app.collectionViews.buttons[name].firstMatch // side by side on a wide screen
        for _ in 0..<12 where !(one.exists ? one : row(name)).isHittable { app.swipeUp(velocity: .slow) }
        return one.exists ? one : see(row(name))
    }

    /// Every tap of a person who adds this device to a server of their own.
    private var taps = 0
    private func tap(_ e: XCUIElement, _ seconds: Double = 20) {
        see(e, seconds).tap()
        taps += 1
    }

    func test1SignIn() {
        app.launch()
        picture("1 sign in")
        tap(app.buttons["Use my own server"].firstMatch)
        let f = see(app.textFields["Server address"])
        f.typeText("127.0.0.1:1\n") // nobody there
        _ = see(app.staticTexts.matching(NSPredicate(format: "label BEGINSWITH 'No server found at 127.0.0.1:1.'")).firstMatch, 10)
        XCTAssertFalse(app.webViews.firstMatch.exists)
        XCTAssertFalse(app.alerts.firstMatch.exists)
        picture("1 no server")
        f.typeText(String(repeating: XCUIKeyboardKey.delete.rawValue, count: 11) + "localhost:48824")
        tap(app.buttons["Use This Server"])
        _ = see(app.buttons["Continue with Google"])
        picture("1 ways in")
        tap(app.buttons["Sign in with a password"])
        tap(XCUIApplication(bundleIdentifier: "com.apple.springboard").buttons["Continue"])
        let web = see(app.webViews.firstMatch, 120), add = web.buttons["Add this device"] // long on a simulator that was just started
        if !add.waitForExistence(timeout: 8) { // else the page still knows her
            _ = see(web.textFields.firstMatch, 40)
            web.textFields.firstMatch.tap()
            web.textFields.firstMatch.typeText("mara")
            app.typeText("\t") // the keyboard may cover the next field
            sleep(1)
            app.typeText(password + "\n")
            if app.buttons["Not Now"].waitForExistence(timeout: 5) { app.buttons["Not Now"].tap() } // the system offers to save the password
        }
        _ = see(add)
        picture("2 the server's page")
        tap(add)
        // no digits, no question, nobody to approve it: the next thing is the files
        let files = app.collectionViews.cells.firstMatch, asks = app.staticTexts.matching(NSPredicate(format: "label CONTAINS[c] 'digits' OR label CONTAINS[c] 'approve this'")).firstMatch
        for _ in 0..<60 where !files.exists {
            XCTAssertFalse(asks.exists, "it asks for more")
            usleep(300_000)
        }
        _ = see(files)
        picture("4 files")
        print("TAPS", taps)
        XCTAssertEqual(taps, 5)
    }

    func test2OpenAFile() {
        app.launch()
        find("Photos").tap()
        see(row("Canada 2026")).tap()
        _ = see(row("Route.txt"))
        sleep(2)
        picture("5 a folder")
        row("Route.txt").tap()
        _ = see(app.navigationBars.matching(NSPredicate(format: "identifier CONTAINS 'Route'")).firstMatch)
        picture("6 a file")

        // of another device
        app.terminate()
        app.launch()
        find("Drawings").tap()
        see(row("Red roof.txt")).tap()
        _ = see(app.navigationBars.matching(NSPredicate(format: "identifier CONTAINS 'Red roof'")).firstMatch)
    }

    func test3SendAPhotoAndComeBack() {
        app.launch()
        find("Family").tap()
        see(app.buttons["New"]).tap()
        see(app.buttons["Upload Photos"]).tap()
        let photo = see(app.scrollViews.images.matching(NSPredicate(format: "label CONTAINS 'Photo'")).firstMatch, 30)
        photo.tap()
        picture("7 choosing")
        see(app.buttons["Add"].firstMatch).tap()
        _ = see(app.collectionViews.cells.containing(NSPredicate(format: "label CONTAINS[c] '.jp' OR label CONTAINS 'IMG_'")).firstMatch, 40)
        picture("8 sent")

        XCUIDevice.shared.press(.home)
        sleep(45) // the system has suspended it by then
        app.activate()
        sleep(2)
        app.buttons["BackButton"].tap()
        if !row("Documents").waitForExistence(timeout: 2) { app.swipeDown() }
        find("Documents").tap()
        _ = see(row("Budget 2027.txt"), 8)
        picture("9 back again")
    }

    func test4Places() {
        app.launch()
        _ = see(app.collectionViews.cells.firstMatch)
        app.buttons["Devices"].firstMatch.tap()
        _ = see(says(row("Atlas"), ["Home network"]), 15)
        _ = see(says(row("Studio"), ["Through localhost:48824"]), 15) // it says nowhere else where it is
        picture("10 devices")
        app.buttons["Transfers"].firstMatch.tap()
        picture("11 transfers")
        XCTAssertFalse(app.buttons["More"].exists, "too many places for the bar")
    }

    func test5LinkForCertainPeople() async throws {
        app.launch()
        find("Documents").tap()
        see(row("Budget 2027.txt")).press(forDuration: 1.2)
        see(app.buttons["Share Link"].firstMatch).tap()
        see(app.buttons.matching(NSPredicate(format: "label CONTAINS 'Who Can Open It'")).firstMatch).tap()
        see(app.buttons["Only these people"].firstMatch).tap()
        let make = app.buttons["Make Link"].firstMatch, f = see(app.textFields["Email address"])
        XCTAssertFalse(make.isEnabled)
        f.typeText("mom\n")
        _ = see(app.staticTexts["“mom” isn’t an email address."])
        f.typeText("@gmail.com\n")
        sleep(1)
        f.typeText("sam@example.com")
        app.swipeUp() // the keyboard goes, and the switch comes from below it
        see(app.switches["Email Them the Link"].firstMatch).switches.firstMatch.tap()
        picture("12 for certain people")
        see(make).tap()
        _ = see(app.staticTexts["sam@example.com"])
        sleep(1)
        picture("13 the link")
        // someone else has the link, then Sam does
        let mail = URL(filePath: ProcessInfo.processInfo.environment["MAIL"]!)
        var came: URL?
        for _ in 0..<50 where came == nil {
            usleep(100_000)
            let got = try? String(contentsOf: mail.appending(path: "sam@example.com"), encoding: .utf8)
            came = got?.replacing("=\r\n", with: "").firstMatch(of: /https:\/\/[^\s]*\/s\/[\w-]+/).flatMap { URL(string: String($0.output)) }
        }
        let l = try XCTUnwrap(came, "no mail with the link")
        let eve = Person(server: server), sam = Person(server: server)
        let shut = try await eve.look(l)
        XCTAssertEqual(shut.code, 401)
        XCTAssertFalse(shut.page.contains("Budget"))
        let hers = try await eve.prove("eve@example.com", at: l, mail: mail), his = try await sam.prove("sam@example.com", at: l, mail: mail)
        XCTAssertFalse(hers)
        XCTAssertTrue(his)
        let open = try await sam.look(l)
        XCTAssertTrue(open.page.contains("Budget 2027.txt"))
        see(app.buttons["Remove sam@example.com"]).tap()
        XCTAssertTrue(app.staticTexts["sam@example.com"].waitForNonExistence(timeout: 5))
        sleep(1)
        let after = try await sam.look(l)
        XCTAssertEqual(after.code, 403, "taken off the list, he is still in")
        app.buttons["Done"].firstMatch.tap()
        app.buttons["Links"].firstMatch.tap()
        _ = see(says(row("Budget 2027.txt"), ["for 1 person"]))
        picture("14 links")
    }

    func test6Start() { measure(metrics: [XCTApplicationLaunchMetric(waitUntilResponsive: true)]) { app.launch() } }
}
