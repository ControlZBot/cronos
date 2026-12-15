package com.cognos

import android.Manifest
import android.app.AlertDialog
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.provider.Settings
import android.view.Gravity
import android.webkit.WebChromeClient
import android.webkit.WebView
import android.webkit.WebViewClient
import android.widget.LinearLayout
import android.widget.TextView
import android.widget.Toast
import androidx.appcompat.app.AppCompatActivity
import org.json.JSONObject

/**
 * cognos Android shell (v3.3): full-screen WebView on the local daemon,
 * share-target handling, and two one-tap setup rows (notification access,
 * battery-optimization exemption).
 *
 * The loopback bridge + device-signal pushes live in CognosService
 * (foreground service), so they survive this Activity being backgrounded.
 * This wrapper does not bundle or start the daemon — run the binary in
 * your Linux environment (Alpine PRoot / Termux) on the same device.
 */
class MainActivity : AppCompatActivity() {

    private lateinit var webView: WebView

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        requestBridgePermissions()
        CognosService.start(this) // idempotent; app class already started it

        webView = WebView(this).apply {
            settings.apply {
                javaScriptEnabled = true
                domStorageEnabled = true          // PWA keeps its token here
                setSupportZoom(true)
                builtInZoomControls = true
                displayZoomControls = false
                loadWithOverviewMode = true
                useWideViewPort = true
            }
            webViewClient = object : WebViewClient() {
                override fun onReceivedError(
                    view: WebView?,
                    errorCode: Int,
                    description: String?,
                    failingUrl: String?
                ) {
                    // Daemon not up yet — say so honestly instead of a blank page.
                    Toast.makeText(
                        view?.context,
                        "cognos daemon not reachable yet — start it on 127.0.0.1:8080",
                        Toast.LENGTH_LONG
                    ).show()
                }
            }
            webChromeClient = WebChromeClient()
            loadUrl(DAEMON_URL)
        }

