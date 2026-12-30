extension Beacon {
    public struct Event: Codable, Sendable {
        public var touch: String
        public var event: String
        public var platform: String?

        public init(
            touch: String,
            event: String,
            platform: String? = nil
        ) {
            self.touch = touch
            self.event = event
            self.platform = platform
        }
    }

    public struct ShareLink: Codable, Sendable {
        public var code: String
        public var url: String

        public init(
            code: String,
            url: String
        ) {
            self.code = code
            self.url = url
        }
    }
}
