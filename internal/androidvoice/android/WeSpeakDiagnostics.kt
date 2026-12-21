package dev.mygo

import android.app.ActivityManager
import android.app.ApplicationExitInfo
import android.content.Context
import android.content.pm.PackageManager
import android.os.Build
import android.util.Log
import androidx.annotation.RequiresApi
import org.json.JSONObject
import java.io.File
import java.io.FileOutputStream
import java.io.RandomAccessFile
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import java.util.TimeZone

/**
 * Persists Kotlin/JVM uncaught exceptions, native Android warnings/errors,
 * and historical OS process exit reasons (API 30+: ANR, native SIGSEGV/SIGABRT, OOM)
 * so intermittent crashes can be exported as a single .log report from Settings.
 */
object WeSpeakDiagnostics {
    private const val DIR_NAME = "wespeak_logs"
    private const val ANDROID_LOG = "android.log"
    private const val ANDROID_LOG_PREV = "android.log.1"
    private const val KOTLIN_CRASH_LOG = "kotlin_crash.log"

    private const val MAX_ANDROID_LOG_BYTES = 512L * 1024L
    private const val MAX_CRASH_LOG_BYTES = 256L * 1024L
    private const val MAX_TRACE_BYTES = 8 * 1024

    private val lock = Any()

    @Volatile
    private var crashHandlerInstalled = false

    fun installCrashHandler(ctx: Context) {
        if (crashHandlerInstalled) return
        synchronized(lock) {
            if (crashHandlerInstalled) return
            val appCtx = ctx.applicationContext
            val previous = Thread.getDefaultUncaughtExceptionHandler()
            Thread.setDefaultUncaughtExceptionHandler { thread, throwable ->
                runCatching {
                    val sb = StringBuilder()
                    sb.append(timestamp()).append(" [FATAL] [JVM] thread=").append(thread.name).append('\n')
                    sb.append("Device: ").append(deviceSummary(appCtx)).append('\n')
                    sb.append(Log.getStackTraceString(throwable)).append("\n---\n")
                    writeCapped(File(logDir(appCtx), KOTLIN_CRASH_LOG), sb.toString().toByteArray(Charsets.UTF_8), MAX_CRASH_LOG_BYTES)
                }
                previous?.uncaughtException(thread, throwable)
            }
            crashHandlerInstalled = true
        }
    }

    fun appendLog(ctx: Context, level: String, tag: String, message: String) {
        val appCtx = ctx.applicationContext
        val line = "${timestamp()} [$level] [$tag] $message\n".toByteArray(Charsets.UTF_8)
        synchronized(lock) {
            runCatching {
                val dir = logDir(appCtx)
                val file = File(dir, ANDROID_LOG)
                val prev = File(dir, ANDROID_LOG_PREV)
                if (file.exists() && file.length() + line.size > MAX_ANDROID_LOG_BYTES) {
                    prev.delete()
                    file.renameTo(prev)
                }
                FileOutputStream(file, true).use { out ->
                    out.write(line)
                    out.flush()
                }
            }
        }
    }

    fun collectReport(ctx: Context): JSONObject {
        val appCtx = ctx.applicationContext
        val dir = logDir(appCtx)
        val kotlinCrash = readTail(File(dir, KOTLIN_CRASH_LOG), MAX_CRASH_LOG_BYTES)
        val androidLog = buildString {
            val prev = readTail(File(dir, ANDROID_LOG_PREV), MAX_ANDROID_LOG_BYTES)
            val cur = readTail(File(dir, ANDROID_LOG), MAX_ANDROID_LOG_BYTES)
            if (prev.isNotBlank()) {
                append(prev.trimEnd()).append('\n')
            }
            if (cur.isNotBlank()) {
                append(cur.trimEnd()).append('\n')
            }
        }
        val exitReasons = if (Build.VERSION.SDK_INT >= 30) {
            collectExitReasonsApi30(appCtx)
        } else {
            ""
        }
        return JSONObject()
            .put("device", deviceSummary(appCtx))
            .put("exitReasons", exitReasons)
            .put("kotlinCrash", kotlinCrash)
            .put("androidLog", androidLog)
    }

    fun clearLogs(ctx: Context) {
        val dir = logDir(ctx.applicationContext)
        synchronized(lock) {
            runCatching { File(dir, KOTLIN_CRASH_LOG).delete() }
            runCatching { File(dir, ANDROID_LOG).delete() }
            runCatching { File(dir, ANDROID_LOG_PREV).delete() }
        }
    }

    fun deviceSummary(ctx: Context): String {
        val pm = ctx.packageManager
        val pkgInfo = runCatching {
            if (Build.VERSION.SDK_INT >= 33) {
                pm.getPackageInfo(ctx.packageName, PackageManager.PackageInfoFlags.of(0))
            } else {
                @Suppress("DEPRECATION")
                pm.getPackageInfo(ctx.packageName, 0)
            }
        }.getOrNull()
        val versionName = pkgInfo?.versionName.orEmpty().ifBlank { "unknown" }
        val versionCode = if (pkgInfo != null) {
            if (Build.VERSION.SDK_INT >= 28) {
                pkgInfo.longVersionCode
            } else {
                @Suppress("DEPRECATION")
                pkgInfo.versionCode.toLong()
            }
        } else {
            0L
        }
        val abis = Build.SUPPORTED_ABIS.joinToString(",")
        return "WeSpeak $versionName ($versionCode) | Android ${Build.VERSION.RELEASE} (API ${Build.VERSION.SDK_INT}) | ${Build.MANUFACTURER} ${Build.MODEL} | ABI $abis"
    }

