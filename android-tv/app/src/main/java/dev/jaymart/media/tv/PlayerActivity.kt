package dev.jaymart.media.tv

import android.graphics.BitmapFactory
import android.net.Uri
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.view.KeyEvent
import android.view.View
import android.view.WindowManager
import android.widget.Button
import android.widget.FrameLayout
import android.widget.ImageView
import android.widget.LinearLayout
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
import androidx.media3.exoplayer.SeekParameters
import androidx.media3.exoplayer.source.DefaultMediaSourceFactory
import androidx.media3.exoplayer.upstream.DefaultAllocator
import androidx.media3.exoplayer.upstream.DefaultLoadErrorHandlingPolicy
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
    private lateinit var controlsOverlay: LinearLayout
    private lateinit var posText: TextView
    private lateinit var durText: TextView
    private lateinit var progressBar: ProgressBar
    private lateinit var btnRewind: Button
    private lateinit var btnPlayPause: Button
    private lateinit var btnForward: Button
    private lateinit var btnStep: Button
    private lateinit var btnSkipIntro: Button
    private lateinit var postCreditBanner: LinearLayout
    private lateinit var btnSkipPostCredit: Button
    private lateinit var upNextCard: LinearLayout
    private lateinit var upNextPoster: ImageView
    private lateinit var upNextReason: TextView
    private lateinit var upNextCountdownText: TextView
    private lateinit var upNextTitle: TextView
    private lateinit var upNextSubtitle: TextView
    private lateinit var btnUpNextPlay: Button
    private lateinit var btnUpNextStop: Button
    private var controlButtons: List<Button> = emptyList()
    private var player: ExoPlayer? = null

    private var serverUrl: String = ""
    private var itemId: String = ""
    private var tvToken: String = ""
    private var viewerId: String = ""
    private var rawHeadersJson: String = ""
    private var firstFrameRendered: Boolean = false
    private var controlsVisible: Boolean = false
    private var stepMode: Boolean = false
    private var lastKnownPosMs: Long = 0L
    private var lastKnownDurMs: Long = 0L
    private var lastCompleted: Boolean = false
    private var transientRetryCount: Int = 0
    private var pendingRetryRunnable: Runnable? = null

    // Intro / Credits / Post-Credit Scene & Smart Up-Next state
    private var introStartSec: Double = 0.0
    private var introEndSec: Double = 0.0
    private var creditsStartSec: Double = 0.0
    private var hasPostCredits: Boolean = false
    private var postCreditScenes: List<PostCreditSceneInfo> = emptyList()
    private var upNextTriggerSec: Double = 0.0
    private var upNextInfo: UpNextInfo? = null
    private var upNextVisible: Boolean = false
    private var upNextDismissed: Boolean = false
    private var upNextCountdownSec: Int = 15

    data class PostCreditSceneInfo(val startSec: Double, val endSec: Double, val label: String)
    data class UpNextInfo(
        val libraryItemId: String,
        val title: String,
        val subtitle: String,
        val reason: String,
        val posterUrl: String
    )

    private val mainHandler = Handler(Looper.getMainLooper())
    private val ioExecutor = Executors.newSingleThreadExecutor()
    private val httpClient = OkHttpClient.Builder()
        .connectTimeout(15, TimeUnit.SECONDS)
        .readTimeout(45, TimeUnit.SECONDS)
        .build()

    // Save watch progress to Postgres every 1 minute (60s) during playback (plus on pause/stop/error/exit)
    private val progressSyncRunnable = object : Runnable {
        override fun run() {
            syncWatchProgress()
            mainHandler.postDelayed(this, PROGRESS_SYNC_INTERVAL_MS)
        }
    }

    private val hideControlsRunnable = Runnable {
        if (controlsVisible && player?.isPlaying == true) {
            hideControls()
        }
    }

    private val uiProgressRunnable = object : Runnable {
        override fun run() {
            if (controlsVisible && !stepMode) {
                refreshControlsUI()
                mainHandler.postDelayed(this, 400L)
            }
        }
    }

    private val markerCheckRunnable = object : Runnable {
        override fun run() {
            checkMarkersAndUpNext()
            mainHandler.postDelayed(this, 1_000L)
        }
    }

    private val upNextTickRunnable = object : Runnable {
        override fun run() {
            if (!upNextVisible || upNextDismissed) return
            upNextCountdownSec -= 1
            if (upNextCountdownSec <= 0) {
                triggerPlayUpNext()
                return
            }
            upNextCountdownText.text = "Play in ${upNextCountdownSec}s"
            mainHandler.postDelayed(this, 1_000L)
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
        controlsOverlay = findViewById(R.id.playerControlsOverlay)
        posText = findViewById(R.id.playerPosText)
        durText = findViewById(R.id.playerDurText)
        progressBar = findViewById(R.id.playerProgressBar)
        btnRewind = findViewById(R.id.playerBtnRewind)
        btnPlayPause = findViewById(R.id.playerBtnPlayPause)
        btnForward = findViewById(R.id.playerBtnForward)
        btnStep = findViewById(R.id.playerBtnStep)
        btnSkipIntro = findViewById(R.id.playerBtnSkipIntro)
        postCreditBanner = findViewById(R.id.playerPostCreditBanner)
        btnSkipPostCredit = findViewById(R.id.playerBtnSkipPostCredit)
        upNextCard = findViewById(R.id.playerUpNextCard)
        upNextPoster = findViewById(R.id.playerUpNextPoster)
        upNextReason = findViewById(R.id.playerUpNextReason)
        upNextCountdownText = findViewById(R.id.playerUpNextCountdown)
        upNextTitle = findViewById(R.id.playerUpNextTitle)
        upNextSubtitle = findViewById(R.id.playerUpNextSubtitle)
        btnUpNextPlay = findViewById(R.id.playerBtnUpNextPlay)
        btnUpNextStop = findViewById(R.id.playerBtnUpNextStop)
        controlButtons = listOf(btnRewind, btnPlayPause, btnForward, btnStep)

        btnSkipIntro.setOnClickListener {
            val exo = player ?: return@setOnClickListener
            if (introEndSec > 0.0) {
                exo.seekTo((introEndSec * 1000.0).toLong())
                btnSkipIntro.visibility = View.GONE
            }
        }
        btnSkipPostCredit.setOnClickListener {
            val exo = player ?: return@setOnClickListener
            val posSec = exo.currentPosition / 1000.0
            val nextSc = postCreditScenes.firstOrNull { it.startSec > posSec + 2.0 }
            if (nextSc != null) {
                exo.seekTo((nextSc.startSec * 1000.0).toLong())
            }
        }
        btnUpNextPlay.setOnClickListener { triggerPlayUpNext() }
        btnUpNextStop.setOnClickListener { cancelUpNextOverlay() }

        btnRewind.setOnClickListener {
            seekRelative(-10_000L)
            scheduleControlsAutoHide()
        }
        btnPlayPause.setOnClickListener {
            togglePlayPause()
        }
        btnForward.setOnClickListener {
            seekRelative(30_000L)
            scheduleControlsAutoHide()
        }
        btnStep.setOnClickListener {
            enterStepMode()
        }

        val streamUrl = intent.getStringExtra(EXTRA_STREAM_URL).orEmpty()
        val title = intent.getStringExtra(EXTRA_TITLE).orEmpty()
        val coverUrl = intent.getStringExtra(EXTRA_COVER_URL).orEmpty()
        val resumeSec = intent.getDoubleExtra(EXTRA_RESUME_SEC, 0.0)
        val headersJson = intent.getStringExtra(EXTRA_HEADERS_JSON).orEmpty()
        val subtitlesJson = intent.getStringExtra(EXTRA_SUBTITLES_JSON).orEmpty()
        rawHeadersJson = headersJson
        itemId = intent.getStringExtra(EXTRA_ITEM_ID).orEmpty()
        tvToken = intent.getStringExtra(EXTRA_TV_TOKEN).orEmpty()
        serverUrl = intent.getStringExtra(EXTRA_SERVER_URL).orEmpty().trimEnd('/')
        viewerId = intent.getStringExtra(EXTRA_VIEWER_ID).orEmpty().trim()

        titleBanner.text = title.ifBlank { "Media Cinema" }
        if (streamUrl.isBlank()) {
            finish()
            return
        }

        if (coverUrl.isNotBlank()) {
            loadCoverBitmap(coverUrl)
        }

        initializePlayer(streamUrl, resumeSec, headersJson, subtitlesJson)
        fetchUpNextAndMarkers()
        mainHandler.postDelayed(markerCheckRunnable, 1_000L)
    }

    private fun fetchUpNextAndMarkers() {
        if (serverUrl.isBlank() || itemId.isBlank()) return
        val targetItemId = itemId
        val vqs = if (viewerId.isNotBlank()) "?viewer_id=${Uri.encode(viewerId)}" else ""
        ioExecutor.execute {
            try {
                val reqBuilder = Request.Builder()
                    .url("$serverUrl/api/playback/$targetItemId/up-next$vqs")
                    .get()
                if (tvToken.isNotBlank()) {
                    reqBuilder.header("Authorization", "Bearer $tvToken")
                }
                httpClient.newCall(reqBuilder.build()).execute().use { resp ->
                    if (!resp.isSuccessful) return@use
                    val bodyStr = resp.body?.string() ?: return@use
                    val obj = JSONObject(bodyStr)
                    val mk = obj.optJSONObject("markers")
                    val iStart = mk?.optDouble("intro_start_sec", 0.0) ?: 0.0
                    val iEnd = mk?.optDouble("intro_end_sec", 0.0) ?: 0.0
                    val cStart = mk?.optDouble("credits_start_sec", 0.0) ?: 0.0
                    val hasPost = mk?.optBoolean("has_post_credits", false) ?: false
                    val scenes = mutableListOf<PostCreditSceneInfo>()
                    val scArr = mk?.optJSONArray("post_credit_scenes")
                    if (scArr != null) {
                        for (i in 0 until scArr.length()) {
                            val sc = scArr.optJSONObject(i) ?: continue
                            scenes.add(
                                PostCreditSceneInfo(
                                    startSec = sc.optDouble("start_sec", 0.0),
                                    endSec = sc.optDouble("end_sec", 0.0),
                                    label = sc.optString("label", "Post-Credit Scene")
                                )
                            )
                        }
                    }
                    val trigSec = obj.optDouble("trigger_sec", 0.0)
                    val unObj = obj.optJSONObject("up_next")
                    val parsedUpNext = if (unObj != null && unObj.optString("library_item_id").isNotBlank()) {
                        UpNextInfo(
                            libraryItemId = unObj.optString("library_item_id"),
                            title = unObj.optString("title", "Up Next"),
                            subtitle = unObj.optString("subtitle", ""),
                            reason = unObj.optString("reason", "Up Next"),
                            posterUrl = unObj.optString("poster_url", "")
                        )
                    } else null

                    mainHandler.post {
                        if (isFinishing || isDestroyed || itemId != targetItemId) return@post
                        introStartSec = iStart
                        introEndSec = iEnd
                        creditsStartSec = cStart
                        hasPostCredits = hasPost
                        postCreditScenes = scenes
                        upNextTriggerSec = trigSec
                        upNextInfo = parsedUpNext
                        if (parsedUpNext != null && parsedUpNext.posterUrl.isNotBlank()) {
                            loadUpNextPoster(parsedUpNext.posterUrl)
                        }
                    }
                }
            } catch (_: Throwable) {
                // non-fatal background enrichment
            }
        }
    }

    private fun loadUpNextPoster(rawUrl: String) {
        val fullUrl = if (rawUrl.startsWith("http://") || rawUrl.startsWith("https://")) rawUrl else "$serverUrl$rawUrl"
        ioExecutor.execute {
            try {
                val reqBuilder = Request.Builder().url(fullUrl)
                if (tvToken.isNotBlank() && fullUrl.startsWith(serverUrl)) {
                    reqBuilder.header("Authorization", "Bearer $tvToken")
                }
                httpClient.newCall(reqBuilder.build()).execute().use { resp ->
                    if (!resp.isSuccessful) return@use
                    val bytes = resp.body?.bytes() ?: return@use
                    val bmp = BitmapFactory.decodeByteArray(bytes, 0, bytes.size) ?: return@use
                    mainHandler.post {
                        if (!isFinishing && !isDestroyed) {
                            upNextPoster.setImageBitmap(bmp)
                            upNextPoster.visibility = View.VISIBLE
                        }
                    }
                }
            } catch (_: Throwable) {
            }
        }
    }

    private fun checkMarkersAndUpNext() {
        val exo = player ?: return
        if (stepMode || !firstFrameRendered) {
            btnSkipIntro.visibility = View.GONE
            postCreditBanner.visibility = View.GONE
            return
        }
        val posSec = (exo.currentPosition / 1000.0).coerceAtLeast(0.0)
        val durSec = (exo.duration.takeIf { it > 0L } ?: lastKnownDurMs) / 1000.0

        // 1. Skip Intro button during [intro_start_sec, intro_end_sec]
        val inIntro = introEndSec > introStartSec && posSec >= introStartSec && posSec < introEndSec - 1.0
        btnSkipIntro.visibility = if (inIntro && !upNextVisible && !controlsVisible) View.VISIBLE else View.GONE

        // 2. Post-Credit Scene Banner during credits when hasPostCredits == true
        val nextPostScene = postCreditScenes.firstOrNull { it.startSec > posSec + 2.0 }
        val lastPostEnd = postCreditScenes.maxOfOrNull { it.endSec } ?: durSec
        val inPostCreditWait = hasPostCredits && creditsStartSec > 0.0 && posSec >= creditsStartSec && !upNextVisible &&
            (nextPostScene != null || postCreditScenes.isEmpty() || posSec < lastPostEnd)
        if (inPostCreditWait && !controlsVisible) {
            postCreditBanner.visibility = View.VISIBLE
            if (nextPostScene != null) {
                btnSkipPostCredit.text = "Skip to ${nextPostScene.label.ifBlank { "Post-Credit Scene" }} ⏭"
                btnSkipPostCredit.visibility = View.VISIBLE
            } else {
                btnSkipPostCredit.visibility = View.GONE
            }
        } else {
            postCreditBanner.visibility = View.GONE
        }

        // 3. Up-Next Overlay (15s countdown) — delayed until AFTER last post-credit scene if hasPostCredits == true
        if (upNextInfo != null && !upNextVisible && !upNextDismissed && durSec > 60.0) {
            val trigger = when {
                upNextTriggerSec > 0.0 -> upNextTriggerSec
                hasPostCredits -> durSec - 3.0
                creditsStartSec > 0.0 -> creditsStartSec
                else -> durSec - 20.0
            }
            if (posSec >= trigger) {
                showUpNextOverlay()
            }
        }
    }

    private fun showUpNextOverlay() {
        val next = upNextInfo ?: return
        if (upNextVisible || upNextDismissed) return
        hideControls()
        btnSkipIntro.visibility = View.GONE
        postCreditBanner.visibility = View.GONE
        upNextVisible = true
        upNextCountdownSec = 15
        upNextReason.text = next.reason
        upNextCountdownText.text = "Play in ${upNextCountdownSec}s"
        upNextTitle.text = next.title
        upNextSubtitle.text = next.subtitle
        upNextSubtitle.visibility = if (next.subtitle.isNotBlank()) View.VISIBLE else View.GONE
        upNextCard.visibility = View.VISIBLE
        btnUpNextPlay.requestFocus()
        mainHandler.removeCallbacks(upNextTickRunnable)
        mainHandler.postDelayed(upNextTickRunnable, 1_000L)
    }

    private fun cancelUpNextOverlay() {
        mainHandler.removeCallbacks(upNextTickRunnable)
        upNextVisible = false
        upNextDismissed = true
        upNextCard.visibility = View.GONE
    }

    private fun triggerPlayUpNext() {
        val next = upNextInfo ?: return
        mainHandler.removeCallbacks(upNextTickRunnable)
        upNextVisible = false
        upNextCard.visibility = View.GONE
        syncWatchProgress(forceCompleted = true)

        // Seamless in-player transition to next movie/episode carrying forward the SAME viewerId
        val nextItemId = next.libraryItemId
        val vqs = if (viewerId.isNotBlank()) "?viewer_id=${Uri.encode(viewerId)}" else ""
        splashContainer.visibility = View.VISIBLE
        loadingSpinner.visibility = View.VISIBLE
        errorText.visibility = View.GONE
        firstFrameRendered = false

        ioExecutor.execute {
            try {
                val reqBuilder = Request.Builder()
                    .url("$serverUrl/api/stream/$nextItemId/info$vqs")
                    .get()
                if (tvToken.isNotBlank()) {
                    reqBuilder.header("Authorization", "Bearer $tvToken")
                }
                httpClient.newCall(reqBuilder.build()).execute().use { resp ->
                    if (!resp.isSuccessful) {
                        mainHandler.post { finishWithProgressResult() }
                        return@use
                    }
                    val obj = JSONObject(resp.body?.string().orEmpty())
                    val itObj = obj.optJSONObject("item")
                    val directPath = obj.optString("direct_play_url")
                    val hlsPath = obj.optString("hls_url")
                    val itemW = itObj?.optInt("width", 0) ?: 0
                    val itemH = itObj?.optInt("height", 0) ?: 0
                    val vc = itObj?.optString("video_codec", "").orEmpty().lowercase()
                    val canDirect = itemW <= 1920 && itemH <= 1088 && (vc == "h264" || vc == "avc" || vc == "hevc" || vc == "h265" || vc.isEmpty())
                    val chosenPath = if (canDirect && directPath.isNotBlank()) directPath else hlsPath
                    val nextUrl = if (chosenPath.startsWith("http://") || chosenPath.startsWith("https://")) chosenPath else "$serverUrl$chosenPath"
                    val nextTitle = itObj?.optString("title", next.title).orEmpty().ifBlank { next.title }

                    mainHandler.post {
                        if (isFinishing || isDestroyed) return@post
                        itemId = nextItemId
                        titleBanner.text = nextTitle
                        lastKnownPosMs = 0L
                        lastKnownDurMs = 0L
                        lastCompleted = false
                        introStartSec = 0.0
                        introEndSec = 0.0
                        creditsStartSec = 0.0
                        hasPostCredits = false
                        postCreditScenes = emptyList()
                        upNextTriggerSec = 0.0
                        upNextInfo = null
                        upNextDismissed = false
                        upNextPoster.visibility = View.GONE
                        val activeExo = player
                        if (activeExo != null) {
                            activeExo.setMediaItem(MediaItem.Builder().setUri(Uri.parse(nextUrl)).build())
                            activeExo.seekTo(0L)
                            activeExo.prepare()
                            activeExo.playWhenReady = true
                        }
                        fetchUpNextAndMarkers()
                    }
                }
            } catch (_: Throwable) {
                mainHandler.post { finishWithProgressResult() }
            }
        }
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

    private fun setKeepScreenOn(keepOn: Boolean) {
        if (keepOn) {
            window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
        } else {
            window.clearFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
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
            .setLoadErrorHandlingPolicy(DefaultLoadErrorHandlingPolicy(6))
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
            lastKnownPosMs = (resumeSec * 1000.0).toLong()
            exo.seekTo(lastKnownPosMs)
        }
        exo.playWhenReady = true
        exo.addListener(object : Player.Listener {
            override fun onIsPlayingChanged(isPlaying: Boolean) {
                setKeepScreenOn(isPlaying)
                if (!stepMode) {
                    refreshControlsUI()
                    if (isPlaying && controlsVisible) {
                        scheduleControlsAutoHide()
                    } else if (!isPlaying) {
                        mainHandler.removeCallbacks(hideControlsRunnable)
                    }
                }
            }

            override fun onRenderedFirstFrame() {
                transientRetryCount = 0
                errorText.visibility = View.GONE
                hideSplash()
            }

            override fun onPlaybackStateChanged(playbackState: Int) {
                if (playbackState == Player.STATE_READY) {
                    transientRetryCount = 0
                    errorText.visibility = View.GONE
                    if (exo.duration > 0) lastKnownDurMs = exo.duration
                    if (controlsVisible && !stepMode) {
                        refreshControlsUI()
                    }
                    if (!firstFrameRendered) {
                        // Fallback hide if audio-only or surface already ready
                        mainHandler.postDelayed({ hideSplash() }, 250L)
                    }
                } else if (playbackState == Player.STATE_ENDED) {
                    setKeepScreenOn(false)
                    lastCompleted = true
                    syncWatchProgress(forceCompleted = true)
                    if (upNextInfo != null && !upNextDismissed) {
                        showUpNextOverlay()
                    } else {
                        finishWithProgressResult()
                    }
                } else if (playbackState == Player.STATE_IDLE) {
                    setKeepScreenOn(false)
                }
            }

            override fun onPlayerError(error: PlaybackException) {
                setKeepScreenOn(false)
                if (exo.currentPosition > 0) lastKnownPosMs = exo.currentPosition
                if (exo.duration > 0) lastKnownDurMs = exo.duration
                // Always persist current watch progress immediately on any playback error
                syncWatchProgress()

                val isTransient = isTransientSourceError(error)
                if (isTransient && transientRetryCount < MAX_TRANSIENT_RETRIES && !isFinishing && !isDestroyed) {
                    transientRetryCount++
                    val backoffMs = 1500L * transientRetryCount
                    loadingSpinner.visibility = View.VISIBLE
                    errorText.visibility = View.GONE
                    splashContainer.visibility = View.VISIBLE
                    firstFrameRendered = false
                    pendingRetryRunnable?.let { mainHandler.removeCallbacks(it) }
                    val retryTask = Runnable {
                        val activeExo = player ?: return@Runnable
                        if (isFinishing || isDestroyed) return@Runnable
                        if (lastKnownPosMs > 0) {
                            activeExo.seekTo(lastKnownPosMs)
                        }
                        activeExo.prepare()
                        activeExo.playWhenReady = true
                    }
                    pendingRetryRunnable = retryTask
                    mainHandler.postDelayed(retryTask, backoffMs)
                    return
                }

                loadingSpinner.visibility = View.GONE
                splashContainer.visibility = View.VISIBLE
                errorText.text = error.localizedMessage ?: "Playback error (${error.errorCodeName})"
                errorText.visibility = View.VISIBLE
            }
        })
        exo.prepare()

        player = exo
        playerView.player = exo
        playerView.useController = false
        hideControls()
        mainHandler.postDelayed(progressSyncRunnable, PROGRESS_SYNC_INTERVAL_MS)
    }

    private fun formatClock(ms: Long): String {
        val totalSec = (ms / 1000L).coerceAtLeast(0L)
        val h = totalSec / 3600L
        val m = (totalSec % 3600L) / 60L
        val s = totalSec % 60L
        return if (h > 0L) {
            String.format("%d:%02d:%02d", h, m, s)
        } else {
            String.format("%d:%02d", m, s)
        }
    }

    private fun refreshControlsUI() {
        val exo = player ?: return
        val pos = exo.currentPosition.coerceAtLeast(0L)
        val dur = exo.duration.takeIf { it > 0L } ?: lastKnownDurMs.coerceAtLeast(0L)
        val remainingMs = (dur - pos).coerceAtLeast(0L)
        posText.text = if (dur > 0L) "-${formatClock(remainingMs)}" else "-0:00"
        durText.text = formatClock(dur)
        progressBar.progress = if (dur > 0L) ((pos * 1000L) / dur).toInt().coerceIn(0, 1000) else 0
        btnPlayPause.text = if (exo.isPlaying) "⏸ Pause" else "▶ Play"
    }

    private fun showControls(focusBtn: Button? = null) {
        if (stepMode || !firstFrameRendered) return
        controlsVisible = true
        controlsOverlay.visibility = View.VISIBLE
        titleBanner.visibility = View.VISIBLE
        refreshControlsUI()
        (focusBtn ?: btnPlayPause).requestFocus()
        mainHandler.removeCallbacks(uiProgressRunnable)
        mainHandler.postDelayed(uiProgressRunnable, 400L)
        scheduleControlsAutoHide()
    }

    private fun hideControls() {
        controlsVisible = false
        mainHandler.removeCallbacks(hideControlsRunnable)
        mainHandler.removeCallbacks(uiProgressRunnable)
        controlsOverlay.visibility = View.GONE
        titleBanner.visibility = View.GONE
    }

    private fun scheduleControlsAutoHide() {
        mainHandler.removeCallbacks(hideControlsRunnable)
        if (player?.isPlaying == true) {
            mainHandler.postDelayed(hideControlsRunnable, CONTROLS_AUTO_HIDE_MS)
        }
    }

    private fun togglePlayPause() {
        val exo = player ?: return
        if (exo.isPlaying) {
            exo.pause()
            syncWatchProgress()
            showControls(btnPlayPause)
        } else {
            exo.play()
            showControls(btnPlayPause)
        }
    }

    private fun seekRelative(deltaMs: Long) {
        val exo = player ?: return
        val target = exo.currentPosition + deltaMs
        val maxPos = if (exo.duration > 0L) exo.duration else target.coerceAtLeast(0L)
        exo.seekTo(target.coerceIn(0L, maxPos))
        refreshControlsUI()
    }

    private fun enterStepMode() {
        val exo = player ?: return
        stepMode = true
        exo.pause()
        exo.setSeekParameters(SeekParameters.EXACT)
        syncWatchProgress()
        // Zero UI: completely clear view of the movie frame
        hideControls()
    }

    private fun exitStepMode(resumePlay: Boolean) {
        val exo = player ?: return
        stepMode = false
        exo.setSeekParameters(SeekParameters.DEFAULT)
        if (resumePlay) {
            exo.play()
            hideControls()
        } else {
            showControls(btnPlayPause)
        }
    }

    private fun stepByMs(deltaMs: Long) {
        val exo = player ?: return
        exo.pause()
        val target = exo.currentPosition + deltaMs
        val maxPos = if (exo.duration > 0L) exo.duration else target.coerceAtLeast(0L)
        exo.seekTo(target.coerceIn(0L, maxPos))
        // Keep 100% unobstructed view (never show controls/title/progress while stepping)
        hideControls()
    }

    private fun isTransientSourceError(error: PlaybackException): Boolean {
        return when (error.errorCode) {
            PlaybackException.ERROR_CODE_IO_UNSPECIFIED,
            PlaybackException.ERROR_CODE_IO_NETWORK_CONNECTION_FAILED,
            PlaybackException.ERROR_CODE_IO_NETWORK_CONNECTION_TIMEOUT,
            PlaybackException.ERROR_CODE_IO_BAD_HTTP_STATUS,
            PlaybackException.ERROR_CODE_IO_READ_POSITION_OUT_OF_RANGE,
            PlaybackException.ERROR_CODE_BEHIND_LIVE_WINDOW,
            PlaybackException.ERROR_CODE_PARSING_CONTAINER_MALFORMED,
            PlaybackException.ERROR_CODE_PARSING_MANIFEST_MALFORMED,
            PlaybackException.ERROR_CODE_TIMEOUT -> true
            else -> false
        }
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
        val exo = player
        if (exo != null) {
            if (exo.currentPosition > 0) lastKnownPosMs = exo.currentPosition
            if (exo.duration > 0) lastKnownDurMs = exo.duration
        }
        if (serverUrl.isBlank() || itemId.isBlank()) return
        val posSec = (lastKnownPosMs / 1000.0).coerceAtLeast(0.0)
        val durSec = (lastKnownDurMs / 1000.0).coerceAtLeast(0.0)
        if (forceCompleted) lastCompleted = true
        val payload = JSONObject().apply {
            if (viewerId.isNotBlank()) {
                put("viewer_id", viewerId)
            }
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

    private fun finishWithProgressResult() {
        val posSec = (lastKnownPosMs / 1000.0).coerceAtLeast(0.0)
        val durSec = (lastKnownDurMs / 1000.0).coerceAtLeast(0.0)
        lastClosedProgress = ClosedProgress(
            itemId = itemId,
            positionSec = posSec,
            durationSec = durSec,
            completed = lastCompleted
        )
        finish()
    }

    override fun onKeyDown(keyCode: Int, event: KeyEvent?): Boolean {
        val exo = player ?: return super.onKeyDown(keyCode, event)

        // Step-Through Mode: Right = +1.0s, Left = -0.5s with ZERO UI overlays!
        if (stepMode) {
            return when (keyCode) {
                KeyEvent.KEYCODE_DPAD_RIGHT,
                KeyEvent.KEYCODE_MEDIA_FAST_FORWARD -> {
                    stepByMs(STEP_FORWARD_MS)
                    true
                }
                KeyEvent.KEYCODE_DPAD_LEFT,
                KeyEvent.KEYCODE_MEDIA_REWIND -> {
                    stepByMs(-STEP_REWIND_MS)
                    true
                }
                KeyEvent.KEYCODE_DPAD_CENTER,
                KeyEvent.KEYCODE_ENTER,
                KeyEvent.KEYCODE_MEDIA_PLAY_PAUSE -> {
                    exitStepMode(resumePlay = true)
                    true
                }
                KeyEvent.KEYCODE_DPAD_UP,
                KeyEvent.KEYCODE_DPAD_DOWN -> {
                    exitStepMode(resumePlay = false)
                    true
                }
                KeyEvent.KEYCODE_BACK -> {
                    exitStepMode(resumePlay = true)
                    true
                }
                else -> true
            }
        }

        // When Up-Next overlay is open, D-pad Left/Right toggles Play Now / Stop, Back cancels cleanly
        if (upNextVisible) {
            return when (keyCode) {
                KeyEvent.KEYCODE_DPAD_LEFT -> {
                    btnUpNextPlay.requestFocus()
                    true
                }
                KeyEvent.KEYCODE_DPAD_RIGHT -> {
                    btnUpNextStop.requestFocus()
                    true
                }
                KeyEvent.KEYCODE_DPAD_CENTER,
                KeyEvent.KEYCODE_ENTER -> {
                    if (btnUpNextStop.isFocused) cancelUpNextOverlay() else triggerPlayUpNext()
                    true
                }
                KeyEvent.KEYCODE_BACK -> {
                    cancelUpNextOverlay()
                    true
                }
                else -> true
            }
        }

        // When Skip Intro or Skip Post-Credit button is visible and controls are hidden, Enter skips immediately!
        if (!controlsVisible && (keyCode == KeyEvent.KEYCODE_DPAD_CENTER || keyCode == KeyEvent.KEYCODE_ENTER)) {
            if (btnSkipIntro.visibility == View.VISIBLE) {
                btnSkipIntro.performClick()
                return true
            }
            if (btnSkipPostCredit.visibility == View.VISIBLE) {
                btnSkipPostCredit.performClick()
                return true
            }
        }

        // When media control bar is open, let Left/Right navigate [-10s | Play/Pause | +30s | Step]
        if (controlsVisible) {
            val focusedIdx = controlButtons.indexOfFirst { it.isFocused }
            return when (keyCode) {
                KeyEvent.KEYCODE_DPAD_LEFT -> {
                    val next = if (focusedIdx > 0) focusedIdx - 1 else 0
                    controlButtons[next].requestFocus()
                    scheduleControlsAutoHide()
                    true
                }
                KeyEvent.KEYCODE_DPAD_RIGHT -> {
                    val next = if (focusedIdx in 0 until controlButtons.lastIndex) focusedIdx + 1 else controlButtons.lastIndex
                    controlButtons[next].requestFocus()
                    scheduleControlsAutoHide()
                    true
                }
                KeyEvent.KEYCODE_DPAD_CENTER,
                KeyEvent.KEYCODE_ENTER -> {
                    val target = if (focusedIdx >= 0) controlButtons[focusedIdx] else btnPlayPause
                    target.performClick()
                    true
                }
                KeyEvent.KEYCODE_MEDIA_PLAY_PAUSE -> {
                    togglePlayPause()
                    true
                }
                KeyEvent.KEYCODE_MEDIA_REWIND -> {
                    seekRelative(-10_000L)
                    scheduleControlsAutoHide()
                    true
                }
                KeyEvent.KEYCODE_MEDIA_FAST_FORWARD -> {
                    seekRelative(30_000L)
                    scheduleControlsAutoHide()
                    true
                }
                KeyEvent.KEYCODE_BACK -> {
                    hideControls()
                    true
                }
                KeyEvent.KEYCODE_DPAD_UP,
                KeyEvent.KEYCODE_DPAD_DOWN -> {
                    scheduleControlsAutoHide()
                    true
                }
                else -> super.onKeyDown(keyCode, event)
            }
        }

        // Controls hidden (normal playback)
        return when (keyCode) {
            KeyEvent.KEYCODE_MEDIA_PLAY_PAUSE,
            KeyEvent.KEYCODE_DPAD_CENTER,
            KeyEvent.KEYCODE_ENTER -> {
                togglePlayPause()
                true
            }
            KeyEvent.KEYCODE_DPAD_UP,
            KeyEvent.KEYCODE_DPAD_DOWN -> {
                showControls(btnPlayPause)
                true
            }
            KeyEvent.KEYCODE_DPAD_LEFT,
            KeyEvent.KEYCODE_MEDIA_REWIND -> {
                seekRelative(-10_000L)
                showControls(btnRewind)
                true
            }
            KeyEvent.KEYCODE_DPAD_RIGHT,
            KeyEvent.KEYCODE_MEDIA_FAST_FORWARD -> {
                seekRelative(30_000L)
                showControls(btnForward)
                true
            }
            KeyEvent.KEYCODE_BACK -> {
                syncWatchProgress()
                finishWithProgressResult()
                true
            }
            else -> super.onKeyDown(keyCode, event)
        }
    }

    override fun onPause() {
        super.onPause()
        setKeepScreenOn(false)
        syncWatchProgress()
        player?.pause()
    }

    override fun onStop() {
        super.onStop()
        setKeepScreenOn(false)
        syncWatchProgress()
    }

    override fun onDestroy() {
        setKeepScreenOn(false)
        pendingRetryRunnable?.let { mainHandler.removeCallbacks(it) }
        mainHandler.removeCallbacks(progressSyncRunnable)
        mainHandler.removeCallbacks(hideControlsRunnable)
        mainHandler.removeCallbacks(uiProgressRunnable)
        mainHandler.removeCallbacks(markerCheckRunnable)
        mainHandler.removeCallbacks(upNextTickRunnable)
        syncWatchProgress()
        if (lastClosedProgress == null && itemId.isNotBlank()) {
            lastClosedProgress = ClosedProgress(
                itemId = itemId,
                positionSec = (lastKnownPosMs / 1000.0).coerceAtLeast(0.0),
                durationSec = (lastKnownDurMs / 1000.0).coerceAtLeast(0.0),
                completed = lastCompleted
            )
        }
        player?.release()
        player = null
        ioExecutor.shutdown()
        super.onDestroy()
    }

    data class ClosedProgress(
        val itemId: String,
        val positionSec: Double,
        val durationSec: Double,
        val completed: Boolean
    )

    companion object {
        @Volatile
        var lastClosedProgress: ClosedProgress? = null

        private const val PROGRESS_SYNC_INTERVAL_MS = 60_000L
        private const val CONTROLS_AUTO_HIDE_MS = 4_500L
        private const val STEP_FORWARD_MS = 1_000L
        private const val STEP_REWIND_MS = 500L
        private const val MAX_TRANSIENT_RETRIES = 4
        const val EXTRA_STREAM_URL = "stream_url"
        const val EXTRA_TITLE = "title"
        const val EXTRA_COVER_URL = "cover_url"
        const val EXTRA_RESUME_SEC = "resume_sec"
        const val EXTRA_HEADERS_JSON = "headers_json"
        const val EXTRA_SUBTITLES_JSON = "subtitles_json"
        const val EXTRA_ITEM_ID = "item_id"
        const val EXTRA_TV_TOKEN = "tv_token"
        const val EXTRA_SERVER_URL = "server_url"
        const val EXTRA_VIEWER_ID = "viewer_id"
    }
}
