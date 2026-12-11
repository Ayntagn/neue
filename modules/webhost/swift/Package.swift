// swift-tools-version: 6.0
import PackageDescription

let package = Package(
    name: "Webhost",
    platforms: [.macOS(.v13)],
    products: [.library(name: "Webhost", type: .dynamic, targets: ["Webhost"])],
    dependencies: [],
    targets: [
        .target(
            name: "Webhost",
            linkerSettings: [
                .linkedFramework("AppKit"),
                .linkedFramework("WebKit"),
            ]
        ),
        .testTarget(name: "WebhostTests", dependencies: ["Webhost"]),
    ],
    swiftLanguageModes: [.v5]
)
