import Foundation

// What the tests of the package and those in the simulator share.

struct Missed: LocalizedError {
    let errorDescription: String?
    init(_ s: String) { errorDescription = s }
}

func until<T>(_ what: String, seconds: Double = 40, _ f: () async throws -> T?) async throws -> T {
    let end = Date(timeIntervalSinceNow: seconds)
    while Date() < end {
        if let v = try await f() { return v }
        try await Task.sleep(for: .milliseconds(100))
    }
    throw Missed("Never happened: \(what)")
}

/// The person in the browser: signs in on the server's page, and says yes to what it asks.
final class Person: NSObject, URLSessionDelegate, URLSessionTaskDelegate, @unchecked Sendable {
    let server: URL
    private(set) var back: URL?
    private lazy var web = URLSession(configuration: .ephemeral, delegate: self, delegateQueue: nil)
    init(server: URL) { self.server = server }

    func urlSession(_: URLSession, task _: URLSessionTask, willPerformHTTPRedirection _: HTTPURLResponse, newRequest r: URLRequest) async -> URLRequest? {
        if r.url?.scheme == "netspline" || r.url?.host() == "127.0.0.1" {
            back = r.url
            return nil
        }
        return r
    }

    // the server of the tests has a certificate of its own
    func urlSession(_: URLSession, didReceive c: URLAuthenticationChallenge) async -> (URLSession.AuthChallengeDisposition, URLCredential?) {
        guard let t = c.protectionSpace.serverTrust, c.protectionSpace.host == "localhost" else { return (.performDefaultHandling, nil) }
        return (.useCredential, URLCredential(trust: t))
    }

    @discardableResult
    func call(_ method: String, _ path: String, _ body: [String: Any]? = nil) async throws -> Any {
        var r = URLRequest(url: URL(string: path, relativeTo: server)!)
        r.httpMethod = method
        r.setValue("1", forHTTPHeaderField: "X-Burrow")
        if let body {
            r.httpBody = try JSONSerialization.data(withJSONObject: body)
            r.setValue("application/json", forHTTPHeaderField: "Content-Type")
        }
        let (d, x) = try await web.data(for: r)
        guard (x as! HTTPURLResponse).statusCode < 300 else { throw Missed("\(method) \(path): " + String(decoding: d, as: UTF8.self)) }
        return (try? JSONSerialization.jsonObject(with: d)) ?? [:]
    }

    /// What a page answers, and the same after sending it a form.
    func look(_ u: URL, _ form: [String: String]? = nil) async throws -> (code: Int, page: String) {
        var r = URLRequest(url: u)
        if let form {
            var c = URLComponents()
            c.queryItems = form.map { URLQueryItem(name: $0, value: $1) }
            (r.httpMethod, r.httpBody) = ("POST", Data((c.percentEncodedQuery ?? "").replacing("+", with: "%2B").utf8))
        }
        let (d, x) = try await web.data(for: r)
        return ((x as! HTTPURLResponse).statusCode, String(decoding: d, as: UTF8.self))
    }

    /// Proves an address on a link's page with the code that comes by mail. mail is where
    /// mail.py keeps it. False when none comes.
    func prove(_ email: String, at link: URL, mail: URL) async throws -> Bool {
        let box = mail.appending(path: email), before = (try? Data(contentsOf: box).count) ?? 0
        let door = URL(string: link.absoluteString + "/code")!
        let asked = try await look(door, ["email": email])
        guard asked.code == 200, asked.page.contains("name=\"code\"") else { throw Missed("No code is asked for: \(asked)") }
        for _ in 0..<30 {
            if let got = try? Data(contentsOf: box), got.count > before {
                let body = String(decoding: got.dropFirst(before), as: UTF8.self).replacing("\r", with: "").split(separator: "\n\n", maxSplits: 1).last ?? ""
                guard let code = body.firstMatch(of: /\b\d{6}\b/) else { throw Missed("No code in \(body)") }
                _ = try await look(door, ["email": email, "code": String(code.output)])
                return true
            }
            try await Task.sleep(for: .milliseconds(100))
        }
        return false
    }

    /// Follows a device's sign-in to its end and gives the link it came back with.
    func allow(_ page: URL) async throws -> URL {
        let (d, x) = try await web.data(from: page)
        let html = String(decoding: d, as: UTF8.self)
        guard let action = html.firstMatch(of: /action="([^"]*)"/)?.output.1 else { throw Missed("No question on \(x.url!): \(html.suffix(600))") }
        var form = URLComponents()
        form.queryItems = html.matches(of: /<input type="hidden" name="([^"]*)" value="([^"]*)"/).map { URLQueryItem(name: String($0.output.1), value: String($0.output.2)) }
        var r = URLRequest(url: URL(string: String(action), relativeTo: x.url)!)
        r.httpMethod = "POST"
        r.setValue(server.absoluteString.trimmingCharacters(in: ["/"]), forHTTPHeaderField: "Origin")
        r.httpBody = Data((form.percentEncodedQuery ?? "").utf8)
        let (d2, _) = try await web.data(for: r)
        guard let back else { throw Missed("The server didn’t send it back: " + String(decoding: d2, as: UTF8.self).suffix(600)) }
        return back
    }

    /// Lets the one device in that waits, by the digits it shows.
    func approve(_ digits: @Sendable () async throws -> String?) async throws {
        let id = try await until("a request on the server") { () -> String? in
            let s = try await call("GET", "/api/app/state") as? [String: Any]
            return ((s?["joins"] as? [[String: Any]])?.first)?["id"] as? String
        }
        try await call("POST", "/api/app/joins/\(id)/open", [:])
        let d = try await until("the digits", digits)
        try await call("POST", "/api/app/joins/\(id)/approve", ["code": d])
    }
}
