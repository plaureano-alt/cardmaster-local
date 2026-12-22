import XCTest
@testable import CardMasterLocalCore

final class AppleUrlRouterTests: XCTestCase {
    func testStartURLAndLocalNavigation() {
        XCTAssertEqual(AppleUrlRouter.startURL(port: 1234).absoluteString, "http://127.0.0.1:1234/")
        XCTAssertFalse(AppleUrlRouter.shouldOpenExternally(url: URL(string: "http://127.0.0.1:1234/a")!, localPort: 1234))
        XCTAssertFalse(AppleUrlRouter.shouldOpenExternally(url: URL(string: "about:blank")!, localPort: 1234))
    }

    func testExternalHTTPDoesNotTrustDifferentHostOrPort() {
        for value in ["https://plaureano.com/", "http://127.0.0.1:4321/", "https://127.0.0.1:1234/", "http://localhost:1234/"] {
            XCTAssertTrue(AppleUrlRouter.shouldOpenExternally(url: URL(string: value)!, localPort: 1234), value)
        }
        XCTAssertFalse(AppleUrlRouter.shouldOpenExternally(url: URL(string: "mailto:test@example.com")!, localPort: 1234))
    }

    func testTrustedSiteStaysInWebView() {
        let url = URL(string: "https://cardmaster.plaureano.com/?client=app")!
        XCTAssertFalse(AppleUrlRouter.shouldOpenExternally(url: url, localPort: 1234))
    }

    func testTrustedDestinationsStayInWebView() {
        let callback = URL(string: "https://cardmaster.plaureano.com")!
            .appendingPathComponent("api").appendingPathComponent("auth")
            .appendingPathComponent("apple").appendingPathComponent("callback")
        let urls = [
            URL(string: "https://cardmaster.plaureano.com/?client=app")!,
            callback,
            URL(string: "https://appleid.apple.com/auth/authorize")!,
            URL(string: "HTTPS://CARDMASTER.PLAUREANO.COM:443/")!
        ]
        for url in urls {
            XCTAssertTrue(AppleUrlRouter.isOnlineURL(url), url.absoluteString)
            XCTAssertFalse(AppleUrlRouter.shouldOpenExternally(url: url, localPort: 1234), url.absoluteString)
            XCTAssertTrue(AppleUrlRouter.isViewingOnline(url: url, localPort: 1234))
        }
    }

    func testUntrustedDestinationsOpenExternally() {
        for value in [
            "https://plaureano.com/cardmaster/en/",
            "http://cardmaster.plaureano.com/",
            "https://cardmaster.plaureano.com.evil.example/",
            "https://user@cardmaster.plaureano.com/",
            "https://user:password@appleid.apple.com/",
            "https://cardmaster.plaureano.com:444/",
            "https://appleid.apple.com.evil.example/",
            "http://user@127.0.0.1:1234/"
        ] {
            let url = URL(string: value)!
            XCTAssertFalse(AppleUrlRouter.isOnlineURL(url), value)
            XCTAssertTrue(AppleUrlRouter.shouldOpenExternally(url: url, localPort: 1234), value)
            XCTAssertFalse(AppleUrlRouter.isViewingOnline(url: url, localPort: 1234), value)
        }
        XCTAssertFalse(AppleUrlRouter.isViewingOnline(url: URL(string: "http://127.0.0.1:1234/"), localPort: 1234))
        XCTAssertFalse(AppleUrlRouter.isViewingOnline(url: nil, localPort: 1234))
    }

    func testNavigationStateTracksTransitionsIndependentlyPerWindow() {
        let first = WebViewNavigationState()
        let second = WebViewNavigationState()
        let online = URL(string: "https://cardmaster.plaureano.com/?client=app")!
        let local = URL(string: "http://127.0.0.1:1234/")!

        let onlineID = first.beginNavigation(to: online, localPort: 1234)
        XCTAssertTrue(first.isViewingOnline)
        XCTAssertFalse(second.isViewingOnline)
        first.commitNavigation(to: online, localPort: 1234, navigationID: onlineID)
        XCTAssertTrue(first.isViewingOnline)
        first.requestBackToLocal()
        XCTAssertEqual(first.backToLocalTrigger, 1)
        XCTAssertEqual(second.backToLocalTrigger, 0)
        let localID = first.beginNavigation(to: local, localPort: 1234)
        first.commitNavigation(to: local, localPort: 1234, navigationID: localID)
        XCTAssertFalse(first.isViewingOnline)
    }

