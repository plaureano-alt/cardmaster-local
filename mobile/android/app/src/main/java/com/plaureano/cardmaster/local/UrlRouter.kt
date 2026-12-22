package com.plaureano.cardmaster.local

import java.net.URI
import java.net.URISyntaxException

object UrlRouter {
    enum class BackAction { GO_BACK_WEBVIEW, RETURN_TO_LOCAL_START, EXIT_APP }

    fun isOnlineRootUrl(url: String?): Boolean {
        if (url == null || !isOnlineUrl(url)) return false
        val uri = URI(url)
        return uri.host == "cardmaster.plaureano.com" && (uri.rawPath.isNullOrEmpty() || uri.rawPath == "/")
    }

    fun isAllowedMainFrameUrl(url: String, localPort: Int): Boolean {
        if (url == "about:blank" || isOnlineUrl(url)) return true
        val uri = try {
            URI(url)
        } catch (_: URISyntaxException) {
            return false
        }
        return localPort in 1..65535 && uri.scheme == "http" && uri.host == "127.0.0.1" &&
            uri.port == localPort && uri.userInfo == null
    }

    @Suppress("UNUSED_PARAMETER")
    fun backAction(currentUrl: String?, previousHistoryUrl: String?, canGoBack: Boolean, localPort: Int): BackAction {
        if (isOnlineRootUrl(currentUrl)) return BackAction.RETURN_TO_LOCAL_START
        if (currentUrl?.equals("about:blank", ignoreCase = true) == true) {
            return if (canGoBack) BackAction.GO_BACK_WEBVIEW else BackAction.EXIT_APP
        }
        val currentIsOnline = currentUrl?.let(::isOnlineUrl) == true
        val previousIsOnline = previousHistoryUrl?.let(::isOnlineUrl) == true
        return if (currentIsOnline) {
            if (canGoBack && previousIsOnline) BackAction.GO_BACK_WEBVIEW
            else BackAction.RETURN_TO_LOCAL_START
        } else {
            if (canGoBack && !previousIsOnline) BackAction.GO_BACK_WEBVIEW
            else BackAction.EXIT_APP
        }
    }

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
