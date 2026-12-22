import XCTest
@testable import CardMasterLocalCore

private final class FakeEngine: AppleEngineBackend {
    var port = 4000
    var health: AppleHealthStatus = .healthy
    var events: [String] = []
    var stopFails = false
    var startFailure: Error?
    var returnZero = false
    func currentPort() -> Int { port }
    func healthStatus() -> AppleHealthStatus { health }
    func start(localhostOnly: Bool) throws -> Int {
        events.append("start:\(localhostOnly)")
        if let startFailure { throw startFailure }
        if returnZero { return 0 }
        port = 5000
        return port
    }
    func stop() throws {
        events.append("stop")
        if stopFails { throw NSError(domain: "test", code: 1) }
        port = 0
    }
}

private final class BlockingEngine: AppleEngineBackend {
    let enteredStart = DispatchSemaphore(value: 0)
    let releaseStart = DispatchSemaphore(value: 0)
    let stopped = DispatchSemaphore(value: 0)
    func currentPort() -> Int { 0 }
    func healthStatus() -> AppleHealthStatus { .dead }
    func start(localhostOnly: Bool) throws -> Int {
        enteredStart.signal()
        _ = releaseStart.wait(timeout: .now() + 5)
        return 5000
    }
    func stop() throws { stopped.signal() }
}

final class AppleEngineLifecycleTests: XCTestCase {
    func testUnknownHealthPreservesExistingServer() throws {
        let backend = FakeEngine()
        backend.health = .unknown
        let lifecycle = AppleEngineLifecycle(backend: backend)
        XCTAssertEqual(try lifecycle.start(localhostOnly: false), 4000)
        XCTAssertEqual(backend.events, [])
    }

    func testDeadServerIsStoppedBeforeReplacement() throws {
        let backend = FakeEngine()
        backend.health = .dead
        let lifecycle = AppleEngineLifecycle(backend: backend)
        XCTAssertEqual(try lifecycle.start(localhostOnly: true), 5000)
        XCTAssertEqual(backend.events, ["stop", "start:true"])
    }

    func testExplicitRestartStopsFirst() throws {
        let backend = FakeEngine()
        let lifecycle = AppleEngineLifecycle(backend: backend)
        XCTAssertEqual(try lifecycle.restart(localhostOnly: false), 5000)
        XCTAssertEqual(backend.events, ["stop", "start:false"])
    }

    func testFailedModeSwitchPreservesRequestedModeAndExplainsFailureOnRetry() throws {
        for zeroPort in [false, true] {
            let backend = FakeEngine()
            let lifecycle = AppleEngineLifecycle(backend: backend)
            if zeroPort {
                backend.returnZero = true
            } else {
                backend.startFailure = NSError(domain: "test", code: 2, userInfo: [
                    NSLocalizedDescriptionKey: "Synthetic switch failure"
                ])
            }
            XCTAssertThrowsError(try lifecycle.switchMode(localhostOnly: true))
            XCTAssertEqual(backend.port, 0)
            XCTAssertEqual(lifecycle.pendingMode, true)
            XCTAssertTrue(lifecycle.switchErrorMessage?.contains("switch") == true)
            XCTAssertTrue(lifecycle.switchErrorMessage?.contains(zeroPort ? "valid port" : "Synthetic switch failure") == true)
            backend.startFailure = nil
            backend.returnZero = false
            XCTAssertEqual(try lifecycle.resume(localhostOnly: false), 5000)
            XCTAssertEqual(backend.events, ["stop", "start:true", "stop", "start:true"])
            XCTAssertNil(lifecycle.pendingMode)
            XCTAssertNil(lifecycle.switchErrorMessage)
        }
    }

    func testFailedStopRetriesModeSwitchRatherThanReusingOldServer() throws {
        let backend = FakeEngine()
        let lifecycle = AppleEngineLifecycle(backend: backend)
        backend.stopFails = true
        XCTAssertThrowsError(try lifecycle.switchMode(localhostOnly: true))
        XCTAssertEqual(backend.port, 4000)
        XCTAssertNotNil(lifecycle.switchErrorMessage)
        backend.stopFails = false
        XCTAssertEqual(try lifecycle.resume(localhostOnly: false), 5000)
        XCTAssertEqual(backend.events, ["stop", "stop", "start:true"])
    }

