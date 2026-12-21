package com.plaureano.cardmaster.local

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.Context
import android.content.Intent
import android.content.pm.ServiceInfo
import android.net.ConnectivityManager
import android.net.LinkProperties
import android.net.Network
import android.net.NetworkCapabilities
import android.net.NetworkRequest
import android.os.Binder
import android.os.Build
import android.os.Handler
import android.os.IBinder
import android.os.Looper
import android.util.Log
import androidbind.Androidbind
import java.net.NetworkInterface
import java.util.Collections
import java.util.concurrent.Executors
import java.util.concurrent.atomic.AtomicLong

class LocalEngineService : Service() {
    companion object {
        const val ACTION_STOP = "com.plaureano.cardmaster.local.STOP"
        const val EXTRA_START_REQUEST = "com.plaureano.cardmaster.local.START_REQUEST"
        private const val CHANNEL = "local_game"
        private const val NOTIF_ID = 1
        private val executor = Executors.newSingleThreadExecutor()
        private val requestSequence = AtomicLong()

        fun nextStartRequestId(): Long = requestSequence.incrementAndGet()

        fun requestStop(context: Context) {
            context.startService(Intent(context, LocalEngineService::class.java).setAction(ACTION_STOP))
        }
    }

    inner class EngineBinder : Binder() {
        internal fun observe(listener: (EngineSnapshot) -> Unit) {
            listeners.add(listener)
            listener(lifecycle.snapshot())
        }

        internal fun remove(listener: (EngineSnapshot) -> Unit) {
            listeners.remove(listener)
        }
    }

    private val binder = EngineBinder()
    private val main = Handler(Looper.getMainLooper())
    private val listeners = mutableSetOf<(EngineSnapshot) -> Unit>()
    private var stopStartId: Int? = null
    private var latestStartId = 0
    @Volatile private var destroyed = false
    private lateinit var connectivity: ConnectivityManager
    private var networkCallbackRegistered = false
    private val lanNetworks = LanNetworkTracker()
    private val networkCallback = object : ConnectivityManager.NetworkCallback() {
        override fun onAvailable(network: Network) = queueLanSync()
        override fun onLinkPropertiesChanged(network: Network, linkProperties: LinkProperties) {
            lanNetworks.onLinkPropertiesChanged(network.networkHandle, addressesFrom(linkProperties))
            queueLanSync()
        }
        override fun onCapabilitiesChanged(network: Network, capabilities: NetworkCapabilities) {
            lanNetworks.onCapabilitiesChanged(network.networkHandle, allowed(capabilities))
            queueLanSync()
        }
        override fun onLost(network: Network) {
            lanNetworks.onLost(network.networkHandle)
            queueLanSync()
        }
    }
    private val lifecycle = EngineLifecycle(
        object : EngineBackend {
            override fun start(): Int {
                syncLanAddresses()
                return Androidbind.start(filesDir.resolve("cache").absolutePath, false).toInt()
            }
            override fun port(): Int = Androidbind.port().toInt()
            override fun health(port: Int): HealthStatus {
                if (Androidbind.port().toInt() != port) return HealthStatus.DEAD
                return when (Androidbind.healthStatus()) {
                    "healthy" -> HealthStatus.HEALTHY
                    "dead" -> HealthStatus.DEAD
                    else -> HealthStatus.UNKNOWN
                }
            }
            override fun stop() = Androidbind.stop()
        },
        { work -> executor.execute(work) },
        { main.post { stateChanged() } },
        { failure -> Log.e("LocalEngineService", "Local engine operation failed", failure) }
    )