    func testOnlineFailureCanRetryOrReturnToLocal() {
        let state = WebViewNavigationState()
        let online = URL(string: "https://appleid.apple.com/auth/authorize")!
        let local = URL(string: "http://127.0.0.1:1234/")!
        let onlineID = state.beginNavigation(to: online, localPort: 1234)
        state.navigationFailed(url: online, httpMethod: "GET", navigationID: onlineID, cancelled: false)
        XCTAssertTrue(state.isViewingOnline)
        XCTAssertTrue(state.onlineLoadFailed)
        XCTAssertEqual(state.failedOnlineURL, online)
        state.requestOnlineRetry()
        XCTAssertEqual(state.onlineRetryTrigger, 1)
        XCTAssertFalse(state.onlineLoadFailed)
        state.navigationFailed(url: online, httpMethod: "GET", navigationID: onlineID, cancelled: false)
        XCTAssertFalse(state.onlineLoadFailed)
        let retryID = state.beginNavigation(to: online, localPort: 1234)
        state.navigationFailed(url: online, httpMethod: "GET", navigationID: retryID, cancelled: false)
        state.requestBackToLocal()
        XCTAssertFalse(state.onlineLoadFailed)
        XCTAssertNil(state.failedOnlineURL)
        XCTAssertEqual(state.backToLocalTrigger, 1)
        state.beginNavigation(to: local, localPort: 1234)
        state.navigationFailed(url: online, httpMethod: "GET", navigationID: onlineID, cancelled: true)
        XCTAssertFalse(state.isViewingOnline)
        XCTAssertFalse(state.onlineLoadFailed)
    }

    func testLateOnlineFailureDoesNotUndoReturnToLocal() {
        let state = WebViewNavigationState()
        let online = URL(string: "https://cardmaster.plaureano.com/")!
        let onlineID = state.beginNavigation(to: online, localPort: 1234)
        state.requestBackToLocal()
        state.navigationFailed(url: online, httpMethod: "GET", navigationID: onlineID, cancelled: false)
        XCTAssertFalse(state.isViewingOnline)
        XCTAssertFalse(state.onlineLoadFailed)
    }

    func testSupersededOnlineFailureDoesNotReplaceCurrentNavigation() {
        let state = WebViewNavigationState()
        let first = URL(string: "https://cardmaster.plaureano.com/first")!
        let second = URL(string: "https://appleid.apple.com/second")!
        let firstID = state.beginNavigation(to: first, localPort: 1234)
        let secondID = state.beginNavigation(to: second, localPort: 1234)
        state.navigationFailed(url: first, httpMethod: "GET", navigationID: firstID, cancelled: false)
        XCTAssertFalse(state.onlineLoadFailed)
        XCTAssertNil(state.failedOnlineURL)
        state.commitNavigation(to: URL(string: "http://127.0.0.1:1234/"), localPort: 1234, navigationID: firstID)
        XCTAssertTrue(state.isViewingOnline)
        state.navigationFailed(url: second, httpMethod: "GET", navigationID: secondID, cancelled: false)
        XCTAssertEqual(state.failedOnlineURL, second)
    }

    func testSameURLFailureIsIgnoredWhenItsNavigationWasSuperseded() {
        let state = WebViewNavigationState()
        let url = URL(string: "https://cardmaster.plaureano.com/")!
        let oldID = state.beginNavigation(to: url, localPort: 1234)
        let newID = state.beginNavigation(to: url, localPort: 1234)
        state.navigationFailed(url: url, httpMethod: "POST", navigationID: oldID, cancelled: false)
        XCTAssertFalse(state.onlineLoadFailed)
        state.navigationFailed(url: url, httpMethod: "GET", navigationID: newID, cancelled: false)
        XCTAssertTrue(state.onlineLoadFailed)
    }

