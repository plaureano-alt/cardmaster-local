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

    @Test fun nonWebAndMalformedLinksAreNotOpenedOutside() {
        assertFalse(UrlRouter.shouldOpenExternally("javascript:alert(1)", 8765))
        assertFalse(UrlRouter.shouldOpenExternally("not a URL", 8765))
    }
}
