package dev.jaymart.media.tv

import android.content.ComponentName
import android.content.Context
import android.graphics.Bitmap
import android.media.MediaMetadata
import android.media.session.MediaController
import android.media.session.MediaSessionManager
import android.media.session.PlaybackState
import android.net.Uri
import android.os.Build
import android.os.SystemClock
import android.provider.Settings
import android.service.notification.NotificationListenerService
import android.util.Base64
import org.json.JSONObject
import java.io.ByteArrayOutputStream
import java.net.HttpURLConnection
import java.net.URL
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.Executors

/**
 * Listens to active Android TV MediaSessions (YouTube, Netflix, Prime Video, Disney+,
 * Hulu, Max, Apple TV+, Peacock, Paramount+, Plex, SmartTube, etc.) and syncs unfinished
 * playback progress to Media's /api/continue-watching/external endpoint.
 */
class AppWatchSessionService : NotificationListenerService() {

    private val ioExecutor = Executors.newSingleThreadExecutor()
    private val trackedControllers = ConcurrentHashMap<String, Pair<MediaController, MediaController.Callback>>()
    private val lastSyncMs = ConcurrentHashMap<String, Long>()
    private var sessionManager: MediaSessionManager? = null

    private val sessionsChangedListener =
        MediaSessionManager.OnActiveSessionsChangedListener { controllers ->
            attachToControllers(controllers ?: emptyList())
        }

    override fun onListenerConnected() {
        super.onListenerConnected()
        try {
            val mgr = getSystemService(Context.MEDIA_SESSION_SERVICE) as? MediaSessionManager ?: return
            sessionManager = mgr
            val comp = ComponentName(this, AppWatchSessionService::class.java)
            mgr.addOnActiveSessionsChangedListener(sessionsChangedListener, comp)
            attachToControllers(mgr.getActiveSessions(comp))
        } catch (_: Throwable) {
        }
    }

    override fun onListenerDisconnected() {
        super.onListenerDisconnected()
        try {
            sessionManager?.removeOnActiveSessionsChangedListener(sessionsChangedListener)
        } catch (_: Throwable) {
        }
        detachAll()
    }

    override fun onDestroy() {
        detachAll()
        ioExecutor.shutdownNow()
        super.onDestroy()
    }

    private fun detachAll() {
        for ((_, pair) in trackedControllers) {
            try {
                pair.first.unregisterCallback(pair.second)
            } catch (_: Throwable) {
            }
        }
        trackedControllers.clear()
    }

    private fun attachToControllers(controllers: List<MediaController>) {
        val activePkgs = HashSet<String>()
        for (controller in controllers) {
            val pkg = controller.packageName?.trim().orEmpty()
            if (pkg.isEmpty() || IGNORED_PACKAGES.contains(pkg)) continue
            activePkgs.add(pkg)

            if (!trackedControllers.containsKey(pkg)) {
                val cb = object : MediaController.Callback() {
                    override fun onMetadataChanged(metadata: MediaMetadata?) {
                        reportControllerState(controller, force = true)
                    }

                    override fun onPlaybackStateChanged(state: PlaybackState?) {
                        val st = state?.state ?: PlaybackState.STATE_NONE
                        val force = st == PlaybackState.STATE_PAUSED ||
                            st == PlaybackState.STATE_STOPPED ||
                            st == PlaybackState.STATE_NONE
                        reportControllerState(controller, force = force)
                    }

                    override fun onSessionDestroyed() {
                        reportControllerState(controller, force = true)
                        trackedControllers.remove(pkg)
                    }
                }
                try {
                    controller.registerCallback(cb)
                    trackedControllers[pkg] = Pair(controller, cb)
                } catch (_: Throwable) {
                }
            }
            reportControllerState(controller, force = false)
        }

        // Clean up controllers that disappeared
        val stale = trackedControllers.keys.filter { !activePkgs.contains(it) }
        for (pkg in stale) {
            trackedControllers.remove(pkg)?.let { (ctrl, cb) ->
                try {
                    ctrl.unregisterCallback(cb)
                } catch (_: Throwable) {
                }
            }
        }
    }