    func testRetryDestinationAvoidsUnsafeRequests() {
        let normal = URL(string: "https://cardmaster.plaureano.com/table")!
        let callback = URL(string: "https://cardmaster.plaureano.com")!
            .appendingPathComponent("api").appendingPathComponent("auth")
            .appendingPathComponent("apple").appendingPathComponent("callback")
        let entry = URL(string: "https://cardmaster.plaureano.com/?client=app")!
        XCTAssertEqual(AppleUrlRouter.onlineEntryURL, entry)
        XCTAssertEqual(AppleUrlRouter.retryURL(for: normal, httpMethod: "post"), entry)
        XCTAssertEqual(AppleUrlRouter.retryURL(for: normal, httpMethod: "DELETE"), entry)
        XCTAssertEqual(AppleUrlRouter.retryURL(for: callback, httpMethod: "GET"), entry)
        XCTAssertEqual(AppleUrlRouter.retryURL(for: normal, httpMethod: "get"), normal)
        XCTAssertEqual(AppleUrlRouter.retryURL(for: normal, httpMethod: nil), normal)
    }

    func testRetryStateUsesFailedRequestMethod() {
        let state = WebViewNavigationState()
        let url = URL(string: "https://cardmaster.plaureano.com/submit")!
        let id = state.beginNavigation(to: url, localPort: 1234)
        state.navigationFailed(url: url, httpMethod: "POST", navigationID: id, cancelled: false)
        XCTAssertEqual(state.onlineRetryURL, URL(string: "https://cardmaster.plaureano.com/?client=app")!)
        state.requestBackToLocal()
        XCTAssertNil(state.onlineRetryURL)
    }

    func testRequestTrackerKeepsMethodWithItsNavigation() {
        let tracker = WebViewRequestTracker()
        let first = NSObject()
        let second = NSObject()
        let firstURL = URL(string: "https://cardmaster.plaureano.com/one")!
        let secondURL = URL(string: "https://cardmaster.plaureano.com/two")!
        tracker.prepare(url: firstURL, httpMethod: "POST", navigationID: 1)
        tracker.started(first, actualURL: firstURL, activeNavigationID: 1)
        tracker.prepare(url: secondURL, httpMethod: "GET", navigationID: 2)
        tracker.started(second, actualURL: secondURL, activeNavigationID: 2)
        XCTAssertEqual(tracker.request(for: first)?.id, 1)
        XCTAssertEqual(tracker.request(for: first)?.httpMethod, "POST")
        XCTAssertEqual(tracker.request(for: second)?.id, 2)
        XCTAssertEqual(tracker.request(for: second)?.url, secondURL)
        XCTAssertEqual(tracker.method(for: first, actualURL: secondURL), "UNKNOWN")
        tracker.remove(first)
        XCTAssertNil(tracker.request(for: first))
        XCTAssertEqual(tracker.request(for: second)?.id, 2)
    }

    func testRequestTrackerKeepsRedirectWithItsNavigation() {
        let tracker = WebViewRequestTracker()
        let navigation = NSObject()
        let firstURL = URL(string: "https://cardmaster.plaureano.com/one")!
        let redirectURL = URL(string: "https://appleid.apple.com/next")!
        tracker.prepare(url: firstURL, httpMethod: "POST", navigationID: 1)
        tracker.started(navigation, actualURL: firstURL, activeNavigationID: 1)
        tracker.prepare(url: redirectURL, httpMethod: "GET", navigationID: 2)
        tracker.redirected(navigation, actualURL: redirectURL, activeNavigationID: 2)
        XCTAssertEqual(tracker.request(for: navigation)?.id, 2)
        XCTAssertEqual(tracker.request(for: navigation)?.url, redirectURL)
        XCTAssertEqual(tracker.request(for: navigation)?.httpMethod, "UNKNOWN")
    }

