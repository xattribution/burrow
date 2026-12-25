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

    /// A list only has the rows near the screen.
    private func find(_ name: String) -> XCUIElement {
        _ = app.collectionViews.cells.firstMatch.waitForExistence(timeout: 20)
        let one = app.collectionViews.buttons[name].firstMatch // side by side on a wide screen
        for _ in 0..<12 where !(one.exists ? one : row(name)).isHittable { app.swipeUp(velocity: .slow) }
        return one.exists ? one : see(row(name))
    }

    func test1SignInAndBeApproved() async throws {
        let mara = Person(server: server)
        try await mara.call("POST", "/api/login", ["user": "mara", "password": password])
        do {
            app.launch()
            picture("1 sign in")
            see(app.buttons["Use my own server"].firstMatch).tap()
            let f = see(app.alerts.textFields.firstMatch)
            f.typeText("localhost:48824")
            app.alerts.buttons["Continue"].tap()
            see(app.buttons["Sign in with a password"]).tap()
            see(XCUIApplication(bundleIdentifier: "com.apple.springboard").buttons["Continue"]).tap()
            let web = see(app.webViews.firstMatch, 120) // long on a simulator that was just started
            if !web.buttons["Sign in this device"].waitForExistence(timeout: 8) { // else the page still knows her
            _ = see(web.textFields.firstMatch, 40)
            sleep(1) // the page puts the cursor there
            web.textFields.firstMatch.typeText("mara")
            app.typeText("\t") // the keyboard may cover the next field
            sleep(1)
            app.typeText(password + "\n")
            if app.buttons["Not Now"].waitForExistence(timeout: 5) { app.buttons["Not Now"].tap() } // the system offers to save the password
            }
            picture("2 the server's page")
            see(web.buttons["Sign in this device"]).tap()
            if ProcessInfo.processInfo.environment["DIGITS"] == nil { _ = see(app.staticTexts["Approve this device on another one"]) }
        }
        if let f = ProcessInfo.processInfo.environment["DIGITS"] { // MoreTests.testApprove on another simulator does it
            let t = see(app.staticTexts.matching(NSPredicate(format: "label MATCHES %@", "([0-9] ){5}[0-9]")).firstMatch, 60)
            picture("2 digits")
            try t.label.replacingOccurrences(of: " ", with: "").write(toFile: f, atomically: true, encoding: .utf8)
        } else { try await mara.approve { @MainActor [app] in
            let t = app.staticTexts.matching(NSPredicate(format: "label MATCHES %@", "([0-9] ){5}[0-9]")).firstMatch
            return t.exists ? t.label.replacingOccurrences(of: " ", with: "") : nil
        } }
        do {
            _ = see(app.buttons["Yes, the same"])
            picture("3 the question")
            app.buttons["Yes, the same"].tap()
            _ = see(app.collectionViews.cells.firstMatch)
            picture("4 files")
        }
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
        see(row("Documents")).tap()
        _ = see(row("Budget 2027.txt"), 8)
        picture("9 back again")
    }

    func test4Places() {
        app.launch()
        _ = see(app.collectionViews.cells.firstMatch)
        app.buttons["Devices"].firstMatch.tap()
        _ = see(row("Atlas"))
        picture("10 devices")
        app.buttons["Transfers"].firstMatch.tap()
        picture("11 transfers")
        XCTAssertFalse(app.buttons["More"].exists, "too many places for the bar")
    }

    func test5Start() { measure(metrics: [XCTApplicationLaunchMetric(waitUntilResponsive: true)]) { app.launch() } }
}
