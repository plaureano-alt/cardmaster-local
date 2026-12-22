package com.plaureano.cardmaster.local

import java.net.URI
import java.net.URISyntaxException

object UrlRouter {
    fun isOnlineUrl(url: String): Boolean {
        val uri = try {
            URI(url)
        } catch (_: URISyntaxException) {
            return false
        }
        return uri.scheme == "https" && uri.userInfo == null &&
            (uri.port == -1 || uri.port == 443) &&
            (uri.host == "cardmaster.plaureano.com" || uri.host == "appleid.apple.com")
    }

    fun startUrl(port: Int, isTv: Boolean): String =
        "http://127.0.0.1:$port/" + if (isTv) "?tv=1" else ""

    fun shouldOpenExternally(url: String, localPort: Int): Boolean {
        val uri = try {
            URI(url)
        } catch (_: URISyntaxException) {
            return false
        }
        val scheme = uri.scheme?.lowercase() ?: return false
        if (scheme != "http" && scheme != "https") return false
        if (uri.host == null) return false
        if (isOnlineUrl(url)) return false
        return !(scheme == "http" && uri.host == "127.0.0.1" &&
            uri.port == localPort && uri.userInfo == null)
    }
}