    func testSupersededRedirectCannotClaimActivePolicy() {
        let tracker = WebViewRequestTracker()
        let old = NSObject()
        let current = NSObject()
        let first = URL(string: "https://cardmaster.plaureano.com/one")!
        let second = URL(string: "https://cardmaster.plaureano.com/two")!
        let third = URL(string: "https://appleid.apple.com/three")!
        tracker.prepare(url: first, httpMethod: "POST", navigationID: 1)
        tracker.started(old, actualURL: first, activeNavigationID: 1)
        tracker.prepare(url: second, httpMethod: "GET", navigationID: 2)
        tracker.started(current, actualURL: second, activeNavigationID: 2)
        tracker.prepare(url: third, httpMethod: "GET", navigationID: 3)
        tracker.redirected(old, actualURL: first, activeNavigationID: 3)
        XCTAssertEqual(tracker.request(for: old)?.id, 1)
        XCTAssertEqual(tracker.request(for: old)?.url, first)
        XCTAssertEqual(tracker.request(for: current)?.id, 2)
        XCTAssertEqual(tracker.request(for: current)?.url, second)
        XCTAssertEqual(tracker.latestAllowedRequest?.id, 3)
        tracker.redirected(current, actualURL: third, activeNavigationID: 3)
        XCTAssertEqual(tracker.request(for: current)?.id, 3)
        XCTAssertEqual(tracker.request(for: current)?.url, third)
        XCTAssertNil(tracker.latestAllowedRequest)
    }

    func testRetiredRedirectCannotClaimActivePolicy() {
        let tracker = WebViewRequestTracker()
        let state = WebViewNavigationState()
        let retired = NSObject()
        let current = NSObject()
        let local = URL(string: "http://127.0.0.1:1234/")!
        let online = URL(string: "https://cardmaster.plaureano.com/?client=app")!
        XCTAssertEqual(tracker.startNavigation(retired, actualURL: local, state: state, localPort: 1234).id, 0)
        let id = state.beginPendingNavigation()
        tracker.prepare(url: online, httpMethod: "GET", navigationID: id)
        let redirect = tracker.redirected(retired, actualURL: online, activeNavigationID: id)
        XCTAssertEqual(redirect?.id, 0)
        XCTAssertEqual(tracker.latestAllowedRequest?.id, id)
        state.activatePendingNavigation(to: redirect?.url, localPort: 1234, navigationID: redirect?.id ?? 0)
        XCTAssertFalse(state.isViewingOnline)
        let started = tracker.startNavigation(current, actualURL: local, state: state, localPort: 1234)
        XCTAssertEqual(started.id, id)
        XCTAssertEqual(started.url, online)
        XCTAssertTrue(state.isViewingOnline)
    }

    func testOverlappingPolicyActionsClaimLatestRequestRegardlessOfObservedURL() {
        let tracker = WebViewRequestTracker()
        let first = NSObject()
        let second = NSObject()
        let firstURL = URL(string: "https://cardmaster.plaureano.com/one")!
        let secondURL = URL(string: "https://cardmaster.plaureano.com/two")!
        tracker.prepare(url: firstURL, httpMethod: "POST", navigationID: 1)
        tracker.prepare(url: secondURL, httpMethod: "GET", navigationID: 2)
        tracker.started(first, actualURL: firstURL, activeNavigationID: 2)
        XCTAssertEqual(tracker.request(for: first)?.id, 2)
        XCTAssertEqual(tracker.request(for: first)?.url, secondURL)
        tracker.started(second, actualURL: secondURL, activeNavigationID: 2)
        XCTAssertNil(tracker.request(for: second))
        XCTAssertEqual(tracker.method(for: first, actualURL: firstURL), "UNKNOWN")
        XCTAssertEqual(tracker.method(for: first, actualURL: secondURL), "GET")
    }

    func testSupersededUnstartedActionDoesNotClassifyNewStart() {
        let tracker = WebViewRequestTracker()
        let state = WebViewNavigationState()
        let navigation = NSObject()
        let local = URL(string: "http://127.0.0.1:1234/")!
        let online = URL(string: "https://cardmaster.plaureano.com/table")!
        let localID = state.beginPendingNavigation()
        tracker.prepare(url: local, httpMethod: "GET", navigationID: localID)
        let onlineID = state.beginPendingNavigation()
        tracker.prepare(url: online, httpMethod: "GET", navigationID: onlineID)
        tracker.started(navigation, actualURL: online, activeNavigationID: onlineID)
        XCTAssertEqual(tracker.request(for: navigation)?.url, online)
        state.activatePendingNavigation(to: online, localPort: 1234, navigationID: onlineID)
        state.navigationFailed(url: online, httpMethod: tracker.method(for: navigation, actualURL: online),
                               navigationID: onlineID, cancelled: false)
        XCTAssertTrue(state.isViewingOnline)
        XCTAssertTrue(state.onlineLoadFailed)
    }

