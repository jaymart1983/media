package dev.jaymart.media.tv

import android.annotation.SuppressLint
import android.app.Activity
import android.app.SearchManager
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.content.pm.ResolveInfo
import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.Color
import android.graphics.drawable.Drawable
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.os.Handler
import android.os.Looper
import android.os.SystemClock
import android.provider.Settings
import android.speech.RecognizerIntent
import android.util.Base64
import android.view.KeyEvent
import android.view.View
import android.webkit.JavascriptInterface
import android.webkit.RenderProcessGoneDetail
import android.webkit.WebChromeClient
import android.webkit.WebResourceError
import android.webkit.WebResourceRequest
import android.webkit.WebResourceResponse
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient
import android.widget.Button
import android.widget.EditText
import android.widget.LinearLayout
import android.widget.TextView
import androidx.activity.OnBackPressedCallback
import androidx.activity.result.contract.ActivityResultContracts
import androidx.appcompat.app.AppCompatActivity
import org.json.JSONArray
import org.json.JSONObject
import java.io.ByteArrayOutputStream
import java.io.File
import java.io.RandomAccessFile
import java.net.HttpURLConnection
import java.net.URL
import java.nio.ByteBuffer
import java.nio.ByteOrder

class MainActivity : AppCompatActivity() {

    private lateinit var webView: WebView
    private lateinit var setupContainer: LinearLayout
    private lateinit var serverUrlInput: EditText
    private lateinit var connectButton: Button
    private lateinit var setupErrorText: TextView

    private val prefs by lazy {
        getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
    }

    private var lastBackHandledMs: Long = 0L
    private var lastUnloadedBackMs: Long = 0L
    private val mainHandler = Handler(Looper.getMainLooper())
    private var backLongPressFired = false
    private var pendingRouteAction: String? = null
    private var retryReloadCount = 0
    @Volatile private var searchVoiceReady = false

    private val voiceSearchLauncher = registerForActivityResult(
        ActivityResultContracts.StartActivityForResult()
    ) { result ->
        if (result.resultCode == Activity.RESULT_OK) {
            val matches = result.data?.getStringArrayListExtra(RecognizerIntent.EXTRA_RESULTS)
            val transcript = matches?.firstOrNull()?.trim().orEmpty()
            if (transcript.isNotEmpty() && ::webView.isInitialized) {
                val quoted = JSONObject.quote(transcript)
                webView.evaluateJavascript(
                    "(function(){ if (typeof window.MediaTVOnVoiceResult === 'function') window.MediaTVOnVoiceResult($quoted); })();",
                    null
                )
            }
        }
    }

    private fun dispatchRawRemoteKeyToWeb(keyCode: Int, scanCode: Int, keyName: String) {
        runOnUiThread {
            if (!::webView.isInitialized) return@runOnUiThread
            val payload = JSONObject().apply {
                put("keyCode", keyCode)
                put("scanCode", scanCode)
                put("keyName", keyName)
            }.toString()
            webView.evaluateJavascript(
                "(function(){ if (typeof window.MediaTVOnRemoteKey === 'function') window.MediaTVOnRemoteKey($payload); })();",
                null
            )
        }
    }

    private fun launchVoiceRecognition(): Boolean {
        return try {
            val intent = Intent(RecognizerIntent.ACTION_RECOGNIZE_SPEECH).apply {
                putExtra(RecognizerIntent.EXTRA_LANGUAGE_MODEL, RecognizerIntent.LANGUAGE_MODEL_FREE_FORM)
                putExtra(RecognizerIntent.EXTRA_PROMPT, "Speak to search Media")
                putExtra(RecognizerIntent.EXTRA_MAX_RESULTS, 1)
            }
            runOnUiThread {
                try {
                    voiceSearchLauncher.launch(intent)
                } catch (_: Throwable) {
                }
            }
            true
        } catch (_: Throwable) {
            false
        }
    }

    private val backLongPressRunnable = Runnable {
        backLongPressFired = true
        if (::webView.isInitialized && webView.visibility == View.VISIBLE) {
            webView.evaluateJavascript(
                "(function(){ if (typeof window.MediaTVOnHomePressed === 'function') window.MediaTVOnHomePressed(); })();",
                null
            )
        }
    }

    private val appsCacheLock = Any()
    @Volatile private var cachedAppsJson: String? = null
    @Volatile private var cachedAppsAtMs: Long = 0L

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        setContentView(R.layout.activity_main)

        webView = findViewById(R.id.tvWebView)
        setupContainer = findViewById(R.id.setupContainer)
        serverUrlInput = findViewById(R.id.serverUrlInput)
        connectButton = findViewById(R.id.connectButton)
        setupErrorText = findViewById(R.id.setupErrorText)

        configureWebView()
        registerBackNavigation()
        intent?.getStringExtra(RemoteButtonService.EXTRA_ROUTE_ACTION)?.trim()?.takeIf { it.isNotEmpty() }?.let {
            pendingRouteAction = it
        }

