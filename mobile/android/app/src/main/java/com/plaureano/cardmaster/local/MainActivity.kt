package com.plaureano.cardmaster.local

import android.Manifest
import android.app.Activity
import android.app.AlertDialog
import android.app.UiModeManager
import android.content.ActivityNotFoundException
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.content.ServiceConnection
import android.content.pm.PackageManager
import android.content.res.Configuration
import android.graphics.Bitmap
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.os.IBinder
import android.view.View
import android.view.WindowManager
import android.webkit.JavascriptInterface
import android.webkit.WebResourceError
import android.webkit.WebResourceRequest
import android.webkit.WebResourceResponse
import android.webkit.WebView
import android.webkit.WebViewClient
import android.widget.Button
import android.widget.LinearLayout
import android.widget.Toast
import androidx.browser.customtabs.CustomTabsIntent
import androidx.credentials.CreateCredentialResponse
import androidx.credentials.CreatePublicKeyCredentialRequest
import androidx.credentials.CreatePublicKeyCredentialResponse
import androidx.credentials.CredentialManager
import androidx.credentials.CredentialManagerCallback
import androidx.credentials.GetCredentialRequest
import androidx.credentials.GetCredentialResponse
import androidx.credentials.GetPublicKeyCredentialOption
import androidx.credentials.PublicKeyCredential
import androidx.credentials.exceptions.CreateCredentialCancellationException
import androidx.credentials.exceptions.CreateCredentialException
import androidx.credentials.exceptions.CreateCredentialUnsupportedException
import androidx.credentials.exceptions.GetCredentialCancellationException
import androidx.credentials.exceptions.GetCredentialException
import androidx.credentials.exceptions.GetCredentialUnsupportedException
import androidx.credentials.exceptions.NoCredentialException
import org.json.JSONObject
import java.io.ByteArrayInputStream
import java.util.concurrent.Executor

