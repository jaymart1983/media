package dev.jaymart.media.tv

import android.app.Activity
import android.content.Intent
import android.widget.Toast
import androidx.core.content.FileProvider
import okhttp3.OkHttpClient
import okhttp3.Request
import org.json.JSONObject
import java.io.File
import java.io.FileOutputStream
import java.util.concurrent.Executors
import java.util.concurrent.TimeUnit

object SelfUpdater {

    private val executor = Executors.newSingleThreadExecutor()
    private val client = OkHttpClient.Builder()
        .connectTimeout(15, TimeUnit.SECONDS)
        .readTimeout(60, TimeUnit.SECONDS)
        .followRedirects(true)
        .build()

    /**
     * Checks server for newer release and, if found, downloads & launches the Android package installer.
     * Periodic silent badge checks happen cleanly inside /tv WebView via /api/tv-app/latest.
     */
    fun checkForUpdate(
        activity: Activity,
        serverUrl: String,
        tvDeviceToken: String,
        currentVersionCode: Int
    ) {
        val base = serverUrl.trimEnd('/')
        val token = tvDeviceToken.trim()
        if (base.isEmpty() || token.isEmpty()) return

        executor.execute {
            try {
                val req = Request.Builder()
                    .url("$base/api/tv-app/latest?force=1")
                    .header("Authorization", "Bearer $token")
                    .get()
                    .build()
                client.newCall(req).execute().use { resp ->
                    if (!resp.isSuccessful) return@execute
                    val body = resp.body?.string() ?: return@execute
                    val json = JSONObject(body)
                    val remoteCode = json.optInt("version_code", 0)
                    val apkPath = json.optString("apk_url", "/api/tv/app/latest.apk")
                    if (remoteCode <= currentVersionCode) return@execute

                    val downloadUrl = if (apkPath.startsWith("http://") || apkPath.startsWith("https://")) {
                        apkPath
                    } else {
                        "$base$apkPath"
                    }
                    downloadAndInstall(activity, downloadUrl, token)
                }
            } catch (_: Exception) {
                // Silent check failure; do not interrupt TV UI
            }
        }
    }

    fun downloadAndInstall(activity: Activity, apkUrl: String, tvDeviceToken: String) {
        activity.runOnUiThread {
            Toast.makeText(activity, "Downloading Media TV update…", Toast.LENGTH_SHORT).show()
        }
        executor.execute {
            try {
                val reqBuilder = Request.Builder().url(apkUrl).get()
                if (tvDeviceToken.isNotBlank()) {
                    reqBuilder.header("Authorization", "Bearer $tvDeviceToken")
                }
                client.newCall(reqBuilder.build()).execute().use { resp ->
                    if (!resp.isSuccessful) {
                        activity.runOnUiThread {
                            Toast.makeText(activity, "Update download failed (HTTP ${resp.code}).", Toast.LENGTH_LONG).show()
                        }
                        return@execute
                    }
                    val input = resp.body?.byteStream() ?: return@execute
                    val dir = File(activity.cacheDir, "updates").apply { mkdirs() }
                    val apkFile = File(dir, "media-tv-update.apk")
                    FileOutputStream(apkFile).use { out ->
                        input.copyTo(out)
                    }

                    val uri = FileProvider.getUriForFile(
                        activity,
                        "${activity.packageName}.fileprovider",
                        apkFile
                    )
                    val intent = Intent(Intent.ACTION_VIEW).apply {
                        setDataAndType(uri, "application/vnd.android.package-archive")
                        addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                        addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
                    }
                    activity.runOnUiThread {
                        activity.startActivity(intent)
                    }
                }
            } catch (_: Exception) {
                activity.runOnUiThread {
                    Toast.makeText(activity, "Update download failed.", Toast.LENGTH_LONG).show()
                }
            }
        }
    }
}