        connectButton.setOnClickListener {
            val normalized = normalizeServerUrl(serverUrlInput.text.toString())
            if (normalized == null) {
                setupErrorText.text = "Please enter a valid http:// or https:// server URL."
                setupErrorText.visibility = View.VISIBLE
                return@setOnClickListener
            }
            setupErrorText.visibility = View.GONE
            prefs.edit().putString(KEY_SERVER_URL, normalized).apply()
            launchTVMode(normalized)
        }

        val embedded = readEmbeddedProvisioning()
        var savedUrl = prefs.getString(KEY_SERVER_URL, null)
        val savedToken = prefs.getString(KEY_TV_TOKEN, "").orEmpty()

        if (savedUrl.isNullOrBlank() && embedded != null && embedded.serverUrl.isNotBlank()) {
            val normalizedEmbedded = normalizeServerUrl(embedded.serverUrl)
            if (normalizedEmbedded != null) {
                savedUrl = normalizedEmbedded
                prefs.edit().putString(KEY_SERVER_URL, normalizedEmbedded).apply()
            }
        }

        val needsAutoClaim =
            !savedUrl.isNullOrBlank() &&
                savedToken.isBlank() &&
                embedded != null &&
                embedded.claimSecret.isNotBlank() &&
                prefs.getString(KEY_CLAIMED_SECRET, "") != embedded.claimSecret