class MainActivity : Activity() {
    private lateinit var webView: WebView
    private lateinit var backToLocal: Button
    private var bound = false
    private var engine: LocalEngineService.EngineBinder? = null
    @Volatile private var currentPort = 0
    private var clearHistoryAfterLocalLoad = false
    private var pendingGoogleAuthId: String? = null
    private lateinit var credentialManager: CredentialManager
    private lateinit var uiExecutor: Executor
    private val startRequestId = LocalEngineService.nextStartRequestId()
    private val activityState = ActivityEngineState(startRequestId)
    private var shownError: EngineStatus? = null
    private val engineListener: (EngineSnapshot) -> Unit = { state ->
        when (activityState.onUpdate(state)) {
            ActivityEngineAction.START_ERROR -> {
                if (shownError != state.status) {
                    shownError = state.status
                    showStartupError()
                }
            }
            ActivityEngineAction.STOP_ERROR -> {
                if (shownError != state.status) {
                    shownError = state.status
                    showStopError()
                }
            }
            ActivityEngineAction.READY -> {
                shownError = null
                if (currentPort != state.port) {
                    currentPort = state.port
                    webView.loadUrl(UrlRouter.startUrl(state.port, isTelevision()))
                }
            }
            ActivityEngineAction.FINISH -> finishAndRemoveTask()
            ActivityEngineAction.WAIT -> {
                if (state.status == EngineStatus.STARTING || state.status == EngineStatus.STOPPING) {
                    shownError = null
                }
            }
        }
    }
    private val connection = object : ServiceConnection {
        override fun onServiceConnected(name: ComponentName, service: IBinder) {
            engine = service as LocalEngineService.EngineBinder
            engine?.observe(engineListener)
        }

        override fun onServiceDisconnected(name: ComponentName) {
            engine = null
            finish()
        }
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
        backToLocal = Button(this).apply {
            setText(R.string.back_to_local)
            visibility = View.GONE
            setOnClickListener { returnToLocal() }
        }
        webView = WebView(this).apply {
            settings.javaScriptEnabled = true
            settings.domStorageEnabled = true
            addJavascriptInterface(AndroidBridge(), "__cmAndroidBridge")
            webViewClient = object : WebViewClient() {
                override fun shouldOverrideUrlLoading(view: WebView, request: WebResourceRequest): Boolean {
                    return if (request.isForMainFrame) route(request.url.toString()) else false
                }

                @Deprecated("Used on older Android versions")
                override fun shouldOverrideUrlLoading(view: WebView, url: String): Boolean = route(url)

                override fun shouldInterceptRequest(
                    view: WebView, request: WebResourceRequest
                ): WebResourceResponse? {
                    val url = request.url.toString()
                    val port = currentPort
                    if (request.isForMainFrame && !UrlRouter.isAllowedMainFrameUrl(url, port)) {
                        if (UrlRouter.shouldOpenExternally(url, port)) {
                            view.post { route(url) }
                        }
                        return WebResourceResponse(
                            "text/plain", "utf-8", 403, "Forbidden", emptyMap(),
                            ByteArrayInputStream(ByteArray(0))
                        )
                    }
                    return null
                }

                override fun onPageStarted(view: WebView, url: String?, favicon: Bitmap?) {
                    if (url == null) return
                    if (!UrlRouter.isAllowedMainFrameUrl(url, currentPort)) {
                        view.stopLoading()
                        returnToLocal()
                        return
                    }
                    if (AndroidNativeAuth.isApprovedOnlineOrigin(url)) {
                        view.evaluateJavascript(AndroidNativeAuth.bridgeScript(), null)
                    }
                    updateBackToLocal(url)
                }

                override fun onPageFinished(view: WebView, url: String) {
                    if (clearHistoryAfterLocalLoad &&
                        url == UrlRouter.startUrl(currentPort, isTelevision()) && view.url == url
                    ) {
                        view.clearHistory()
                        clearHistoryAfterLocalLoad = false
                    }
                    if (AndroidNativeAuth.isApprovedOnlineOrigin(url)) {
                        view.evaluateJavascript(AndroidNativeAuth.bridgeScript(), null)
                    }
                    updateBackToLocal(url)
                }

                override fun doUpdateVisitedHistory(view: WebView, url: String, isReload: Boolean) {
                    updateBackToLocal(url)
                }

                override fun onReceivedError(
                    view: WebView, request: WebResourceRequest, error: WebResourceError
                ) {
                    val url = request.url.toString()
                    if (request.isForMainFrame && UrlRouter.isOnlineUrl(url) && !isFinishing && !isDestroyed) {
                        AlertDialog.Builder(this@MainActivity)
                            .setMessage(R.string.page_load_error)
                            .setCancelable(false)
                            .setPositiveButton(R.string.retry) { _, _ -> view.loadUrl(url) }
                            .setNegativeButton(R.string.back_to_local) { _, _ -> returnToLocal() }
                            .show()
                    }
                }
            }
            isFocusable = true
            isFocusableInTouchMode = true
        }
        setContentView(LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            addView(backToLocal, LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT, LinearLayout.LayoutParams.WRAP_CONTENT
            ))
            addView(webView, LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT, 0, 1f
            ))
        })
        credentialManager = CredentialManager.create(this)
        uiExecutor = Executor { command -> webView.post(command) }
        webView.requestFocus()
        startAndBind(startRequestId)
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU &&
            checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED
        ) {
            requestPermissions(arrayOf(Manifest.permission.POST_NOTIFICATIONS), 1)
        }
    }

    private fun startAndBind(requestId: Long) {
        val serviceIntent = Intent(this, LocalEngineService::class.java)
            .putExtra(LocalEngineService.EXTRA_START_REQUEST, requestId)
        try {
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
                startForegroundService(serviceIntent)
            } else {
                startService(serviceIntent)
            }
            if (!bound) bound = bindService(serviceIntent, connection, Context.BIND_AUTO_CREATE)
            if (!bound) showStartupError()
        } catch (_: RuntimeException) {
            showStartupError()
        }
    }

    private fun isTelevision(): Boolean {
        val uiMode = getSystemService(UiModeManager::class.java)
        return uiMode.currentModeType == Configuration.UI_MODE_TYPE_TELEVISION ||
            packageManager.hasSystemFeature(PackageManager.FEATURE_LEANBACK)
    }

    private fun updateBackToLocal(url: String) {
        backToLocal.visibility = if (UrlRouter.isOnlineUrl(url)) View.VISIBLE else View.GONE
    }

    private fun returnToLocal() {
        if (currentPort > 0) {
            clearHistoryAfterLocalLoad = true
            webView.loadUrl(UrlRouter.startUrl(currentPort, isTelevision()))
        }
    }

    private fun route(url: String): Boolean {
        if (UrlRouter.isAllowedMainFrameUrl(url, currentPort)) return false
        val uri = Uri.parse(url)
        val scheme = uri.scheme?.lowercase()
        if ((scheme != "http" && scheme != "https") || uri.host == null) return true
        if (!UrlRouter.shouldOpenExternally(url, currentPort)) return true
        try {
            startActivity(Intent(Intent.ACTION_VIEW, uri).addCategory(Intent.CATEGORY_BROWSABLE))
        } catch (_: ActivityNotFoundException) {
            Toast.makeText(this, R.string.browser_error, Toast.LENGTH_SHORT).show()
        }
        return true
    }

    private fun showStartupError() {
        AlertDialog.Builder(this).setMessage(R.string.startup_error)
            .setPositiveButton(android.R.string.ok) { _, _ -> finish() }
            .setOnCancelListener { finish() }
            .show()
    }

    private fun showStopError() {
        AlertDialog.Builder(this).setMessage(R.string.stop_error)
            .setPositiveButton(R.string.retry_stop) { _, _ ->
                shownError = null
                try {
                    LocalEngineService.requestStop(this)
                } catch (_: RuntimeException) {
                    showStopError()
                }
            }
            .setNegativeButton(android.R.string.ok) { _, _ -> recoverBlankPage() }
            .setOnCancelListener { recoverBlankPage() }
            .show()
    }

    private fun recoverBlankPage() {
        if (isFinishing || isDestroyed || webView.url != null) return
        val requestId = LocalEngineService.nextStartRequestId()
        if (activityState.recoverAfterStopError(hasPage = webView.url != null, newStartId = requestId)) {
            currentPort = 0
            shownError = null
            startAndBind(requestId)
        }
    }

    override fun onRequestPermissionsResult(
        requestCode: Int, permissions: Array<out String>, grantResults: IntArray
    ) {
        super.onRequestPermissionsResult(requestCode, permissions, grantResults)
        if (requestCode == 1 && grantResults.firstOrNull() != PackageManager.PERMISSION_GRANTED) {
            Toast.makeText(this, R.string.notification_denied, Toast.LENGTH_LONG).show()
        }
    }

    @Deprecated("Used for Android and TV back navigation")
    override fun onBackPressed() {
        val history = webView.copyBackForwardList()
        val previous = history.getItemAtIndex(history.currentIndex - 1)?.url
        when (UrlRouter.backAction(webView.url, previous, webView.canGoBack(), currentPort)) {
            UrlRouter.BackAction.GO_BACK_WEBVIEW -> webView.goBack()
            UrlRouter.BackAction.RETURN_TO_LOCAL_START -> returnToLocal()
            UrlRouter.BackAction.EXIT_APP -> {
                AlertDialog.Builder(this).setTitle(R.string.exit_title)
                    .setMessage(R.string.exit_message)
                    .setPositiveButton(R.string.stop_and_exit) { _, _ ->
                        try {
                            LocalEngineService.requestStop(this)
                        } catch (_: RuntimeException) {
                            showStopError()
                        }
                    }
                    .setNeutralButton(R.string.keep_running) { _, _ -> moveTaskToBack(true) }
                    .setNegativeButton(R.string.cancel, null)
                    .show()
            }
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        handleAuthCallbackIntent(intent)
    }

    override fun onResume() {
        super.onResume()
        val id = pendingGoogleAuthId ?: return
        webView.postDelayed({
            if (pendingGoogleAuthId == id && !isFinishing && !isDestroyed) {
                pendingGoogleAuthId = null
                dispatchGoogleCallback(JSONObject().put("id", id).put("cancelled", true))
            }
        }, 300L)
    }

    private fun handleAuthCallbackIntent(intent: Intent?) {
        val result = AndroidNativeAuth.parseAuthCallbackUri(intent?.dataString) ?: return
        val id = pendingGoogleAuthId ?: return
        pendingGoogleAuthId = null
        val payload = JSONObject().put("id", id)
        when {
            result.code != null -> payload.put("code", result.code)
            result.error == "cancelled" || result.error?.endsWith("_cancelled") == true -> payload.put("cancelled", true)
            else -> payload.put("error", result.error ?: "failed")
        }
        dispatchGoogleCallback(payload)
    }

    private fun dispatchGoogleCallback(payload: JSONObject) {
        if (isFinishing || isDestroyed) return
        webView.evaluateJavascript("window.__cmAndroidGoogleCallback && window.__cmAndroidGoogleCallback($payload);", null)
    }

    private fun dispatchPublicKeyCallback(payload: JSONObject) {
        if (isFinishing || isDestroyed) return
        webView.evaluateJavascript("window.__cmAndroidPublicKeyCallback && window.__cmAndroidPublicKeyCallback($payload);", null)
    }

    inner class AndroidBridge {
        @JavascriptInterface
        fun startGoogleSignIn(id: String, authUrl: String) {
            webView.post {
                if (isFinishing || isDestroyed || !AndroidNativeAuth.isApprovedOnlineOrigin(webView.url)) {
                    dispatchGoogleCallback(JSONObject().put("id", id).put("error", "failed"))
                    return@post
                }
                val validUrl = AndroidNativeAuth.parseGoogleAuthUrl(authUrl)
                if (validUrl == null) {
                    dispatchGoogleCallback(JSONObject().put("id", id).put("error", "failed"))
                    return@post
                }
                pendingGoogleAuthId = id
                val uri = Uri.parse(validUrl)
                try {
                    CustomTabsIntent.Builder().setShowTitle(true).build().launchUrl(this@MainActivity, uri)
                } catch (_: ActivityNotFoundException) {
                    try {
                        startActivity(Intent(Intent.ACTION_VIEW, uri).addCategory(Intent.CATEGORY_BROWSABLE))
                    } catch (_: ActivityNotFoundException) {
                        pendingGoogleAuthId = null
                        dispatchGoogleCallback(JSONObject().put("id", id).put("error", "failed"))
                    }
                }
            }
        }

        @JavascriptInterface
        fun startCredentialCeremony(id: String, kind: String, optionsJson: String) {
            webView.post {
                if (isFinishing || isDestroyed || !AndroidNativeAuth.isApprovedOnlineOrigin(webView.url) || optionsJson.isBlank()) {
                    dispatchPublicKeyCallback(JSONObject().put("id", id).put("error", "ceremony_failed"))
                    return@post
                }
                if (kind == "login") {
                    val req = GetCredentialRequest(listOf(GetPublicKeyCredentialOption(optionsJson)))
                    credentialManager.getCredentialAsync(
                        this@MainActivity,
                        req,
                        null,
                        uiExecutor,
                        object : CredentialManagerCallback<GetCredentialResponse, GetCredentialException> {
                            override fun onResult(result: GetCredentialResponse) {
                                val cred = result.credential
                                if (cred is PublicKeyCredential) {
                                    dispatchPublicKeyCallback(
                                        JSONObject().put("id", id).put("payloadJson", cred.authenticationResponseJson)
                                    )
                                } else {
                                    dispatchPublicKeyCallback(JSONObject().put("id", id).put("error", "ceremony_failed"))
                                }
                            }

                            override fun onError(e: GetCredentialException) {
                                val out = JSONObject().put("id", id)
                                when (e) {
                                    is GetCredentialCancellationException -> out.put("cancelled", true)
                                    is GetCredentialUnsupportedException -> out.put("error", "ceremony_failed")
                                    is NoCredentialException -> out.put("error", "ceremony_failed")
                                    else -> out.put("error", "ceremony_failed")
                                }
                                dispatchPublicKeyCallback(out)
                            }
                        }
                    )
                } else {
                    val req = CreatePublicKeyCredentialRequest(optionsJson)
                    credentialManager.createCredentialAsync(
                        this@MainActivity,
                        req,
                        null,
                        uiExecutor,
                        object : CredentialManagerCallback<CreateCredentialResponse, CreateCredentialException> {
                            override fun onResult(result: CreateCredentialResponse) {
                                if (result is CreatePublicKeyCredentialResponse) {
                                    dispatchPublicKeyCallback(
                                        JSONObject().put("id", id).put("payloadJson", result.registrationResponseJson)
                                    )
                                } else {
                                    dispatchPublicKeyCallback(JSONObject().put("id", id).put("error", "ceremony_failed"))
                                }
                            }

                            override fun onError(e: CreateCredentialException) {
                                val out = JSONObject().put("id", id)
                                when (e) {
                                    is CreateCredentialCancellationException -> out.put("cancelled", true)
                                    is CreateCredentialUnsupportedException -> out.put("error", "ceremony_failed")
                                    else -> out.put("error", "ceremony_failed")
                                }
                                dispatchPublicKeyCallback(out)
                            }
                        }
                    )
                }
            }
        }
    }

    override fun onDestroy() {
        engine?.remove(engineListener)
        if (bound) unbindService(connection)
        webView.destroy()
        super.onDestroy()
    }
}
