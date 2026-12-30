// swift-tools-version: 6.2
import PackageDescription

// SwiftPM 支持从仓库根目录或 sdk/swift 引用同一份清单。
let swift = Context.packageDirectory.hasSuffix("/sdk/swift") ? "" : "sdk/swift/"

let package = Package(
    name: "LuminyraBeacon",
    platforms: [.iOS(.v16), .macCatalyst(.v16), .macOS(.v13)],
    products: [.library(name: "LuminyraBeacon", targets: ["LuminyraBeacon"])],
    targets: [
        .target(name: "LuminyraBeacon", path: swift + "Sources/LuminyraBeacon"),
        .testTarget(name: "LuminyraBeaconTests", dependencies: ["LuminyraBeacon"],
                    path: swift + "Tests/LuminyraBeaconTests"),
    ],
    swiftLanguageModes: [.v6]
)