        if (needsAutoClaim && embedded != null && !savedUrl.isNullOrBlank()) {
            val targetUrl = savedUrl
            claimEmbeddedProvisioningAndLaunch(targetUrl, embedded)
        } else if (savedUrl.isNullOrBlank()) {
            showSetupScreen("")
        } else {
            launchTVMode(savedUrl)
        }
    }

    private data class EmbeddedProvision(
        val serverUrl: String,
        val linkCode: String,
        val claimSecret: String,
        val deviceName: String
    )

    private fun readEmbeddedProvisioning(): EmbeddedProvision? {
        return try {
            val apkPath = applicationInfo?.sourceDir ?: return null
            val file = File(apkPath)
            if (!file.exists() || file.length() < 64) return null
            RandomAccessFile(file, "r").use { raf ->
                val fileLen = raf.length()
                val searchWindow = minOf(fileLen, 65557L).toInt()
                val tail = ByteArray(searchWindow)
                raf.seek(fileLen - searchWindow)
                raf.readFully(tail)

                var cdOffset = -1L
                for (i in (searchWindow - 22) downTo 0) {
                    if (tail[i] == 0x50.toByte() &&
                        tail[i + 1] == 0x4b.toByte() &&
                        tail[i + 2] == 0x05.toByte() &&
                        tail[i + 3] == 0x06.toByte()
                    ) {
                        val bb = ByteBuffer.wrap(tail, i, 22).order(ByteOrder.LITTLE_ENDIAN)
                        val commentLen = bb.getShort(20).toInt() and 0xffff
                        if (i + 22 + commentLen == searchWindow) {
                            cdOffset = bb.getInt(16).toLong() and 0xffffffffL
                            break
                        }
                    }
                }
                if (cdOffset < 32L || cdOffset >= fileLen) return null

                val footer = ByteArray(24)
                raf.seek(cdOffset - 24L)
                raf.readFully(footer)
                val magic = String(footer, 8, 16, Charsets.US_ASCII)
                if (magic != "APK Sig Block 42") return null

                val sizeOfBlock = ByteBuffer.wrap(footer, 0, 8).order(ByteOrder.LITTLE_ENDIAN).long
                if (sizeOfBlock < 24L || sizeOfBlock > cdOffset - 8L || sizeOfBlock > 16L * 1024L * 1024L) {
                    return null
                }
                val pairsLen = (sizeOfBlock - 24L).toInt()
                val blockStart = cdOffset - sizeOfBlock - 8L
                val pairs = ByteArray(pairsLen)
                raf.seek(blockStart + 8L)
                raf.readFully(pairs)

                var pos = 0
                while (pos + 12 <= pairsLen) {
                    val hdr = ByteBuffer.wrap(pairs, pos, 12).order(ByteOrder.LITTLE_ENDIAN)
                    val pairLen = hdr.getLong(0)
                    val pairId = hdr.getInt(8)
                    if (pairLen < 4L || pos + 8L + pairLen > pairsLen.toLong()) break
                    val valLen = (pairLen - 4L).toInt()
                    if (pairId == APK_PROVISION_BLOCK_ID && valLen > 0) {
                        val rawJson = String(pairs, pos + 12, valLen, Charsets.UTF_8)
                        val obj = JSONObject(rawJson)
                        return EmbeddedProvision(
                            serverUrl = obj.optString("server_url", "").trim(),
                            linkCode = obj.optString("link_code", "").trim(),
                            claimSecret = obj.optString("claim_secret", "").trim(),
                            deviceName = obj.optString("device_name", "").trim()
                        )
                    }
                    pos += 8 + pairLen.toInt()
                }
                null
            }
        } catch (_: Throwable) {
            null
        }
    }

    private fun claimEmbeddedProvisioningAndLaunch(serverUrl: String, prov: EmbeddedProvision) {
        Thread {
            try {
                val url = URL("$serverUrl/api/tv/pair/claim")
                val conn = (url.openConnection() as HttpURLConnection).apply {
                    requestMethod = "POST"
                    connectTimeout = 5000
                    readTimeout = 5000
                    doOutput = true
                    setRequestProperty("Content-Type", "application/json")
                }
                val body = JSONObject().apply {
                    put("code", prov.linkCode)
                    put("claim_secret", prov.claimSecret)
                    put("device_name", prov.deviceName.ifBlank { Build.MODEL ?: "Google TV" })
                }.toString()
                conn.outputStream.use { it.write(body.toByteArray(Charsets.UTF_8)) }
                if (conn.responseCode in 200..299) {
                    val respText = conn.inputStream.bufferedReader().use { it.readText() }
                    val respObj = JSONObject(respText)
                    val token = respObj.optString("device_token", "").trim()
                    if (token.isNotBlank()) {
                        prefs.edit()
                            .putString(KEY_TV_TOKEN, token)
                            .putString(KEY_CLAIMED_SECRET, prov.claimSecret)
                            .apply()
                    }
                }
                conn.disconnect()
            } catch (_: Throwable) {
                // Fall back to launching /tv even if offline
            }
            runOnUiThread {
                launchTVMode(serverUrl)
            }
        }.start()
    }

    override fun onResume() {
        super.onResume()
        Thread {
            AppWatchSessionService.syncFromWatchNext(applicationContext)
        }.start()
        val closed = PlayerActivity.lastClosedProgress
        if (closed != null) {
            PlayerActivity.lastClosedProgress = null
            if (::webView.isInitialized && webView.visibility == View.VISIBLE) {
                val payload = JSONObject().apply {
                    put("library_item_id", closed.itemId)
                    put("position_sec", closed.positionSec)
                    put("duration_sec", closed.durationSec)
                    put("completed", closed.completed)
                }.toString()
                webView.evaluateJavascript(
                    "(function(){ if (typeof window.MediaTVOnPlayerClosed === 'function') window.MediaTVOnPlayerClosed($payload); })();",
                    null
                )
            }
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        val routeAction = intent.getStringExtra(RemoteButtonService.EXTRA_ROUTE_ACTION)?.trim().orEmpty()
        if (routeAction.isNotEmpty()) {
            dispatchRouteActionToWeb(routeAction)
            return
        }
        if (intent.hasCategory(Intent.CATEGORY_HOME) && ::webView.isInitialized && webView.visibility == View.VISIBLE) {
            webView.evaluateJavascript(
                "(function(){ if (typeof window.MediaTVOnHomePressed === 'function') window.MediaTVOnHomePressed(); })();",
                null
            )
        }
    }

    private fun dispatchRouteActionToWeb(action: String) {
        val clean = action.trim()
        if (clean.isEmpty()) return
        pendingRouteAction = clean
        if (::webView.isInitialized && webView.visibility == View.VISIBLE) {
            val quoted = JSONObject.quote(clean)
            webView.evaluateJavascript(
                "(function(){ if (typeof window.MediaTVHandleRemoteAction === 'function') { window.MediaTVHandleRemoteAction($quoted); return 'ok'; } return 'pending'; })();"
            ) { res ->
                if (res?.contains("ok") == true) {
                    pendingRouteAction = null
                }
            }
        }
    }

    private fun scheduleWebViewRecovery() {
        val serverUrl = prefs.getString(KEY_SERVER_URL, null) ?: return
        if (retryReloadCount >= 4) return
        retryReloadCount++
        mainHandler.postDelayed({
            if (!isFinishing && ::webView.isInitialized && webView.visibility == View.VISIBLE) {
                webView.loadUrl("$serverUrl/tv", mapOf("Cache-Control" to "no-cache"))
            }
        }, 1800L * retryReloadCount)
    }

    @SuppressLint("SetJavaScriptEnabled")
    private fun configureWebView() {
        webView.setBackgroundColor(Color.parseColor("#05070D"))
        webView.settings.apply {
            javaScriptEnabled = true
            domStorageEnabled = true
            mediaPlaybackRequiresUserGesture = false
            mixedContentMode = WebSettings.MIXED_CONTENT_COMPATIBILITY_MODE
            cacheMode = WebSettings.LOAD_DEFAULT
            useWideViewPort = true
            loadWithOverviewMode = true
            userAgentString = "$userAgentString MediaTVHybrid/${BuildConfig.VERSION_NAME}"
        }
        webView.webChromeClient = WebChromeClient()
        webView.webViewClient = object : WebViewClient() {
            override fun shouldOverrideUrlLoading(
                view: WebView?,
                request: WebResourceRequest?
            ): Boolean {
                return false
            }

            override fun onPageFinished(view: WebView?, url: String?) {
                super.onPageFinished(view, url)
                retryReloadCount = 0
                pendingRouteAction?.let { act ->
                    mainHandler.postDelayed({ dispatchRouteActionToWeb(act) }, 250L)
                }
            }

            override fun onReceivedError(
                view: WebView?,
                request: WebResourceRequest?,
                error: WebResourceError?
            ) {
                super.onReceivedError(view, request, error)
                if (request?.isForMainFrame == true) {
                    scheduleWebViewRecovery()
                }
            }

            override fun onReceivedHttpError(
                view: WebView?,
                request: WebResourceRequest?,
                errorResponse: WebResourceResponse?
            ) {
                super.onReceivedHttpError(view, request, errorResponse)
                val code = errorResponse?.statusCode ?: 0
                if (request?.isForMainFrame == true && code >= 500) {
                    scheduleWebViewRecovery()
                }
            }

            override fun onRenderProcessGone(
                view: WebView?,
                detail: RenderProcessGoneDetail?
            ): Boolean {
                scheduleWebViewRecovery()
                return true
            }
        }
        webView.addJavascriptInterface(MediaTVJsBridge(), "MediaTVBridge")
    }

    private fun showSetupScreen(currentUrl: String) {
        webView.visibility = View.GONE
        setupContainer.visibility = View.VISIBLE
        serverUrlInput.setText(currentUrl)
        serverUrlInput.requestFocus()
    }

    private fun launchTVMode(serverUrl: String) {
        setupContainer.visibility = View.GONE
        webView.visibility = View.VISIBLE
        webView.settings.cacheMode = WebSettings.LOAD_DEFAULT
        val noCacheHeaders = mapOf(
            "Cache-Control" to "no-cache"
        )
        webView.loadUrl("$serverUrl/tv", noCacheHeaders)
        webView.requestFocus()
    }

    private fun normalizeServerUrl(raw: String): String? {
        val trimmed = raw.trim().trimEnd('/')
        if (trimmed.isEmpty()) return null
        val withScheme = if (trimmed.startsWith("http://") || trimmed.startsWith("https://")) {
            trimmed
        } else {
            "https://$trimmed"
        }
        return if (withScheme.length > 10 && withScheme.contains(".")) withScheme else null
    }

    private fun isDefaultHomeLauncher(): Boolean {
        return try {
            val homeIntent = Intent(Intent.ACTION_MAIN).apply {
                addCategory(Intent.CATEGORY_HOME)
            }
            val resolved = packageManager.resolveActivity(homeIntent, PackageManager.MATCH_DEFAULT_ONLY)
            resolved?.activityInfo?.packageName == packageName
        } catch (_: Throwable) {
            false
        }
    }

    private fun preferredRank(pkg: String): Int {
        val exactIdx = PREFERRED_PACKAGES.indexOf(pkg)
        if (exactIdx >= 0) return exactIdx
        if (pkg.startsWith("com.liskovsoft.smarttubetv")) return 2
        return -1
    }

    private fun drawableToDataUrl(drawable: Drawable, width: Int, height: Int): String {
        return try {
            val bitmap = Bitmap.createBitmap(width, height, Bitmap.Config.ARGB_8888)
            val canvas = Canvas(bitmap)
            drawable.setBounds(0, 0, width, height)
            drawable.draw(canvas)
            val out = ByteArrayOutputStream()
            bitmap.compress(Bitmap.CompressFormat.PNG, 85, out)
            bitmap.recycle()
            val encoded = Base64.encodeToString(out.toByteArray(), Base64.NO_WRAP)
            "data:image/png;base64,$encoded"
        } catch (_: Throwable) {
            ""
        }
    }

    private fun buildInstalledAppsJson(): String {
        val pm = packageManager
        val unique = LinkedHashMap<String, ResolveInfo>()
        val categories = listOf(Intent.CATEGORY_LEANBACK_LAUNCHER, Intent.CATEGORY_LAUNCHER)
        for (cat in categories) {
            val intent = Intent(Intent.ACTION_MAIN).apply { addCategory(cat) }
            val resolvedList = try {
                pm.queryIntentActivities(intent, 0)
            } catch (_: Throwable) {
                emptyList<ResolveInfo>()
            }
            for (ri in resolvedList) {
                val pkg = ri.activityInfo?.packageName ?: continue
                if (pkg == packageName) continue
                if (!unique.containsKey(pkg)) {
                    unique[pkg] = ri
                }
            }
        }

        data class AppEntry(
            val packageName: String,
            val label: String,
            val iconDataUrl: String,
            val preferred: Boolean,
            val rank: Int,
            val isBanner: Boolean
        )

        val entries = ArrayList<AppEntry>(unique.size)
        for ((pkg, ri) in unique) {
            val label = try {
                ri.loadLabel(pm)?.toString()?.trim().orEmpty().ifEmpty { pkg }
            } catch (_: Throwable) {
                pkg
            }
            val banner = try {
                ri.activityInfo?.loadBanner(pm) ?: ri.activityInfo?.applicationInfo?.loadBanner(pm)
            } catch (_: Throwable) {
                null
            }
            val isBanner = banner != null
            val iconDataUrl = if (banner != null) {
                drawableToDataUrl(banner, 160, 90)
            } else {
                val icon = try {
                    ri.loadIcon(pm)
                } catch (_: Throwable) {
                    null
                }
                if (icon != null) drawableToDataUrl(icon, 96, 96) else ""
            }
            val rank = preferredRank(pkg)
            entries.add(
                AppEntry(
                    packageName = pkg,
                    label = label,
                    iconDataUrl = iconDataUrl,
                    preferred = rank >= 0,
                    rank = rank,
                    isBanner = isBanner
                )
            )
        }

        entries.sortWith(
            compareBy<AppEntry>(
                { if (it.preferred) 0 else 1 },
                { if (it.preferred) it.rank else Int.MAX_VALUE },
                { it.label.lowercase() }
            )
        )

        val arr = JSONArray()
        for (entry in entries) {
            val obj = JSONObject()
            obj.put("packageName", entry.packageName)
            obj.put("label", entry.label)
            obj.put("iconDataUrl", entry.iconDataUrl)
            obj.put("preferred", entry.preferred)
            obj.put("isBanner", entry.isBanner)
            arr.put(obj)
        }
        return arr.toString()
    }

    private fun handleTVBackPress() {
        val now = SystemClock.elapsedRealtime()
        if (now - lastBackHandledMs < 250L) {
            return
        }
        lastBackHandledMs = now

        if (webView.visibility != View.VISIBLE) {
            if (!isDefaultHomeLauncher()) {
                finishAffinity()
            }
            return
        }
        webView.evaluateJavascript(
            "(function(){ return typeof window.MediaTVHandleBack === 'function' ? window.MediaTVHandleBack() : 'unloaded'; })();"
        ) { rawResult ->
            val cleaned = rawResult?.trim()?.trim('"')?.lowercase().orEmpty()
            when (cleaned) {
                "exit" -> {
                    if (!isDefaultHomeLauncher()) {
                        finishAffinity()
                    }
                }
                "unloaded" -> {
                    if (!isDefaultHomeLauncher()) {
                        val t = SystemClock.elapsedRealtime()
                        if (t - lastUnloadedBackMs < 2500L) {
                            finishAffinity()
                        } else {
                            lastUnloadedBackMs = t
                        }
                    }
                }
            }
        }
    }

    private fun registerBackNavigation() {
        onBackPressedDispatcher.addCallback(this, object : OnBackPressedCallback(true) {
            override fun handleOnBackPressed() {
                handleTVBackPress()
            }
        })
    }

    override fun onPause() {
        super.onPause()
        RemoteButtonService.remoteCaptureMode = false
        RemoteButtonService.rawKeyListener = null
    }

    override fun onDestroy() {
        RemoteButtonService.remoteCaptureMode = false
        RemoteButtonService.rawKeyListener = null
        super.onDestroy()
    }

    override fun dispatchKeyEvent(event: KeyEvent): Boolean {
        val keyCode = event.keyCode
        // 1. Remote Buttons capture mode: suspend ALL mapped/system actions & forward raw key to WebView
        if (RemoteButtonService.remoteCaptureMode && !RemoteButtonService.isProtectedNavOrSystemKey(keyCode)) {
            if (event.action == KeyEvent.ACTION_DOWN && event.repeatCount == 0) {
                dispatchRawRemoteKeyToWeb(keyCode, event.scanCode, RemoteButtonService.friendlyKeyName(keyCode))
            }
            return true
        }

        // 2. Voice mic button interception when Search tab/box is active (zero system IME popup)
        if (
            !RemoteButtonService.remoteCaptureMode &&
            searchVoiceReady &&
            (keyCode == KeyEvent.KEYCODE_VOICE_ASSIST ||
                keyCode == KeyEvent.KEYCODE_SEARCH ||
                keyCode == KeyEvent.KEYCODE_ASSIST)
        ) {
            if (event.action == KeyEvent.ACTION_DOWN && event.repeatCount == 0) {
                launchVoiceRecognition()
            }
            return true
        }

        // 3. Instant 0ms mapped key execution inside Media TV
        if (!RemoteButtonService.remoteCaptureMode && !RemoteButtonService.isProtectedNavOrSystemKey(keyCode)) {
            val mappedAction = RemoteButtonService.lookupAction(this, keyCode)
            if (!mappedAction.isNullOrBlank()) {
                if (event.action == KeyEvent.ACTION_DOWN && event.repeatCount == 0) {
                    if (mappedAction.startsWith("app:") || mappedAction == "device_settings") {
                        RemoteButtonService.executeMappedAction(this, mappedAction)
                    } else {
                        dispatchRouteActionToWeb(mappedAction)
                    }
                }
                return true
            }
        }

        return super.dispatchKeyEvent(event)
    }

    override fun onKeyDown(keyCode: Int, event: KeyEvent?): Boolean {
        if (keyCode == KeyEvent.KEYCODE_BACK) {
            if (event == null || event.repeatCount == 0) {
                backLongPressFired = false
                mainHandler.removeCallbacks(backLongPressRunnable)
                mainHandler.postDelayed(backLongPressRunnable, 550L)
            }
            return true
        }
        if (keyCode == KeyEvent.KEYCODE_MENU) {
            showSetupScreen(prefs.getString(KEY_SERVER_URL, "") ?: "")
            return true
        }
        return super.onKeyDown(keyCode, event)
    }

    override fun onKeyUp(keyCode: Int, event: KeyEvent?): Boolean {
        if (keyCode == KeyEvent.KEYCODE_BACK) {
            mainHandler.removeCallbacks(backLongPressRunnable)
            if (!backLongPressFired) {
                handleTVBackPress()
            }
            backLongPressFired = false
            return true
        }
        return super.onKeyUp(keyCode, event)
    }

    inner class MediaTVJsBridge {

        @JavascriptInterface
        fun listInstalledApps(): String {
            val now = SystemClock.elapsedRealtime()
            val cached = cachedAppsJson
            if (cached != null && now - cachedAppsAtMs < APPS_CACHE_TTL_MS) {
                return cached
            }
            synchronized(appsCacheLock) {
                val now2 = SystemClock.elapsedRealtime()
                val cached2 = cachedAppsJson
                if (cached2 != null && now2 - cachedAppsAtMs < APPS_CACHE_TTL_MS) {
                    return cached2
                }
                val fresh = buildInstalledAppsJson()
                cachedAppsJson = fresh
                cachedAppsAtMs = SystemClock.elapsedRealtime()
                return fresh
            }
        }

        @JavascriptInterface
        fun launchApp(packageName: String): Boolean {
            val cleanPkg = packageName.trim()
            if (cleanPkg.isEmpty()) return false
            return try {
                val launchIntent =
                    packageManager.getLeanbackLaunchIntentForPackage(cleanPkg)
                        ?: packageManager.getLaunchIntentForPackage(cleanPkg)
                        ?: return false
                launchIntent.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                runOnUiThread {
                    try {
                        startActivity(launchIntent)
                    } catch (_: Throwable) {
                    }
                }
                true
            } catch (_: Throwable) {
                false
            }
        }

        private fun tryStartResolvedIntent(intent: Intent): Boolean {
            return try {
                if (packageManager.resolveActivity(intent, 0) == null) {
                    return false
                }
                runOnUiThread {
                    try {
                        startActivity(intent)
                    } catch (_: Throwable) {
                    }
                }
                true
            } catch (_: Throwable) {
                false
            }
        }

        @JavascriptInterface
        fun launchDeepLink(
            packageName: String,
            deepLinkUrl: String,
            webUrl: String,
            title: String
        ): Boolean {
            val cleanPkg = packageName.trim()
            val cleanDeep = deepLinkUrl.trim()
            val cleanWeb = webUrl.trim()
            val cleanTitle = title.trim()

            // 1. Try Android TV intent:// or direct deep link URI
            if (cleanDeep.isNotEmpty()) {
                try {
                    val intent = if (cleanDeep.startsWith("intent:", ignoreCase = true)) {
                        Intent.parseUri(cleanDeep, Intent.URI_INTENT_SCHEME)
                    } else {
                        Intent(Intent.ACTION_VIEW, Uri.parse(cleanDeep))
                    }
                    intent.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                    if (cleanPkg.isNotEmpty() && intent.`package`.isNullOrBlank()) {
                        intent.setPackage(cleanPkg)
                    }
                    if (cleanPkg == "com.netflix.ninja" && intent.getStringExtra("source") == null) {
                        intent.putExtra("source", "30")
                    }
                    if (tryStartResolvedIntent(intent)) return true

                    // If an explicit component didn't match (e.g. Fire TV component on Chromecast), clear it and target cleanPkg
                    if (intent.component != null && cleanPkg.isNotEmpty()) {
                        intent.component = null
                        intent.setPackage(cleanPkg)
                        if (tryStartResolvedIntent(intent)) return true
                    }
                } catch (_: Throwable) {
                }
            }

            // 2. Try standard web URL routed straight to the target streaming app package
            if (cleanWeb.isNotEmpty()) {
                try {
                    val webIntent = Intent(Intent.ACTION_VIEW, Uri.parse(cleanWeb)).apply {
                        addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                        if (cleanPkg.isNotEmpty()) setPackage(cleanPkg)
                        if (cleanPkg == "com.netflix.ninja") putExtra("source", "30")
                    }
                    if (tryStartResolvedIntent(webIntent)) return true
                } catch (_: Throwable) {
                }
            }

            // 3. Try in-app search intent for the title if no exact deep link matched
            if (cleanTitle.isNotEmpty() && cleanPkg.isNotEmpty()) {
                try {
                    val searchIntent = Intent(Intent.ACTION_SEARCH).apply {
                        setPackage(cleanPkg)
                        putExtra(SearchManager.QUERY, cleanTitle)
                        addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                    }
                    if (tryStartResolvedIntent(searchIntent)) return true
                } catch (_: Throwable) {
                }
            }

            // 4. Always fall back to opening the streaming app cleanly
            return if (cleanPkg.isNotEmpty()) launchApp(cleanPkg) else false
        }

        @JavascriptInterface
        fun openDeviceSettings(section: String?): Boolean {
            val action = when (section?.trim()?.lowercase()) {
                "wifi", "network" -> Settings.ACTION_WIFI_SETTINGS
                "bluetooth", "remotes" -> Settings.ACTION_BLUETOOTH_SETTINGS
                "display" -> Settings.ACTION_DISPLAY_SETTINGS
                "apps", "applications" -> Settings.ACTION_APPLICATION_SETTINGS
                else -> Settings.ACTION_SETTINGS
            }
            runOnUiThread {
                val primary = Intent(action).apply {
                    addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                }
                try {
                    startActivity(primary)
                } catch (_: Throwable) {
                    if (action != Settings.ACTION_SETTINGS) {
                        try {
                            val fallback = Intent(Settings.ACTION_SETTINGS).apply {
                                addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                            }
                            startActivity(fallback)
                        } catch (_: Throwable) {
                        }
                    }
                }
            }
            return true
        }

        @JavascriptInterface
        fun openAndroidSettings() {
            openDeviceSettings("main")
        }

        @JavascriptInterface
        fun isDefaultLauncher(): Boolean {
            return isDefaultHomeLauncher()
        }

        @JavascriptInterface
        fun isWatchTrackerEnabled(): Boolean {
            return AppWatchSessionService.isEnabled(this@MainActivity)
        }

        @JavascriptInterface
        fun openNotificationListenerSettings(): Boolean {
            runOnUiThread {
                val intents = listOf(
                    Intent("android.settings.ACTION_NOTIFICATION_LISTENER_SETTINGS"),
                    Intent(Settings.ACTION_NOTIFICATION_LISTENER_SETTINGS),
                    Intent(Settings.ACTION_SETTINGS)
                )
                for (it in intents) {
                    try {
                        it.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                        startActivity(it)
                        return@runOnUiThread
                    } catch (_: Throwable) {
                    }
                }
            }
            return true
        }

        @JavascriptInterface
        fun getInstalledApps(): String {
            return listInstalledApps()
        }

        @JavascriptInterface
        fun isRemoteRemapperEnabled(): Boolean {
            return RemoteButtonService.isEnabled(this@MainActivity)
        }

        @JavascriptInterface
        fun isRemoteServiceEnabled(): Boolean {
            return RemoteButtonService.isEnabled(this@MainActivity)
        }

        @JavascriptInterface
        fun setRemoteCaptureMode(enabled: Boolean): Boolean {
            RemoteButtonService.remoteCaptureMode = enabled
            RemoteButtonService.rawKeyListener = if (enabled) {
                { kc, sc, name -> dispatchRawRemoteKeyToWeb(kc, sc, name) }
            } else {
                null
            }
            return true
        }

        @JavascriptInterface
        fun setButtonMappings(json: String): Boolean {
            return RemoteButtonService.setAllMappingsJson(this@MainActivity, json)
        }

        @JavascriptInterface
        fun getAppVersionCode(): Int {
            return BuildConfig.VERSION_CODE
        }

        @JavascriptInterface
        fun getAppVersionName(): String {
            return BuildConfig.VERSION_NAME
        }

        @JavascriptInterface
        fun downloadAndInstallUpdate(apkUrl: String): Boolean {
            val serverUrl = prefs.getString(KEY_SERVER_URL, "")?.trimEnd('/').orEmpty()
            val token = prefs.getString(KEY_TV_TOKEN, "").orEmpty().trim()
            val raw = apkUrl.trim()
            val resolved = when {
                raw.startsWith("http://") || raw.startsWith("https://") -> raw
                raw.startsWith("/") && serverUrl.isNotEmpty() -> "$serverUrl$raw"
                serverUrl.isNotEmpty() -> "$serverUrl/api/tv/app/latest.apk"
                else -> return false
            }
            SelfUpdater.downloadAndInstall(this@MainActivity, resolved, token)
            return true
        }

        @JavascriptInterface
        fun setSearchVoiceReady(ready: Boolean): Boolean {
            searchVoiceReady = ready
            return true
        }

        @JavascriptInterface
        fun startVoiceSearch(): Boolean {
            return launchVoiceRecognition()
        }

        @JavascriptInterface
        fun openAccessibilitySettings(): Boolean {
            runOnUiThread {
                try {
                    startActivity(
                        Intent(Settings.ACTION_ACCESSIBILITY_SETTINGS).apply {
                            addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                        }
                    )
                } catch (_: Throwable) {
                    openDeviceSettings("main")
                }
            }
            return true
        }

        @JavascriptInterface
        fun getRemoteButtonMappings(): String {
            return RemoteButtonService.getMappingsJson(this@MainActivity)
        }

        @JavascriptInterface
        fun setRemoteButtonMapping(keyCode: Int, action: String, label: String): String {
            return RemoteButtonService.setMapping(this@MainActivity, keyCode, action, label)
        }

        @JavascriptInterface
        fun removeRemoteButtonMapping(keyCode: Int): String {
            return RemoteButtonService.removeMapping(this@MainActivity, keyCode)
        }

        @JavascriptInterface
        fun startRemoteKeyCapture(): Boolean {
            RemoteButtonService.captureListener = { code, name ->
                runOnUiThread {
                    if (::webView.isInitialized) {
                        val qName = JSONObject.quote(name)
                        webView.evaluateJavascript(
                            "(function(){ if (typeof window.MediaTVOnRemoteKeyCaptured === 'function') window.MediaTVOnRemoteKeyCaptured($code, $qName); })();",
                            null
                        )
                    }
                }
            }
            return true
        }

        @JavascriptInterface
        fun cancelRemoteKeyCapture(): Boolean {
            RemoteButtonService.captureListener = null
            return true
        }

        @JavascriptInterface
        fun getProvisionedToken(): String {
            return prefs.getString(KEY_TV_TOKEN, "").orEmpty().trim()
        }

        @JavascriptInterface
        fun onPaired(tvToken: String) {
            val clean = tvToken.trim()
            if (clean.isEmpty()) return
            prefs.edit().putString(KEY_TV_TOKEN, clean).apply()
        }

        @JavascriptInterface
        fun play(
            streamUrl: String,
            title: String,
            resumeSec: Double,
            headersJson: String,
            subtitlesJson: String,
            itemId: String,
            tvToken: String
        ) {
            playWithCover(streamUrl, title, resumeSec, headersJson, subtitlesJson, itemId, tvToken, "")
        }

        @JavascriptInterface
        fun playWithCover(
            streamUrl: String,
            title: String,
            resumeSec: Double,
            headersJson: String,
            subtitlesJson: String,
            itemId: String,
            tvToken: String,
            coverUrl: String
        ) {
            playWithViewer(streamUrl, title, resumeSec, headersJson, subtitlesJson, itemId, tvToken, coverUrl, "")
        }

        @JavascriptInterface
        fun playWithViewer(
            streamUrl: String,
            title: String,
            resumeSec: Double,
            headersJson: String,
            subtitlesJson: String,
            itemId: String,
            tvToken: String,
            coverUrl: String,
            viewerId: String
        ) {
            playWithMeta(streamUrl, title, resumeSec, headersJson, subtitlesJson, itemId, tvToken, coverUrl, viewerId, "")
        }

        @JavascriptInterface
        fun playWithMeta(
            streamUrl: String,
            title: String,
            resumeSec: Double,
            headersJson: String,
            subtitlesJson: String,
            itemId: String,
            tvToken: String,
            coverUrl: String,
            viewerId: String,
            metaJson: String
        ) {
            if (tvToken.isNotBlank()) {
                prefs.edit().putString(KEY_TV_TOKEN, tvToken.trim()).apply()
            }
            val serverUrl = prefs.getString(KEY_SERVER_URL, "") ?: ""
            runOnUiThread {
                val intent = Intent(this@MainActivity, PlayerActivity::class.java).apply {
                    putExtra(PlayerActivity.EXTRA_STREAM_URL, streamUrl)
                    putExtra(PlayerActivity.EXTRA_TITLE, title)
                    putExtra(PlayerActivity.EXTRA_COVER_URL, coverUrl)
                    putExtra(PlayerActivity.EXTRA_RESUME_SEC, resumeSec)
                    putExtra(PlayerActivity.EXTRA_HEADERS_JSON, headersJson)
                    putExtra(PlayerActivity.EXTRA_SUBTITLES_JSON, subtitlesJson)
                    putExtra(PlayerActivity.EXTRA_ITEM_ID, itemId)
                    putExtra(PlayerActivity.EXTRA_TV_TOKEN, tvToken)
                    putExtra(PlayerActivity.EXTRA_SERVER_URL, serverUrl)
                    putExtra(PlayerActivity.EXTRA_VIEWER_ID, viewerId)
                    putExtra(PlayerActivity.EXTRA_META_JSON, metaJson)
                }
                startActivity(intent)
            }
        }

        @JavascriptInterface
        fun checkForUpdate() {
            val serverUrl = prefs.getString(KEY_SERVER_URL, null) ?: return
            val tvToken = prefs.getString(KEY_TV_TOKEN, "").orEmpty()
            if (tvToken.isNotBlank()) {
                SelfUpdater.checkForUpdate(this@MainActivity, serverUrl, tvToken, BuildConfig.VERSION_CODE)
            }
        }

        @JavascriptInterface
        fun openServerSettings() {
            runOnUiThread {
                showSetupScreen(prefs.getString(KEY_SERVER_URL, "") ?: "")
            }
        }

        @JavascriptInterface
        fun quitApp() {
            runOnUiThread {
                if (!isDefaultHomeLauncher()) {
                    finishAffinity()
                }
            }
        }
    }

    companion object {
        private const val PREFS_NAME = "media_tv_prefs"
        private const val KEY_SERVER_URL = "server_url"
        private const val KEY_TV_TOKEN = "tv_device_token"
        private const val KEY_CLAIMED_SECRET = "claimed_provision_secret"
        private const val APK_PROVISION_BLOCK_ID = 0x4d454449
        private const val APPS_CACHE_TTL_MS = 60_000L

        private val PREFERRED_PACKAGES = listOf(
            "com.google.android.youtube.tv",
            "com.teamsmart.videomanager.tv",
            "com.liskovsoft.smarttubetv.beta",
            "com.netflix.ninja",
            "com.amazon.amazonvideo.livingroom",
            "com.disney.disneyplus",
            "com.hulu.livingroomplus",
            "com.wbd.stream",
            "com.hbo.hbonow",
            "com.apple.atve.androidtv.appletv",
            "com.peacocktv.peacockandroid",
            "com.cbs.ott",
            "com.spotify.tv.android",
            "tv.twitch.android.app",
            "com.android.vending"
        )
    }
}
