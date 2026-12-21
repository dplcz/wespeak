package dev.mygo

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import org.json.JSONObject

/**
 * Handles mute/disconnect actions tapped from WeSpeakCallService's ongoing
 * notification and forwards them to Go via PluginHost.emit.
 */
class WeSpeakCallActionReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent?) {
        val action = when (intent?.action) {
            WeSpeakCallService.ACTION_TOGGLE_MUTE -> "toggleMute"
            WeSpeakCallService.ACTION_DISCONNECT -> "disconnect"
            else -> return
        }
        PluginHost.emit("wespeak_android", "callAction", JSONObject().put("action", action))
    }
}
