// swift-tools-version: 6.0
import PackageDescription

let package = Package(
    name: "AbacusMac",
    platforms: [.macOS(.v15)],
    products: [
        .library(name: "AbacusKit", targets: ["AbacusKit"]),
        .library(name: "AbacusUI", targets: ["AbacusUI"]),
        .executable(name: "AbacusMac", targets: ["AbacusMac"]),
    ],
    targets: [
        // Codable models, CLI runner, error mapping, async client. No UI imports.
        .target(name: "AbacusKit"),
        // SwiftUI views and @Observable view models.
        .target(name: "AbacusUI", dependencies: ["AbacusKit"]),
        // Thin @main shell.
        .executableTarget(name: "AbacusMac", dependencies: ["AbacusUI", "AbacusKit"]),
        // Test doubles: transcript replayer and an in-memory transport. Not a product.
        .target(name: "AbacusTestSupport", dependencies: ["AbacusKit"]),
        .testTarget(
            name: "AbacusKitTests",
            dependencies: ["AbacusKit", "AbacusTestSupport"],
            resources: [.copy("Fixtures")]
        ),
        .testTarget(name: "AbacusUITests", dependencies: ["AbacusUI", "AbacusKit", "AbacusTestSupport"]),
    ]
)
