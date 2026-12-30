# Media for Google TV / Chromecast (Hybrid APK)

Sideloadable Android TV / Google TV Leanback wrapper for **Media** (`jaymart1983/media`):

- **Zero hardcoded server URLs:** Prompts once on first launch for your Media instance URL (for example `https://media.example.com`). Press **Menu** on your TV remote anytime to switch servers.
- **Fullscreen 10-foot WebView (`/tv`):** Shared 4-tab Cinema UI (`Home`, `TV`, `Movies`, `Discover`) with full D-pad spatial navigation and 6-character device pairing (`/link`).
- **Native AndroidX Media3 / ExoPlayer (`PlayerActivity.kt`):** Invoked via JS bridge `window.MediaTVBridge.play(...)` for hardware-accelerated **4K HDR**, **HEVC/H.265**, **EAC3 5.1 surround**, WebVTT subtitles, D-pad scrubbing, and automatic resume sync (`PUT /api/watch-progress/{id}`).
- **Authenticated Built-In Self-Updater (`SelfUpdater.kt`):** Authenticates using the paired TV device Bearer token (`Authorization: Bearer <tv_device_token>`) against `<server>/api/tv/app/version.json` and `<server>/api/tv/app/latest.apk` — never exposes unauthenticated APK downloads.

## Building Locally

Requires JDK 17, Android SDK (API 35), and Gradle 8.11+:

```bash
gradle -p android-tv assembleRelease
```

The signed APK is written to `android-tv/app/build/outputs/apk/release/app-release.apk`.

## Installing on Chromecast with Google TV

Open `<your-media-url>/link` on your phone or computer for:
1. **4-digit code-gated `/app` download** (for Chromecast **Downloader** app / TV browser — 10-min TTL, single-use, brute-force protected).
2. **6-character TV Device Pairing** and device revocation.
3. **Admin 1-Click LAN ADB Push** directly to your Chromecast over your private LAN (with persistent ADB RSA keys in `/data/adb`).
