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
 * Lightweight AccessibilityService (canRequestFilterKeyEvents="true") that intercepts
 * hardware partner keys (Netflix, YouTube, Disney+, Prime Video, Live TV, Star, etc.):
 * - When remoteCaptureMode == true (Remote Buttons screen open): consumes ALL non-navigation
 *   hardware keys so NO partner app or mapped action launches, forwarding raw key metadata
 *   straight to MainActivity -> window.MediaTVOnRemoteKey(...).
 * - When remoteCaptureMode == false: executes any custom saved mapping instantaneously (0ms),
 *   or returns false to pass unassigned keys through to the system.
 */
class RemoteButtonService : AccessibilityService() {

    override fun onAccessibilityEvent(event: AccessibilityEvent?) {
        // Key-event only service
    }

    override fun onInterrupt() {}

    override fun onKeyEvent(event: KeyEvent?): Boolean {
        if (event == null) return false
        val keyCode = event.keyCode

        // Never intercept navigation, volume, or power keys
        if (isProtectedNavOrSystemKey(keyCode)) return false

        // 1. Remote Buttons capture mode: suspend ALL actions & forward raw key to WebView
        if (remoteCaptureMode) {
            if (event.action == KeyEvent.ACTION_DOWN && event.repeatCount == 0) {
                rawKeyListener?.invoke(keyCode, event.scanCode, friendlyKeyName(keyCode))
            }
            return true
        }

        // Legacy single-shot capture hook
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
            executeMappedAction(this, action)
        }
        return true
    }

    companion object {
        const val EXTRA_ROUTE_ACTION = "media_tv_route_action"
        private const val PREFS_NAME = "media_tv_prefs"
        private const val KEY_REMOTE_MAPPINGS = "remote_button_mappings_v1"

        @Volatile
        var remoteCaptureMode: Boolean = false

        @Volatile
        var rawKeyListener: ((Int, Int, String) -> Unit)? = null

        @Volatile
        var captureListener: ((Int, String) -> Unit)? = null

        // Navigation, OK/Back, Volume, and Power keys are never captured or blocked
        private val PROTECTED_NAV_AND_SYSTEM_KEYS = setOf(
            KeyEvent.KEYCODE_DPAD_UP,
            KeyEvent.KEYCODE_DPAD_DOWN,
            KeyEvent.KEYCODE_DPAD_LEFT,
            KeyEvent.KEYCODE_DPAD_RIGHT,
            KeyEvent.KEYCODE_DPAD_CENTER,
            KeyEvent.KEYCODE_ENTER,
            KeyEvent.KEYCODE_NUMPAD_ENTER,
            KeyEvent.KEYCODE_BACK,
            KeyEvent.KEYCODE_VOLUME_UP,
            KeyEvent.KEYCODE_VOLUME_DOWN,
            KeyEvent.KEYCODE_VOLUME_MUTE,
            KeyEvent.KEYCODE_POWER,
            KeyEvent.KEYCODE_SLEEP,
            KeyEvent.KEYCODE_WAKEUP
        )

        fun isProtectedNavOrSystemKey(keyCode: Int): Boolean {
            return PROTECTED_NAV_AND_SYSTEM_KEYS.contains(keyCode)
        }

        fun executeMappedAction(context: Context, action: String) {
            val clean = action.trim()
            if (clean.isEmpty()) return
            try {
                if (clean.startsWith("app:")) {
                    val pkg = clean.removePrefix("app:").trim()
                    if (pkg.isNotEmpty()) {
                        val pm = context.packageManager
                        val launchIntent =
                            pm.getLeanbackLaunchIntentForPackage(pkg)
                                ?: pm.getLaunchIntentForPackage(pkg)
                        if (launchIntent != null) {
                            launchIntent.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                            context.startActivity(launchIntent)
                            return
                        }
                    }
                    return
                }
                if (clean == "device_settings") {
                    val settingsIntent = Intent(Settings.ACTION_SETTINGS).apply {
                        addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                    }
                    context.startActivity(settingsIntent)
                    return
                }
                val intent = Intent(context, MainActivity::class.java).apply {
                    addFlags(
                        Intent.FLAG_ACTIVITY_NEW_TASK or
                            Intent.FLAG_ACTIVITY_SINGLE_TOP or
                            Intent.FLAG_ACTIVITY_REORDER_TO_FRONT
                    )
                    putExtra(EXTRA_ROUTE_ACTION, clean)
                }
                context.startActivity(intent)
            } catch (_: Throwable) {
            }
        }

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
                KeyEvent.KEYCODE_TV_DATA_SERVICE, KeyEvent.KEYCODE_GUIDE, KeyEvent.KEYCODE_TV -> "Live TV / Guide"
                KeyEvent.KEYCODE_BOOKMARK -> "Bookmark / Star"
                KeyEvent.KEYCODE_INFO -> "Info"
                KeyEvent.KEYCODE_SEARCH -> "Search"
                KeyEvent.KEYCODE_VOICE_ASSIST, KeyEvent.KEYCODE_ASSIST -> "Voice / Assistant"
                KeyEvent.KEYCODE_PROG_RED -> "Red Button"
                KeyEvent.KEYCODE_PROG_GREEN -> "Green Button"
                KeyEvent.KEYCODE_PROG_YELLOW -> "Yellow Button"
                KeyEvent.KEYCODE_PROG_BLUE -> "Blue Button"
                else -> KeyEvent.keyCodeToString(keyCode)
                    .removePrefix("KEYCODE_")
                    .replace('_', ' ')
                    .lowercase()
                    .replaceFirstChar { it.uppercase() }
            }
        }

        fun getMappingsJson(context: Context): String {
            val prefs = context.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
            return prefs.getString(KEY_REMOTE_MAPPINGS, "[]") ?: "[]"
        }

        fun setAllMappingsJson(context: Context, json: String): Boolean {
            return try {
                val arr = JSONArray(json)
                val clean = JSONArray()
                for (i in 0 until arr.length()) {
                    val obj = arr.optJSONObject(i) ?: continue
                    val kc = obj.optInt("key_code", obj.optInt("keyCode", -1))
                    if (kc <= 0) continue
                    val act = obj.optString("action", "").trim()
                    if (act.isEmpty()) continue
                    clean.put(
                        JSONObject().apply {
                            put("key_code", kc)
                            put("scan_code", obj.optInt("scan_code", obj.optInt("scanCode", 0)))
                            put("key_name", obj.optString("key_name", obj.optString("keyName", "")))
                            put("label", obj.optString("label", friendlyKeyName(kc)))
                            put("action", act)
                            put("app_package", obj.optString("app_package", ""))
                            put("app_label", obj.optString("app_label", ""))
                        }
                    )
                }
                context.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
                    .edit()
                    .putString(KEY_REMOTE_MAPPINGS, clean.toString())
                    .apply()
                true
            } catch (_: Throwable) {
                false
            }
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
