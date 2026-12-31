package dev.jaymart.media.tv

import android.graphics.BitmapFactory
import android.net.Uri
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.view.KeyEvent
import android.view.View
import android.widget.FrameLayout
import android.widget.ImageView
import android.widget.ProgressBar
import android.widget.TextView
import androidx.annotation.OptIn
import androidx.appcompat.app.AppCompatActivity
import androidx.media3.common.C
import androidx.media3.common.MediaItem
import androidx.media3.common.MimeTypes
import androidx.media3.common.PlaybackException
import androidx.media3.common.Player
import androidx.media3.common.util.UnstableApi
import androidx.media3.datasource.okhttp.OkHttpDataSource
import androidx.media3.exoplayer.DefaultLoadControl
import androidx.media3.exoplayer.ExoPlayer
import androidx.media3.exoplayer.source.DefaultMediaSourceFactory
import androidx.media3.exoplayer.upstream.DefaultAllocator
import androidx.media3.ui.PlayerView
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import org.json.JSONArray
import org.json.JSONObject
import java.util.concurrent.Executors
import java.util.concurrent.TimeUnit

@OptIn(UnstableApi::class)
class PlayerActivity : AppCompatActivity() {

    private lateinit var playerView: PlayerView
    private lateinit var titleBanner: TextView
    private lateinit var splashContainer: FrameLayout
    private lateinit var coverArtView: ImageView
    private lateinit var loadingSpinner: ProgressBar
    private lateinit var errorText: TextView
    private var player: ExoPlayer? = null

    private var serverUrl: String = ""
    private var itemId: String = ""
    private var tvToken: String = ""
    private var firstFrameRendered: Boolean = false

    private val mainHandler = Handler(Looper.getMainLooper())
    private val ioExecutor = Executors.newSingleThreadExecutor()
    private val httpClient = OkHttpClient.Builder()
        .connectTimeout(15, TimeUnit.SECONDS)
        .readTimeout(45, TimeUnit.SECONDS)
        .build()

    private val progressSyncRunnable = object : Runnable {
        override fun run() {
            syncWatchProgress()
            mainHandler.postDelayed(this, 15_000L)
        }
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        setContentView(R.layout.activity_player)

        playerView = findViewById(R.id.playerView)
        titleBanner = findViewById(R.id.playerTitleBanner)
        splashContainer = findViewById(R.id.playerSplashContainer)
        coverArtView = findViewById(R.id.playerCoverArt)
        loadingSpinner = findViewById(R.id.playerLoadingSpinner)
        errorText = findViewById(R.id.playerErrorText)

        val streamUrl = intent.getStringExtra(EXTRA_STREAM_URL).orEmpty()
        val title = intent.getStringExtra(EXTRA_TITLE).orEmpty()
        val coverUrl = intent.getStringExtra(EXTRA_COVER_URL).orEmpty()
        val resumeSec = intent.getDoubleExtra(EXTRA_RESUME_SEC, 0.0)
        val headersJson = intent.getStringExtra(EXTRA_HEADERS_JSON).orEmpty()
        val subtitlesJson = intent.getStringExtra(EXTRA_SUBTITLES_JSON).orEmpty()
        itemId = intent.getStringExtra(EXTRA_ITEM_ID).orEmpty()
        tvToken = intent.getStringExtra(EXTRA_TV_TOKEN).orEmpty()
        serverUrl = intent.getStringExtra(EXTRA_SERVER_URL).orEmpty().trimEnd('/')

        titleBanner.text = title.ifBlank { "Media Cinema" }
        if (streamUrl.isBlank()) {
            finish()
            return
        }

        if (coverUrl.isNotBlank()) {
            loadCoverBitmap(coverUrl)
        }

        initializePlayer(streamUrl, resumeSec, headersJson, subtitlesJson)
    }

