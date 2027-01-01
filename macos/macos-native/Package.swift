// swift-tools-version: 5.9
import PackageDescription

let package = Package(
    name: "XEHNNative",
    platforms: [
        .macOS(.v13)
    ],
    products: [
        .executable(name: "XEHNNative", targets: ["XEHNNative"])
    ],
    targets: [
        .executableTarget(
            name: "XEHNNative",
            path: "Sources/XEHNNative"
        )
    ]
)
