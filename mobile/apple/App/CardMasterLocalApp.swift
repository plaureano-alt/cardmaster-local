import SwiftUI

@main
struct CardMasterLocalApp: App {
    @StateObject private var engine = AppleEngineService()
    @Environment(\.scenePhase) private var scenePhase

    var body: some Scene {
        WindowGroup {
            ContentView(engine: engine)
                .onAppear { engine.resume() }
                #if os(iOS)
                .onChange(of: scenePhase) {
                    if scenePhase == .active { engine.resume() }
                }
                #else
                .onChange(of: scenePhase) { phase in
                    if phase == .active { engine.resume() }
                }
                #endif
        }
        #if os(macOS)
        .commands {
            CommandMenu("Network") {
                Toggle("Localhost-Only Mode (Disable LAN)", isOn: Binding(
                    get: { engine.localhostOnly },
                    set: { engine.requestModeChange($0) }
                ))
                .disabled(engine.busy)
            }
        }
        #endif
    }
}

private struct ContentView: View {
    @ObservedObject var engine: AppleEngineService
    @State private var loadFailed = false
    @State private var retryGeneration = 0
    @StateObject private var recovery = WebViewRecovery()

    var body: some View {
        VStack(spacing: 0) {
            #if os(iOS)
            HStack {
                Spacer()
                Menu {
                    Toggle("Localhost-Only Mode (Disable LAN)", isOn: Binding(
                        get: { engine.localhostOnly },
                        set: { engine.requestModeChange($0) }
                    ))
                    .disabled(engine.busy)
                } label: {
                    Image(systemName: "network")
                        .padding(12)
                        .accessibilityLabel("Network")
                }
            }
            #endif
            if engine.port > 0 {
                ZStack {
                    LocalWebView(port: engine.port, engine: engine, loadFailed: $loadFailed,
                                 retryGeneration: retryGeneration, recovery: recovery)
                    if loadFailed {
                        RetryCard {
                            loadFailed = false
                            retryGeneration += 1
                        }
                    }
                }
            } else if engine.startFailed {
                RetryCard(
                    message: engine.failureDetail ?? "Could not connect to local server",
                    revert: engine.canRevertFailedModeSwitch ? { revertModeSwitch() } : nil,
                    retry: { retryEngine() }
                )
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                ProgressView("Starting CardMaster Local…")
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            }
        }
        .alert("Restart the local server?", isPresented: $engine.confirmRestart) {
            Button("Cancel", role: .cancel) { engine.cancelModeChange() }
            Button("Restart & Switch", role: .destructive) { engine.confirmModeChange() }
        } message: {
            Text("Switching network mode restarts the local server and ends any active games.")
        }
        .alert("Server Error", isPresented: Binding(
            get: { engine.errorMessage != nil },
            set: { if !$0 { engine.errorMessage = nil } }
        )) {
            Button("OK") { engine.errorMessage = nil }
            Button("Retry") { retryEngine() }
            if engine.canRevertFailedModeSwitch {
                Button("Revert") { revertModeSwitch() }
            }
        } message: {
            Text(engine.errorMessage ?? "")
        }
        #if os(iOS)
        .onChange(of: engine.port) {
            if engine.port > 0 { clearFailedRecovery() }
        }
        .onChange(of: engine.instanceID) {
            if engine.port > 0 { clearFailedRecovery() }
        }
        #else
        .onChange(of: engine.port) { port in
            if port > 0 { clearFailedRecovery() }
        }
        .onChange(of: engine.instanceID) { _ in
            if engine.port > 0 { clearFailedRecovery() }
        }
        #endif
    }

    private func clearFailedRecovery() {
        guard recovery.state.loadFailed else { return }
        recovery.state.clearFailure()
        loadFailed = false
    }

    private func retryEngine() {
        recovery.state.clearFailure()
        loadFailed = false
        if engine.port > 0 { retryGeneration += 1 }
        engine.errorMessage = nil
        engine.resume()
    }

    private func revertModeSwitch() {
        recovery.state.clearFailure()
        loadFailed = false
        if engine.port > 0 { retryGeneration += 1 }
        engine.errorMessage = nil
        engine.revertFailedModeSwitch()
    }
}

private struct RetryCard: View {
    var message = "Could not connect to local server"
    var revert: (() -> Void)? = nil
    let retry: () -> Void

    var body: some View {
        VStack(spacing: 12) {
            Text(message)
            Button("Retry", action: retry)
            if let revert {
                Button("Revert", action: revert)
            }
        }
        .padding(24)
        .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 16))
        .shadow(radius: 8)
    }
}
