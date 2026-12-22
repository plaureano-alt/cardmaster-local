import Foundation
import SwiftUI
import Applebind
#if os(iOS)
import UIKit
#else
import AppKit
#endif

private final class NativeUpstreamTransportAdapter: NSObject, ApplebindUpstreamTransportProtocol {
    private let transport = AppleUpstreamTransport()

    func fetch(_ rawURL: String?, maxBytes: Int64) throws -> Data {
        try transport.fetch(rawURL: rawURL ?? "", maxBytes: maxBytes)
    }

    func fetchLeaderboard(_ wsURL: String?, game: String?) throws -> Data {
        try transport.fetchLeaderboard(wsURL: wsURL ?? "", game: game ?? "")
    }
}

private final class BindBackend: AppleEngineBackend {
    let cacheDirectory: String
    private let transport = NativeUpstreamTransportAdapter()

    init(cacheDirectory: String) { self.cacheDirectory = cacheDirectory }
    func currentPort() -> Int { Int(ApplebindPort()) }
    func healthStatus() -> AppleHealthStatus {
        AppleHealthStatus(rawValue: ApplebindHealthStatus()) ?? .unknown
    }
    func start(localhostOnly: Bool) throws -> Int {
        var port: Int = 0
        var error: NSError?
        guard ApplebindStartWithTransport(cacheDirectory, localhostOnly, transport, &port, &error) else {
            throw error ?? NSError(domain: "CardMasterLocal", code: 2, userInfo: [NSLocalizedDescriptionKey: "The server could not start."])
        }
        return port
    }
    func stop() throws {
        var error: NSError?
        guard ApplebindStop(&error) else {
            throw error ?? NSError(domain: "CardMasterLocal", code: 3, userInfo: [NSLocalizedDescriptionKey: "The server could not stop."])
        }
    }
}

final class AppleEngineService: ObservableObject {
    @Published private(set) var port = 0
    @Published private(set) var instanceID = ""
    @Published private(set) var localhostOnly: Bool
    @Published private(set) var busy = false
    @Published private(set) var startFailed = false
    @Published private(set) var failureDetail: String?
    @Published private(set) var canRevertFailedModeSwitch = false
    @Published var confirmRestart = false
    @Published var errorMessage: String?
    private let queue = DispatchQueue(label: "com.plaureano.cardmaster.engine")
    private let backend: BindBackend
    private let lifecycle: AppleEngineLifecycle
    private let defaults: UserDefaults
    private var desiredMode: Bool?
    private var previousLocalhostOnly: Bool?
    private var recoveryWaiters: [(Int?) -> Void] = []
    #if os(macOS)
    private var activity: NSObjectProtocol?
    private var terminationObserver: NSObjectProtocol?
    #endif

    init(defaults: UserDefaults = .standard) {
        self.defaults = defaults
        localhostOnly = defaults.bool(forKey: "localhostOnly")
        let dir = FileManager.default.urls(for: .cachesDirectory, in: .userDomainMask)[0]
            .appendingPathComponent("CardMasterLocal", isDirectory: true)
        backend = BindBackend(cacheDirectory: dir.path)
        lifecycle = AppleEngineLifecycle(backend: backend)
        #if os(macOS)
        terminationObserver = NotificationCenter.default.addObserver(
            forName: NSApplication.willTerminateNotification, object: nil, queue: .main
        ) { [weak self] _ in self?.stopForTermination() }
        #endif
    }

    func resume() {
        guard !busy, !confirmRestart else { return }
        busy = true
        startFailed = false
        let mode = localhostOnly
        queue.async {
            do {
                let resumedMode = self.lifecycle.pendingMode ?? mode
                let newPort = try self.lifecycle.resume(localhostOnly: mode)
                let instanceID = ApplebindInstanceID()
                ApplebindRefreshLAN()
                DispatchQueue.main.async {
                    self.localhostOnly = resumedMode
                    self.defaults.set(resumedMode, forKey: "localhostOnly")
                    self.instanceID = instanceID
                    self.port = newPort
                    self.busy = false
                    self.startFailed = false
                    self.failureDetail = nil
                    self.errorMessage = nil
                    self.canRevertFailedModeSwitch = false
                    self.previousLocalhostOnly = nil
                    self.keepAwake()
                    self.completeRecoveries(port: newPort)
                }
            } catch {
                let port = Int(ApplebindPort())
                let switchError = self.lifecycle.switchErrorMessage
                let message = switchError ?? error.localizedDescription
                DispatchQueue.main.async {
                    self.port = port
                    self.busy = false
                    self.startFailed = port == 0
                    self.failureDetail = message
                    self.keepAwake()
                    if switchError != nil || (port > 0 && self.recoveryWaiters.isEmpty) {
                        self.errorMessage = message
                    }
                    self.completeRecoveries(port: nil)
                }
            }
        }
    }

