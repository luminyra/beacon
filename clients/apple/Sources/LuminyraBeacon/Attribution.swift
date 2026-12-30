import Foundation

extension Beacon {
    public struct Attribution: Codable, Sendable {
        public let destination: URL
        public let touch: String
        public let capturedAt: Date
    }

    public enum AttributionError: Error { case consentRequired, noTouch }
}

/// Scope one instance to one destination and account. Consent is never restored from a cache.
public actor BeaconAttribution {
    private let client: BeaconClient
    private let destination: URL
    private let ttl: TimeInterval
    private let now: @Sendable () -> Date
    private var allowed = false
    private var cached: Beacon.Attribution?
    private var inFlight: [UUID: @Sendable () -> Void] = [:]

    public init(client: BeaconClient, destination: URL, ttl: TimeInterval = 30 * 86400,
                now: @escaping @Sendable () -> Date = { Date() }) throws {
        try validateURL(destination)
        guard destination.query == nil, ttl > 0, ttl <= 30 * 86400 else { throw Beacon.ClientError.invalidInput }
        self.client = client
        self.destination = destination
        self.ttl = ttl
        self.now = now
    }

    public func setConsent(_ granted: Bool) {
        allowed = granted
        if !granted {
            cached = nil
            for cancel in inFlight.values { cancel() }
        }
    }

    @discardableResult
    public func capture(_ url: URL) throws -> Bool {
        guard allowed else { return false }
        try validateURL(url)
        guard var parts = URLComponents(url: url, resolvingAgainstBaseURL: true) else { return false }
        let tokens = parts.queryItems?.filter { $0.name == "bc" }
        parts.query = nil
        guard parts.url == destination, tokens?.count == 1, let token = tokens?.first?.value,
              valid(token) else { return false }
        cached = .init(destination: destination, touch: token, capturedAt: now())
        return true
    }

    @discardableResult
    public func restore(_ value: Beacon.Attribution) -> Bool {
        guard allowed, value.destination == destination, valid(value.touch), fresh(value),
              cached == nil || value.capturedAt > cached!.capturedAt else { return false }
        cached = value
        return true
    }

    public func snapshot() -> Beacon.Attribution? {
        if let value = cached, !fresh(value) { cached = nil }
        return cached
    }

    public func track(_ event: String, platform: String) async throws {
        let touch = try currentTouch()
        try await gated { try await $0.track(.init(touch: touch, event: event, platform: platform)) }
    }

    public func bind() async throws {
        let touch = try currentTouch()
        try await gated { try await $0.bind(touch: touch) }
    }

    public func share(code: String) async throws -> Beacon.ShareLink {
        try await gated { try await $0.share(code: code) }
    }

    public func forget() async throws {
        setConsent(false)
        try await client.forget()
    }

    private func gated<T: Sendable>(_ operation: @escaping @Sendable (BeaconClient) async throws -> T) async throws -> T {
        guard allowed else { throw Beacon.AttributionError.consentRequired }
        try Task.checkCancellation()
        let id = UUID()
        let work = Task { [client] in
            try Task.checkCancellation()
            return try await operation(client)
        }
        inFlight[id] = { work.cancel() }
        defer { inFlight[id] = nil }
        let result = try await withTaskCancellationHandler {
            try await work.value
        } onCancel: { work.cancel() }
        guard !work.isCancelled else { throw CancellationError() }
        return result
    }

    private func currentTouch() throws -> String {
        guard allowed else { throw Beacon.AttributionError.consentRequired }
        guard let touch = snapshot()?.touch else { throw Beacon.AttributionError.noTouch }
        return touch
    }

    private func fresh(_ value: Beacon.Attribution) -> Bool {
        let age = now().timeIntervalSince(value.capturedAt)
        return age >= 0 && age < ttl
    }

    private func valid(_ token: String) -> Bool {
        token.utf8.count == 22 && token.range(of: "^[A-Za-z0-9_-]{22}$", options: .regularExpression) != nil
    }
}
