package dev.jaymart.media.tv

import android.accessibilityservice.AccessibilityService
import android.content.Context
import android.content.Intent
import android.provider.Settings
import android.view.KeyEvent
import android.view.accessibility.AccessibilityEvent
import org.json.JSONArray
import org.json.JSONObject

/**
 * Intercepts Onn / Google TV remote shortcut buttons (Free TV, Paramount+, Netflix,
 * Disney+, YouTube, etc.) and routes them directly into Media TV (e.g., Discover
 * auto-filtered to a streaming service, Home, For You, Search, Movies, or TV).
 */
class RemoteButtonService : AccessibilityService() {

    override fun onAccessibilityEvent(event: AccessibilityEvent?) {
        // Key-event only service
    }

    override fun onInterrupt() {}

    override fun onKeyEvent(event: KeyEvent?): Boolean {
        if (event == null) return false
        val keyCode = event.keyCode

        // Never intercept essential navigation, volume, or power keys
        if (PROTECTED_KEYS.contains(keyCode)) return false

        // 1. Live key capture mode (user pressed "Capture Remote Button" in TV Settings)
        val listener = captureListener
        if (listener != null) {
            if (event.action == KeyEvent.ACTION_DOWN && event.repeatCount == 0) {
                captureListener = null
                listener(keyCode, friendlyKeyName(keyCode))
            }
            return true
        }

        // 2. Check persisted user button mappings
        val action = lookupAction(this, keyCode) ?: return false
        if (event.action == KeyEvent.ACTION_DOWN && event.repeatCount == 0) {
            dispatchActionToMediaTV(action)
        }
        return true
    }

    private fun dispatchActionToMediaTV(action: String) {
        try {
            val intent = Intent(this, MainActivity::class.java).apply {
                addFlags(
                    Intent.FLAG_ACTIVITY_NEW_TASK or
                        Intent.FLAG_ACTIVITY_SINGLE_TOP or
                        Intent.FLAG_ACTIVITY_REORDER_TO_FRONT
                )
                putExtra(EXTRA_ROUTE_ACTION, action)
            }
            startActivity(intent)
        } catch (_: Throwable) {
        }
    }

    companion object {
        const val EXTRA_ROUTE_ACTION = "media_tv_route_action"
        private const val PREFS_NAME = "media_tv_prefs"
        private const val KEY_REMOTE_MAPPINGS = "remote_button_mappings_v1"

        @Volatile
        var captureListener: ((Int, String) -> Unit)? = null

        private val PROTECTED_KEYS = setOf(
            KeyEvent.KEYCODE_DPAD_UP,
            KeyEvent.KEYCODE_DPAD_DOWN,
            KeyEvent.KEYCODE_DPAD_LEFT,
            KeyEvent.KEYCODE_DPAD_RIGHT,
            KeyEvent.KEYCODE_DPAD_CENTER,
            KeyEvent.KEYCODE_ENTER,
            KeyEvent.KEYCODE_BACK,
            KeyEvent.KEYCODE_HOME,
            KeyEvent.KEYCODE_VOLUME_UP,
            KeyEvent.KEYCODE_VOLUME_DOWN,
            KeyEvent.KEYCODE_VOLUME_MUTE,
            KeyEvent.KEYCODE_POWER,
            KeyEvent.KEYCODE_SLEEP,
            KeyEvent.KEYCODE_WAKEUP,
            KeyEvent.KEYCODE_MEDIA_PLAY_PAUSE,
            KeyEvent.KEYCODE_MEDIA_PLAY,
            KeyEvent.KEYCODE_MEDIA_PAUSE,
            KeyEvent.KEYCODE_MEDIA_REWIND,
            KeyEvent.KEYCODE_MEDIA_FAST_FORWARD,
            KeyEvent.KEYCODE_SEARCH,
            KeyEvent.KEYCODE_ASSIST,
            KeyEvent.KEYCODE_VOICE_ASSIST
        )

        fun isEnabled(context: Context): Boolean {
            return try {
                val enabled = Settings.Secure.getString(
                    context.contentResolver,
                    Settings.Secure.ENABLED_ACCESSIBILITY_SERVICES
                ).orEmpty()
                enabled.contains("${context.packageName}/${RemoteButtonService::class.java.name}") ||
                    enabled.contains("${context.packageName}/.RemoteButtonService")
            } catch (_: Throwable) {
                false
            }
        }

        fun friendlyKeyName(keyCode: Int): String {
            return when (keyCode) {
                KeyEvent.KEYCODE_TV_DATA_SERVICE, KeyEvent.KEYCODE_GUIDE, KeyEvent.KEYCODE_TV -> "Free TV / Guide"
                KeyEvent.KEYCODE_PROG_RED -> "Red Button"
                KeyEvent.KEYCODE_PROG_GREEN -> "Green Button"
                KeyEvent.KEYCODE_PROG_YELLOW -> "Yellow Button"
                KeyEvent.KEYCODE_PROG_BLUE -> "Blue Button"
                else -> KeyEvent.keyCodeToString(keyCode)
                    .removePrefix("KEYCODE_")
                    .replace('_', ' ')
                    .lowercase()
                    .replaceFirstChar { it.uppercase() } + " (#$keyCode)"
            }
        }

        fun getMappingsJson(context: Context): String {
            val prefs = context.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
            return prefs.getString(KEY_REMOTE_MAPPINGS, "[]") ?: "[]"
        }

        fun lookupAction(context: Context, keyCode: Int): String? {
            return try {
                val arr = JSONArray(getMappingsJson(context))
                for (i in 0 until arr.length()) {
                    val obj = arr.optJSONObject(i) ?: continue
                    if (obj.optInt("key_code", -1) == keyCode) {
                        val act = obj.optString("action", "").trim()
                        if (act.isNotEmpty()) return act
                    }
                }
                null
            } catch (_: Throwable) {
                null
            }
        }

        fun setMapping(context: Context, keyCode: Int, action: String, label: String): String {
            val cleanAction = action.trim()
            val cleanLabel = label.trim().ifBlank { friendlyKeyName(keyCode) }
            val next = JSONArray()
            try {
                val arr = JSONArray(getMappingsJson(context))
                for (i in 0 until arr.length()) {
                    val obj = arr.optJSONObject(i) ?: continue
                    if (obj.optInt("key_code", -1) != keyCode) {
                        next.put(obj)
                    }
                }
            } catch (_: Throwable) {
            }
            if (cleanAction.isNotEmpty()) {
                next.put(
                    JSONObject().apply {
                        put("key_code", keyCode)
                        put("action", cleanAction)
                        put("label", cleanLabel)
                    }
                )
            }
            val encoded = next.toString()
            context.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
                .edit()
                .putString(KEY_REMOTE_MAPPINGS, encoded)
                .apply()
            return encoded
        }

        fun removeMapping(context: Context, keyCode: Int): String {
            return setMapping(context, keyCode, "", "")
        }
    }
}
