package dev.mygo

import android.Manifest
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.content.pm.PackageManager
import android.media.AudioAttributes
import android.media.AudioDeviceCallback
import android.media.AudioDeviceInfo
import android.media.AudioFocusRequest
import android.media.AudioManager
import android.os.Build
import android.os.Handler
import android.os.Looper
import androidx.annotation.RequiresApi
import org.json.JSONArray
import org.json.JSONObject

/**
 * Manages Android communication audio mode, audio focus, output routing
 * (API 31+ setCommunicationDevice with API 26-30 speaker/SCO fallback),
 * and AudioDeviceCallback notifications (Phase A2 Batch 4).
 */
object WeSpeakAudioController {
    private val mainHandler = Handler(Looper.getMainLooper())
    private var active: Boolean = false
    private var savedMode: Int = AudioManager.MODE_NORMAL
    private var focusRequest: AudioFocusRequest? = null
    private var deviceCallback: AudioDeviceCallback? = null
    private var scoReceiver: BroadcastReceiver? = null
    private var scoStarted: Boolean = false
    private var speakerChanged: Boolean = false

    fun hasBluetoothConnectPermission(ctx: Context): Boolean {
        if (Build.VERSION.SDK_INT < 31) {
            return true
        }
        return checkBtConnectApi31(ctx)
    }

    @RequiresApi(31)
    private fun checkBtConnectApi31(ctx: Context): Boolean =
        ctx.checkSelfPermission(Manifest.permission.BLUETOOTH_CONNECT) == PackageManager.PERMISSION_GRANTED

    fun startCallAudio(ctx: Context) {
        if (active) return
        val appCtx = ctx.applicationContext
        val am = appCtx.getSystemService(Context.AUDIO_SERVICE) as AudioManager
        active = true
        savedMode = am.mode
        runCatching { am.mode = AudioManager.MODE_IN_COMMUNICATION }
        requestFocus(am)
        registerDeviceCallback(appCtx, am)
        if (Build.VERSION.SDK_INT < 31) {
            registerScoReceiver(appCtx)
        }
    }

    fun stopCallAudio(ctx: Context) {
        if (!active) return
        val appCtx = ctx.applicationContext
        val am = appCtx.getSystemService(Context.AUDIO_SERVICE) as AudioManager
        active = false

        unregisterScoReceiver(appCtx)
        unregisterDeviceCallback(am)
        clearRoute(am)
        abandonFocus(am)
        runCatching { am.mode = savedMode }
    }

    fun listRoutes(ctx: Context): JSONArray {
        val am = ctx.applicationContext.getSystemService(Context.AUDIO_SERVICE) as AudioManager
        return if (Build.VERSION.SDK_INT >= 31) {
            listRoutesApi31(am)
        } else {
            listRoutesLegacy(am)
        }
    }

    fun setRoute(ctx: Context, routeId: String): Boolean {
        val am = ctx.applicationContext.getSystemService(Context.AUDIO_SERVICE) as AudioManager
        val target = routeId.trim().lowercase()
        return if (Build.VERSION.SDK_INT >= 31) {
            setRouteApi31(am, target)
        } else {
            setRouteLegacy(am, target)
        }
    }

    private fun requestFocus(am: AudioManager) {
        val attrs = AudioAttributes.Builder()
            .setUsage(AudioAttributes.USAGE_VOICE_COMMUNICATION)
            .setContentType(AudioAttributes.CONTENT_TYPE_SPEECH)
            .build()
        val req = AudioFocusRequest.Builder(AudioManager.AUDIOFOCUS_GAIN)
            .setAudioAttributes(attrs)
            .setAcceptsDelayedFocusGain(true)
            .setWillPauseWhenDucked(true)
            .setOnAudioFocusChangeListener({ change ->
                when (change) {
                    AudioManager.AUDIOFOCUS_LOSS_TRANSIENT,
                    AudioManager.AUDIOFOCUS_LOSS_TRANSIENT_CAN_DUCK,
                    AudioManager.AUDIOFOCUS_LOSS -> emitFocus("paused")

                    AudioManager.AUDIOFOCUS_GAIN -> emitFocus("gained")
                }
            }, mainHandler)
            .build()
        focusRequest = req
        val res = runCatching { am.requestAudioFocus(req) }
            .onFailure { WeSpeakDiagnostics.appendLog(PluginHost.context, "WARN", "AudioCtrl", "requestAudioFocus error: ${it.message}") }
            .getOrDefault(AudioManager.AUDIOFOCUS_REQUEST_FAILED)
        if (res == AudioManager.AUDIOFOCUS_REQUEST_DELAYED) {
            emitFocus("paused")
        } else if (res == AudioManager.AUDIOFOCUS_REQUEST_FAILED) {
            WeSpeakDiagnostics.appendLog(PluginHost.context, "WARN", "AudioCtrl", "requestAudioFocus returned FAILED")
        }
    }