    private fun reportControllerState(controller: MediaController, force: Boolean) {
        val pkg = controller.packageName?.trim().orEmpty()
        if (pkg.isEmpty() || IGNORED_PACKAGES.contains(pkg)) return
        val meta = controller.metadata ?: return
        val state = controller.playbackState ?: return

        val title = firstNonBlank(
            meta.getString(MediaMetadata.METADATA_KEY_DISPLAY_TITLE),
            meta.getString(MediaMetadata.METADATA_KEY_TITLE)
        )
        if (title.isBlank()) return

        val subtitle = firstNonBlank(
            meta.getString(MediaMetadata.METADATA_KEY_DISPLAY_SUBTITLE),
            meta.getString(MediaMetadata.METADATA_KEY_ARTIST),
            meta.getString(MediaMetadata.METADATA_KEY_ALBUM)
        )

        val durationMs = meta.getLong(MediaMetadata.METADATA_KEY_DURATION).coerceAtLeast(0L)
        var positionMs = state.position.coerceAtLeast(0L)
        if (state.state == PlaybackState.STATE_PLAYING && state.lastPositionUpdateTime > 0L) {
            val delta = (SystemClock.elapsedRealtime() - state.lastPositionUpdateTime).coerceAtLeast(0L)
            positionMs += (delta * state.playbackSpeed).toLong()
        }
        if (durationMs > 0L && positionMs > durationMs) {
            positionMs = durationMs
        }

        val posSec = positionMs / 1000.0
        val durSec = durationMs / 1000.0

        // Skip tiny accidental previews (< 15s played) unless duration is unknown and paused
        if (posSec < 15.0) return
        // Skip ultra-short clips (< 45s total) like ads or trailers
        if (durSec > 0.0 && durSec < 45.0) return

        val throttleKey = "$pkg|$title"
        val now = SystemClock.elapsedRealtime()
        val prev = lastSyncMs[throttleKey] ?: 0L
        if (!force && now - prev < 25_000L) return
        lastSyncMs[throttleKey] = now

        val artUri = firstNonBlank(
            meta.getString(MediaMetadata.METADATA_KEY_ART_URI),
            meta.getString(MediaMetadata.METADATA_KEY_ALBUM_ART_URI),
            meta.getString(MediaMetadata.METADATA_KEY_DISPLAY_ICON_URI)
        )
        val artBmp = if (artUri.startsWith("http://") || artUri.startsWith("https://")) {
            null
        } else {
            meta.getBitmap(MediaMetadata.METADATA_KEY_ART)
                ?: meta.getBitmap(MediaMetadata.METADATA_KEY_ALBUM_ART)
                ?: meta.getBitmap(MediaMetadata.METADATA_KEY_DISPLAY_ICON)
        }

        val payload = JSONObject().apply {
            put("package_name", pkg)
            put("title", title)
            put("subtitle", subtitle)
            put("position_sec", posSec)
            put("duration_sec", durSec)
            put("completed", durSec >= 60.0 && (posSec / durSec) >= 0.92)
            put("source", "media_session")
            if (artUri.startsWith("http://") || artUri.startsWith("https://")) {
                put("artwork_url", artUri)
            } else if (artBmp != null) {
                encodeScaledBitmap(artBmp)?.let { put("artwork_url", it) }
            }
        }

        ioExecutor.execute {
            postExternalWatchProgress(applicationContext, payload)
        }
    }

