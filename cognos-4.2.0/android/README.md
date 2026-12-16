# cognos — Android wrapper

Kotlin/WebView companion for the cognos daemon. The wrapper does **not**
bundle the daemon binary: the daemon runs on the same device (Termux /
Alpine PRoot static binary) and the wrapper provides the full-screen UI,
the loopback ContentProvider bridge (calendar/contacts), a foreground
service that keeps that bridge alive in the background, pushed device
signals (screen/charging/battery — see `CognosService`), and an optional
`NotificationListenerService` that forwards real device notifications to
the daemon.

## Building

Requires JDK 17 and the Android SDK. The Gradle wrapper is committed
(`gradlew`, `gradle/wrapper/gradle-wrapper.jar` for Gradle 8.13):

```sh
cd android
./gradlew :app:assembleDebug   # app/build/outputs/apk/debug/app-debug.apk
```

**CI builds this APK on every tagged release** and attaches
`cognos-android-debug.apk` to the GitHub Release next to the daemon
tarballs (see `.github/workflows/release.yml`, job `apk`). The workflow
*fails* if the wrapper files are missing — a skipped APK is a broken
release, not a silent pass.

The APK is **debug-signed**. Configure a signing keystore secret in CI
before treating it as a production-signed artifact.

> Note: this sandbox cannot run the JVM (PaX blocks executable heap), so
> local APK assembly here is impossible; CI on a normal runner is the
> build proof. Physical-device testing (fresh install, pairing, reboot,
> process death, OEM battery killing, permission grants/denials,
> multi-hour screen-off) remains a human follow-up — see Vault →
> Setup & readiness for what the daemon can and cannot see.

## What the wrapper does

- Full-screen WebView (DOM storage on; the PWA keeps its token in
  `localStorage`), wide viewport + pinch zoom.
- Loads `http://127.0.0.1:8080/` and shows an offline hint while the
  daemon is unreachable (it never pretends to be the app itself).
- `CognosApp` starts `CognosService` (foreground service) immediately;
  it hosts the loopback bridge (`ping`, `calendar.list`,
  `calendar.create`, `contacts.search`) so tools keep working with the
  app backgrounded, registers screen/power/battery receivers, pushes
  signals to `POST /api/v1/device/events`, and heartbeats every minute.
  `BootReceiver` restarts it after reboot.
- `CognosNotificationListener` (Settings → Notification access grant)
  forwards posted notifications to `POST /api/v1/device/notifications`;
  per-package mute lives in wrapper prefs and is honoured daemon-side.
- "Set up" row (top of the WebView overlay): one-tap deep links to
  Notification access and battery-optimization exemption, with live
  status. OEM killers (Xiaomi/Oppo) can still reap the service —
  exemption is the mitigation, not a guarantee.
- v3.5 quick actions (no new permissions): launcher shortcuts
  **Today / Inbox / Memory** and `cognos://today|inbox|memory` links
  open the same WebView at `#/chat`, `#/auto`, `#/memory`. Notification
  actions (snooze/task/note/calendar/mute) run **daemon-side** from the
  PWA inbox; muting and capture pause live in Memory → Capture &
  retention. The wrapper itself adds no wake-word or accessibility
  service.
- v3.6 assistant (still no new permissions, no wake-word, no
  always-on microphone): `AssistActivity` handles `ACTION_ASSIST`,
  `ACTION_VOICE_COMMAND`, and `cognos://assist`, forwarding to the
  WebView at `?assist=1#/chat` (Today-first compact chat, composer
  focused, existing voice recorder). `CognosVoiceInteractionService`
  + session service register cognos as a selectable **Digital
  assistant app**: Settings → Default apps → Digital assistant app →
  cognos. Where the phone maker honors the default-assistant setting,
  long-press power / assist gesture then opens cognos; where it does
  not (common on some OEMs), use the **Assistant** launcher shortcut
  or `cognos://assist`. Voice input stays in the PWA recorder — the
  wrapper never opens the microphone. Screen/charging transitions are
  pushed as before (daemon records only changes), powering away
  briefs; the bridge ping now also carries `time_ms` for clock-skew
  honesty.