    @RequiresApi(30)
    private fun collectExitReasonsApi30(ctx: Context): String {
        val am = ctx.getSystemService(Context.ACTIVITY_SERVICE) as? ActivityManager ?: return ""
        val reasons = runCatching {
            am.getHistoricalProcessExitReasons(ctx.packageName, 0, 5)
        }.getOrDefault(emptyList())
        if (reasons.isEmpty()) return ""
        val sb = StringBuilder()
        for (info in reasons) {
            sb.append(formatTimestamp(info.timestamp))
                .append(" reason=").append(exitReasonName(info.reason))
                .append(" status=").append(info.status)
                .append(" importance=").append(info.importance)
                .append(" pss=").append(info.pss / 1024L).append("MB")
            val desc = info.description
            if (!desc.isNullOrBlank()) {
                sb.append(" desc=").append(desc)
            }
            sb.append('\n')
            if (info.reason == ApplicationExitInfo.REASON_ANR ||
                info.reason == ApplicationExitInfo.REASON_CRASH_NATIVE ||
                info.reason == ApplicationExitInfo.REASON_CRASH
            ) {
                runCatching {
                    info.traceInputStream?.use { stream ->
                        val buf = ByteArray(MAX_TRACE_BYTES)
                        val n = stream.read(buf)
                        if (n > 0) {
                            sb.append(String(buf, 0, n, Charsets.UTF_8)).append('\n')
                        }
                    }
                }
            }
        }
        return sb.toString()
    }

    @RequiresApi(30)
    private fun exitReasonName(reason: Int): String = when (reason) {
        ApplicationExitInfo.REASON_ANR -> "ANR"
        ApplicationExitInfo.REASON_CRASH -> "CRASH"
        ApplicationExitInfo.REASON_CRASH_NATIVE -> "CRASH_NATIVE"
        ApplicationExitInfo.REASON_LOW_MEMORY -> "LOW_MEMORY"
        ApplicationExitInfo.REASON_EXCESSIVE_RESOURCE_USAGE -> "EXCESSIVE_RESOURCE_USAGE"
        ApplicationExitInfo.REASON_USER_REQUESTED -> "USER_REQUESTED"
        ApplicationExitInfo.REASON_USER_STOPPED -> "USER_STOPPED"
        ApplicationExitInfo.REASON_EXIT_SELF -> "EXIT_SELF"
        ApplicationExitInfo.REASON_SIGNALED -> "SIGNALED"
        ApplicationExitInfo.REASON_INITIALIZATION_FAILURE -> "INITIALIZATION_FAILURE"
        ApplicationExitInfo.REASON_PERMISSION_CHANGE -> "PERMISSION_CHANGE"
        ApplicationExitInfo.REASON_DEPENDENCY_DIED -> "DEPENDENCY_DIED"
        ApplicationExitInfo.REASON_OTHER -> "OTHER"
        else -> "UNKNOWN($reason)"
    }

    private fun logDir(ctx: Context): File = File(ctx.filesDir, DIR_NAME).apply { mkdirs() }

    private fun writeCapped(file: File, data: ByteArray, maxBytes: Long) {
        val existing = if (file.exists()) readTail(file, maxBytes / 2).toByteArray(Charsets.UTF_8) else ByteArray(0)
        FileOutputStream(file, false).use { out ->
            if (existing.isNotEmpty()) {
                out.write(existing)
            }
            out.write(data)
            out.flush()
            runCatching { out.fd.sync() }
        }
    }

    private fun readTail(file: File, maxBytes: Long): String {
        if (!file.exists() || file.length() == 0L) return ""
        return runCatching {
            val len = file.length()
            if (len <= maxBytes) {
                file.readText(Charsets.UTF_8)
            } else {
                RandomAccessFile(file, "r").use { raf ->
                    val start = len - maxBytes
                    raf.seek(start)
                    val buf = ByteArray(maxBytes.toInt())
                    val read = raf.read(buf)
                    if (read > 0) {
                        "... (truncated older entries) ...\n" + String(buf, 0, read, Charsets.UTF_8)
                    } else {
                        ""
                    }
                }
            }
        }.getOrDefault("")
    }

    private fun timestamp(): String = formatTimestamp(System.currentTimeMillis())

    private fun formatTimestamp(ms: Long): String {
        val fmt = SimpleDateFormat("yyyy-MM-dd'T'HH:mm:ss.SSS'Z'", Locale.US)
        fmt.timeZone = TimeZone.getTimeZone("UTC")
        return fmt.format(Date(ms))
    }
}