    func testFailureClassificationUsesActualFailureURL() {
        let state = WebViewNavigationState()
        let local = URL(string: "http://127.0.0.1:1234/")!
        let online = URL(string: "https://cardmaster.plaureano.com/table")!
        let id = state.beginNavigation(to: local, localPort: 1234)
        state.navigationFailed(url: online, httpMethod: "GET", navigationID: id, cancelled: false)
        XCTAssertTrue(state.isViewingOnline)
        XCTAssertTrue(state.onlineLoadFailed)
        XCTAssertEqual(state.failedOnlineURL, online)
    }

    func testPolicyImmediatelyInvalidatesEarlierFailureBeforeStart() {
        let state = WebViewNavigationState()
        let first = URL(string: "https://cardmaster.plaureano.com/one")!
        let second = URL(string: "https://cardmaster.plaureano.com/two")!
        let firstID = state.beginNavigation(to: first, localPort: 1234)
        let secondID = state.beginPendingNavigation()
        state.navigationFailed(url: first, httpMethod: "POST", navigationID: firstID, cancelled: false)
        XCTAssertFalse(state.onlineLoadFailed)
        state.activatePendingNavigation(to: second, localPort: 1234, navigationID: secondID)
        state.navigationFailed(url: second, httpMethod: "GET", navigationID: secondID, cancelled: false)
        XCTAssertEqual(state.failedOnlineURL, second)
    }

    func testStartedOldNavigationFailureCannotSupersedeNewerPolicy() {
        let state = WebViewNavigationState()
        let tracker = WebViewRequestTracker()
        let old = NSObject()
        let current = NSObject()
        let first = URL(string: "https://cardmaster.plaureano.com/first")!
        let second = URL(string: "https://cardmaster.plaureano.com/second")!
        let firstID = state.beginPendingNavigation()
        tracker.prepare(url: first, httpMethod: "GET", navigationID: firstID)
        let id = tracker.startNavigation(old, actualURL: first, state: state, localPort: 1234).id
        let secondID = state.beginPendingNavigation()
        tracker.prepare(url: second, httpMethod: "GET", navigationID: secondID)
        XCTAssertEqual(id, firstID)
        state.navigationFailed(url: first, httpMethod: "GET", navigationID: id, cancelled: false)
        XCTAssertEqual(state.activeNavigationID, secondID)
        XCTAssertFalse(state.onlineLoadFailed)
        XCTAssertEqual(tracker.latestAllowedRequest?.url, second)
        let request = tracker.startNavigation(current, actualURL: second, state: state, localPort: 1234)
        XCTAssertEqual(request.id, secondID)
        state.commitNavigation(to: second, localPort: 1234, navigationID: request.id)
        XCTAssertTrue(state.isViewingOnline)
        XCTAssertFalse(state.onlineLoadFailed)
        XCTAssertNil(tracker.latestAllowedRequest)
    }

    func testFailureWithoutErrorURLUsesNavigationURL() {
        let state = WebViewNavigationState()
        let tracker = WebViewRequestTracker()
        let navigation = NSObject()
        let online = URL(string: "https://cardmaster.plaureano.com/table")!
        let local = URL(string: "http://127.0.0.1:1234/")!
        let id = state.beginPendingNavigation()
        tracker.prepare(url: online, httpMethod: "GET", navigationID: id)
        tracker.startNavigation(navigation, actualURL: online, state: state, localPort: 1234)
        let errorURL: URL? = nil
        let failureURL = tracker.failureURL(for: navigation, errorURL: errorURL, webViewURL: local)
        state.navigationFailed(url: failureURL, httpMethod: "GET", navigationID: id, cancelled: false)
        XCTAssertTrue(state.isViewingOnline)
        XCTAssertTrue(state.onlineLoadFailed)
        XCTAssertEqual(state.failedOnlineURL, online)
        XCTAssertEqual(tracker.failureURL(for: navigation, errorURL: nil, webViewURL: nil), online)
        XCTAssertEqual(tracker.failureURL(for: navigation, errorURL: local, webViewURL: online), local)
    }

