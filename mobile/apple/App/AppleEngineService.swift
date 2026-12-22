import Foundation
import SwiftUI
import Applebind
#if os(iOS)
import UIKit
#else
import AppKit
#endif

private final class BindBackend: AppleEngineBackend {
    let cacheDirectory: String

    init(cacheDirectory: String) { self.cacheDirectory = cacheDirectory }
    func currentPort() -> Int { Int(ApplebindPort()) }
    func healthStatus() -> AppleHealthStatus {
        AppleHealthStatus(rawValue: ApplebindHealthStatus()) ?? .unknown
    }
    func start(localhostOnly: Bool) throws -> Int {
        var port: Int = 0
        var error: NSError?
        guard ApplebindStart(cacheDirectory, localhostOnly, &port, &error) else {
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
    @Published var confirmRestart = false
    @Published var errorMessage: String?
    private let queue = DispatchQueue(label: "com.plaureano.cardmaster.engine")
    private let backend: BindBackend
    private let lifecycle: AppleEngineLifecycle
    private let defaults: UserDefaults
    private var desiredMode: Bool?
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
                let newPort = try self.lifecycle.start(localhostOnly: mode)
                let instanceID = ApplebindInstanceID()
                ApplebindRefreshLAN()
                DispatchQueue.main.async {
                    self.instanceID = instanceID
                    self.port = newPort
                    self.busy = false
                    self.startFailed = false
                    self.keepAwake()
                    self.completeRecoveries(port: newPort)
                }
            } catch {
                let port = Int(ApplebindPort())
                DispatchQueue.main.async {
                    self.port = port
                    self.busy = false
                    self.startFailed = port == 0
                    self.keepAwake()
                    if port > 0 && self.recoveryWaiters.isEmpty {
                        self.errorMessage = error.localizedDescription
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
        busy = true
        queue.async {
            do {
                let newPort = try self.lifecycle.restart(localhostOnly: mode)
                let instanceID = ApplebindInstanceID()
                DispatchQueue.main.async {
                    self.localhostOnly = mode
                    self.defaults.set(mode, forKey: "localhostOnly")
                    self.instanceID = instanceID
                    self.port = newPort
                    self.busy = false
                    self.startFailed = false
                    self.keepAwake()
                    self.completeRecoveries(port: newPort)
                }
            } catch {
                let port = Int(ApplebindPort())
                DispatchQueue.main.async {
                    self.port = port
                    self.busy = false
                    self.startFailed = port == 0
                    self.keepAwake()
                    if port > 0 && self.recoveryWaiters.isEmpty {
                        self.errorMessage = error.localizedDescription
                    }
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
