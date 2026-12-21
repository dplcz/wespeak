package dev.mygo

import android.Manifest
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.content.pm.ServiceInfo
import android.graphics.drawable.Icon
import android.os.Build
import android.os.Handler
import android.os.IBinder
import android.os.Looper
import android.os.PowerManager
import org.json.JSONObject

/**
 * Ongoing voice-call foreground service for WeSpeak (Phase A2 Batch 3).
 *
 * Keeps UDP keepalives and AAudio active when the app is backgrounded or the
 * screen is locked, dynamically switches foregroundServiceType between
 * mediaPlayback (listen-only) and microphone|mediaPlayback (active capture)
 * for Android 14+ compliance, and triggers a fast disconnect when the user
 * swipes the task away from Recents (Option A).
 */
class WeSpeakCallService : Service() {
    companion object {
        const val CHANNEL_ID = "wespeak_call"
        const val NOTIFICATION_ID = 0x5753
        const val ACTION_START = "io.github.dplcz.wespeak.action.CALL_START"
        const val ACTION_TOGGLE_MUTE = "io.github.dplcz.wespeak.action.CALL_TOGGLE_MUTE"
        const val ACTION_DISCONNECT = "io.github.dplcz.wespeak.action.CALL_DISCONNECT"

        const val EXTRA_TITLE = "title"
        const val EXTRA_TEXT = "text"
        const val EXTRA_MUTED = "muted"
        const val EXTRA_MIC_ACTIVE = "micActive"

        private const val TASK_REMOVED_TIMEOUT_MS = 1500L

        @Volatile
        var running: Boolean = false
            private set

        private var activeInstance: WeSpeakCallService? = null
        private var stoppingRequested: Boolean = false
        private var pendingStop: Runnable? = null
        private val mainHandler = Handler(Looper.getMainLooper())

        fun startOrUpdate(
            ctx: Context,
            title: String,
            text: String,
            muted: Boolean,
            micActive: Boolean
        ) {
            cancelPendingStop()
            stoppingRequested = false

            val safeTitle = title.ifBlank { "WeSpeak" }
            val safeText = text.ifBlank { "语音通话中" }

            val inst = activeInstance
            if (inst != null && !inst.stoppedSelf) {
                inst.applyState(safeTitle, safeText, muted, micActive)
                return
            }

            val intent = Intent(ctx, WeSpeakCallService::class.java)
                .setAction(ACTION_START)
                .putExtra(EXTRA_TITLE, safeTitle)
                .putExtra(EXTRA_TEXT, safeText)
                .putExtra(EXTRA_MUTED, muted)
                .putExtra(EXTRA_MIC_ACTIVE, micActive)
            ctx.startForegroundService(intent)
        }

        fun stop(ctx: Context) {
            cancelPendingStop()
            stoppingRequested = true

            val inst = activeInstance
            if (inst != null) {
                inst.stopServiceNow()
            } else {
                runCatching { ctx.stopService(Intent(ctx, WeSpeakCallService::class.java)) }
            }
        }

        private fun cancelPendingStop() {
            pendingStop?.let { mainHandler.removeCallbacks(it) }
            pendingStop = null
        }
    }

    private var wakeLock: PowerManager.WakeLock? = null
    private var stoppedSelf: Boolean = false

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onCreate() {
        super.onCreate()
        activeInstance = this
        runCatching { WeSpeakDiagnostics.installCrashHandler(this) }
        ensureChannel()
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        if (intent == null || stoppingRequested) {
            promoteForeground(buildNotification("WeSpeak", "正在断开连接…", false), micActive = false)
            stopServiceNow()
            return START_NOT_STICKY
        }

        val title = intent.getStringExtra(EXTRA_TITLE).orEmpty().ifBlank { "WeSpeak" }
        val text = intent.getStringExtra(EXTRA_TEXT).orEmpty().ifBlank { "语音通话中" }
        val muted = intent.getBooleanExtra(EXTRA_MUTED, false)
        val micActive = intent.getBooleanExtra(EXTRA_MIC_ACTIVE, false)
        applyState(title, text, muted, micActive)
        return START_NOT_STICKY
    }

    override fun onTaskRemoved(rootIntent: Intent?) {
        super.onTaskRemoved(rootIntent)
        if (!running || stoppingRequested) {
            stopServiceNow()
            return
        }
        cancelPendingStop()
        val task = Runnable {
            pendingStop = null
            stopServiceNow()
        }
        pendingStop = task
        // Give Go a short window to transmit UDP clientdisconnect before the
        // foreground service tears down and Android marks the process cached.
        mainHandler.postDelayed(task, TASK_REMOVED_TIMEOUT_MS)
        PluginHost.emit(
            "wespeak_android",
            "callAction",
            JSONObject().put("action", "taskRemoved")
        )
    }

    override fun onDestroy() {
        if (activeInstance === this) {
            cancelPendingStop()
            activeInstance = null
            running = false
            WeSpeakNetworkMonitor.stop()
            WeSpeakAudioController.stopCallAudio(this)
        }
        releaseWakeLock()
        super.onDestroy()
    }