- v3.7 assistant reliability (still no new permissions — the manifest
  carries the same 9 `uses-permission` entries; no wake-word, no
  always-on microphone, no Accessibility Service, no screen capture):
  - **Diagnostics**: the bridge `ping` may now also report
    `assistant_role_held` (RoleManager, API 29+), the resolved
    `default_assistant_pkg`, whether our voice component is enabled,
    and the last local test result. Absent values are omitted, so the
    daemon shows "unknown" instead of guessing.
  - **Test launch**: the wrapper's second setup row ("Assistant test
    launch") fires the same internal route as `AssistActivity` and
    records `launched`/`failed` locally. That proves the route works;
    long-press behavior still depends on the phone maker.
  - **Quick Settings tile**: "Ask cognos" (`CognosTileService`,
    `BIND_QUICK_SETTINGS_TILE`) starts `AssistActivity` — reliable on
    OEMs that ignore the default-assistant role.
  - **Home-screen widget**: Ask cognos / Today (`CognosWidgetProvider`
    + `widget_cognos_info.xml`). It renders no previews and fetches
    nothing; taps just launch the PWA routes.
  - **OEM guidance** (in the Set up dialog): Samsung side-key may
    still open Bixby (Settings → Advanced features → Side key →
    choose Assistant app); Xiaomi/Oppo/Vivo also need battery
    Unrestricted; Pixel/standard Android usually routes as expected.
  - **Timed privacy controls** (daemon-side, Memory → Capture &
    retention): package mutes and capture pauses can now expire
    (1h / tonight / tomorrow) and auto-resume at ingest; privacy
    receipts show counts by package. Voice input remains the PWA
    recorder in all cases.
  - **v3.8 (version-only)**: no wrapper changes — versionCode 38 /
    versionName 3.8.0 only. Nudges, digests, and the quiet-signal
    controls are daemon-delivered (Chat Today, wake briefs, morning /
    evening briefs, Memory → Capture & retention); the widget still
    fetches no previews.
  - **v3.9 (version-only, audit-verified)**: reliability audit found
    the foreground service already compliant (manifest
    `dataSync` type + permission, SDK-34 `startForegroundCompat`),
    so no wrapper code changes — versionCode 39 / versionName 3.9.0.
    Knowledge updates, weekly review, cascade-lite, and calibration
    readouts are daemon-delivered; WorkManager periodic pings were
    deliberately not added (new dependency; the daemon tolerates
    bridge gaps and labels them unknown).
  - **v4.0 (Stage G)**: 
    - **Assist session owns its UI** (`CognosVoiceSession.onCreateContentView`):
      M3-on-black sheet (typed question → daemon `/api/v1/chat`, Open app,
      Close). Bouncing to an activity from `onShow` is blocked on
      Android 14/15+, so the sheet is the primary path; `AssistActivity`
      remains the explicit-tap fallback (`startVoiceActivity`).
    - **Screen context is opt-in** (`assist_context` pref, default OFF):
      when on, `onHandleScreenshot` marks context attached and the sheet
      labels it in the question prefix. Lock-screen spoken answers vary
      by OEM — TTS on lock screen is not promised.
    - **Floating bubble** (`CognosBubbleService`, opt-in + SYSTEM_ALERT_WINDOW,
      default OFF): draggable orb → assist route. A visible overlay is
      also the Android 15+ background-launch exemption.
    - **WorkManager periodic sync** (`CognosSyncWorker`, 15-min floor,
      constraints + exponential backoff): the Android 15/16-compliant home
      for periodic pushes; `dataSync` FGS remains for the active bridge
      only (no boot-start of restricted types). ROG/ASUS: also allow
      Background activity for cognos.
    - **Setup checklist** (device-verify on your phone): ① Settings →
      Default apps → Digital assistant app → cognos. ② Long-press power →
      sheet appears (if the OEM blocks it, the fallback toast/activity
      shows — use tile/shortcut/bubble). ③ Enable screen context only if
      you want labelled context. ④ Bubble: grant Display-over-other-apps
      in system settings first, then toggle in the wrapper.
    - Dependencies: WorkManager 2.10.0 + coroutines 1.9.0 (see build.gradle.kts).

## Building the APK (CI)

The APK is built by `.github/workflows/release.yml` (`apk` job) on tag
push or manual dispatch — this sandbox cannot run a JVM (proot/PaX), so
no local APK is produced here. Without secrets it is **debug-signed**
(`cognos-android-debug.apk`, labelled as such). To get a release-signed
APK, add repo secrets `KEYSTORE_BASE64`, `KEY_ALIAS`, `KEY_PASSWORD`,
`STORE_PASSWORD` — CI then runs `assembleRelease` + `apksigner verify`
and publishes `cognos-android-release.apk`. Version: `versionCode 42`,
`versionName "4.2.0"` (matches the daemon/tarball). v4.2 embeds the
GenieX SDK (`com.qualcomm.qti:geniex-android:0.13.0`, `minSdk` 27) —
the APK grows by the AAR's native libs; the bridge starts lazily with
the foreground service and never blocks the shell if no model exists.

## On-device checklist (verify on your ROG Phone 9 Pro)

1. Install the APK, open cognos once (foreground service starts).
2. Grant permissions from the in-app Set up row (notifications,
   calendar, contacts as prompted).
3. Battery: allow unrestricted battery + background activity for
   cognos (ROG/ASUS settings) so the bridge/sync survive.
4. Assistant: Settings → Default apps → Digital assistant app →
   cognos; long-press power / gesture should open the assist sheet.
5. Chat: send one message (local model or cloud provider) — the
   trace shows latency + decode tok/s; repeat with a local model and
   Vault → Measured shows medians from your own runs.
6. Optional: floating bubble (Display-over-other-apps grant first,
   then wrapper toggle); screen-context toggle stays OFF unless wanted.
7. GenieX NPU (v4.2): place a `.gguf` (any community GGUF, incl.
   ggml-Hexagon builds) where the app can read it — app external files
   `models/`, `files/models/`, or `/sdcard/cognos/models/` — then in
   Store tap **Probe GenieX bridge (NPU)**. On success cognos registers
   a `geniex` local provider; chat with it and compare Vault →
   Measured tok/s against the CPU llama-server numbers. QAIRT bundles
   (AI Hub `SM8750`) load via the same bridge's `/v1/load` (`qairt`
   runtime) — build/convert them on a PC with QAIRT 2.42; cognos never
   bundles Qualcomm binaries.

## Running the daemon alongside

1. Install the static binary (`install.sh` from the release tarball) —
   it runs in Termux/PRoot on the same device.
2. Install the APK, open it once (starts the foreground service +
   bridge), grant permissions via the Set up row.
3. The daemon's Vault → Setup & readiness card shows bridge liveness,
   signal freshness, permission states, eco state, and provider/model
   readiness — unknown means "cannot tell from here", never a guess.