    private fun loadCoverBitmap(coverUrl: String) {
        ioExecutor.execute {
            try {
                val reqBuilder = Request.Builder().url(coverUrl)
                if (tvToken.isNotBlank() && coverUrl.startsWith(serverUrl)) {
                    reqBuilder.header("Authorization", "Bearer $tvToken")
                }
                httpClient.newCall(reqBuilder.build()).execute().use { resp ->
                    if (!resp.isSuccessful) return@use
                    val bytes = resp.body?.bytes() ?: return@use
                    val opts = BitmapFactory.Options().apply { inJustDecodeBounds = true }
                    BitmapFactory.decodeByteArray(bytes, 0, bytes.size, opts)
                    var sample = 1
                    while (opts.outWidth / sample > 960 || opts.outHeight / sample > 540) {
                        sample *= 2
                    }
                    val decodeOpts = BitmapFactory.Options().apply { inSampleSize = sample }
                    val bmp = BitmapFactory.decodeByteArray(bytes, 0, bytes.size, decodeOpts) ?: return@use
                    mainHandler.post {
                        if (!isFinishing && !isDestroyed && !firstFrameRendered) {
                            coverArtView.setImageBitmap(bmp)
                        }
                    }
                }
            } catch (_: Throwable) {
                // Non-fatal: spinner still shows cleanly on dark backdrop
            }
        }
    }

    private fun hideSplash() {
        if (firstFrameRendered) return
        firstFrameRendered = true
        splashContainer.visibility = View.GONE
        coverArtView.setImageDrawable(null)
    }

    private fun initializePlayer(
        streamUrl: String,
        resumeSec: Double,
        headersJson: String,
        subtitlesJson: String
    ) {
        val headers = parseHeaders(headersJson)
        val dataSourceFactory = OkHttpDataSource.Factory(httpClient).apply {
            if (headers.isNotEmpty()) {
                setDefaultRequestProperties(headers)
            }
        }

        // Memory-safe bounded buffer ceiling (24 MB max) prevents OutOfMemoryError on Chromecast HD
        // during high-bitrate HLS/Direct Play movies while starting playback in 1.5s.
        val loadControl = DefaultLoadControl.Builder()
            .setAllocator(DefaultAllocator(true, C.DEFAULT_BUFFER_SEGMENT_SIZE))
            .setBufferDurationsMs(
                12_000,
                25_000,
                1_500,
                3_000
            )
            .setTargetBufferBytes(24 * 1024 * 1024)
            .setPrioritizeTimeOverSizeThresholds(false)
            .build()

        val mediaSourceFactory = DefaultMediaSourceFactory(dataSourceFactory)
        val exo = ExoPlayer.Builder(this)
            .setMediaSourceFactory(mediaSourceFactory)
            .setLoadControl(loadControl)
            .build()

        val mediaItemBuilder = MediaItem.Builder().setUri(Uri.parse(streamUrl))
        val subtitleConfigs = parseSubtitles(subtitlesJson)
        if (subtitleConfigs.isNotEmpty()) {
            mediaItemBuilder.setSubtitleConfigurations(subtitleConfigs)
        }

        exo.setMediaItem(mediaItemBuilder.build())
        if (resumeSec > 5.0) {
            exo.seekTo((resumeSec * 1000.0).toLong())
        }
        exo.playWhenReady = true
        exo.addListener(object : Player.Listener {
            override fun onRenderedFirstFrame() {
                hideSplash()
            }

            override fun onPlaybackStateChanged(playbackState: Int) {
                if (playbackState == Player.STATE_READY && !firstFrameRendered) {
                    // Fallback hide if audio-only or surface already ready
                    mainHandler.postDelayed({ hideSplash() }, 250L)
                } else if (playbackState == Player.STATE_ENDED) {
                    syncWatchProgress(forceCompleted = true)
                    finish()
                }
            }

            override fun onPlayerError(error: PlaybackException) {
                loadingSpinner.visibility = View.GONE
                splashContainer.visibility = View.VISIBLE
                errorText.text = error.localizedMessage ?: "Playback error (${error.errorCodeName})"
                errorText.visibility = View.VISIBLE
            }
        })
        exo.prepare()

        player = exo
        playerView.player = exo
        playerView.hideController()
        playerView.setControllerVisibilityListener(
            PlayerView.ControllerVisibilityListener { visibility ->
                titleBanner.visibility = if (firstFrameRendered) visibility else View.GONE
            }
        )
        mainHandler.postDelayed(progressSyncRunnable, 15_000L)
    }

    private fun parseHeaders(raw: String): Map<String, String> {
        val map = mutableMapOf<String, String>()
        if (raw.isBlank()) return map
        try {
            val obj = JSONObject(raw)
            val keys = obj.keys()
            while (keys.hasNext()) {
                val k = keys.next()
                val v = obj.optString(k)
                if (k.isNotBlank() && v.isNotBlank()) {
                    map[k] = v
                }
            }
        } catch (_: Exception) {
            // ignore malformed headers
        }
        return map
    }