        val root = LinearLayout(this).apply {
            orientation = LinearLayout.VERTICAL
            addView(webView, LinearLayout.LayoutParams(
                LinearLayout.LayoutParams.MATCH_PARENT, 0, 1f))
            addView(setupRow(
                title = "Device signals & notifications",
                action = "Set up →",
                onClick = { showSetupDialog() }
            ))
            addView(setupRow(
                title = "Assistant test launch",
                action = "Test →",
                onClick = { testAssistantLaunch() }
            ))
        }
        setContentView(root)
        handleShareIntent(intent)
        handleDeepLink(intent)
        handleAssist(intent)
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        handleShareIntent(intent)
        handleDeepLink(intent)
        handleAssist(intent)
    }

    /**
     * v3.6 assistant entry: AssistActivity / ACTION_ASSIST open the
     * WebView at ?assist=1#/chat (Today-first compact chat). Normal
     * launches are untouched.
     */
    private fun handleAssist(intent: Intent?) {
        if (intent == null) return
        val isAssist = intent.action == Intent.ACTION_ASSIST ||
            intent.action == Intent.ACTION_VOICE_COMMAND ||
            intent.getBooleanExtra(AssistActivity.EXTRA_ASSIST, false)
        if (!isAssist || !::webView.isInitialized) return
        val target = DAEMON_URL.trimEnd('/') + "?assist=1#/chat"
        webView.post { webView.loadUrl(target) }
    }

    /**
     * v3.5 quick actions: cognos://today | inbox | memory open the wrapper
     * WebView at the matching hash route (#/chat, #/auto, #/memory). Reuses
     * the existing activity + WebView; no new permissions. Unknown hosts
     * are ignored (normal launch behaviour).
     */
    private fun handleDeepLink(intent: Intent?) {
        if (intent == null) return
        val data = intent.data ?: return
        if (data.scheme != "cognos") return
        val route = when (data.host?.lowercase()) {
            "today" -> "#/chat"
            "inbox", "auto" -> "#/auto"
            "memory" -> "#/memory"
            "vault" -> "#/vault"
            else -> return
        }
        if (!::webView.isInitialized) return
        val target = DAEMON_URL.trimEnd('/') + "/" + route
        webView.post { webView.loadUrl(target) }
    }

    override fun onBackPressed() {
        if (::webView.isInitialized && webView.canGoBack()) {
            webView.goBack()
        } else {
            super.onBackPressed()
        }
    }

    // ---------- setup rows ----------

    private fun setupRow(title: String, action: String, onClick: () -> Unit): TextView {
        return TextView(this).apply {
            text = "$title   ·   $action"
            setPadding(32, 24, 32, 24)
            gravity = Gravity.CENTER_VERTICAL
            setOnClickListener { onClick() }
        }
    }

    /** Honest explainer + deep links for the two optional Android grants. */
    private fun showSetupDialog() {
        val notifGranted = CognosService.hasNotificationAccess(this)
        val battExempt = CognosService.isBatteryOptExempt(this)
        val msg = buildString {
            append("1) Notification access — lets cognos capture real device notifications (WhatsApp, banking…) into its memory.\n")
            append(if (notifGranted) "   Status: granted ✓\n" else "   Status: NOT granted — notifications won't be captured.\n")
            append("\n2) Battery optimization exemption — stops aggressive OEM battery managers (Xiaomi/Oppo…) from killing the background bridge. Without it the service may be reaped; the daemon then honestly reports signals as unknown.\n")
            append(if (battExempt) "   Status: exempt ✓" else "   Status: NOT exempt — background bridge may be killed.")
            append("\n\n3) Assistant (optional) — make cognos your default assistant: Settings → Default apps → Digital assistant app → cognos. Then long-press power / assist gesture opens cognos where your phone maker honors it. No wake-word, no always-on microphone — voice stays in the PWA recorder.\n")
            append("   Samsung: long-press side key may still open Bixby — check Settings → Advanced features → Side key → choose Assistant app.\n")
            append("   Xiaomi/Oppo/Vivo: also set cognos battery to Unrestricted, or the bridge gets reaped.\n")
            append("   If your OEM ignores the role: use the “Ask cognos” Quick Settings tile, the home-screen widget, or cognos://assist links — they always work.")
            append("\n   Last test launch: " + (CognosService.lastAssistTest(this@MainActivity) ?: "not tested yet"))
        }
        AlertDialog.Builder(this)
            .setTitle("cognos setup")
            .setMessage(msg)
            .setPositiveButton("Notification access") { _, _ -> openNotificationAccess() }
            .setNeutralButton("Battery settings") { _, _ -> openBatterySettings() }
            .setNegativeButton("Assistant") { _, _ -> openDefaultAppsSettings() }
            .show()
        // Test-launch button lives on the dialog's custom view path:
        // tapping the message area won't work, so we also add a second
        // row via the setup strip (see testAssistantLaunch below).
    }

    /** Fires the same internal route as AssistActivity and records the local outcome. */
    private fun testAssistantLaunch() {
        try {
            startActivity(
                Intent(this, AssistActivity::class.java).apply {
                    action = Intent.ACTION_ASSIST
                    addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                }
            )
            CognosService.recordAssistTest(this, "launched")
            Toast.makeText(this, "Assistant route launched — if cognos opened, the route works; long-press behavior still depends on your phone maker", Toast.LENGTH_LONG).show()
        } catch (e: Exception) {
            CognosService.recordAssistTest(this, "failed")
            Toast.makeText(this, "Assistant launch failed: ${e.message}", Toast.LENGTH_LONG).show()
        }
    }

    /** Opens system Default-apps settings (assistant picker lives there). */
    private fun openDefaultAppsSettings() {
        try {
            startActivity(
                Intent(android.provider.Settings.ACTION_MANAGE_DEFAULT_APPS_SETTINGS)
                    .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
            )
        } catch (e: Exception) {
            Toast.makeText(
                this,
                "Open Settings → Default apps → Digital assistant app → cognos",
                Toast.LENGTH_LONG
            ).show()
        }
    }

    private fun openNotificationAccess() {
        try {
            startActivity(
                Intent(Settings.ACTION_NOTIFICATION_LISTENER_SETTINGS)
                    .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
            )
        } catch (e: Exception) {
            Toast.makeText(this, "Open Settings → Apps → Special access → Notification access", Toast.LENGTH_LONG).show()
        }
    }

    private fun openBatterySettings() {
        try {
            val intent = Intent(Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS).apply {
                data = Uri.parse("package:$packageName")
                addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
            }
            startActivity(intent)
        } catch (e: Exception) {
            try {
                startActivity(
                    Intent(Settings.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS)
                        .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                )
            } catch (_: Exception) {
                Toast.makeText(this, "Open Settings → Battery → cognos → Unrestricted", Toast.LENGTH_LONG).show()
            }
        }
    }

    // ---------- permissions ----------

    private fun requestBridgePermissions() {
        val needed = mutableListOf(
            Manifest.permission.READ_CALENDAR,
            Manifest.permission.WRITE_CALENDAR,
            Manifest.permission.READ_CONTACTS
        )
        if (Build.VERSION.SDK_INT >= 33) {
            needed.add(Manifest.permission.POST_NOTIFICATIONS)
        }
        val missing = needed.filter {
            checkSelfPermission(it) != PackageManager.PERMISSION_GRANTED
        }
        if (missing.isNotEmpty()) {
            requestPermissions(missing.toTypedArray(), PERM_REQUEST)
        }
    }

    // ---------- share target ----------

    private fun handleShareIntent(intent: Intent?) {
        if (intent == null) return
        val text: String? = when (intent.action) {
            Intent.ACTION_SEND -> intent.getStringExtra(Intent.EXTRA_TEXT)
            Intent.ACTION_SEND_MULTIPLE ->
                intent.getParcelableArrayListExtra<Uri>(Intent.EXTRA_STREAM)
                    ?.joinToString("\n") { it.toString() }
            else -> null
        }
        if (text.isNullOrBlank()) return
        val title = intent.getStringExtra(Intent.EXTRA_SUBJECT) ?: "shared"
        Thread {
            try {
                val isUrl = text.startsWith("http://") || text.startsWith("https://")
                val body = JSONObject().apply {
                    put("title", title)
                    if (isUrl) put("url", text.trim()) else put("text", text)
                }
                val conn = (java.net.URL("$DAEMON_URL/api/v1/share/ingest")
                    .openConnection() as java.net.HttpURLConnection).apply {
                    requestMethod = "POST"
                    doOutput = true
                    setRequestProperty("Content-Type", "application/json")
                }
                conn.outputStream.use { it.write(body.toString().toByteArray()) }
                val code = conn.responseCode
                runOnUiThread {
                    Toast.makeText(
                        this,
                        if (code in 200..299) "Shared into cognos memory ✓"
                        else "cognos ingest failed (HTTP $code) — is the daemon running?",
                        Toast.LENGTH_LONG
                    ).show()
                }
            } catch (e: Exception) {
                runOnUiThread {
                    Toast.makeText(this, "cognos daemon unreachable — start it first", Toast.LENGTH_LONG).show()
                }
            }
        }.start()
    }

    companion object {
        const val DAEMON_URL = "http://127.0.0.1:8080/"
        const val PERM_REQUEST = 42
    }
}