    func testFailedModeSwitchCanRevertToPreviousMode() throws {
        for zeroPort in [false, true] {
            let backend = FakeEngine()
            let lifecycle = AppleEngineLifecycle(backend: backend)
            if zeroPort {
                backend.returnZero = true
            } else {
                backend.startFailure = NSError(domain: "test", code: 2)
            }
            XCTAssertThrowsError(try lifecycle.switchMode(localhostOnly: true))
            XCTAssertEqual(lifecycle.pendingMode, true)
            backend.returnZero = false
            backend.startFailure = nil

            XCTAssertEqual(try lifecycle.revertFailedModeSwitch(previousLocalhostOnly: false), 5000)
            XCTAssertEqual(backend.events, ["stop", "start:true", "stop", "start:false"])
            XCTAssertEqual(backend.port, 5000)
            XCTAssertNil(lifecycle.pendingMode)
            XCTAssertNil(lifecycle.switchErrorMessage)
        }
    }

    func testFailedRevertKeepsPreviousModePendingForRetry() throws {
        let backend = FakeEngine()
        let lifecycle = AppleEngineLifecycle(backend: backend)
        backend.stopFails = true
        XCTAssertThrowsError(try lifecycle.switchMode(localhostOnly: true))
        XCTAssertThrowsError(try lifecycle.revertFailedModeSwitch(previousLocalhostOnly: false))
        XCTAssertEqual(lifecycle.pendingMode, false)
        XCTAssertNotNil(lifecycle.switchErrorMessage)
        backend.stopFails = false
        XCTAssertEqual(try lifecycle.resume(localhostOnly: true), 5000)
        XCTAssertEqual(backend.events, ["stop", "stop", "stop", "start:false"])
        XCTAssertNil(lifecycle.pendingMode)
        XCTAssertNil(lifecycle.switchErrorMessage)
    }

    func testFailedStopDoesNotStartReplacement() {
        let backend = FakeEngine()
        backend.health = .dead
        backend.stopFails = true
        let lifecycle = AppleEngineLifecycle(backend: backend)
        XCTAssertThrowsError(try lifecycle.start(localhostOnly: false))
        XCTAssertEqual(backend.events, ["stop"])
    }

    func testStopWaitsUntilConcurrentStartFinishes() {
        let backend = BlockingEngine()
        let lifecycle = AppleEngineLifecycle(backend: backend)
        let attemptingStop = DispatchSemaphore(value: 0)
        let group = DispatchGroup()
        group.enter()
        DispatchQueue.global().async {
            _ = try? lifecycle.start(localhostOnly: false)
            group.leave()
        }
        XCTAssertEqual(backend.enteredStart.wait(timeout: .now() + 5), .success)
        group.enter()
        DispatchQueue.global().async {
            attemptingStop.signal()
            try? lifecycle.stop()
            group.leave()
        }
        XCTAssertEqual(attemptingStop.wait(timeout: .now() + 5), .success)
        XCTAssertEqual(backend.stopped.wait(timeout: .now() + 0.1), .timedOut)
        backend.releaseStart.signal()
        XCTAssertEqual(group.wait(timeout: .now() + 5), .success)
        XCTAssertEqual(backend.stopped.wait(timeout: .now() + 1), .success)
    }

    func testConfirmationIsRequiredEvenWhenCurrentlyIdle() {
        XCTAssertTrue(AppleEngineLifecycle.requiresRestartConfirmation(activeRooms: 0))
        XCTAssertTrue(AppleEngineLifecycle.requiresRestartConfirmation(activeRooms: 1))
        XCTAssertTrue(AppleEngineLifecycle.requiresRestartConfirmation(activeRooms: -1))
        XCTAssertTrue(AppleEngineLifecycle.requiresRestartConfirmation(activeRooms: nil))
    }