    private fun abandonFocus(am: AudioManager) {
        val req = focusRequest ?: return
        focusRequest = null
        runCatching { am.abandonAudioFocusRequest(req) }
    }

    private fun registerDeviceCallback(appCtx: Context, am: AudioManager) {
        val cb = object : AudioDeviceCallback() {
            override fun onAudioDevicesAdded(addedDevices: Array<out AudioDeviceInfo>?) {
                if (active) emitRoutesChanged(appCtx)
            }

            override fun onAudioDevicesRemoved(removedDevices: Array<out AudioDeviceInfo>?) {
                if (active) emitRoutesChanged(appCtx)
            }
        }
        deviceCallback = cb
        runCatching { am.registerAudioDeviceCallback(cb, mainHandler) }
    }

    private fun unregisterDeviceCallback(am: AudioManager) {
        val cb = deviceCallback ?: return
        deviceCallback = null
        runCatching { am.unregisterAudioDeviceCallback(cb) }
    }

    @Suppress("DEPRECATION")
    private fun registerScoReceiver(appCtx: Context) {
        val rx = object : BroadcastReceiver() {
            override fun onReceive(context: Context, intent: Intent?) {
                if (active && intent?.action == AudioManager.ACTION_SCO_AUDIO_STATE_UPDATED) {
                    emitRoutesChanged(appCtx)
                }
            }
        }
        scoReceiver = rx
        val filter = IntentFilter(AudioManager.ACTION_SCO_AUDIO_STATE_UPDATED)
        runCatching { appCtx.registerReceiver(rx, filter) }
    }

    private fun unregisterScoReceiver(appCtx: Context) {
        val rx = scoReceiver ?: return
        scoReceiver = null
        runCatching { appCtx.unregisterReceiver(rx) }
    }

    private fun clearRoute(am: AudioManager) {
        if (Build.VERSION.SDK_INT >= 31) {
            clearRouteApi31(am)
        } else {
            clearRouteLegacy(am)
        }
    }

    @RequiresApi(31)
    private fun clearRouteApi31(am: AudioManager) {
        runCatching { am.clearCommunicationDevice() }
    }

    @Suppress("DEPRECATION")
    private fun clearRouteLegacy(am: AudioManager) {
        if (scoStarted) {
            scoStarted = false
            runCatching {
                am.isBluetoothScoOn = false
                am.stopBluetoothSco()
            }
        }
        if (speakerChanged) {
            speakerChanged = false
            runCatching { am.isSpeakerphoneOn = false }
        }
    }

    @RequiresApi(31)
    private fun routeInfoApi31(dev: AudioDeviceInfo): Pair<String, String>? {
        return when (dev.type) {
            AudioDeviceInfo.TYPE_BUILTIN_EARPIECE -> "earpiece" to "听筒"
            AudioDeviceInfo.TYPE_BUILTIN_SPEAKER -> "speaker" to "扬声器"
            AudioDeviceInfo.TYPE_WIRED_HEADSET,
            AudioDeviceInfo.TYPE_WIRED_HEADPHONES -> "wired:${dev.id}" to "有线耳机"
            AudioDeviceInfo.TYPE_USB_HEADSET,
            AudioDeviceInfo.TYPE_USB_DEVICE,
            AudioDeviceInfo.TYPE_USB_ACCESSORY -> "usb:${dev.id}" to "USB 耳机"
            AudioDeviceInfo.TYPE_BLUETOOTH_SCO,
            AudioDeviceInfo.TYPE_BLE_HEADSET,
            AudioDeviceInfo.TYPE_BLE_SPEAKER -> "bluetooth:${dev.id}" to "蓝牙耳机"
            else -> null
        }
    }

    @RequiresApi(31)
    private fun listRoutesApi31(am: AudioManager): JSONArray {
        val out = JSONArray()
        val devices = runCatching { am.availableCommunicationDevices }.getOrDefault(emptyList())
        val activeId = runCatching { am.communicationDevice?.id }.getOrNull()
        val seen = HashSet<String>()
        for (dev in devices) {
            val (id, label) = routeInfoApi31(dev) ?: continue
            if (!seen.add(id)) continue
            out.put(
                JSONObject()
                    .put("id", id)
                    .put("name", label)
                    .put("isDefault", activeId != null && dev.id == activeId)
            )
        }
        if (out.length() == 0) {
            out.put(JSONObject().put("id", "earpiece").put("name", "听筒").put("isDefault", true))
            out.put(JSONObject().put("id", "speaker").put("name", "扬声器").put("isDefault", false))
        }
        return out
    }

