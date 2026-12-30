package com.plaureano.cardmaster.local

import java.net.URI
import java.net.URISyntaxException
import java.net.URLDecoder
import java.nio.charset.StandardCharsets

data class AuthCallbackResult(val code: String?, val error: String?)

object AndroidNativeAuth {
    private const val ONLINE_HOST = "cardmaster.plaureano.com"
    private const val GOOGLE_HOST = "accounts.google.com"

    fun isApprovedOnlineOrigin(rawUrl: String?): Boolean {
        if (rawUrl.isNullOrBlank()) return false
        val uri = try {
            URI(rawUrl)
        } catch (_: URISyntaxException) {
            return false
        }
        return uri.scheme?.lowercase() == "https" &&
            uri.host == ONLINE_HOST &&
            uri.userInfo == null &&
            (uri.port == -1 || uri.port == 443)
    }

    fun parseGoogleAuthUrl(rawUrl: String?): String? {
        if (rawUrl.isNullOrBlank()) return null
        val uri = try {
            URI(rawUrl)
        } catch (_: URISyntaxException) {
            return null
        }
        if (uri.scheme?.lowercase() != "https" ||
            uri.host != GOOGLE_HOST ||
            uri.userInfo != null ||
            (uri.port != -1 && uri.port != 443)
        ) {
            return null
        }
        val path = uri.rawPath.orEmpty()
        if (!path.startsWith("/o/")) return null
        return rawUrl
    }

    fun parseAuthCallbackUri(rawUrl: String?): AuthCallbackResult? {
        if (rawUrl.isNullOrBlank()) return null
        val uri = try {
            URI(rawUrl)
        } catch (_: URISyntaxException) {
            return null
        }
        val scheme = uri.scheme?.lowercase() ?: return null
        val isCustom = scheme == "cardmasterlocal" &&
            uri.host == "auth" &&
            uri.rawPath == "/callback" &&
            uri.userInfo == null
        val isAppLink = scheme == "https" &&
            uri.host == ONLINE_HOST &&
            uri.rawPath == "/auth/android-callback" &&
            uri.userInfo == null &&
            (uri.port == -1 || uri.port == 443)
        if (!isCustom && !isAppLink) return null

        val params = parseQuery(uri.rawQuery)
        val code = params["code"]?.takeIf { it.isNotEmpty() }
        val err = params["auth_error"]?.takeIf { it.isNotEmpty() }
        if (code == null && err == null) return null
        return AuthCallbackResult(code = code, error = err)
    }

    private fun parseQuery(rawQuery: String?): Map<String, String> {
        if (rawQuery.isNullOrEmpty()) return emptyMap()
        val out = LinkedHashMap<String, String>()
        for (pair in rawQuery.split('&')) {
            if (pair.isEmpty()) continue
            val idx = pair.indexOf('=')
            val key = decode(if (idx >= 0) pair.substring(0, idx) else pair)
            val value = if (idx >= 0) decode(pair.substring(idx + 1)) else ""
            if (key.isNotEmpty()) out[key] = value
        }
        return out
    }

    private fun decode(part: String): String =
        URLDecoder.decode(part, StandardCharsets.UTF_8.name())

    fun bridgeScript(): String = """
        (() => {
          if (location.origin !== 'https://$ONLINE_HOST') return;
          if (window.cardmasterNativeGoogleAuth && window.cardmasterNativePublicKeyAuth) return;
          const googlePending = Object.create(null);
          const pkPending = Object.create(null);
          let seq = 0;
          window.__cmAndroidGoogleCallback = (msg) => {
            if (!msg || typeof msg.id !== 'string') return;
            const entry = googlePending[msg.id];
            if (!entry) return;
            delete googlePending[msg.id];
            if (msg.error) entry.reject(new Error(String(msg.error)));
            else entry.resolve(msg);
          };
          window.__cmAndroidPublicKeyCallback = (msg) => {
            if (!msg || typeof msg.id !== 'string') return;
            const entry = pkPending[msg.id];
            if (!entry) return;
            delete pkPending[msg.id];
            if (msg.error) entry.reject(new Error(String(msg.error)));
            else if (msg.cancelled) entry.resolve({ cancelled: true });
            else entry.resolve(msg.payloadJson || '');
          };
          window.cardmasterNativeGoogleAuth = (opts) => new Promise((resolve, reject) => {
            const b = window.__cmAndroidBridge;
            if (!b || typeof b.startGoogleSignIn !== 'function') {
              reject(new Error('unavailable'));
              return;
            }
            const id = 'g-' + (++seq) + '-' + Date.now();
            googlePending[id] = { resolve, reject };
            b.startGoogleSignIn(id, String((opts && opts.auth_url) || ''));
          });
          window.cardmasterNativePublicKeyAuth = (kind, optionsJson) => new Promise((resolve, reject) => {
            const b = window.__cmAndroidBridge;
            if (!b || typeof b.startCredentialCeremony !== 'function') {
              reject(new Error('unavailable'));
              return;
            }
            const id = 'pk-' + (++seq) + '-' + Date.now();
            pkPending[id] = { resolve, reject };
            b.startCredentialCeremony(id, String(kind || ''), String(optionsJson || ''));
          });
        })();
    """.trimIndent()
}