    func testRedirectKeepsIdentityAndUpdatesFailureFallback() {
        let tracker = WebViewRequestTracker()
        let state = WebViewNavigationState()
        let nav = NSObject()
        let first = URL(string: "https://cardmaster.plaureano.com/first")!
        let next = URL(string: "https://appleid.apple.com/next")!
        let id = state.beginPendingNavigation()
        tracker.prepare(url: first, httpMethod: "POST", navigationID: id)
        tracker.startNavigation(nav, actualURL: first, state: state, localPort: 1234)
        tracker.redirected(nav, actualURL: next, activeNavigationID: id)
        XCTAssertEqual(tracker.request(for: nav)?.id, id)
        XCTAssertEqual(tracker.failureURL(for: nav, errorURL: nil, webViewURL: first), next)
        XCTAssertEqual(tracker.method(for: nav, actualURL: next), "UNKNOWN")
    }

    func testRetiredNavigationCannotChangeInitialState() {
        let state = WebViewNavigationState()
        let online = URL(string: "https://cardmaster.plaureano.com/")!
        state.navigationFailed(url: online, httpMethod: "GET", navigationID: 0, cancelled: false)
        state.commitNavigation(to: online, localPort: 1234, navigationID: 0)
        XCTAssertFalse(state.isViewingOnline)
        XCTAssertFalse(state.onlineLoadFailed)
    }

    func testRedirectDoesNotClaimInactiveAllowedRequest() {
        let tracker = WebViewRequestTracker()
        let state = WebViewNavigationState()
        let old = NSObject()
        let first = URL(string: "https://cardmaster.plaureano.com/first")!
        let redirect = URL(string: "https://appleid.apple.com/next")!
        let next = URL(string: "https://cardmaster.plaureano.com/next")!
        let oldID = state.beginPendingNavigation()
        tracker.prepare(url: first, httpMethod: "POST", navigationID: oldID)
        tracker.startNavigation(old, actualURL: first, state: state, localPort: 1234)
        let nextID = state.beginPendingNavigation()
        tracker.prepare(url: next, httpMethod: "GET", navigationID: nextID)
        state.invalidateNavigation()
        tracker.redirected(old, actualURL: redirect, activeNavigationID: state.activeNavigationID)
        XCTAssertEqual(tracker.request(for: old)?.id, oldID)
        XCTAssertEqual(tracker.request(for: old)?.url, redirect)
        XCTAssertEqual(tracker.method(for: old, actualURL: redirect), "UNKNOWN")
        XCTAssertEqual(tracker.latestAllowedRequest?.id, nextID)
    }

    func testDelayedStartAfterReturnIsRetired() {
        let tracker = WebViewRequestTracker()
        let state = WebViewNavigationState()
        let old = NSObject()
        let online = URL(string: "https://cardmaster.plaureano.com/")!
        let id = state.beginPendingNavigation()
        tracker.prepare(url: online, httpMethod: "GET", navigationID: id)
        state.requestBackToLocal()
        let request = tracker.startNavigation(old, actualURL: online, state: state, localPort: 1234)
        XCTAssertEqual(request.id, 0)
        XCTAssertFalse(state.isViewingOnline)
        XCTAssertNil(tracker.latestAllowedRequest)
    }

    func testOnlineStartUsesAllowedURLWhenWebViewURLIsStaleOrNil() {
        let online = URL(string: "https://cardmaster.plaureano.com/table")!
        let local = URL(string: "http://127.0.0.1:1234/")!
        for actualURL: URL? in [nil, local] {
            let tracker = WebViewRequestTracker()
            let state = WebViewNavigationState()
            let navigation = NSObject()
            let id = state.beginPendingNavigation()
            tracker.prepare(url: online, httpMethod: "GET", navigationID: id)
            let request = tracker.startNavigation(navigation, actualURL: actualURL, state: state, localPort: 1234)
            XCTAssertEqual(request.id, id)
            XCTAssertEqual(request.url, online)
            XCTAssertEqual(tracker.request(for: navigation)?.url, online)
            XCTAssertNil(tracker.latestAllowedRequest)
            XCTAssertTrue(state.isViewingOnline)
            let failureURL = tracker.failureURL(for: navigation, errorURL: nil, webViewURL: local)
            state.navigationFailed(url: failureURL, httpMethod: tracker.method(for: navigation, actualURL: failureURL),
                                   navigationID: request.id, cancelled: false)
            XCTAssertTrue(state.onlineLoadFailed)
            XCTAssertEqual(state.failedOnlineURL, online)
            XCTAssertEqual(state.onlineRetryURL, online)
            XCTAssertTrue(state.isViewingOnline)
            state.requestBackToLocal()
            XCTAssertEqual(state.backToLocalTrigger, 1)
            XCTAssertFalse(state.isViewingOnline)
        }
    }

