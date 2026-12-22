package com.plaureano.cardmaster.local

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class UrlRouterTest {
    @Test fun phoneStartsAtLocalRoot() {
        assertEquals("http://127.0.0.1:8765/", UrlRouter.startUrl(8765, false))
    }

    @Test fun televisionStartsInTvMode() {
        assertEquals("http://127.0.0.1:8765/?tv=1", UrlRouter.startUrl(8765, true))
    }

    @Test fun localJoinStaysInside() {
        assertFalse(UrlRouter.shouldOpenExternally("http://127.0.0.1:8765/?join=ABCD-12", 8765))
    }

    @Test fun externalWebLinksOpenOutside() {
        assertTrue(UrlRouter.shouldOpenExternally("https://plaureano.com/cardmaster/pt/", 8765))
        assertTrue(UrlRouter.shouldOpenExternally("http://127.0.0.1:8766/", 8765))
        assertTrue(UrlRouter.shouldOpenExternally("http://127.0.0.1.example.com:8765/", 8765))
        assertTrue(UrlRouter.shouldOpenExternally("http://127.0.0.1:8765@example.com/", 8765))
    }

    @Test fun approvedSecureSitesStayInside() {
        for (url in listOf(
            "https://cardmaster.plaureano.com/?client=app",
            "https://appleid.apple.com/sign-in",
            "https://cardmaster.plaureano.com:443/"
        )) {
            assertTrue(url, UrlRouter.isOnlineUrl(url))
            assertFalse(url, UrlRouter.shouldOpenExternally(url, 8765))
        }
    }

    @Test fun unapprovedWebAddressesOpenOutside() {
        for (url in listOf(
            "http://cardmaster.plaureano.com/",
            "https://cardmaster.plaureano.com.evil.example/",
            "https://appleid.apple.com.evil.example/",
            "https://cardmaster.plaureano.com:444/",
            "https://user@cardmaster.plaureano.com/",
            "http://user@127.0.0.1:8765/"
        )) {
            assertFalse(url, UrlRouter.isOnlineUrl(url))
            assertTrue(url, UrlRouter.shouldOpenExternally(url, 8765))
        }
    }

    @Test fun mainFrameAllowsOnlyLocalAndApprovedPages() {
        for (url in listOf(
            "about:blank",
            "http://127.0.0.1:8765/",
            "http://127.0.0.1:8765/?tv=1",
            "https://cardmaster.plaureano.com/?client=app",
            "https://appleid.apple.com/sign-in"
        )) {
            assertTrue(url, UrlRouter.isAllowedMainFrameUrl(url, 8765))
        }
        for (url in listOf(
            "about:blank#other",
            "http://cardmaster.plaureano.com/",
            "https://cardmaster.plaureano.com.evil.example/",
            "https://appleid.apple.com.evil.example/",
            "https://cardmaster.plaureano.com:444/",
            "https://user@cardmaster.plaureano.com/",
            "http://127.0.0.1:8766/",
            "http://user@127.0.0.1:8765/",
            "javascript:alert(1)",
            "not a URL"
        )) {
            assertFalse(url, UrlRouter.isAllowedMainFrameUrl(url, 8765))
        }
    }

    @Test fun mainFrameRequiresAnExplicitValidLocalPort() {
        assertFalse(UrlRouter.isAllowedMainFrameUrl("http://127.0.0.1/", -1))
        assertFalse(UrlRouter.isAllowedMainFrameUrl("http://127.0.0.1:0/", 0))
    }

    @Test fun onlineRootRequiresExactSecureHostAndRootPath() {
        for (url in listOf(
            "https://cardmaster.plaureano.com",
            "https://cardmaster.plaureano.com/?client=app",
            "https://cardmaster.plaureano.com:443/#top"
        )) {
            assertTrue(url, UrlRouter.isOnlineRootUrl(url))
        }
        for (url in listOf(
            null,
            "not a URL",
            "http://cardmaster.plaureano.com/",
            "https://user@cardmaster.plaureano.com/",
            "https://cardmaster.plaureano.com:444/",
            "https://cardmaster.plaureano.com.evil.example/",
            "https://appleid.apple.com/",
            "https://cardmaster.plaureano.com/play"
        )) {
            assertFalse(url, UrlRouter.isOnlineRootUrl(url))
        }
    }

    @Test fun backFromOnlineRootReturnsToLocalEvenWithOnlineHistory() {
        for (url in listOf(
            "https://cardmaster.plaureano.com",
            "https://cardmaster.plaureano.com/",
            "https://cardmaster.plaureano.com/?client=app",
            "https://cardmaster.plaureano.com:443/"
        )) {
            for (previous in listOf(
                "https://appleid.apple.com/sign-in",
                "https://cardmaster.plaureano.com/play",
                "http://127.0.0.1:8765/"
            )) {
                assertEquals(url, UrlRouter.BackAction.RETURN_TO_LOCAL_START,
                    UrlRouter.backAction(url, previous, true, 8765))
            }
            assertEquals(UrlRouter.BackAction.RETURN_TO_LOCAL_START,
                UrlRouter.backAction(url, null, false, 8765))
        }
    }

    @Test fun backFromBlankUsesHistoryRegardlessOfPreviousPage() {
        for (previous in listOf(
            "https://appleid.apple.com/sign-in",
            "http://127.0.0.1:8765/",
            null
        )) {
            assertEquals(UrlRouter.BackAction.GO_BACK_WEBVIEW,
                UrlRouter.backAction("about:blank", previous, true, 8765))
            assertEquals(UrlRouter.BackAction.GO_BACK_WEBVIEW,
                UrlRouter.backAction("ABOUT:BLANK", previous, true, 8765))
            assertEquals(UrlRouter.BackAction.EXIT_APP,
                UrlRouter.backAction("about:blank", previous, false, 8765))
        }
    }

    @Test fun backWithinOnlineHistoryStaysOnline() {
        val current = "https://appleid.apple.com/sign-in"
        assertEquals(UrlRouter.BackAction.GO_BACK_WEBVIEW, UrlRouter.backAction(
            current, "https://cardmaster.plaureano.com/", true, 8765
        ))
        for ((previous, canGoBack) in listOf(
            "http://127.0.0.1:8765/old" to true,
            null to true,
            "https://cardmaster.plaureano.com/" to false,
            null to false
        )) {
            assertEquals(UrlRouter.BackAction.RETURN_TO_LOCAL_START,
                UrlRouter.backAction(current, previous, canGoBack, 8765))
        }
    }

    @Test fun backWithinLocalHistoryNeverReopensOnlinePage() {
        val current = "http://127.0.0.1:8765/"
        assertEquals(UrlRouter.BackAction.GO_BACK_WEBVIEW, UrlRouter.backAction(
            current, "http://127.0.0.1:8765/old", true, 8765
        ))
        assertEquals(UrlRouter.BackAction.GO_BACK_WEBVIEW, UrlRouter.backAction(
            current, null, true, 8765
        ))
        for ((previous, canGoBack) in listOf(
            "https://cardmaster.plaureano.com/" to true,
            "https://appleid.apple.com/" to true,
            "http://127.0.0.1:8765/old" to false,
            null to false
        )) {
            assertEquals(UrlRouter.BackAction.EXIT_APP,
                UrlRouter.backAction(current, previous, canGoBack, 8765))
        }
        assertEquals(UrlRouter.BackAction.EXIT_APP, UrlRouter.backAction(
            null, "https://cardmaster.plaureano.com/", true, 8765
        ))
    }

    @Test fun nonWebAndMalformedLinksAreNotOpenedOutside() {
        assertFalse(UrlRouter.shouldOpenExternally("javascript:alert(1)", 8765))
        assertFalse(UrlRouter.shouldOpenExternally("not a URL", 8765))
    }
}