    override fun onCreate() {
        super.onCreate()
        promote()
        connectivity = getSystemService(ConnectivityManager::class.java)
        val request = NetworkRequest.Builder()
            .removeCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET)
            .addTransportType(NetworkCapabilities.TRANSPORT_WIFI)
            .addTransportType(NetworkCapabilities.TRANSPORT_ETHERNET)
            .addTransportType(NetworkCapabilities.TRANSPORT_BLUETOOTH)
            .build()
        connectivity.registerNetworkCallback(request, networkCallback)
        networkCallbackRegistered = true
        try {
            connectivity.allNetworks.forEach { network ->
                val caps = connectivity.getNetworkCapabilities(network)
                val properties = connectivity.getLinkProperties(network)
                lanNetworks.seed(network.networkHandle, caps != null && allowed(caps), addressesFrom(properties))
            }
        } catch (failure: Exception) {
            Log.e("LocalEngineService", "Initial LAN address discovery failed", failure)
        } finally {
            lanNetworks.finishSeed()
        }
        queueLanSync()
    }

    private fun queueLanSync() {
        executor.execute {
            if (!destroyed) {
                try {
                    syncLanAddresses()
                } catch (failure: Exception) {
                    Log.e("LocalEngineService", "LAN address update failed", failure)
                }
            }
        }
    }

    private fun allowed(caps: NetworkCapabilities): Boolean = LanAddresses.isAllowedCapabilities(
        caps.hasTransport(NetworkCapabilities.TRANSPORT_WIFI),
        caps.hasTransport(NetworkCapabilities.TRANSPORT_ETHERNET),
        caps.hasTransport(NetworkCapabilities.TRANSPORT_BLUETOOTH),
        caps.hasTransport(NetworkCapabilities.TRANSPORT_CELLULAR),
        caps.hasTransport(NetworkCapabilities.TRANSPORT_VPN),
        caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_TRUSTED),
        caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_NOT_RESTRICTED),
        caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_NOT_VPN)
    )

    private fun addressesFrom(properties: LinkProperties?): List<String> =
        LanAddresses.filterIpv4Addresses(properties?.linkAddresses.orEmpty().map { it.address })

    private fun syncLanAddresses() {
        val addresses = LanAddresses.mergeWithFallback(
            LanAddresses.parseCsv(lanNetworks.csv()), lanNetworks.blockedAddresses()
        ) { name -> NetworkInterface.getByName(name)?.let { Collections.list(it.inetAddresses) }.orEmpty() }
        Androidbind.updateLANAddresses(addresses)
    }

    private fun promote() {
        val notification = notification()
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
            startForeground(NOTIF_ID, notification, ServiceInfo.FOREGROUND_SERVICE_TYPE_DATA_SYNC)
        } else {
            startForeground(NOTIF_ID, notification)
        }
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        latestStartId = startId
        if (intent?.action == ACTION_STOP) {
            stopStartId = startId
            lifecycle.stop()
        } else {
            stopStartId = null
            promote()
            val requestId = if (intent?.hasExtra(EXTRA_START_REQUEST) == true) {
                intent.getLongExtra(EXTRA_START_REQUEST, 0)
            } else {
                lifecycle.snapshot().startRequestId
            }
            lifecycle.start(requestId)
        }
        return START_NOT_STICKY
    }

    override fun onBind(intent: Intent?): IBinder = binder

    override fun onTimeout(startId: Int, fgsType: Int) {
        stopStartId = startId
        lifecycle.stop()
        // Android requires this timed-out service to stop promptly.
        stopSelf(startId)
    }

    override fun onDestroy() {
        destroyed = true
        if (networkCallbackRegistered) {
            connectivity.unregisterNetworkCallback(networkCallback)
            networkCallbackRegistered = false
        }
        val status = lifecycle.snapshot().status
        if (status != EngineStatus.STOPPED && status != EngineStatus.STOPPING) lifecycle.stop()
        super.onDestroy()
    }

    private fun stateChanged() {
        if (destroyed) return
        val state = lifecycle.snapshot()
        listeners.toList().forEach { it(state) }
        if (state.status == EngineStatus.STOPPED) {
            stopStartId?.let { stopSelfResult(it) }
        } else if (state.status == EngineStatus.START_FAILED) {
            stopSelfResult(latestStartId)
        }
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
