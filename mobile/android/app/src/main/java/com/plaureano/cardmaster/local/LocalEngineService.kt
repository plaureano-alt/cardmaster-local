package com.plaureano.cardmaster.local

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.Intent
import android.content.pm.ServiceInfo
import android.os.Binder
import android.os.Build
import android.os.Handler
import android.os.IBinder
import android.os.Looper
import androidbind.Androidbind
import java.util.concurrent.Executors

class LocalEngineService : Service() {
    companion object {
        const val ACTION_STOP = "com.plaureano.cardmaster.local.STOP"
        private const val CHANNEL = "local_game"
        private const val NOTIF_ID = 1
        private val engineLock = Any()
        private val executor = Executors.newSingleThreadExecutor()
    }

    inner class EngineBinder : Binder() {
        fun observe(listener: (Int, String?) -> Unit) {
            listeners.add(listener)
            if (port != 0 || error != null || stopping) listener(port, error)
        }

        fun remove(listener: (Int, String?) -> Unit) {
            listeners.remove(listener)
        }
    }

    private val binder = EngineBinder()
    private val main = Handler(Looper.getMainLooper())
    private val listeners = mutableSetOf<(Int, String?) -> Unit>()
    private var port = 0
    private var error: String? = null
    @Volatile private var stopping = false
    private var ownsEngine = false
    private var stopScheduled = false

    override fun onCreate() {
        super.onCreate()
        val notification = notification()
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
            startForeground(NOTIF_ID, notification, ServiceInfo.FOREGROUND_SERVICE_TYPE_DATA_SYNC)
        } else {
            startForeground(NOTIF_ID, notification)
        }
        executor.execute {
            try {
                val startedPort = synchronized(engineLock) {
                    if (stopping) 0 else {
                        val value = Androidbind.start(filesDir.resolve("cache").absolutePath, false).toInt()
                        ownsEngine = true
                        value
                    }
                }
                main.post {
                    if (!stopping) {
                        port = startedPort
                        publish()
                    }
                }
            } catch (_: Exception) {
                main.post {
                    if (!stopping) {
                        error = getString(R.string.startup_error)
                        publish()
                        stopSelf()
                    }
                }
            }
        }
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        if (intent?.action == ACTION_STOP) {
            stopping = true
            port = 0
            publish()
            scheduleStop()
            stopSelf()
        }
        return START_NOT_STICKY
    }

    override fun onBind(intent: Intent?): IBinder = binder

    override fun onTimeout(startId: Int, fgsType: Int) {
        stopping = true
        port = 0
        publish()
        scheduleStop()
        stopSelf(startId)
    }

    override fun onDestroy() {
        stopping = true
        scheduleStop()
        super.onDestroy()
    }

    private fun scheduleStop() {
        if (stopScheduled) return
        stopScheduled = true
        executor.execute {
            synchronized(engineLock) {
                if (ownsEngine) {
                    try {
                        Androidbind.stop()
                    } catch (_: Exception) {
                        // The process is exiting the service; there is no caller to notify.
                    }
                    ownsEngine = false
                }
            }
        }
    }

    private fun publish() {
        listeners.toList().forEach { it(port, error) }
    }

    private fun notification(): Notification {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            getSystemService(NotificationManager::class.java).createNotificationChannel(
                NotificationChannel(CHANNEL, getString(R.string.channel_name), NotificationManager.IMPORTANCE_LOW)
            )
        }
        val open = PendingIntent.getActivity(
            this, 0, Intent(this, MainActivity::class.java),
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE
        )
        val stop = PendingIntent.getService(
            this, 1, Intent(this, LocalEngineService::class.java).setAction(ACTION_STOP),
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE
        )
        val builder = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            Notification.Builder(this, CHANNEL)
        } else {
            @Suppress("DEPRECATION")
            Notification.Builder(this)
        }
        return builder.setSmallIcon(android.R.drawable.ic_media_play)
            .setContentTitle(getString(R.string.app_name))
            .setContentText(getString(R.string.service_running))
            .setContentIntent(open)
            .setOngoing(true)
            .addAction(android.R.drawable.ic_media_pause, getString(R.string.stop), stop)
            .build()
    }
}
