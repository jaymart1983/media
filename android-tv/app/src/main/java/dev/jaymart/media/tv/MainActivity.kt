package dev.jaymart.media.tv

import android.annotation.SuppressLint
import android.content.Context
import android.content.Intent
import android.graphics.Color
import android.os.Bundle
import android.view.KeyEvent
import android.view.View
import android.webkit.JavascriptInterface
import android.webkit.WebChromeClient
import android.webkit.WebResourceRequest
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient
import android.widget.Button
import android.widget.EditText
import android.widget.LinearLayout
import android.widget.TextView
import androidx.activity.OnBackPressedCallback
import androidx.appcompat.app.AppCompatActivity

class MainActivity : AppCompatActivity() {

    private lateinit var webView: WebView
    private lateinit var setupContainer: LinearLayout
    private lateinit var serverUrlInput: EditText
    private lateinit var connectButton: Button
    private lateinit var setupErrorText: TextView

    private val prefs by lazy {
        getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
    }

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

        val savedUrl = prefs.getString(KEY_SERVER_URL, null)
        if (savedUrl.isNullOrBlank()) {
            showSetupScreen("")
        } else {
            launchTVMode(savedUrl)
        }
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
        webView.loadUrl("$serverUrl/tv")
        webView.requestFocus()
        val savedToken = prefs.getString(KEY_TV_TOKEN, "").orEmpty()
        if (savedToken.isNotBlank()) {
            SelfUpdater.checkForUpdate(this, serverUrl, savedToken, BuildConfig.VERSION_CODE)
        }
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

    private fun registerBackNavigation() {
        onBackPressedDispatcher.addCallback(this, object : OnBackPressedCallback(true) {
            override fun handleOnBackPressed() {
                if (webView.visibility != View.VISIBLE) {
                    finish()
                    return
                }
                webView.evaluateJavascript(
                    "(function(){ return typeof window.MediaTVHandleBack === 'function' ? window.MediaTVHandleBack() : 'exit'; })();"
                ) { rawResult ->
                    val cleaned = rawResult?.trim()?.trim('"')?.lowercase().orEmpty()
                    if (cleaned == "exit") {
                        finish()
                    }
                }
            }
        })
    }

    override fun onKeyDown(keyCode: Int, event: KeyEvent?): Boolean {
        if (keyCode == KeyEvent.KEYCODE_MENU) {
            showSetupScreen(prefs.getString(KEY_SERVER_URL, "") ?: "")
            return true
        }
        return super.onKeyDown(keyCode, event)
    }

    inner class MediaTVJsBridge {

        @JavascriptInterface
        fun onPaired(tvToken: String) {
            val clean = tvToken.trim()
            if (clean.isEmpty()) return
            prefs.edit().putString(KEY_TV_TOKEN, clean).apply()
            val serverUrl = prefs.getString(KEY_SERVER_URL, null) ?: return
            SelfUpdater.checkForUpdate(this@MainActivity, serverUrl, clean, BuildConfig.VERSION_CODE)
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
            if (tvToken.isNotBlank()) {
                prefs.edit().putString(KEY_TV_TOKEN, tvToken.trim()).apply()
            }
            val serverUrl = prefs.getString(KEY_SERVER_URL, "") ?: ""
            runOnUiThread {
                val intent = Intent(this@MainActivity, PlayerActivity::class.java).apply {
                    putExtra(PlayerActivity.EXTRA_STREAM_URL, streamUrl)
                    putExtra(PlayerActivity.EXTRA_TITLE, title)
                    putExtra(PlayerActivity.EXTRA_RESUME_SEC, resumeSec)
                    putExtra(PlayerActivity.EXTRA_HEADERS_JSON, headersJson)
                    putExtra(PlayerActivity.EXTRA_SUBTITLES_JSON, subtitlesJson)
                    putExtra(PlayerActivity.EXTRA_ITEM_ID, itemId)
                    putExtra(PlayerActivity.EXTRA_TV_TOKEN, tvToken)
                    putExtra(PlayerActivity.EXTRA_SERVER_URL, serverUrl)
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
    }

    companion object {
        private const val PREFS_NAME = "media_tv_prefs"
        private const val KEY_SERVER_URL = "server_url"
        private const val KEY_TV_TOKEN = "tv_device_token"
    }
}
