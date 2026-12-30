import Foundation

extension BeaconClient {
    public func redirectURL(code: String) throws -> URL {
        try endpoint("/r/" + segment(code))
    }

    public func track(_ event: Beacon.Event) async throws {
        _ = try await raw("POST", "/beacon/v1/events", event, auth: .none)
    }

    public func share(code: String) async throws -> Beacon.ShareLink {
        try await request("POST", "/beacon/v1/share", ["code": code])
    }

    public func bind(touch: String) async throws {
        _ = try await raw("POST", "/beacon/v1/bind", ["touch": touch])
    }

    public func forget() async throws {
        _ = try await raw("POST", "/beacon/v1/forget")
    }
}
