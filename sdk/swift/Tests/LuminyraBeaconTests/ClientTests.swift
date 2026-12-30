import Foundation
#if canImport(FoundationNetworking)
import FoundationNetworking
#endif
import Testing
import LuminyraBeacon

private let base = URL(string: "https://gateway.test/api/")!

@Test func requestBinding() async throws {
    let client = try BeaconClient(baseURL: base, accessToken: { "user" }, transport: { request in
        #expect(request.httpMethod == "POST")
        #expect(request.url?.absoluteString == base.absoluteString + "beacon/v1/events")
        #expect(request.value(forHTTPHeaderField: "Authorization") == nil)
        let sent = try #require(request.httpBody)
        let object = try JSONSerialization.jsonObject(with: sent) as? NSDictionary
        let expected = try JSONSerialization.jsonObject(with: Data(#"{"touch":"abc","event":"open"}"#.utf8)) as? NSDictionary
        #expect(object == expected)
        return (Data(#""#.utf8), HTTPURLResponse(url: base, statusCode: 200, httpVersion: nil, headerFields: nil)!)
    })
    _ = try await client.track(.init(touch: "abc", event: "open"))
}

@Test func rejectsUnsafeCredentials() async throws {
    #expect(throws: Beacon.ClientError.self) {
        _ = try BeaconClient(baseURL: URL(string: "http://example.test/")!, accessToken: { nil })
    }
    for token in ["", "sk_x", "till_sk_x", "ward_sk_x", "parley_sk_x", "berth_enroll_x", "my-app_enroll_x", "Bearer bad", "x\r\ny"] {
        let client = try BeaconClient(baseURL: base, accessToken: { token }, transport: { _ in
            Issue.record("Unexpected network call")
            throw CancellationError()
        })
        await #expect(throws: Beacon.ClientError.self) {
            _ = try await client.forget()
        }
    }
}

@Test func errorDetails() async throws {
    let client = try BeaconClient(baseURL: base, accessToken: { "user" }, transport: { _ in
        let response = HTTPURLResponse(url: base, statusCode: 429, httpVersion: nil, headerFields: ["Retry-After": "7"])!
        return (Data(#"{"details":[{"reason":"RATE_LIMITED"}]}"#.utf8), response)
    })
    do {
        _ = try await client.track(.init(touch: "abc", event: "open"))
        Issue.record("Expected HTTP error")
    } catch let error as Beacon.HTTPError {
        #expect(error.code == "RATE_LIMITED")
        #expect(error.status == 429)
        #expect(error.retryAfter == "7")
    }
}

@Test func consentBoundAttributionAndWithdrawal() async throws {
    let client = try BeaconClient(baseURL: base, accessToken: { "user" }, transport: { request in
        if request.url?.path.hasSuffix("/events") == true {
            let event = try JSONDecoder().decode(Beacon.Event.self, from: request.httpBody!)
            #expect(event.touch == "abcdefghijklmnopqrstuv")
            #expect(event.platform == "ios")
        } else {
            #expect(request.url?.path.hasSuffix("/forget") == true)
        }
        return (Data(), HTTPURLResponse(url: base, statusCode: 200, httpVersion: nil, headerFields: nil)!)
    })
    let attribution = try BeaconAttribution(client: client, destination: base)
    let url = URL(string: base.absoluteString + "?bc=abcdefghijklmnopqrstuv")!
    #expect(try await !attribution.capture(url))
    await #expect(throws: Beacon.AttributionError.self) { try await attribution.bind() }
    await attribution.setConsent(true)
    #expect(try await !attribution.capture(URL(string: url.absoluteString + "&bc=a")!))
    #expect(try await !attribution.capture(URL(string: "https://other.test/?bc=abcdefghijklmnopqrstuv")!))
    #expect(try await attribution.capture(url))
    try await attribution.track("open", platform: "ios")
    let cache = try #require(await attribution.snapshot())
    try await attribution.forget()
    #expect(await attribution.snapshot() == nil)
    #expect(await !attribution.restore(cache))
    let expired = try BeaconAttribution(client: client, destination: base, ttl: 10,
                                        now: { cache.capturedAt.addingTimeInterval(10) })
    await expired.setConsent(true)
    #expect(await !expired.restore(cache))
}
