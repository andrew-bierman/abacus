// swift-tools-version: 6.0
import PackageDescription

let package = Package(
    name: "AbacusMac",
    platforms: [.macOS(.v15), .iOS(.v18)],
    products: [
        .library(name: "AbacusKit", targets: ["AbacusKit"]),
        .library(name: "AbacusUI", targets: ["AbacusUI"]),
        .executable(name: "AbacusMac", targets: ["AbacusMac"]),
    ],
    dependencies: [
        // Self-update. Only the app shell links it; the libraries and their tests stay free of it.
        .package(url: "https://github.com/sparkle-project/Sparkle", from: "2.10.1"),
    ],
    targets: [
        // Codable models, CLI runner, error mapping, async client. No UI imports.
        .target(name: "AbacusKit"),
        // SwiftUI views and @Observable view models.
        .target(name: "AbacusUI", dependencies: ["AbacusKit"]),
        // Thin @main shell.
        .executableTarget(name: "AbacusMac", dependencies: ["AbacusUI", "AbacusKit", .product(name: "Sparkle", package: "Sparkle")]),
        // Test doubles: transcript replayer and an in-memory transport. Not a product.
        .target(name: "AbacusTestSupport", dependencies: ["AbacusKit"]),
        .testTarget(
            name: "AbacusKitTests",
            dependencies: ["AbacusKit", "AbacusTestSupport"],
            resources: [.copy("Fixtures")]
        ),
        .testTarget(name: "AbacusUITests", dependencies: ["AbacusMac", "AbacusUI", "AbacusKit", "AbacusTestSupport"]),
    ]
)
