package com.plaureano.cardmaster.local

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class AndroidNativeAuthTest {
    @Test fun approvesOnlyExactGoogleAuthUrl() {
        val good = "https://accounts.google.com/o/v2/auth?client_id=c1&state=and.1"
        assertEquals(good, AndroidNativeAuth.parseGoogleAuthUrl(good))
        for (bad in listOf(
            "http://accounts.google.com/o/v2/auth",
            "https://accounts.google.com.evil.example/o/v2/auth",
            "https://user@accounts.google.com/o/v2/auth",
            "https://accounts.google.com:8443/o/v2/auth",
            "https://cardmaster.plaureano.com/",
            ""
        )) {
            assertNull(bad, AndroidNativeAuth.parseGoogleAuthUrl(bad))
        }
    }

    @Test fun parsesCallbackUrisAndRejectsOthers() {
        val custom = AndroidNativeAuth.parseAuthCallbackUri("cardmasterlocal://auth/callback?code=c123")
        assertNotNull(custom)
        assertEquals("c123", custom?.code)
        assertNull(custom?.error)

        val appLink = AndroidNativeAuth.parseAuthCallbackUri("https://cardmaster.plaureano.com/auth/android-callback?auth_error=cancelled")
        assertNotNull(appLink)
        assertNull(appLink?.code)
        assertEquals("cancelled", appLink?.error)

        for (bad in listOf(
            null,
            "",
            "http://cardmaster.plaureano.com/auth/android-callback?code=c1",
            "https://cardmaster.plaureano.com.evil.example/auth/android-callback?code=c1",
            "cardmasterlocal://other/callback?code=c1",
            "https://user@cardmaster.plaureano.com/auth/android-callback?code=c1"
        )) {
            assertNull(bad.toString(), AndroidNativeAuth.parseAuthCallbackUri(bad))
        }
    }

    @Test fun approvesOnlyOnlineOriginForBridge() {
        assertTrue(AndroidNativeAuth.isApprovedOnlineOrigin("https://cardmaster.plaureano.com/?client=app"))
        assertTrue(AndroidNativeAuth.isApprovedOnlineOrigin("https://cardmaster.plaureano.com:443/"))
        assertFalse(AndroidNativeAuth.isApprovedOnlineOrigin("http://127.0.0.1:8765/"))
        assertFalse(AndroidNativeAuth.isApprovedOnlineOrigin("https://appleid.apple.com/"))
        assertFalse(AndroidNativeAuth.isApprovedOnlineOrigin("https://user@cardmaster.plaureano.com/"))
    }

    @Test fun bridgeScriptTargetsExactOriginAndExposesBothBridges() {
        val js = AndroidNativeAuth.bridgeScript()
        assertTrue(js.contains("https://cardmaster.plaureano.com"))
        assertTrue(js.contains("cardmasterNativeGoogleAuth"))
        assertTrue(js.contains("cardmasterNativePublicKeyAuth"))
    }
}