    func requestModeChange(_ mode: Bool) {
        guard !busy, !confirmRestart, mode != localhostOnly else { return }
        desiredMode = mode
        confirmRestart = AppleEngineLifecycle.requiresRestartConfirmation(activeRooms: nil)
    }

    func cancelModeChange() {
        desiredMode = nil
        confirmRestart = false
        if !recoveryWaiters.isEmpty { resume() }
    }

    func confirmModeChange() {
        guard let mode = desiredMode, !busy else { return }
        desiredMode = nil
        confirmRestart = false
        if canRevertFailedModeSwitch, mode == previousLocalhostOnly {
            revertFailedModeSwitch()
            return
        }
        previousLocalhostOnly = localhostOnly
        performModeSwitch(mode, reverting: false)
    }

    func revertFailedModeSwitch() {
        guard !busy, canRevertFailedModeSwitch, let mode = previousLocalhostOnly else { return }
        performModeSwitch(mode, reverting: true)
    }

    private func performModeSwitch(_ mode: Bool, reverting: Bool) {
        busy = true
        // Persist the confirmed intent even if the restart fails or the app quits.
        localhostOnly = mode
        defaults.set(mode, forKey: "localhostOnly")
        errorMessage = nil
        queue.async {
            do {
                let newPort = try reverting
                    ? self.lifecycle.revertFailedModeSwitch(previousLocalhostOnly: mode)
                    : self.lifecycle.switchMode(localhostOnly: mode)
                let instanceID = ApplebindInstanceID()
                DispatchQueue.main.async {
                    self.localhostOnly = mode
                    self.defaults.set(mode, forKey: "localhostOnly")
                    self.instanceID = instanceID
                    self.port = newPort
                    self.busy = false
                    self.startFailed = false
                    self.failureDetail = nil
                    self.errorMessage = nil
                    self.canRevertFailedModeSwitch = false
                    self.previousLocalhostOnly = nil
                    self.keepAwake()
                    self.completeRecoveries(port: newPort)
                }
            } catch {
                let port = Int(ApplebindPort())
                let message = self.lifecycle.switchErrorMessage ?? error.localizedDescription
                DispatchQueue.main.async {
                    self.port = port
                    self.busy = false
                    self.startFailed = port == 0
                    self.failureDetail = message
                    self.canRevertFailedModeSwitch = true
                    self.keepAwake()
                    self.errorMessage = message
                    self.completeRecoveries(port: nil)
                }
            }
        }
    }

    func ensureHealthyOrRestart(completion: @escaping (Int?) -> Void) {
        recoveryWaiters.append(completion)
        resume()
    }

    private func completeRecoveries(port: Int?) {
        let waiters = recoveryWaiters
        recoveryWaiters.removeAll()
        waiters.forEach { $0(port) }
    }

    private func keepAwake() {
        #if os(iOS)
        UIApplication.shared.isIdleTimerDisabled = port > 0
        #else
        if activity == nil && port > 0 {
            activity = ProcessInfo.processInfo.beginActivity(options: [.userInitiated, .idleSystemSleepDisabled], reason: "Host local games")
        } else if port == 0, let activity {
            ProcessInfo.processInfo.endActivity(activity)
            self.activity = nil
        }
        #endif
    }

    #if os(macOS)
    private func stopForTermination() {
        queue.sync { try? lifecycle.stop() }
        if let activity { ProcessInfo.processInfo.endActivity(activity) }
        activity = nil
    }
    #endif
}
