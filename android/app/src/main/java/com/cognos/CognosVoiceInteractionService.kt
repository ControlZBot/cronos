package com.cognos

import android.content.Context
import android.content.Intent
import android.graphics.Bitmap
import android.graphics.Color
import android.os.Bundle
import android.os.Handler
import android.service.voice.VoiceInteractionService
import android.service.voice.VoiceInteractionSession
import android.service.voice.VoiceInteractionSessionService
import android.view.Gravity
import android.view.View
import android.view.ViewGroup
import android.widget.Button
import android.widget.EditText
import android.widget.LinearLayout
import android.widget.ScrollView
import android.widget.TextView
import org.json.JSONObject
import java.net.HttpURLConnection
import java.net.URL

/**
 * Default-assistant registration (v3.6) + owned session UI (v4 Stage G).
 *
 * The session shows its OWN bottom sheet (M3-on-black, amber accent) —
 * Android 14/15+ blocks background activity launches, so bouncing to an
 * Activity from onShow is the known silent failure. The sheet offers:
 * typed question → daemon POST /api/v1/chat (SSE ignored; the sheet
 * shows the final text), "Open full app" (explicit tap → startVoiceActivity),
 * and dismiss. Voice input stays in the PWA recorder (no RecognitionService,
 * no wake-word, no microphone in Kotlin).
 *
 * Screen context (screenshot / assist structure) is privacy-gated by the
 * "assist_context" pref (default OFF). When on, the sheet visibly labels
 * "screen context attached" and the context note rides along as a prefix
 * line in the chat message. OEMs that block session UI degrade to
 * AssistActivity (kept as fallback) — see android/README setup checklist.
 */
class CognosVoiceInteractionService : VoiceInteractionService()

class CognosVoiceSession(context: Context, handler: Handler?) : VoiceInteractionSession(context, handler) {

    private var root: LinearLayout? = null
    private var answerView: TextView? = null
    private var inputView: EditText? = null
    private var statusView: TextView? = null
    private var contextAttached = false

    override fun onShow(args: Bundle?, flags: Int) {
        super.onShow(args, flags)
        contextAttached = false
        statusView?.text = if (assistContextEnabled(context)) {
            "Ready — screen context will be labelled if the system provides it."
        } else {
            "Ready — type a question. (Screen context is OFF; enable it in Settings → cognos.)"
        }
        inputView?.requestFocus()
    }

    override fun onCreateContentView(): View {
        val ctx = context
        val amber = Color.parseColor("#FFB000")
        val surface = Color.parseColor("#141414")
        val textCol = Color.parseColor("#F5F5F5")
        val dim = Color.parseColor("#9E9E9E")

        val container = LinearLayout(ctx).apply {
            orientation = LinearLayout.VERTICAL
            setBackgroundColor(Color.BLACK)
            setPadding(dp(20), dp(16), dp(20), dp(16))
        }
        val title = TextView(ctx).apply {
            text = "cognos"
            textSize = 20f
            setTextColor(amber)
            typeface = android.graphics.Typeface.DEFAULT_BOLD
        }
        val status = TextView(ctx).apply {
            text = "Ready."
            textSize = 13f
            setTextColor(dim)
            setPadding(0, dp(4), 0, dp(8))
        }
        statusView = status
        val input = EditText(ctx).apply {
            hint = "Ask cognos…"
            setHintTextColor(dim)
            setTextColor(textCol)
            textSize = 16f
            setBackgroundColor(surface)
            setPadding(dp(12), dp(10), dp(12), dp(10))
            minHeight = dp(52)
        }
        inputView = input
        val scroll = ScrollView(ctx)
        val answer = TextView(ctx).apply {
            textSize = 15f
            setTextColor(textCol)
            setLineSpacing(0f, 1.25f)
            setPadding(0, dp(10), 0, dp(10))
        }
        answerView = answer
        scroll.addView(answer)
        val scrollParams = LinearLayout.LayoutParams(
            ViewGroup.LayoutParams.MATCH_PARENT, 0, 1f
        )
        val row = LinearLayout(ctx).apply {
            orientation = LinearLayout.HORIZONTAL
            gravity = Gravity.END
        }
        fun actionButton(label: String, onClick: () -> Unit): Button {
            return Button(ctx).apply {
                text = label
                textSize = 13f
                setTextColor(Color.BLACK)
                setBackgroundColor(amber)
                setPadding(dp(14), dp(8), dp(14), dp(8))
                minHeight = dp(48)
                setOnClickListener { onClick() }
            }
        }
        val ask = actionButton("Ask") { askCognos() }
        val open = actionButton("Open app") { openFullApp() }
        val close = actionButton("Close") { hide(); finish() }
        val params = ViewGroup.MarginLayoutParams(
            ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT
        ).apply { marginStart = dp(8) }
        row.addView(ask); row.addView(open, params); row.addView(close, params)
        container.addView(title)
        container.addView(status)
        container.addView(input)
        container.addView(scroll, scrollParams)
        container.addView(row)
        root = container
        return container
    }

