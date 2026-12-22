package dev.mygo

import android.Manifest
import android.app.NotificationManager
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import android.provider.Settings
import org.json.JSONObject

/**
 * Native Android bridge for WeSpeak (Phase A2).
 *
 * Batch 2 covers runtime RECORD_AUDIO / POST_NOTIFICATIONS permission checks
 * and opening the system app-details screen. Batch 3 adds WeSpeakCallService
 * lifecycle control. Batch 4 adds AudioManager communication mode/focus/routing
 * and ConnectivityManager.NetworkCallback notifications.
 */
class WeSpeakAndroidPlugin : MyGoPlugin {
    init {
        runCatching { WeSpeakDiagnostics.installCrashHandler(PluginHost.context) }
    }

    private val prefs
        get() = PluginHost.context.getSharedPreferences("wespeak.permissions", Context.MODE_PRIVATE)

    private fun micPermissions(): Array<String> = arrayOf(Manifest.permission.RECORD_AUDIO)

    private fun notificationPermissions(): Array<String> =
        if (Build.VERSION.SDK_INT >= 33) arrayOf(Manifest.permission.POST_NOTIFICATIONS) else emptyArray()

    private fun isDeclared(perms: Array<String>): Boolean {
        if (perms.isEmpty()) return true
        val ctx = PluginHost.context
        val pm = ctx.packageManager
        val info = if (Build.VERSION.SDK_INT >= 33) {
            pm.getPackageInfo(ctx.packageName, PackageManager.PackageInfoFlags.of(PackageManager.GET_PERMISSIONS.toLong()))
        } else {
            @Suppress("DEPRECATION")
            pm.getPackageInfo(ctx.packageName, PackageManager.GET_PERMISSIONS)
        }
        val listed = info.requestedPermissions ?: emptyArray()
        return perms.all { it in listed }
    }

    private fun micStatus(): String {
        val ctx = PluginHost.context
        if (ctx.checkSelfPermission(Manifest.permission.RECORD_AUDIO) == PackageManager.PERMISSION_GRANTED) {
            return "granted"
        }
        val asked = prefs.getBoolean("microphone", false)
        if (!asked) return "notDetermined"
        val act = PluginHost.activity
        return if (act != null && !act.shouldShowRequestPermissionRationale(Manifest.permission.RECORD_AUDIO)) {
            "permanentlyDenied"
        } else {
            "denied"
        }
    }

    private fun notificationStatus(): String {
        val ctx = PluginHost.context
        val nm = ctx.getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager
        val enabled = nm.areNotificationsEnabled()
        val perms = notificationPermissions()
        if (enabled && perms.all { ctx.checkSelfPermission(it) == PackageManager.PERMISSION_GRANTED }) {
            return "granted"
        }
        val asked = prefs.getBoolean("notifications", false)
        if (!asked && perms.isNotEmpty()) return "notDetermined"
        val act = PluginHost.activity
        if (perms.isNotEmpty() && act != null && !act.shouldShowRequestPermissionRationale(perms[0])) {
            return "permanentlyDenied"
        }
        return "denied"
    }

