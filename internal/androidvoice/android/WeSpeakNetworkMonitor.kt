package dev.mygo

import android.content.Context
import android.net.ConnectivityManager
import android.net.Network
import android.net.NetworkCapabilities
import org.json.JSONObject

/**
 * Monitors the active default network and notifies Go when Wi-Fi / cellular
 * connectivity switches so TS3 reconnect skips waiting for keepalive timeout.
 */
object WeSpeakNetworkMonitor {
    private var manager: ConnectivityManager? = null
    private var callback: ConnectivityManager.NetworkCallback? = null
    private val lock = Any()
    private var hasBaseline: Boolean = false
    private var activeHandle: Long? = null
    private var lastEmittedHandle: Long? = null
    private var lastEmittedTransport: String = ""

    fun start(ctx: Context) {
        synchronized(lock) {
            if (callback != null) return
            val cm = ctx.applicationContext.getSystemService(Context.CONNECTIVITY_SERVICE) as ConnectivityManager
            hasBaseline = false
            activeHandle = null
            lastEmittedHandle = null
            lastEmittedTransport = ""

            val cb = object : ConnectivityManager.NetworkCallback() {
                override fun onAvailable(network: Network) {
                    val caps = runCatching { cm.getNetworkCapabilities(network) }.getOrNull()
                    handleNetwork(network.networkHandle, classifyTransport(caps))
                }

                override fun onCapabilitiesChanged(network: Network, networkCapabilities: NetworkCapabilities) {
                    handleNetwork(network.networkHandle, classifyTransport(networkCapabilities))
                }

                override fun onLost(network: Network) {
                    synchronized(lock) {
                        if (activeHandle == network.networkHandle) {
                            activeHandle = null
                            lastEmittedHandle = null
                            lastEmittedTransport = ""
                        }
                    }
                }
            }
            manager = cm
            callback = cb
            runCatching { cm.registerDefaultNetworkCallback(cb) }
                .onFailure {
                    WeSpeakDiagnostics.appendLog(ctx, "WARN", "NetMon", "registerDefaultNetworkCallback failed: ${it.message}")
                    callback = null
                    manager = null
                }
        }
    }

    fun stop() {
        val cm: ConnectivityManager?
        val cb: ConnectivityManager.NetworkCallback?
        synchronized(lock) {
            cm = manager
            cb = callback
            manager = null
            callback = null
            hasBaseline = false
            activeHandle = null
            lastEmittedHandle = null
            lastEmittedTransport = ""
        }
        if (cm != null && cb != null) {
            runCatching { cm.unregisterNetworkCallback(cb) }
        }
    }

    private fun handleNetwork(handle: Long, transport: String) {
        val shouldEmit: Boolean
        synchronized(lock) {
            activeHandle = handle
            if (!hasBaseline) {
                hasBaseline = true
                lastEmittedHandle = handle
                lastEmittedTransport = transport
                return
            }
            shouldEmit = handle != lastEmittedHandle || transport != lastEmittedTransport
            if (shouldEmit) {
                lastEmittedHandle = handle
                lastEmittedTransport = transport
            }
        }
        if (shouldEmit) {
            PluginHost.emit(
                "wespeak_android",
                "networkChanged",
                JSONObject()
                    .put("transport", transport)
                    .put("available", true)
            )
        }
    }

    private fun classifyTransport(caps: NetworkCapabilities?): String {
        if (caps == null) return "other"
        return when {
            caps.hasTransport(NetworkCapabilities.TRANSPORT_WIFI) -> "wifi"
            caps.hasTransport(NetworkCapabilities.TRANSPORT_CELLULAR) -> "cellular"
            caps.hasTransport(NetworkCapabilities.TRANSPORT_ETHERNET) -> "ethernet"
            caps.hasTransport(NetworkCapabilities.TRANSPORT_VPN) -> "vpn"
            caps.hasTransport(NetworkCapabilities.TRANSPORT_BLUETOOTH) -> "bluetooth"
            else -> "other"
        }
    }
}