    override fun onHandleScreenshot(screenshot: Bitmap?) {
        super.onHandleScreenshot(screenshot)
        if (screenshot != null && assistContextEnabled(context)) {
            contextAttached = true
            statusView?.text = "Screen context attached (screenshot) — labelled in your question."
        }
    }

    override fun onHide() {
        super.onHide()
        answerView?.text = ""
    }

    // ---- minimal daemon client (loopback; token from wrapper prefs/files) ----

    private fun askCognos() {
        val q = inputView?.text?.toString()?.trim().orEmpty()
        if (q.isBlank()) {
            statusView?.text = "Type a question first."
            return
        }
        statusView?.text = "Asking cognos…"
        answerView?.text = ""
        Thread {
            try {
                val message = if (contextAttached) {
                    "[screen context attached — user invoked assist at " +
                        java.text.SimpleDateFormat("HH:mm").format(java.util.Date()) + "]\n" + q
                } else q
                val body = JSONObject().apply {
                    put("message", message)
                    put("mode", "auto")
                }
                val conn = (URL("${CognosService.DAEMON_URL}/api/v1/chat").openConnection() as HttpURLConnection).apply {
                    requestMethod = "POST"
                    doOutput = true
                    connectTimeout = 8000
                    readTimeout = 60000
                    setRequestProperty("Content-Type", "application/json")
                    readDaemonToken(context)?.let { setRequestProperty("Authorization", "Bearer $it") }
                }
                conn.outputStream.use { it.write(body.toString().toByteArray()) }
                val code = conn.responseCode
                val text = conn.inputStream.bufferedReader().readText()
                val reply = extractReply(text)
                postToUi {
                    if (code in 200..299 && reply.isNotBlank()) {
                        answerView?.text = reply
                        statusView?.text = "Done. (Full conversation continues in the app.)"
                        CognosService.recordAssistTest(context, "session_answered")
                    } else {
                        answerView?.text = "cognos daemon returned HTTP $code — is it running on 127.0.0.1:8080?"
                        statusView?.text = "Daemon error (HTTP $code)."
                        CognosService.recordAssistTest(context, "session_http_$code")
                    }
                }
            } catch (e: Exception) {
                postToUi {
                    answerView?.text = "Could not reach the cognos daemon (127.0.0.1:8080). Start it, or tap Open app."
                    statusView?.text = "Daemon unreachable: ${e.message}"
                    CognosService.recordAssistTest(context, "session_unreachable")
                }
            }
        }.start()
    }

    private fun openFullApp() {
        // Explicit user tap is the legitimate path to startVoiceActivity
        // (system-mediated assist activation, not a background launch).
        try {
            val intent = Intent(context, AssistActivity::class.java).apply {
                action = Intent.ACTION_ASSIST
            }
            startVoiceActivity(intent)
        } catch (_: Exception) {
            try {
                val intent = Intent(context, AssistActivity::class.java).apply {
                    action = Intent.ACTION_ASSIST
                    addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                }
                context.startActivity(intent)
            } catch (_: Exception) {
                statusView?.text = "Could not open the app — open cognos from the launcher."
            }
        }
        hide()
        finish()
    }

    private fun postToUi(block: () -> Unit) {
        root?.post { block() } ?: block()
    }

    private fun dp(v: Int): Int = (v * context.resources.displayMetrics.density).toInt()

    companion object {
        /** Screen-context toggle (privacy gate; default OFF). */
        fun assistContextEnabled(context: Context): Boolean {
            return try {
                context.getSharedPreferences("cognos", Context.MODE_PRIVATE)
                    .getBoolean("assist_context", false)
            } catch (_: Exception) { false }
        }

        /** Daemon bearer token, when the wrapper has stored one (best-effort). */
        fun readDaemonToken(context: Context): String? {
            return try {
                context.getSharedPreferences("cognos", Context.MODE_PRIVATE)
                    .getString("daemon_token", null)
            } catch (_: Exception) { null }
        }

        /** Extract the assistant text from the daemon's SSE stream (best-effort). */
        fun extractReply(sse: String): String {
            var last = ""
            for (line in sse.lines()) {
                val t = line.trim()
                if (!t.startsWith("data:")) continue
                val payload = t.removePrefix("data:").trim()
                if (payload.isBlank() || payload == "[DONE]") continue
                try {
                    val obj = JSONObject(payload)
                    val delta = obj.optString("delta").ifBlank { obj.optString("text") }
                        .ifBlank { obj.optString("content") }
                    if (delta.isNotBlank()) last += delta
                    val choices = obj.optJSONArray("choices")
                    if (choices != null && choices.length() > 0) {
                        val msg = choices.optJSONObject(0)?.optJSONObject("message")
                        val content = msg?.optString("content").orEmpty()
                        if (content.isNotBlank()) last = content
                    }
                } catch (_: Exception) { /* SSE framing varies — keep last good text */ }
            }
            return last.trim()
        }
    }
}

class CognosVoiceSessionService : VoiceInteractionSessionService() {
    override fun onNewSession(args: Bundle?): VoiceInteractionSession =
        CognosVoiceSession(this, null)
}
