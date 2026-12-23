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
        .defaultSize(width: 1120, height: 780)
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
    @StateObject private var navState = WebViewNavigationState()
    #if os(iOS)
    @Environment(\.verticalSizeClass) private var verticalSizeClass
    #endif

    var body: some View {
        VStack(spacing: 0) {
            #if os(iOS)
            let compact = verticalSizeClass == .compact
            HStack {
                if navState.isViewingOnline {
                    Button(action: navState.requestBackToLocal) {
                        Label("Back to Local", systemImage: "chevron.left")
                            .font((compact ? Font.caption : Font.subheadline).weight(.semibold))
                            .padding(.horizontal, compact ? 10 : 14)
                            .padding(.vertical, compact ? 4 : 8)
                            .background(.thinMaterial, in: Capsule())
                    }
                    .padding(.leading, 12)
                }
                Spacer()
                Menu {
                    Toggle("Localhost-Only Mode (Disable LAN)", isOn: Binding(
                        get: { engine.localhostOnly },
                        set: { engine.requestModeChange($0) }
                    ))
                    .disabled(engine.busy)
                } label: {
                    Image(systemName: "network")
                        .font(compact ? .footnote : .body)
                        .padding(.horizontal, 12)
                        .padding(.vertical, compact ? 4 : 12)
                        .accessibilityLabel("Network")
                }
            }
            #endif
            if engine.port > 0 {
                ZStack {
                    LocalWebView(port: engine.port, engine: engine, loadFailed: $loadFailed,
                                 retryGeneration: retryGeneration, recovery: recovery, navState: navState)
                    if loadFailed {
                        RetryCard {
                            loadFailed = false
                            retryGeneration += 1
                        }
                    } else if navState.onlineLoadFailed {
                        RetryCard(message: "Could not connect to CardMaster Online") {
                            navState.requestOnlineRetry()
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
        #if os(macOS)
        .toolbar {
            ToolbarItem {
                if navState.isViewingOnline {
                    Button("Back to Local", action: navState.requestBackToLocal)
                }
            }
        }
        #endif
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
