package dev.jaymart.media.tv

import android.graphics.BitmapFactory
import android.graphics.Color
import android.net.Uri
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.os.SystemClock
import android.util.TypedValue
import android.view.Gravity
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
import androidx.media3.common.TrackSelectionOverride
import androidx.media3.common.Tracks
import androidx.media3.common.util.UnstableApi
import androidx.media3.datasource.okhttp.OkHttpDataSource
import androidx.media3.exoplayer.DefaultLoadControl
import androidx.media3.exoplayer.ExoPlayer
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
    private lateinit var splashContainer: FrameLayout
    private lateinit var coverArtView: ImageView
    private lateinit var loadingSpinner: ProgressBar
    private lateinit var errorText: TextView

    // Top Edge Bar
    private lateinit var topBar: LinearLayout
    private lateinit var miniPosterView: ImageView
    private lateinit var titleText: TextView
    private lateinit var ratingPill: TextView
    private lateinit var scorePill: TextView
    private lateinit var totalTimeText: TextView

    // Bottom Edge Bar (Elapsed | Tracking Play/Pause Progress Bar | -Remaining)
    private lateinit var bottomBar: LinearLayout
    private lateinit var elapsedText: TextView
    private lateinit var remainingText: TextView
    private lateinit var trackContainer: FrameLayout
    private lateinit var trackFill: View
    private lateinit var trackMarker: LinearLayout
    private lateinit var trackGlyph: TextView
    private lateinit var scrubLeftBadge: TextView
    private lateinit var scrubRightBadge: TextView

    // Playback Options Drawer (DPAD_DOWN)
    private lateinit var optionsDrawer: LinearLayout
    private lateinit var optCcRow: LinearLayout
    private lateinit var optAudioRow: LinearLayout
    private lateinit var optSpeedRow: LinearLayout
    private lateinit var optQualityRow: LinearLayout

    // 0021 Overlays (Skip Intro, Post-Credit Scene, Smart Up-Next)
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

    private var player: ExoPlayer? = null

    private var serverUrl: String = ""
    private var itemId: String = ""
    private var tvToken: String = ""
    private var viewerId: String = ""
    private var rawHeadersJson: String = ""
    private var rawSubtitlesJson: String = ""

    // Metadata & streaming options
    private var directPlayUrl: String = ""
    private var hlsBaseUrl: String = ""
    private var preferDirect: Boolean = true
    private var isCurrentlyDirect: Boolean = true
    private var selectedQuality: String = QUALITY_ORIGINAL
    private var selectedAudioServerIdx: Int = 0
    private var selectedSpeed: Float = 1.0f
    private var serverAudioTracks: List<ServerTrackOption> = emptyList()
    private var serverSubTracks: List<ServerTrackOption> = emptyList()

    // Minimal HUD state
    private var firstFrameRendered: Boolean = false
    private var hudVisible: Boolean = false          // Top + Bottom edge bars (pinned indefinitely while paused)
    private var bottomBarTempVisible: Boolean = false // Slim bottom bar briefly shown on +/-5s seek taps
    private var optionsOpen: Boolean = false
    private var optionsRowIdx: Int = 0
    private var optionsColIdx: Int = 0
    private var optionRowChips: List<List<OptionChipEntry>> = listOf(emptyList(), emptyList(), emptyList(), emptyList())

    // Hold-to-scrub progressive acceleration state
    private var scrubDir: Int = 0 // -1 left, +1 right, 0 idle
    private var scrubHolding: Boolean = false
    private var scrubDownAtMs: Long = 0L
    private var scrubTargetMs: Long = 0L
    private var scrubStepSec: Int = 5

    // Runtime progress state
    private var lastKnownPosMs: Long = 0L
    private var lastKnownDurMs: Long = 0L
    private var lastCompleted: Boolean = false
    private var transientRetryCount: Int = 0
    private var pendingRetryRunnable: Runnable? = null

    // Intro / Credits / Post-Credit Scene & Smart Up-Next state (0021)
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

    data class ServerTrackOption(val index: Int, val label: String, val language: String)
    data class OptionChipEntry(val view: TextView, val onSelect: () -> Unit)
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

    // Save watch progress to Postgres every 60s during playback
    private val progressSyncRunnable = object : Runnable {
        override fun run() {
            syncWatchProgress()
            mainHandler.postDelayed(this, PROGRESS_SYNC_INTERVAL_MS)
        }
    }

    private val hideTempBottomBarRunnable = Runnable {
        bottomBarTempVisible = false
        syncHudVisibility()
    }

    private val uiProgressRunnable = object : Runnable {
        override fun run() {
            if (isBottomBarShown()) {
                refreshProgressUI()
                mainHandler.postDelayed(this, 300L)
            }
        }
    }

    private val scrubHoldStartRunnable = Runnable {
        if (scrubDir == 0) return@Runnable
        scrubHolding = true
        mainHandler.removeCallbacks(hideTempBottomBarRunnable)
        bottomBarTempVisible = true
        syncHudVisibility()
        scrubTickRunnable.run()
    }

    private val scrubTickRunnable = object : Runnable {
        override fun run() {
            if (!scrubHolding || scrubDir == 0) return
            val holdMs = SystemClock.elapsedRealtime() - scrubDownAtMs
            val stepSec = computeScrubStepSec(holdMs)
            scrubStepSec = stepSec
            val durMs = resolveDurationMs()
            val deltaMs = scrubDir * stepSec * 1000L
            scrubTargetMs = if (durMs > 0L) {
                (scrubTargetMs + deltaMs).coerceIn(0L, durMs)
            } else {
                (scrubTargetMs + deltaMs).coerceAtLeast(0L)
            }
            refreshProgressUI()
            mainHandler.postDelayed(this, SCRUB_TICK_MS)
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
        splashContainer = findViewById(R.id.playerSplashContainer)
        coverArtView = findViewById(R.id.playerCoverArt)
        loadingSpinner = findViewById(R.id.playerLoadingSpinner)
        errorText = findViewById(R.id.playerErrorText)

        topBar = findViewById(R.id.playerTopBar)
        miniPosterView = findViewById(R.id.playerMiniPoster)
        titleText = findViewById(R.id.playerTitleText)
        ratingPill = findViewById(R.id.playerRatingPill)
        scorePill = findViewById(R.id.playerScorePill)
        totalTimeText = findViewById(R.id.playerTotalTimeText)

        bottomBar = findViewById(R.id.playerBottomBar)
        elapsedText = findViewById(R.id.playerElapsedText)
        remainingText = findViewById(R.id.playerRemainingText)
        trackContainer = findViewById(R.id.playerTrackContainer)
        trackFill = findViewById(R.id.playerTrackFill)
        trackMarker = findViewById(R.id.playerTrackMarker)
        trackGlyph = findViewById(R.id.playerTrackGlyph)
        scrubLeftBadge = findViewById(R.id.playerScrubLeftBadge)
        scrubRightBadge = findViewById(R.id.playerScrubRightBadge)

        optionsDrawer = findViewById(R.id.playerOptionsDrawer)
        optCcRow = findViewById(R.id.playerOptCcRow)
        optAudioRow = findViewById(R.id.playerOptAudioRow)
        optSpeedRow = findViewById(R.id.playerOptSpeedRow)
        optQualityRow = findViewById(R.id.playerOptQualityRow)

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

        trackContainer.addOnLayoutChangeListener { _, _, _, _, _, _, _, _, _ ->
            if (isBottomBarShown()) {
                refreshProgressUI()
            }
        }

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

        val streamUrl = intent.getStringExtra(EXTRA_STREAM_URL).orEmpty()
        val title = intent.getStringExtra(EXTRA_TITLE).orEmpty()
        val coverUrl = intent.getStringExtra(EXTRA_COVER_URL).orEmpty()
        val resumeSec = intent.getDoubleExtra(EXTRA_RESUME_SEC, 0.0)
        val headersJson = intent.getStringExtra(EXTRA_HEADERS_JSON).orEmpty()
        val subtitlesJson = intent.getStringExtra(EXTRA_SUBTITLES_JSON).orEmpty()
        val metaJson = intent.getStringExtra(EXTRA_META_JSON).orEmpty()
        rawHeadersJson = headersJson
        rawSubtitlesJson = subtitlesJson
        itemId = intent.getStringExtra(EXTRA_ITEM_ID).orEmpty()
        tvToken = intent.getStringExtra(EXTRA_TV_TOKEN).orEmpty()
        serverUrl = intent.getStringExtra(EXTRA_SERVER_URL).orEmpty().trimEnd('/')
        viewerId = intent.getStringExtra(EXTRA_VIEWER_ID).orEmpty().trim()

        titleText.text = title.ifBlank { "Media Cinema" }
        if (streamUrl.isBlank()) {
            finish()
            return
        }

        applyMetaJson(metaJson, streamUrl, coverUrl)
        if (coverUrl.isNotBlank()) {
            loadCoverBitmap(coverUrl)
        }

        initializePlayer(streamUrl, resumeSec, headersJson, subtitlesJson)
        fetchUpNextAndMarkers()
        mainHandler.postDelayed(markerCheckRunnable, 1_000L)
    }

    private fun applyMetaJson(metaJson: String, fallbackStreamUrl: String, fallbackCoverUrl: String) {
        directPlayUrl = fallbackStreamUrl
        hlsBaseUrl = if (serverUrl.isNotBlank() && itemId.isNotBlank()) {
            val tokQs = if (tvToken.isNotBlank()) "?tv_token=${Uri.encode(tvToken)}" else ""
            "$serverUrl/api/stream/$itemId/master.m3u8$tokQs"
        } else {
            ""
        }
        isCurrentlyDirect = !fallbackStreamUrl.contains(".m3u8", ignoreCase = true)
        preferDirect = isCurrentlyDirect

        var posterThumb = fallbackCoverUrl
        var cert = ""
        var score = 0.0
        var durSec = 0.0

        if (metaJson.isNotBlank()) {
            try {
                val obj = JSONObject(metaJson)
                posterThumb = obj.optString("poster_url", fallbackCoverUrl).ifBlank { fallbackCoverUrl }
                cert = obj.optString("certification", "").trim()
                score = obj.optDouble("vote_average", 0.0)
                durSec = obj.optDouble("duration_sec", 0.0)
                val dp = obj.optString("direct_play_url", "").trim()
                val hls = obj.optString("hls_url", "").trim()
                if (dp.isNotBlank()) directPlayUrl = dp
                if (hls.isNotBlank()) hlsBaseUrl = hls
                preferDirect = obj.optBoolean("prefer_direct", isCurrentlyDirect)

                val audList = mutableListOf<ServerTrackOption>()
                val audArr = obj.optJSONArray("audio_tracks")
                if (audArr != null) {
                    for (i in 0 until audArr.length()) {
                        val a = audArr.optJSONObject(i) ?: continue
                        audList.add(
                            ServerTrackOption(
                                index = a.optInt("index", i),
                                label = a.optString("label", "Track ${i + 1}"),
                                language = a.optString("language", "")
                            )
                        )
                    }
                }
                serverAudioTracks = audList

                val subList = mutableListOf<ServerTrackOption>()
                val subArr = obj.optJSONArray("subtitle_tracks")
                if (subArr != null) {
                    for (i in 0 until subArr.length()) {
                        val s = subArr.optJSONObject(i) ?: continue
                        subList.add(
                            ServerTrackOption(
                                index = s.optInt("index", i),
                                label = s.optString("label", "Subtitle ${i + 1}"),
                                language = s.optString("language", "")
                            )
                        )
                    }
                }
                serverSubTracks = subList
            } catch (_: Throwable) {
                // ignore malformed metadata JSON
            }
        }

        if (durSec > 0.0) {
            lastKnownDurMs = (durSec * 1000.0).toLong()
            totalTimeText.text = formatClock(lastKnownDurMs)
        }
        applyRatingAndScorePills(cert, score)
        if (posterThumb.isNotBlank()) {
            loadMiniPosterBitmap(posterThumb)
        }
    }

    private fun applyRatingAndScorePills(certification: String, voteAverage: Double) {
        if (certification.isNotBlank()) {
            ratingPill.text = certification
            ratingPill.visibility = View.VISIBLE
        } else {
            ratingPill.visibility = View.GONE
        }
        if (voteAverage > 0.0) {
            scorePill.text = String.format("★ %.1f", voteAverage)
            scorePill.visibility = View.VISIBLE
        } else {
            scorePill.visibility = View.GONE
        }
    }

    private fun loadMiniPosterBitmap(rawUrl: String) {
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
                            miniPosterView.setImageBitmap(bmp)
                            miniPosterView.visibility = View.VISIBLE
                        }
                    }
                }
            } catch (_: Throwable) {
            }
        }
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
        if (!firstFrameRendered || optionsOpen) {
            btnSkipIntro.visibility = View.GONE
            postCreditBanner.visibility = View.GONE
            return
        }
        val posSec = (exo.currentPosition / 1000.0).coerceAtLeast(0.0)
        val durSec = resolveDurationMs() / 1000.0

        val inIntro = introEndSec > introStartSec && posSec >= introStartSec && posSec < introEndSec - 1.0
        btnSkipIntro.visibility = if (inIntro && !upNextVisible && !hudVisible) View.VISIBLE else View.GONE

        val nextPostScene = postCreditScenes.firstOrNull { it.startSec > posSec + 2.0 }
        val lastPostEnd = postCreditScenes.maxOfOrNull { it.endSec } ?: durSec
        val inPostCreditWait = hasPostCredits && creditsStartSec > 0.0 && posSec >= creditsStartSec && !upNextVisible &&
            (nextPostScene != null || postCreditScenes.isEmpty() || posSec < lastPostEnd)
        if (inPostCreditWait && !hudVisible) {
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
        hideAllHud()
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
                    val fullDirect = if (directPath.startsWith("http")) directPath else "$serverUrl$directPath"
                    val fullHls = if (hlsPath.startsWith("http")) hlsPath else "$serverUrl$hlsPath"
                    val nextUrl = if (canDirect && directPath.isNotBlank()) fullDirect else fullHls
                    val nextTitle = itObj?.optString("title", next.title).orEmpty().ifBlank { next.title }
                    val nextCert = itObj?.optString("certification", "").orEmpty()
                    val nextScore = itObj?.optDouble("vote_average", 0.0) ?: 0.0
                    val nextPoster = itObj?.optString("poster_url", "").orEmpty()

                    mainHandler.post {
                        if (isFinishing || isDestroyed) return@post
                        itemId = nextItemId
                        directPlayUrl = fullDirect
                        hlsBaseUrl = fullHls
                        preferDirect = canDirect
                        isCurrentlyDirect = canDirect
                        selectedQuality = QUALITY_ORIGINAL
                        selectedAudioServerIdx = 0
                        titleText.text = nextTitle
                        applyRatingAndScorePills(nextCert, nextScore)
                        if (nextPoster.isNotBlank()) loadMiniPosterBitmap(nextPoster)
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
                            activeExo.setPlaybackSpeed(selectedSpeed)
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

        val loadControl = DefaultLoadControl.Builder()
            .setAllocator(DefaultAllocator(true, C.DEFAULT_BUFFER_SEGMENT_SIZE))
            .setBufferDurationsMs(12_000, 25_000, 1_500, 3_000)
            .setTargetBufferBytes(24 * 1024 * 1024)
            .setPrioritizeTimeOverSizeThresholds(false)
            .build()

        val mediaSourceFactory = DefaultMediaSourceFactory(dataSourceFactory)
            .setLoadErrorHandlingPolicy(DefaultLoadErrorHandlingPolicy(6))
        val exo = ExoPlayer.Builder(this)
            .setMediaSourceFactory(mediaSourceFactory)
            .setLoadControl(loadControl)
            .build()

        // Default Closed Captions to Off until explicitly enabled in Options Drawer
        exo.trackSelectionParameters = exo.trackSelectionParameters
            .buildUpon()
            .setTrackTypeDisabled(C.TRACK_TYPE_TEXT, true)
            .build()

        val mediaItem = buildMediaItem(streamUrl, subtitlesJson)
        exo.setMediaItem(mediaItem)
        if (resumeSec > 5.0) {
            lastKnownPosMs = (resumeSec * 1000.0).toLong()
            exo.seekTo(lastKnownPosMs)
        }
        exo.playWhenReady = true
        exo.addListener(object : Player.Listener {
            override fun onIsPlayingChanged(isPlaying: Boolean) {
                setKeepScreenOn(isPlaying)
                if (isBottomBarShown()) {
                    refreshProgressUI()
                }
            }

            override fun onTracksChanged(tracks: Tracks) {
                if (optionsOpen) {
                    rebuildOptionsDrawer(preserveFocus = true)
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
                    if (exo.duration > 0) {
                        lastKnownDurMs = exo.duration
                        totalTimeText.text = formatClock(lastKnownDurMs)
                    }
                    if (isBottomBarShown()) {
                        refreshProgressUI()
                    }
                    if (!firstFrameRendered) {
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
        hideAllHud()
        mainHandler.postDelayed(progressSyncRunnable, PROGRESS_SYNC_INTERVAL_MS)
    }

    private fun buildMediaItem(streamUrl: String, subtitlesJson: String): MediaItem {
        val builder = MediaItem.Builder().setUri(Uri.parse(streamUrl))
        val subtitleConfigs = parseSubtitles(subtitlesJson)
        if (subtitleConfigs.isNotEmpty()) {
            builder.setSubtitleConfigurations(subtitleConfigs)
        }
        return builder.build()
    }

    private fun resolveDurationMs(): Long {
        val exoDur = player?.duration ?: 0L
        return if (exoDur > 0L) exoDur else lastKnownDurMs.coerceAtLeast(0L)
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

    private fun isBottomBarShown(): Boolean =
        firstFrameRendered && (hudVisible || bottomBarTempVisible || scrubHolding || optionsOpen)

    private fun syncHudVisibility() {
        val showTop = firstFrameRendered && hudVisible
        val showBottom = isBottomBarShown()
        topBar.visibility = if (showTop) View.VISIBLE else View.GONE
        bottomBar.visibility = if (showBottom) View.VISIBLE else View.GONE
        optionsDrawer.visibility = if (optionsOpen) View.VISIBLE else View.GONE

        mainHandler.removeCallbacks(uiProgressRunnable)
        if (showBottom) {
            refreshProgressUI()
            mainHandler.postDelayed(uiProgressRunnable, 300L)
        }
    }

    private fun hideAllHud() {
        hudVisible = false
        bottomBarTempVisible = false
        optionsOpen = false
        mainHandler.removeCallbacks(hideTempBottomBarRunnable)
        syncHudVisibility()
    }

    private fun flashBottomBar() {
        mainHandler.removeCallbacks(hideTempBottomBarRunnable)
        bottomBarTempVisible = true
        syncHudVisibility()
        if (player?.isPlaying == true && !hudVisible && !optionsOpen && !scrubHolding) {
            mainHandler.postDelayed(hideTempBottomBarRunnable, SEEK_BAR_AUTO_HIDE_MS)
        }
    }

    private fun refreshProgressUI() {
        val exo = player ?: return
        val dur = resolveDurationMs()
        val pos = if (scrubHolding) scrubTargetMs else exo.currentPosition.coerceAtLeast(0L)
        val remaining = (dur - pos).coerceAtLeast(0L)

        elapsedText.text = formatClock(pos)
        remainingText.text = "-${formatClock(remaining)}"
        totalTimeText.text = formatClock(dur)
        trackGlyph.text = if (exo.isPlaying) "❚❚" else "▶"

        if (scrubHolding && scrubDir < 0) {
            scrubLeftBadge.text = "« ${scrubStepSec}s"
            scrubLeftBadge.visibility = View.VISIBLE
            scrubRightBadge.visibility = View.GONE
        } else if (scrubHolding && scrubDir > 0) {
            scrubRightBadge.text = "» ${scrubStepSec}s"
            scrubRightBadge.visibility = View.VISIBLE
            scrubLeftBadge.visibility = View.GONE
        } else {
            scrubLeftBadge.visibility = View.GONE
            scrubRightBadge.visibility = View.GONE
        }

        val frac = if (dur > 0L) (pos.toFloat() / dur.toFloat()).coerceIn(0f, 1f) else 0f
        val trackW = trackContainer.width
        if (trackW > 0) {
            val fillPx = (trackW * frac).toInt().coerceIn(0, trackW)
            val lp = trackFill.layoutParams
            if (lp.width != fillPx) {
                lp.width = fillPx
                trackFill.layoutParams = lp
            }
            // Center the Play/Pause glyph cleanly at fillPx while clamping within trackContainer bounds
            trackMarker.measure(
                View.MeasureSpec.makeMeasureSpec(trackW, View.MeasureSpec.AT_MOST),
                View.MeasureSpec.makeMeasureSpec(trackContainer.height, View.MeasureSpec.AT_MOST)
            )
            val markerW = trackMarker.measuredWidth
            val glyphOffset = if (scrubLeftBadge.visibility == View.VISIBLE) {
                scrubLeftBadge.measuredWidth + dp(6) + dp(13)
            } else {
                dp(13)
            }
            val rawX = fillPx - glyphOffset
            val maxX = (trackW - markerW).coerceAtLeast(0)
            trackMarker.translationX = rawX.toFloat().coerceIn(0f, maxX.toFloat())
        }
    }

    /**
     * Exact Center / OK / Enter / Play-Pause behavior:
     * - Playing -> Pause + show Top Edge Bar & Bottom Edge Bar INDEFINITELY while paused (never auto-hide!).
     * - Paused -> Un-pause + IMMEDIATELY hide Top Edge Bar & Bottom Edge Bar (zero lingering HUD!).
     */
    private fun togglePlayPause() {
        val exo = player ?: return
        if (exo.isPlaying) {
            exo.pause()
            syncWatchProgress()
            mainHandler.removeCallbacks(hideTempBottomBarRunnable)
            hudVisible = true
            bottomBarTempVisible = false
            syncHudVisibility()
        } else {
            exo.play()
            hideAllHud()
        }
    }

    private fun seekRelative(deltaMs: Long) {
        val exo = player ?: return
        val dur = resolveDurationMs()
        val target = (exo.currentPosition + deltaMs).let {
            if (dur > 0L) it.coerceIn(0L, dur) else it.coerceAtLeast(0L)
        }
        exo.seekTo(target)
        flashBottomBar()
    }

    private fun computeScrubStepSec(holdMs: Long): Int = when {
        holdMs < 1_500L -> 5
        holdMs < 3_500L -> 15
        holdMs < 6_000L -> 30
        holdMs < 9_000L -> 60
        else -> 120
    }

    private fun cancelScrubTimers() {
        mainHandler.removeCallbacks(scrubHoldStartRunnable)
        mainHandler.removeCallbacks(scrubTickRunnable)
    }

    private fun beginDirectionalScrub(dir: Int) {
        if (scrubDir == dir) return
        val exo = player ?: return
        cancelScrubTimers()
        scrubDir = dir
        scrubHolding = false
        scrubDownAtMs = SystemClock.elapsedRealtime()
        scrubTargetMs = exo.currentPosition.coerceAtLeast(0L)
        scrubStepSec = 5
        mainHandler.postDelayed(scrubHoldStartRunnable, SCRUB_HOLD_THRESHOLD_MS)
    }

    private fun finishDirectionalScrub(dir: Int) {
        if (scrubDir != dir) return
        cancelScrubTimers()
        val wasHolding = scrubHolding
        val targetMs = scrubTargetMs
        scrubDir = 0
        scrubHolding = false

        if (wasHolding) {
            player?.seekTo(targetMs)
            flashBottomBar()
        } else {
            // Short tap: clean ±5 seconds
            seekRelative(dir * TAP_SEEK_MS)
        }
    }

    // ==================== Playback Options Drawer (DPAD_DOWN) ====================

    private fun openOptionsDrawer() {
        if (!firstFrameRendered) return
        optionsOpen = true
        optionsRowIdx = 0
        optionsColIdx = 0
        mainHandler.removeCallbacks(hideTempBottomBarRunnable)
        rebuildOptionsDrawer(preserveFocus = false)
        syncHudVisibility()
        focusCurrentOptionChip()
    }

    private fun closeOptionsDrawer() {
        optionsOpen = false
        syncHudVisibility()
    }

    private fun dp(value: Int): Int =
        TypedValue.applyDimension(TypedValue.COMPLEX_UNIT_DIP, value.toFloat(), resources.displayMetrics).toInt()

    private fun makeOptionChip(label: String, isActive: Boolean, onSelect: () -> Unit): OptionChipEntry {
        val tv = TextView(this).apply {
            text = label
            setTextSize(TypedValue.COMPLEX_UNIT_SP, 13f)
            setTextColor(Color.WHITE)
            gravity = Gravity.CENTER
            isFocusable = true
            isSelected = isActive
            background = getDrawable(R.drawable.tv_option_chip_bg)
            setPadding(dp(14), dp(6), dp(14), dp(6))
            layoutParams = LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.WRAP_CONTENT,
                LinearLayout.LayoutParams.WRAP_CONTENT
            ).apply {
                marginEnd = dp(8)
            }
            setOnClickListener { onSelect() }
        }
        return OptionChipEntry(tv, onSelect)
    }

    private fun rebuildOptionsDrawer(preserveFocus: Boolean) {
        val exo = player ?: return
        optCcRow.removeAllViews()
        optAudioRow.removeAllViews()
        optSpeedRow.removeAllViews()
        optQualityRow.removeAllViews()

        // 1. Closed Captions / Subtitles (Off + ExoPlayer embedded & VTT text tracks)
        val ccChips = mutableListOf<OptionChipEntry>()
        val textDisabled = exo.trackSelectionParameters.disabledTrackTypes.contains(C.TRACK_TYPE_TEXT)
        val textGroups = exo.currentTracks.groups.filter { it.type == C.TRACK_TYPE_TEXT }
        val anyTextSelected = !textDisabled && textGroups.any { it.isSelected }

        ccChips.add(
            makeOptionChip("Off", !anyTextSelected) {
                exo.trackSelectionParameters = exo.trackSelectionParameters
                    .buildUpon()
                    .setTrackTypeDisabled(C.TRACK_TYPE_TEXT, true)
                    .clearOverridesOfType(C.TRACK_TYPE_TEXT)
                    .build()
                rebuildOptionsDrawer(preserveFocus = true)
            }
        )
        var textIdx = 0
        for (grp in textGroups) {
            for (ti in 0 until grp.length) {
                if (!grp.isTrackSupported(ti)) continue
                val fmt = grp.getTrackFormat(ti)
                val lang = fmt.language?.uppercase().orEmpty()
                val rawLbl = fmt.label?.trim().orEmpty()
                val chipLbl = when {
                    rawLbl.isNotBlank() -> rawLbl
                    lang.isNotBlank() -> lang
                    else -> "Subtitle ${textIdx + 1}"
                }
                val isSel = !textDisabled && grp.isTrackSelected(ti)
                val targetGroup = grp.mediaTrackGroup
                val targetTrackIdx = ti
                ccChips.add(
                    makeOptionChip(chipLbl, isSel) {
                        exo.trackSelectionParameters = exo.trackSelectionParameters
                            .buildUpon()
                            .setTrackTypeDisabled(C.TRACK_TYPE_TEXT, false)
                            .setOverrideForType(TrackSelectionOverride(targetGroup, listOf(targetTrackIdx)))
                            .build()
                        rebuildOptionsDrawer(preserveFocus = true)
                    }
                )
                textIdx++
            }
        }
        ccChips.forEach { optCcRow.addView(it.view) }

        // 2. Audio Track (Direct Play uses instant ExoPlayer audio track switching; HLS uses ?audio=N)
        val audioChips = mutableListOf<OptionChipEntry>()
        val exoAudioGroups = exo.currentTracks.groups.filter { it.type == C.TRACK_TYPE_AUDIO }
        if (isCurrentlyDirect && exoAudioGroups.isNotEmpty()) {
            var aNum = 0
            for (grp in exoAudioGroups) {
                for (ti in 0 until grp.length) {
                    if (!grp.isTrackSupported(ti)) continue
                    val fmt = grp.getTrackFormat(ti)
                    val lang = fmt.language?.uppercase().orEmpty()
                    val ch = if (fmt.channelCount > 0) "${fmt.channelCount}ch" else ""
                    val rawLbl = fmt.label?.trim().orEmpty()
                    val lbl = buildString {
                        if (rawLbl.isNotBlank()) append(rawLbl)
                        else if (lang.isNotBlank()) append(lang)
                        else append("Audio ${aNum + 1}")
                        if (ch.isNotBlank() && !contains(ch, ignoreCase = true)) {
                            append(" ($ch)")
                        }
                    }
                    val isSel = grp.isTrackSelected(ti)
                    val targetGroup = grp.mediaTrackGroup
                    val targetTrackIdx = ti
                    audioChips.add(
                        makeOptionChip(lbl, isSel) {
                            exo.trackSelectionParameters = exo.trackSelectionParameters
                                .buildUpon()
                                .setOverrideForType(TrackSelectionOverride(targetGroup, listOf(targetTrackIdx)))
                                .build()
                            rebuildOptionsDrawer(preserveFocus = true)
                        }
                    )
                    aNum++
                }
            }
        } else if (serverAudioTracks.isNotEmpty()) {
            for (tr in serverAudioTracks) {
                audioChips.add(
                    makeOptionChip(tr.label, selectedAudioServerIdx == tr.index) {
                        if (selectedAudioServerIdx != tr.index) {
                            selectedAudioServerIdx = tr.index
                            reloadStreamPreservingPosition()
                        }
                    }
                )
            }
        } else {
            audioChips.add(makeOptionChip("Default Audio", true) {})
        }
        audioChips.forEach { optAudioRow.addView(it.view) }

        // 3. Playback Speed
        val speedChips = SPEED_OPTIONS.map { rate ->
            val lbl = if (rate == 1.0f) "1.0x" else "${rate}x"
            makeOptionChip(lbl, kotlin.math.abs(selectedSpeed - rate) < 0.01f) {
                selectedSpeed = rate
                exo.setPlaybackSpeed(rate)
                rebuildOptionsDrawer(preserveFocus = true)
            }
        }
        speedChips.forEach { optSpeedRow.addView(it.view) }

        // 4. Quality / Streaming Mode
        val qualityChips = QUALITY_OPTIONS.map { (tierId, label) ->
            makeOptionChip(label, selectedQuality == tierId) {
                if (selectedQuality != tierId) {
                    selectedQuality = tierId
                    reloadStreamPreservingPosition()
                }
            }
        }
        qualityChips.forEach { optQualityRow.addView(it.view) }

        optionRowChips = listOf(ccChips, audioChips, speedChips, qualityChips)
        if (preserveFocus && optionsOpen) {
            focusCurrentOptionChip()
        }
    }

    private fun focusCurrentOptionChip() {
        if (optionRowChips.isEmpty()) return
        optionsRowIdx = optionsRowIdx.coerceIn(0, optionRowChips.lastIndex)
        val row = optionRowChips[optionsRowIdx]
        if (row.isEmpty()) return
        optionsColIdx = optionsColIdx.coerceIn(0, row.lastIndex)
        row[optionsColIdx].view.requestFocus()
    }

    private fun buildUrlForQuality(quality: String, audioIdx: Int): Pair<String, Boolean> {
        if (quality == QUALITY_ORIGINAL && preferDirect && directPlayUrl.isNotBlank() && audioIdx == 0) {
            return Pair(directPlayUrl, true)
        }
        val base = hlsBaseUrl.ifBlank { directPlayUrl }
        if (base.isBlank() || !base.contains("m3u8", ignoreCase = true)) {
            return Pair(base, true)
        }
        val sep = if (base.contains("?")) "&" else "?"
        val params = mutableListOf("audio=$audioIdx")
        if (quality != QUALITY_ORIGINAL) {
            params.add("quality=$quality")
        }
        return Pair("$base$sep${params.joinToString("&")}", false)
    }

    private fun reloadStreamPreservingPosition() {
        val exo = player ?: return
        val resumePosMs = exo.currentPosition.coerceAtLeast(0L)
        val wasPlaying = exo.isPlaying
        val (nextUrl, nextDirect) = buildUrlForQuality(selectedQuality, selectedAudioServerIdx)
        if (nextUrl.isBlank()) return
        isCurrentlyDirect = nextDirect
        lastKnownPosMs = resumePosMs

        val mediaItem = buildMediaItem(nextUrl, rawSubtitlesJson)
        exo.setMediaItem(mediaItem)
        if (resumePosMs > 1_000L) {
            exo.seekTo(resumePosMs)
        }
        exo.setPlaybackSpeed(selectedSpeed)
        exo.prepare()
        exo.playWhenReady = wasPlaying
        rebuildOptionsDrawer(preserveFocus = true)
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
        if (player == null) return super.onKeyDown(keyCode, event)

        // 1. Up-Next overlay captures D-pad cleanly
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

        // 2. Playback Options Drawer D-pad navigation
        if (optionsOpen) {
            return when (keyCode) {
                KeyEvent.KEYCODE_BACK -> {
                    closeOptionsDrawer()
                    true
                }
                KeyEvent.KEYCODE_DPAD_UP -> {
                    if (optionsRowIdx <= 0) {
                        closeOptionsDrawer()
                    } else {
                        optionsRowIdx -= 1
                        val row = optionRowChips[optionsRowIdx]
                        val selIdx = row.indexOfFirst { it.view.isSelected }
                        optionsColIdx = if (selIdx >= 0) selIdx else 0
                        focusCurrentOptionChip()
                    }
                    true
                }
                KeyEvent.KEYCODE_DPAD_DOWN -> {
                    if (optionsRowIdx < optionRowChips.lastIndex) {
                        optionsRowIdx += 1
                        val row = optionRowChips[optionsRowIdx]
                        val selIdx = row.indexOfFirst { it.view.isSelected }
                        optionsColIdx = if (selIdx >= 0) selIdx else 0
                        focusCurrentOptionChip()
                    }
                    true
                }
                KeyEvent.KEYCODE_DPAD_LEFT -> {
                    val row = optionRowChips.getOrNull(optionsRowIdx).orEmpty()
                    if (row.isNotEmpty()) {
                        optionsColIdx = (optionsColIdx - 1 + row.size) % row.size
                        focusCurrentOptionChip()
                    }
                    true
                }
                KeyEvent.KEYCODE_DPAD_RIGHT -> {
                    val row = optionRowChips.getOrNull(optionsRowIdx).orEmpty()
                    if (row.isNotEmpty()) {
                        optionsColIdx = (optionsColIdx + 1) % row.size
                        focusCurrentOptionChip()
                    }
                    true
                }
                KeyEvent.KEYCODE_DPAD_CENTER,
                KeyEvent.KEYCODE_ENTER -> {
                    optionRowChips.getOrNull(optionsRowIdx)?.getOrNull(optionsColIdx)?.onSelect?.invoke()
                    true
                }
                KeyEvent.KEYCODE_MEDIA_PLAY_PAUSE -> {
                    togglePlayPause()
                    true
                }
                else -> true
            }
        }

        // 3. Normal playback controls (zero-center-clutter!)
        return when (keyCode) {
            KeyEvent.KEYCODE_DPAD_CENTER,
            KeyEvent.KEYCODE_ENTER -> {
                if (!hudVisible) {
                    if (btnSkipIntro.visibility == View.VISIBLE) {
                        btnSkipIntro.performClick()
                        return true
                    }
                    if (btnSkipPostCredit.visibility == View.VISIBLE) {
                        btnSkipPostCredit.performClick()
                        return true
                    }
                }
                togglePlayPause()
                true
            }
            KeyEvent.KEYCODE_MEDIA_PLAY_PAUSE -> {
                togglePlayPause()
                true
            }
            KeyEvent.KEYCODE_DPAD_UP -> {
                if (hudVisible || bottomBarTempVisible) {
                    hideAllHud()
                }
                true
            }
            KeyEvent.KEYCODE_DPAD_DOWN -> {
                openOptionsDrawer()
                true
            }
            KeyEvent.KEYCODE_DPAD_LEFT,
            KeyEvent.KEYCODE_MEDIA_REWIND -> {
                if (event == null || event.repeatCount == 0) {
                    beginDirectionalScrub(-1)
                }
                true
            }
            KeyEvent.KEYCODE_DPAD_RIGHT,
            KeyEvent.KEYCODE_MEDIA_FAST_FORWARD -> {
                if (event == null || event.repeatCount == 0) {
                    beginDirectionalScrub(1)
                }
                true
            }
            KeyEvent.KEYCODE_BACK -> {
                cancelScrubTimers()
                scrubDir = 0
                scrubHolding = false
                syncWatchProgress()
                finishWithProgressResult()
                true
            }
            else -> super.onKeyDown(keyCode, event)
        }
    }

    override fun onKeyUp(keyCode: Int, event: KeyEvent?): Boolean {
        if (scrubDir != 0) {
            when (keyCode) {
                KeyEvent.KEYCODE_DPAD_LEFT,
                KeyEvent.KEYCODE_MEDIA_REWIND -> {
                    finishDirectionalScrub(-1)
                    return true
                }
                KeyEvent.KEYCODE_DPAD_RIGHT,
                KeyEvent.KEYCODE_MEDIA_FAST_FORWARD -> {
                    finishDirectionalScrub(1)
                    return true
                }
            }
        }
        return super.onKeyUp(keyCode, event)
    }

    override fun onPause() {
        super.onPause()
        cancelScrubTimers()
        scrubDir = 0
        scrubHolding = false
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
        cancelScrubTimers()
        pendingRetryRunnable?.let { mainHandler.removeCallbacks(it) }
        mainHandler.removeCallbacks(progressSyncRunnable)
        mainHandler.removeCallbacks(hideTempBottomBarRunnable)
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
        private const val SEEK_BAR_AUTO_HIDE_MS = 2_500L
        private const val TAP_SEEK_MS = 5_000L
        private const val SCRUB_HOLD_THRESHOLD_MS = 260L
        private const val SCRUB_TICK_MS = 240L
        private const val MAX_TRANSIENT_RETRIES = 4

        private const val QUALITY_ORIGINAL = "original"
        private val SPEED_OPTIONS = listOf(0.5f, 0.75f, 1.0f, 1.25f, 1.5f, 2.0f)
        private val QUALITY_OPTIONS = listOf(
            QUALITY_ORIGINAL to "Original (Direct Play)",
            "1080p_high" to "1080p High · 12 Mbps",
            "1080p" to "1080p · 8 Mbps",
            "720p" to "720p · 4 Mbps",
            "480p" to "480p · 1.5 Mbps"
        )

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
        const val EXTRA_META_JSON = "meta_json"
    }
}