    func testTerminatedWebContentWaitsForAValidEngineAndReloadsOnce() {
        var recovery = AppleWebContentRecovery()
        XCTAssertNil(recovery.engineReady(port: 4000))
        recovery.request()
        recovery.request()
        XCTAssertNil(recovery.engineReady(port: 0))
        XCTAssertEqual(recovery.engineReady(port: 4000)?.absoluteString, "http://127.0.0.1:4000/")
        XCTAssertNil(recovery.engineReady(port: 4000))
    }

    func testTerminatedWebContentPreservesUnknownEngineAndReloads() throws {
        let backend = FakeEngine()
        backend.health = .unknown
        let lifecycle = AppleEngineLifecycle(backend: backend)
        var recovery = AppleWebContentRecovery()
        recovery.request()
        let port = try lifecycle.start(localhostOnly: false)
        XCTAssertEqual(backend.events, [])
        XCTAssertEqual(recovery.engineReady(port: port)?.absoluteString, "http://127.0.0.1:4000/")
    }

    func testTerminatedWebContentReplacesDeadEngineBeforeReload() throws {
        let backend = FakeEngine()
        backend.health = .dead
        let lifecycle = AppleEngineLifecycle(backend: backend)
        var recovery = AppleWebContentRecovery()
        recovery.request()
        let port = try lifecycle.start(localhostOnly: false)
        XCTAssertEqual(backend.events, ["stop", "start:false"])
        XCTAssertEqual(recovery.engineReady(port: port)?.absoluteString, "http://127.0.0.1:5000/")
    }

    func testWebContentRecoveryBelongsToEachView() {
        var first = AppleWebContentRecovery()
        var second = AppleWebContentRecovery()
        first.request()
        XCTAssertNil(second.engineReady(port: 4000))
        XCTAssertEqual(first.engineReady(port: 4000)?.absoluteString, "http://127.0.0.1:4000/")
        XCTAssertNil(first.engineReady(port: 4000))
    }

    func testCompletedNavigationCancelsPendingRecoveryForThatView() {
        var recovery = AppleWebContentRecovery()
        recovery.request()
        recovery.navigationSucceeded()
        XCTAssertNil(recovery.engineReady(port: 4000))
    }

    func testLocalNavigationFailuresHaveBoundedRetriesAndResetOnSuccess() {
        var recovery = AppleWebContentRecovery()
        let local = URL(string: "http://127.0.0.1:4000/")!
        XCTAssertFalse(recovery.shouldRetryAfterFailure(url: nil, localPort: 4000, cancelled: false))
        XCTAssertFalse(recovery.shouldRetryAfterFailure(url: URL(string: "https://example.com/")!, localPort: 4000, cancelled: false))
        XCTAssertFalse(recovery.shouldRetryAfterFailure(url: URL(string: "http://127.0.0.1:4001/")!, localPort: 4000, cancelled: false))
        XCTAssertFalse(recovery.shouldRetryAfterFailure(url: local, localPort: 4000, cancelled: true))
        XCTAssertTrue(recovery.shouldRetryAfterFailure(url: local, localPort: 4000, cancelled: false))
        XCTAssertTrue(recovery.shouldRetryAfterFailure(url: local, localPort: 4000, cancelled: false))
        XCTAssertFalse(recovery.shouldRetryAfterFailure(url: local, localPort: 4000, cancelled: false))
        recovery.navigationSucceeded()
        XCTAssertTrue(recovery.shouldRetryAfterFailure(url: local, localPort: 4000, cancelled: false))
    }