    private fun applyState(title: String, text: String, muted: Boolean, micActive: Boolean) {
        ensureChannel()
        val notification = buildNotification(title, text, muted)
        if (promoteForeground(notification, micActive)) {
            running = true
            acquireWakeLock()
            WeSpeakAudioController.startCallAudio(this)
            WeSpeakNetworkMonitor.start(this)
        } else {
            stopServiceNow()
        }
    }

    private fun promoteForeground(notification: Notification, micActive: Boolean): Boolean {
        val micGranted =
            checkSelfPermission(Manifest.permission.RECORD_AUDIO) == PackageManager.PERMISSION_GRANTED
        if (Build.VERSION.SDK_INT >= 29) {
            val baseType = ServiceInfo.FOREGROUND_SERVICE_TYPE_MEDIA_PLAYBACK
            val desiredType = if (micActive && micGranted && Build.VERSION.SDK_INT >= 30) {
                baseType or ServiceInfo.FOREGROUND_SERVICE_TYPE_MICROPHONE
            } else {
                baseType
            }
            try {
                startForeground(NOTIFICATION_ID, notification, desiredType)
                return true
            } catch (e: SecurityException) {
                WeSpeakDiagnostics.appendLog(this, "WARN", "CallService", "startForeground SecurityException type=$desiredType: ${e.message}")
                if (desiredType != baseType) {
                    return runCatching {
                        startForeground(NOTIFICATION_ID, notification, baseType)
                    }.onFailure {
                        WeSpeakDiagnostics.appendLog(this, "ERROR", "CallService", "fallback mediaPlayback failed: ${it.message}")
                    }.isSuccess
                }
                return false
            } catch (e: IllegalStateException) {
                WeSpeakDiagnostics.appendLog(this, "ERROR", "CallService", "startForeground IllegalStateException: ${e.message}")
                return false
            }
        }
        return try {
            startForeground(NOTIFICATION_ID, notification)
            true
        } catch (e: IllegalStateException) {
            WeSpeakDiagnostics.appendLog(this, "ERROR", "CallService", "startForeground legacy IllegalStateException: ${e.message}")
            false
        }
    }

    private fun stopServiceNow() {
        cancelPendingStop()
        stoppedSelf = true
        running = false
        WeSpeakNetworkMonitor.stop()
        WeSpeakAudioController.stopCallAudio(this)
        releaseWakeLock()
        stopForeground(STOP_FOREGROUND_REMOVE)
        stopSelf()
    }

    private fun ensureChannel() {
        val nm = getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager
        if (nm.getNotificationChannel(CHANNEL_ID) != null) {
            return
        }
        val channel = NotificationChannel(
            CHANNEL_ID,
            "语音通话",
            NotificationManager.IMPORTANCE_LOW
        ).apply {
            setShowBadge(false)
            description = "保持后台语音通话并提供静音与挂断操作"
        }
        nm.createNotificationChannel(channel)
    }

    private fun buildNotification(title: String, text: String, muted: Boolean): Notification {
        val openIntent = Intent(this, MyGoActivity::class.java)
            .addFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP or Intent.FLAG_ACTIVITY_CLEAR_TOP)
        val contentIntent = PendingIntent.getActivity(
            this,
            0,
            openIntent,
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE
        )

        val muteLabel = if (muted) "开麦" else "闭麦"
        val muteAction = Notification.Action.Builder(
            null as Icon?,
            muteLabel,
            actionPendingIntent(1, ACTION_TOGGLE_MUTE)
        ).build()
        val hangupAction = Notification.Action.Builder(
            null as Icon?,
            "挂断",
            actionPendingIntent(2, ACTION_DISCONNECT)
        ).build()

        return Notification.Builder(this, CHANNEL_ID)
            .setSmallIcon(applicationInfo.icon)
            .setContentTitle(title)
            .setContentText(text)
            .setOngoing(true)
            .setOnlyAlertOnce(true)
            .setCategory(Notification.CATEGORY_CALL)
            .setVisibility(Notification.VISIBILITY_PUBLIC)
            .setContentIntent(contentIntent)
            .addAction(muteAction)
            .addAction(hangupAction)
            .build()
    }

    private fun actionPendingIntent(requestCode: Int, action: String): PendingIntent {
        val intent = Intent(this, WeSpeakCallActionReceiver::class.java).setAction(action)
        return PendingIntent.getBroadcast(
            this,
            requestCode,
            intent,
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE
        )
    }

    private fun acquireWakeLock() {
        val current = wakeLock
        if (current != null && current.isHeld) {
            return
        }
        val pm = getSystemService(Context.POWER_SERVICE) as PowerManager
        val lock = pm.newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "wespeak:call").apply {
            setReferenceCounted(false)
        }
        runCatching { lock.acquire() }
        wakeLock = lock
    }

    private fun releaseWakeLock() {
        val lock = wakeLock ?: return
        wakeLock = null
        if (lock.isHeld) {
            runCatching { lock.release() }
        }
    }
}
