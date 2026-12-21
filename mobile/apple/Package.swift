// swift-tools-version: 5.9
import PackageDescription

let package = Package(
    name: "CardMasterLocalCore",
    platforms: [.iOS("18.0"), .macOS(.v13)],
    products: [.library(name: "CardMasterLocalCore", targets: ["CardMasterLocalCore"])],
    targets: [
        .target(name: "CardMasterLocalCore"),
        .testTarget(name: "CardMasterLocalCoreTests", dependencies: ["CardMasterLocalCore"])
    ]
)
