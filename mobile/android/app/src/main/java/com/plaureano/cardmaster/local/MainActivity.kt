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
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.os.IBinder
import android.view.WindowManager
import android.webkit.WebResourceRequest
import android.webkit.WebView
import android.webkit.WebViewClient
import android.widget.Toast

class MainActivity : Activity() {
    private lateinit var webView: WebView
    private var bound = false
    private var engine: LocalEngineService.EngineBinder? = null
    private var currentPort = 0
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
        webView = WebView(this).apply {
            settings.javaScriptEnabled = true
            settings.domStorageEnabled = true
            webViewClient = object : WebViewClient() {
                override fun shouldOverrideUrlLoading(view: WebView, request: WebResourceRequest): Boolean {
                    return if (request.isForMainFrame) route(request.url.toString()) else false
                }

                @Deprecated("Used on older Android versions")
                override fun shouldOverrideUrlLoading(view: WebView, url: String): Boolean = route(url)
            }
            isFocusable = true
            isFocusableInTouchMode = true
        }
        setContentView(webView)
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

    private fun route(url: String): Boolean {
        val uri = Uri.parse(url)
        val scheme = uri.scheme?.lowercase()
        if ((scheme != "http" && scheme != "https") || uri.host == null) return true
        if (!UrlRouter.shouldOpenExternally(url, currentPort)) return false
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
        if (webView.canGoBack()) {
            webView.goBack()
        } else {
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

    override fun onDestroy() {
        engine?.remove(engineListener)
        if (bound) unbindService(connection)
        webView.destroy()
        super.onDestroy()
    }
}