    @RequiresApi(31)
    private fun setRouteApi31(am: AudioManager, target: String): Boolean {
        if (target.isEmpty() || target == "default") {
            return runCatching { am.clearCommunicationDevice() }.isSuccess
        }
        val devices = runCatching { am.availableCommunicationDevices }.getOrDefault(emptyList())
        val match = devices.firstOrNull { dev ->
            val (id, _) = routeInfoApi31(dev) ?: return@firstOrNull false
            id.equals(target, ignoreCase = true)
        } ?: devices.firstOrNull { dev ->
            val (id, _) = routeInfoApi31(dev) ?: return@firstOrNull false
            id.substringBefore(':').equals(target.substringBefore(':'), ignoreCase = true)
        } ?: return false
        return runCatching { am.setCommunicationDevice(match) }
            .onFailure { WeSpeakDiagnostics.appendLog(PluginHost.context, "WARN", "AudioCtrl", "setCommunicationDevice failed: ${it.message}") }
            .getOrDefault(false)
    }

    @Suppress("DEPRECATION")
    private fun listRoutesLegacy(am: AudioManager): JSONArray {
        val outputs = runCatching { am.getDevices(AudioManager.GET_DEVICES_OUTPUTS) }.getOrDefault(emptyArray())
        var hasEarpiece = false
        var hasSpeaker = false
        var hasWired = false
        var hasUsb = false
        var hasBt = false
        for (dev in outputs) {
            when (dev.type) {
                AudioDeviceInfo.TYPE_BUILTIN_EARPIECE -> hasEarpiece = true
                AudioDeviceInfo.TYPE_BUILTIN_SPEAKER -> hasSpeaker = true
                AudioDeviceInfo.TYPE_WIRED_HEADSET,
                AudioDeviceInfo.TYPE_WIRED_HEADPHONES -> hasWired = true
                AudioDeviceInfo.TYPE_USB_HEADSET,
                AudioDeviceInfo.TYPE_USB_DEVICE,
                AudioDeviceInfo.TYPE_USB_ACCESSORY -> hasUsb = true
                AudioDeviceInfo.TYPE_BLUETOOTH_SCO,
                AudioDeviceInfo.TYPE_BLUETOOTH_A2DP -> hasBt = true
            }
        }
        if (!hasEarpiece && !hasSpeaker) {
            hasEarpiece = true
            hasSpeaker = true
        }
        val activeId = when {
            am.isBluetoothScoOn && hasBt -> "bluetooth"
            am.isSpeakerphoneOn && hasSpeaker -> "speaker"
            hasWired -> "wired"
            hasUsb -> "usb"
            hasEarpiece -> "earpiece"
            else -> "speaker"
        }
        val out = JSONArray()
        fun add(id: String, name: String) {
            out.put(JSONObject().put("id", id).put("name", name).put("isDefault", id == activeId))
        }
        if (hasEarpiece) add("earpiece", "听筒")
        if (hasSpeaker) add("speaker", "扬声器")
        if (hasWired) add("wired", "有线耳机")
        if (hasUsb) add("usb", "USB 耳机")
        if (hasBt) add("bluetooth", "蓝牙耳机")
        return out
    }

    @Suppress("DEPRECATION")
    private fun setRouteLegacy(am: AudioManager, target: String): Boolean {
        val category = target.substringBefore(':')
        return when (category) {
            "speaker" -> {
                if (scoStarted) {
                    scoStarted = false
                    runCatching {
                        am.isBluetoothScoOn = false
                        am.stopBluetoothSco()
                    }
                }
                speakerChanged = true
                runCatching { am.isSpeakerphoneOn = true }.isSuccess
            }
            "bluetooth" -> {
                runCatching {
                    am.isSpeakerphoneOn = false
                    am.startBluetoothSco()
                    am.isBluetoothScoOn = true
                }.onSuccess {
                    speakerChanged = false
                    scoStarted = true
                }.isSuccess
            }
            "", "default", "earpiece", "wired", "usb" -> {
                if (scoStarted) {
                    scoStarted = false
                    runCatching {
                        am.isBluetoothScoOn = false
                        am.stopBluetoothSco()
                    }
                }
                speakerChanged = false
                runCatching { am.isSpeakerphoneOn = false }.isSuccess
            }
            else -> false
        }
    }

    private fun emitFocus(state: String) {
        PluginHost.emit("wespeak_android", "audioFocus", JSONObject().put("state", state))
    }

    private fun emitRoutesChanged(ctx: Context) {
        PluginHost.emit("wespeak_android", "routesChanged", JSONObject().put("routes", listRoutes(ctx)))
    }
}
