// swift-tools-version: 6.0

import PackageDescription

let package = Package(
    name: "AbacusSwiftUI",
    platforms: [
        .macOS(.v14)
    ],
    products: [
        .library(
            name: "AbacusClient",
            targets: ["AbacusClient"]
        ),
        .executable(
            name: "AbacusApp",
            targets: ["AbacusApp"]
        )
    ],
    targets: [
        .target(
            name: "AbacusClient"
        ),
        .executableTarget(
            name: "AbacusApp",
            dependencies: ["AbacusClient"]
        ),
        .testTarget(
            name: "AbacusClientTests",
            dependencies: ["AbacusClient"]
        )
    ]
)