    companion object {
        private const val PREFS_NAME = "media_tv_prefs"
        private const val KEY_SERVER_URL = "server_url"
        private const val KEY_TV_TOKEN = "tv_device_token"

        private val IGNORED_PACKAGES = setOf(
            "dev.jaymart.media.tv",
            "dev.jaymart.media.tv.debug",
            "com.spotify.tv.android",
            "com.spotify.music",
            "com.pandora.android.atv",
            "com.apple.android.music",
            "com.amazon.mp3",
            "com.google.android.apps.youtube.music"
        )

        fun isEnabled(context: Context): Boolean {
            return try {
                val flat = Settings.Secure.getString(context.contentResolver, "enabled_notification_listeners").orEmpty()
                flat.contains(context.packageName)
            } catch (_: Throwable) {
                false
            }
        }

        private fun firstNonBlank(vararg vals: String?): String {
            for (v in vals) {
                val clean = v?.trim().orEmpty()
                if (clean.isNotEmpty()) return clean
            }
            return ""
        }

        private fun encodeScaledBitmap(src: Bitmap): String? {
            return try {
                val maxSide = 240
                val scale = minOf(1f, maxSide.toFloat() / maxOf(src.width, src.height).coerceAtLeast(1))
                val w = (src.width * scale).toInt().coerceAtLeast(1)
                val h = (src.height * scale).toInt().coerceAtLeast(1)
                val scaled = if (scale < 0.99f) Bitmap.createScaledBitmap(src, w, h, true) else src
                val out = ByteArrayOutputStream()
                scaled.compress(Bitmap.CompressFormat.JPEG, 76, out)
                if (scaled !== src) scaled.recycle()
                val bytes = out.toByteArray()
                if (bytes.size > 32_000) return null
                "data:image/jpeg;base64," + Base64.encodeToString(bytes, Base64.NO_WRAP)
            } catch (_: Throwable) {
                null
            }
        }

        fun postExternalWatchProgress(context: Context, payload: JSONObject) {
            try {
                val prefs = context.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
                val serverUrl = prefs.getString(KEY_SERVER_URL, "")?.trim()?.trimEnd('/').orEmpty()
                val token = prefs.getString(KEY_TV_TOKEN, "")?.trim().orEmpty()
                if (serverUrl.isEmpty() || token.isEmpty()) return

                val url = URL("$serverUrl/api/continue-watching/external")
                val conn = (url.openConnection() as HttpURLConnection).apply {
                    requestMethod = "POST"
                    connectTimeout = 5000
                    readTimeout = 5000
                    doOutput = true
                    setRequestProperty("Content-Type", "application/json")
                    setRequestProperty("Authorization", "Bearer $token")
                }
                conn.outputStream.use { it.write(payload.toString().toByteArray(Charsets.UTF_8)) }
                conn.responseCode
                conn.disconnect()
            } catch (_: Throwable) {
            }
        }

        /**
         * Opportunistically reads Android TV's native WatchNextPrograms ContentProvider
         * whenever OS permissions allow it, bringing in exact deep-link intent URIs.
         */
        fun syncFromWatchNext(context: Context) {
            if (Build.VERSION.SDK_INT < Build.VERSION_CODES.O) return
            try {
                val uri = Uri.parse("content://android.media.tv/watch_next_program")
                val projection = arrayOf(
                    "package_name",
                    "title",
                    "episode_title",
                    "poster_art_uri",
                    "intent_uri",
                    "last_playback_position_millis",
                    "duration_millis",
                    "type"
                )
                context.contentResolver.query(uri, projection, null, null, null)?.use { cursor ->
                    var count = 0
                    while (cursor.moveToNext() && count < 12) {
                        val pkg = cursor.getString(0)?.trim().orEmpty()
                        val title = cursor.getString(1)?.trim().orEmpty()
                        if (pkg.isEmpty() || title.isEmpty() || IGNORED_PACKAGES.contains(pkg)) continue
                        val epTitle = cursor.getString(2)?.trim().orEmpty()
                        val artUri = cursor.getString(3)?.trim().orEmpty()
                        val intentUri = cursor.getString(4)?.trim().orEmpty()
                        val posSec = (cursor.getLong(5).coerceAtLeast(0L)) / 1000.0
                        val durSec = (cursor.getLong(6).coerceAtLeast(0L)) / 1000.0
                        val typeInt = cursor.getInt(7)
                        val mediaType = when (typeInt) {
                            0 -> "movie"
                            1, 2, 3 -> "tv"
                            else -> "video"
                        }
                        val payload = JSONObject().apply {
                            put("package_name", pkg)
                            put("title", title)
                            put("subtitle", epTitle)
                            put("media_type", mediaType)
                            if (artUri.startsWith("http://") || artUri.startsWith("https://")) {
                                put("artwork_url", artUri)
                            }
                            if (intentUri.isNotEmpty()) {
                                put("deep_link_url", intentUri)
                            }
                            put("position_sec", posSec)
                            put("duration_sec", durSec)
                            put("completed", durSec >= 60.0 && (posSec / durSec) >= 0.92)
                            put("source", "watch_next")
                        }
                        postExternalWatchProgress(context, payload)
                        count++
                    }
                }
            } catch (_: SecurityException) {
                // Expected on restricted Google TV builds without READ_EPG_DATA
            } catch (_: Throwable) {
            }
        }
    }
}