    func testDelayedStartAfterCurrentStartIsRetired() {
        let tracker = WebViewRequestTracker()
        let state = WebViewNavigationState()
        let old = NSObject()
        let current = NSObject()
        let first = URL(string: "https://cardmaster.plaureano.com/first")!
        let second = URL(string: "https://appleid.apple.com/second")!
        let firstID = state.beginPendingNavigation()
        tracker.prepare(url: first, httpMethod: "POST", navigationID: firstID)
        let secondID = state.beginPendingNavigation()
        tracker.prepare(url: second, httpMethod: "GET", navigationID: secondID)
        let currentRequest = tracker.startNavigation(current, actualURL: second, state: state, localPort: 1234)
        XCTAssertEqual(currentRequest.id, secondID)
        XCTAssertNil(tracker.latestAllowedRequest)
        let oldRequest = tracker.startNavigation(old, actualURL: first, state: state, localPort: 1234)
        XCTAssertEqual(oldRequest.id, 0)
        XCTAssertEqual(oldRequest.httpMethod, "UNKNOWN")
        XCTAssertEqual(state.activeNavigationID, secondID)
        state.navigationFailed(url: first, httpMethod: oldRequest.httpMethod,
                               navigationID: oldRequest.id, cancelled: false)
        XCTAssertFalse(state.onlineLoadFailed)
        XCTAssertNil(state.failedOnlineURL)
        tracker.remove(old)
        state.commitNavigation(to: second, localPort: 1234, navigationID: currentRequest.id)
        tracker.remove(current)
        XCTAssertEqual(state.activeNavigationID, secondID)
        XCTAssertTrue(state.isViewingOnline)
        XCTAssertFalse(state.onlineLoadFailed)
    }

    func testLocalToOnlineRedirectUsesAllowedURLForActivationAndFailure() {
        let local = URL(string: "http://127.0.0.1:1234/")!
        let online = URL(string: "https://cardmaster.plaureano.com/?client=app")!
        for actualURL: URL? in [nil, local] {
            let tracker = WebViewRequestTracker()
            let state = WebViewNavigationState()
            let navigation = NSObject()
            let localID = state.beginPendingNavigation()
            tracker.prepare(url: local, httpMethod: "GET", navigationID: localID)
            tracker.startNavigation(navigation, actualURL: local, state: state, localPort: 1234)
            XCTAssertFalse(state.isViewingOnline)
            let onlineID = state.beginPendingNavigation()
            tracker.prepare(url: online, httpMethod: "GET", navigationID: onlineID)
            let redirected = tracker.redirected(navigation, actualURL: actualURL, activeNavigationID: onlineID)!
            XCTAssertEqual(redirected.id, onlineID)
            XCTAssertEqual(redirected.url, online)
            XCTAssertEqual(redirected.httpMethod, "UNKNOWN")
            XCTAssertNil(tracker.latestAllowedRequest)
            state.activatePendingNavigation(to: redirected.url, localPort: 1234, navigationID: redirected.id)
            XCTAssertTrue(state.isViewingOnline)
            let failedURL = tracker.failureURL(for: navigation, errorURL: nil, webViewURL: actualURL)
            state.navigationFailed(url: failedURL, httpMethod: tracker.method(for: navigation, actualURL: failedURL),
                                   navigationID: redirected.id, cancelled: false)
            XCTAssertTrue(state.onlineLoadFailed)
            XCTAssertEqual(state.failedOnlineURL, online)
            XCTAssertEqual(state.onlineRetryURL, online)
            state.requestOnlineRetry()
            XCTAssertEqual(state.onlineRetryTrigger, 1)
            state.requestBackToLocal()
            XCTAssertEqual(state.backToLocalTrigger, 1)
            XCTAssertFalse(state.isViewingOnline)
        }
    }
}