    private fun parseSubtitles(raw: String): List<MediaItem.SubtitleConfiguration> {
        val out = mutableListOf<MediaItem.SubtitleConfiguration>()
        if (raw.isBlank()) return out
        try {
            val arr = JSONArray(raw)
            for (i in 0 until arr.length()) {
                val item = arr.optJSONObject(i) ?: continue
                val url = item.optString("url")
                if (url.isBlank()) continue
                val lang = item.optString("language").ifBlank { "en" }
                val label = item.optString("label").ifBlank { lang.uppercase() }
                val cfg = MediaItem.SubtitleConfiguration.Builder(Uri.parse(url))
                    .setMimeType(MimeTypes.TEXT_VTT)
                    .setLanguage(lang)
                    .setLabel(label)
                    .build()
                out.add(cfg)
            }
        } catch (_: Exception) {
            // ignore malformed subtitles list
        }
        return out
    }

    private fun syncWatchProgress(forceCompleted: Boolean = false) {
        val exo = player ?: return
        if (serverUrl.isBlank() || itemId.isBlank()) return
        val posSec = (exo.currentPosition / 1000.0).coerceAtLeast(0.0)
        val durSec = if (exo.duration > 0) exo.duration / 1000.0 else 0.0
        val payload = JSONObject().apply {
            put("position_sec", posSec)
            put("duration_sec", durSec)
            if (forceCompleted) {
                put("completed", true)
            }
        }.toString()

        ioExecutor.execute {
            try {
                val body = payload.toRequestBody("application/json; charset=utf-8".toMediaType())
                val reqBuilder = Request.Builder()
                    .url("$serverUrl/api/watch-progress/$itemId")
                    .put(body)
                if (tvToken.isNotBlank()) {
                    reqBuilder.header("Authorization", "Bearer $tvToken")
                }
                httpClient.newCall(reqBuilder.build()).execute().use { /* ignore */ }
            } catch (_: Exception) {
                // non-fatal background sync error
            }
        }
    }

    override fun onKeyDown(keyCode: Int, event: KeyEvent?): Boolean {
        val exo = player ?: return super.onKeyDown(keyCode, event)
        return when (keyCode) {
            KeyEvent.KEYCODE_MEDIA_PLAY_PAUSE,
            KeyEvent.KEYCODE_DPAD_CENTER,
            KeyEvent.KEYCODE_ENTER -> {
                if (exo.isPlaying) {
                    exo.pause()
                    syncWatchProgress()
                } else {
                    exo.play()
                }
                playerView.showController()
                true
            }
            KeyEvent.KEYCODE_DPAD_LEFT,
            KeyEvent.KEYCODE_MEDIA_REWIND -> {
                exo.seekTo((exo.currentPosition - 10_000L).coerceAtLeast(0L))
                playerView.showController()
                true
            }
            KeyEvent.KEYCODE_DPAD_RIGHT,
            KeyEvent.KEYCODE_MEDIA_FAST_FORWARD -> {
                val target = exo.currentPosition + 30_000L
                val maxPos = if (exo.duration > 0) exo.duration else target
                exo.seekTo(target.coerceAtMost(maxPos))
                playerView.showController()
                true
            }
            KeyEvent.KEYCODE_BACK -> {
                syncWatchProgress()
                finish()
                true
            }
            else -> super.onKeyDown(keyCode, event)
        }
    }

    override fun onPause() {
        super.onPause()
        syncWatchProgress()
        player?.pause()
    }

    override fun onDestroy() {
        mainHandler.removeCallbacks(progressSyncRunnable)
        syncWatchProgress()
        player?.release()
        player = null
        ioExecutor.shutdown()
        super.onDestroy()
    }

    companion object {
        const val EXTRA_STREAM_URL = "stream_url"
        const val EXTRA_TITLE = "title"
        const val EXTRA_COVER_URL = "cover_url"
        const val EXTRA_RESUME_SEC = "resume_sec"
        const val EXTRA_HEADERS_JSON = "headers_json"
        const val EXTRA_SUBTITLES_JSON = "subtitles_json"
        const val EXTRA_ITEM_ID = "item_id"
        const val EXTRA_TV_TOKEN = "tv_token"
        const val EXTRA_SERVER_URL = "server_url"
    }
}
