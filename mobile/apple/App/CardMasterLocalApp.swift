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
                RetryCard(message: engine.failureDetail ?? "Could not connect to local server") {
                    recovery.state.manualRetry()
                    loadFailed = false
                    engine.resume()
                }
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
            Button("Retry") { engine.errorMessage = nil; engine.resume() }
        } message: {
            Text(engine.errorMessage ?? "")
        }
    }
}

private struct RetryCard: View {
    var message = "Could not connect to local server"
    let retry: () -> Void

    var body: some View {
        VStack(spacing: 12) {
            Text(message)
            Button("Retry", action: retry)
        }
        .padding(24)
        .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 16))
        .shadow(radius: 8)
    }
}
