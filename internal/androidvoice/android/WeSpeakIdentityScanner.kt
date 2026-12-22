package dev.mygo

import android.app.Activity
import android.os.Bundle
import android.view.WindowManager
import com.google.zxing.client.android.Intents
import com.journeyapps.barcodescanner.CaptureActivity
import com.journeyapps.barcodescanner.ScanOptions
import org.json.JSONObject

// The embedded scanner requests CAMERA only when launched. No external intent,
// gallery or file is involved. Hide the preview from screenshots and Recents.
class WeSpeakIdentityScanner : CaptureActivity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        window.addFlags(WindowManager.LayoutParams.FLAG_SECURE)
        super.onCreate(savedInstanceState)
    }

    companion object {
        fun launch(reply: PluginReply) {
            val intent = ScanOptions()
                .setCaptureActivity(WeSpeakIdentityScanner::class.java)
                .setDesiredBarcodeFormats(ScanOptions.QR_CODE)
                .setPrompt("请扫描自己电脑上 WeSpeak 显示的身份二维码")
                .setBeepEnabled(false)
                .setBarcodeImageEnabled(false)
                .setTimeout(60000L)
                .addExtra(Intents.Scan.SHOW_MISSING_CAMERA_PERMISSION_DIALOG, false)
                .createScanIntent(PluginHost.context)
            PluginHost.startForResult(intent) { result, data ->
                val response = JSONObject()
                when {
                    result == Activity.RESULT_OK ->
                        response.put("code", data?.getStringExtra(Intents.Scan.RESULT))
                    data?.getBooleanExtra(Intents.Scan.MISSING_CAMERA_PERMISSION, false) == true ->
                        response.put("denied", true)
                    data?.getBooleanExtra(Intents.Scan.TIMEOUT, false) == true ->
                        response.put("timeout", true)
                    // Back or another cancellation returns no content.
                }
                reply.success(response)
            }
        }
    }
}