    override fun call(method: String, args: JSONObject, reply: PluginReply) {
        when (method) {
            "scanIdentity" -> WeSpeakIdentityScanner.launch(reply)

            "checkPermissions" -> {
                val mic = micStatus()
                val notif = notificationStatus()
                reply.success(
                    JSONObject()
                        .put("micGranted", mic == "granted")
                        .put("micStatus", mic)
                        .put("notificationsGranted", notif == "granted")
                        .put("notificationsStatus", notif)
                )
            }

            "ensureMicPermission" -> {
                val perms = micPermissions()
                if (PluginHost.context.checkSelfPermission(Manifest.permission.RECORD_AUDIO) == PackageManager.PERMISSION_GRANTED) {
                    reply.success(JSONObject().put("granted", true).put("status", "granted"))
                    return
                }
                if (!isDeclared(perms)) {
                    reply.failure(PluginFailure("MissingPermission", "AndroidManifest lacks RECORD_AUDIO"))
                    return
                }
                if (PluginHost.activity == null) {
                    reply.success(JSONObject().put("granted", false).put("status", micStatus()))
                    return
                }
                PluginHost.requestPermissions(perms) { granted ->
                    prefs.edit().putBoolean("microphone", true).apply()
                    val status = if (granted) "granted" else micStatus()
                    reply.success(JSONObject().put("granted", granted).put("status", status))
                }
            }

            "ensureNotificationPermission" -> {
                val perms = notificationPermissions()
                if (perms.isEmpty()) {
                    val status = notificationStatus()
                    reply.success(JSONObject().put("granted", status == "granted").put("status", status))
                    return
                }
                if (notificationStatus() == "granted") {
                    reply.success(JSONObject().put("granted", true).put("status", "granted"))
                    return
                }
                if (!isDeclared(perms)) {
                    reply.failure(PluginFailure("MissingPermission", "AndroidManifest lacks POST_NOTIFICATIONS"))
                    return
                }
                if (PluginHost.activity == null) {
                    reply.success(JSONObject().put("granted", false).put("status", notificationStatus()))
                    return
                }
                PluginHost.requestPermissions(perms) { granted ->
                    prefs.edit().putBoolean("notifications", true).apply()
                    val status = if (granted) "granted" else notificationStatus()
                    reply.success(JSONObject().put("granted", granted).put("status", status))
                }
            }

            "openAppSettings" -> {
                val ctx = PluginHost.context
                val intent = Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS, Uri.parse("package:" + ctx.packageName))
                    .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                (PluginHost.activity ?: ctx).startActivity(intent)
                reply.success(null)
            }

            "startCallService", "updateCallService" -> {
                val title = args.optString("title", "WeSpeak")
                val text = args.optString("text", "语音通话中")
                val muted = args.optBoolean("muted", false)
                val micActive = args.optBoolean("micActive", false)
                try {
                    WeSpeakCallService.startOrUpdate(PluginHost.context, title, text, muted, micActive)
                    reply.success(null)
                } catch (e: IllegalStateException) {
                    WeSpeakDiagnostics.appendLog(PluginHost.context, "ERROR", "CallService", "ForegroundDenied: ${e.message}")
                    reply.failure(PluginFailure("ForegroundDenied", e.message ?: "cannot start foreground service"))
                } catch (e: SecurityException) {
                    WeSpeakDiagnostics.appendLog(PluginHost.context, "ERROR", "CallService", "SecurityError: ${e.message}")
                    reply.failure(PluginFailure("SecurityError", e.message ?: "foreground service permission denied"))
                }
            }

            "stopCallService" -> {
                WeSpeakCallService.stop(PluginHost.context)
                reply.success(null)
            }

            "listRoutes" -> {
                reply.success(
                    JSONObject().put("routes", WeSpeakAudioController.listRoutes(PluginHost.context))
                )
            }

            "setRoute" -> {
                val routeId = args.optString("routeId", "")
                if (Build.VERSION.SDK_INT >= 31 &&
                    routeId.lowercase().startsWith("bluetooth") &&
                    !WeSpeakAudioController.hasBluetoothConnectPermission(PluginHost.context)
                ) {
                    if (PluginHost.activity == null) {
                        reply.failure(PluginFailure("MissingPermission", "BLUETOOTH_CONNECT required"))
                        return
                    }
                    PluginHost.requestPermissions(arrayOf(Manifest.permission.BLUETOOTH_CONNECT)) { granted ->
                        if (!granted) {
                            reply.failure(PluginFailure("MissingPermission", "BLUETOOTH_CONNECT denied"))
                            return@requestPermissions
                        }
                        val ok = WeSpeakAudioController.setRoute(PluginHost.context, routeId)
                        reply.success(JSONObject().put("ok", ok))
                    }
                    return
                }
                val ok = WeSpeakAudioController.setRoute(PluginHost.context, routeId)
                reply.success(JSONObject().put("ok", ok))
            }

            "getDiagnostics" -> {
                WeSpeakDiagnostics.installCrashHandler(PluginHost.context)
                reply.success(WeSpeakDiagnostics.collectReport(PluginHost.context))
            }

            "clearDiagnostics" -> {
                WeSpeakDiagnostics.clearLogs(PluginHost.context)
                reply.success(null)
            }

            else -> reply.failure(PluginFailure("NoMethod", method))
        }
    }
}
