package com.cognos

import android.Manifest
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.widget.Toast
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.runtime.getValue
import androidx.compose.ui.Modifier
import com.cognos.ui.shell.AppShell
import com.cognos.ui.theme.CognosTheme
import org.json.JSONObject
import java.net.HttpURLConnection
import java.net.URL

/**
 * Native Compose host (plan Stage 4). No WebView anywhere: the UI is
 * Jetpack Compose talking REST/SSE to the daemon (embedded or external).
 *
 * Responsibilities kept from the old shell:
 * - runtime permission requests (calendar/contacts/notifications);
 * - share-target ingest (now via the typed API client, with honest Toasts);
 * - deep links (cognos://today|inbox|memory|vault|assist) → native routes;
 * - ACTION_ASSIST / voice-command / widget / tile entry points.
 *
 * The loopback bridge + device signals live in [CognosService]; the daemon
 * itself runs embedded (libcognos.so) or externally — the shell only ever
 * shows native status, never a browser error page.
 */
class MainActivity : ComponentActivity() {

    private val permissionLauncher =
        registerForActivityResult(ActivityResultContracts.RequestMultiplePermissions()) { results ->
            val denied = results.filterValues { !it }.keys
            if (denied.isNotEmpty()) {
                Toast.makeText(
                    this,
                    "Some permissions were not granted — cognos will report those signals as unknown.",
                    Toast.LENGTH_LONG,
                ).show()
            }
        }

    private val routeState = androidx.compose.runtime.mutableStateOf<String?>(null)
    private val assistState = androidx.compose.runtime.mutableStateOf(false)

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        enableEdgeToEdge()
        requestBridgePermissions()
        try { CognosService.start(this) } catch (_: Throwable) {}

        routeState.value = routeFromIntent(intent)
        assistState.value = isAssistIntent(intent)
        handleShareIntent(intent)

        // Orb theme: local mirror immediately, server value when reachable.
        // Guarded + breadcrumb: an uncaught throw here died before setContent.
        try {
            java.io.File(filesDir, "crash.log").appendText("${System.currentTimeMillis()} activity_orbtheme_init\n")
        } catch (_: Throwable) {}
        try {
            com.cognos.ui.theme.OrbThemeStore.init(this) {
                runCatching { (application as CognosApp).graph.api.settings()["orb_theme_v1"] }.getOrNull()
            }
        } catch (_: Throwable) {}

        setContent {
            val route by routeState
            val assist by assistState
            CognosTheme(orbTheme = com.cognos.ui.theme.OrbThemeStore.theme) {
                AppShell(
                    // Intent host (cognos://today…) or AssistActivity extra.
                    initialRoute = route ?: intent.getStringExtra(EXTRA_ROUTE),
                    assistMode = assist,
                    modifier = Modifier.fillMaxSize(),
                )
            }
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        handleShareIntent(intent)
        // State-driven routing: AppShell reacts to the new values without
        // recreating the activity (no recreate loops, no double share-ingest
        // because handleShareIntent only runs for SEND actions).
        routeState.value = routeFromIntent(intent) ?: intent.getStringExtra(EXTRA_ROUTE)
        assistState.value = isAssistIntent(intent)
    }

    // ---------- routing ----------

    private fun routeFromIntent(intent: Intent?): String? {
        val data: Uri = intent?.data ?: return null
        if (data.scheme != "cognos") return null
        return data.host?.lowercase()
    }

    private fun isAssistIntent(intent: Intent?): Boolean {
        if (intent == null) return false
        return intent.action == Intent.ACTION_ASSIST ||
            intent.action == Intent.ACTION_VOICE_COMMAND ||
            intent.getBooleanExtra(AssistActivity.EXTRA_ASSIST, false) ||
            intent.data?.host?.equals("assist", ignoreCase = true) == true
    }

    // ---------- permissions ----------

    private fun requestBridgePermissions() {
        val needed = mutableListOf(
            Manifest.permission.READ_CALENDAR,
            Manifest.permission.WRITE_CALENDAR,
            Manifest.permission.READ_CONTACTS,
        )
        if (Build.VERSION.SDK_INT >= 33) {
            needed.add(Manifest.permission.POST_NOTIFICATIONS)
        }
        val missing = needed.filter {
            checkSelfPermission(it) != PackageManager.PERMISSION_GRANTED
        }
        if (missing.isNotEmpty()) {
            permissionLauncher.launch(missing.toTypedArray())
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
                val token = runCatching {
                    (application as CognosApp).graph.tokenStore.get()
                }.getOrDefault("")
                val conn = (URL("http://127.0.0.1:8080/api/v1/share/ingest")
                    .openConnection() as HttpURLConnection).apply {
                    requestMethod = "POST"
                    doOutput = true
                    setRequestProperty("Content-Type", "application/json")
                    if (token.isNotEmpty()) setRequestProperty("Authorization", "Bearer $token")
                }
                conn.outputStream.use { it.write(body.toString().toByteArray()) }
                val code = conn.responseCode
                runOnUiThread {
                    Toast.makeText(
                        this,
                        if (code in 200..299) "Shared into cognos memory ✓"
                        else "cognos ingest failed (HTTP $code) — is the daemon running?",
                        Toast.LENGTH_LONG,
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
        const val EXTRA_ROUTE = "com.cognos.extra.ROUTE"
        const val EXTRA_ASSIST = "com.cognos.extra.ASSIST"
    }
}