    func testExhaustedRetriesOfferManualRecoveryWithFreshBudget() {
        var recovery = AppleWebContentRecovery()
        let local = URL(string: "http://127.0.0.1:4000/")!
        XCTAssertTrue(recovery.shouldRetryAfterFailure(url: local, localPort: 4000, cancelled: false))
        XCTAssertTrue(recovery.shouldRetryAfterFailure(url: local, localPort: 4000, cancelled: false))
        XCTAssertFalse(recovery.loadFailed)
        XCTAssertFalse(recovery.shouldRetryAfterFailure(url: local, localPort: 4000, cancelled: false))
        XCTAssertTrue(recovery.loadFailed)
        recovery.manualRetry()
        XCTAssertFalse(recovery.loadFailed)
        XCTAssertTrue(recovery.isPending)
        XCTAssertEqual(recovery.engineReady(port: 4000)?.absoluteString, "http://127.0.0.1:4000/")
        XCTAssertTrue(recovery.shouldRetryAfterFailure(url: local, localPort: 4000, cancelled: false))
    }

    func testRepeatedEngineReplacementsExhaustWindowRecoveryBudget() throws {
        let backend = FakeEngine()
        let lifecycle = AppleEngineLifecycle(backend: backend)
        var recovery = AppleWebContentRecovery()
        for _ in 0..<2 {
            XCTAssertTrue(recovery.shouldRetryAfterWebContentTermination())
            backend.health = .dead
            recovery.request()
            let port = try lifecycle.start(localhostOnly: true)
            XCTAssertEqual(recovery.engineReady(port: port)?.port, 5000)
        }
        XCTAssertFalse(recovery.shouldRetryAfterWebContentTermination())
        XCTAssertTrue(recovery.loadFailed)
        recovery.manualRetry()
        XCTAssertTrue(recovery.shouldRetryAfterWebContentTermination())
    }

    func testNavigationFailuresAcrossEngineReplacementsExhaustSameBudget() throws {
        let backend = FakeEngine()
        let lifecycle = AppleEngineLifecycle(backend: backend)
        var recovery = AppleWebContentRecovery()
        var port = 4000
        for _ in 0..<2 {
            let url = AppleUrlRouter.startURL(port: port)
            XCTAssertTrue(recovery.shouldRetryAfterFailure(url: url, localPort: port, cancelled: false))
            backend.health = .dead
            recovery.request()
            port = try lifecycle.start(localhostOnly: true)
            XCTAssertEqual(recovery.engineReady(port: port)?.port, port)
        }
        XCTAssertFalse(recovery.shouldRetryAfterFailure(
            url: AppleUrlRouter.startURL(port: port), localPort: port, cancelled: false))
        XCTAssertTrue(recovery.loadFailed)
    }

    func testFailedEngineRecoveryOffersRetryAndSuccessClearsFailure() {
        var recovery = AppleWebContentRecovery()
        recovery.request()
        recovery.recoveryFailed()
        XCTAssertTrue(recovery.loadFailed)
        XCTAssertFalse(recovery.isPending)
        recovery.manualRetry()
        XCTAssertFalse(recovery.loadFailed)
        XCTAssertEqual(recovery.engineReady(port: 5000)?.absoluteString, "http://127.0.0.1:5000/")
        recovery.recoveryFailed()
        recovery.navigationSucceeded()
        XCTAssertFalse(recovery.loadFailed)
    }

    func testExternalRetryClearsFailureBeforeNextEngineURLLoads() {
        var recovery = AppleWebContentRecovery()
        recovery.recoveryFailed()
        XCTAssertTrue(recovery.loadFailed)

        recovery.clearFailure()
        XCTAssertFalse(recovery.loadFailed)
        XCTAssertFalse(recovery.isPending)
        recovery.request()
        XCTAssertEqual(recovery.engineReady(port: 5000)?.absoluteString, "http://127.0.0.1:5000/")
        XCTAssertTrue(recovery.shouldRetryAfterWebContentTermination())
    }

    func testLANURLJSONRejectsMalformedAndNonStringArrays() {
        XCTAssertEqual(AppleEngineLifecycle.parseLANURLsJSON("[\"http://192.168.1.3:5000/\"]"), ["http://192.168.1.3:5000/"])
        XCTAssertEqual(AppleEngineLifecycle.parseLANURLsJSON("bad"), [])
        XCTAssertEqual(AppleEngineLifecycle.parseLANURLsJSON("[1]"), [])
    }
}
