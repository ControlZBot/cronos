package com.cognos

import android.app.Activity
import android.content.Intent
import android.net.Uri
import android.os.Bundle
import android.widget.Toast

/**
 * Power-button assistant entry (v3.6).
 *
 * No UI of its own: forwards ACTION_ASSIST / ACTION_VOICE_COMMAND /
 * cognos://assist into MainActivity at the PWA assist route
 * (?assist=1#/chat) and finishes. Voice input stays in the WebView's
 * existing recorder — this wrapper never opens the microphone, and
 * there is no wake-word or always-listening component.
 */
class AssistActivity : Activity() {

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        forward()
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        forward()
    }

    private fun forward() {
        val target = Intent(this, MainActivity::class.java).apply {
            action = Intent.ACTION_VIEW
            data = Uri.parse("${DAEMON_URL.trimEnd('/')}?assist=1#/chat")
            addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_SINGLE_TOP or Intent.FLAG_ACTIVITY_CLEAR_TOP)
            // Marker extra so MainActivity can distinguish "open assist"
            // from a normal open even if the URL is ever rewritten.
            putExtra(EXTRA_ASSIST, true)
        }
        try {
            startActivity(target)
        } catch (e: Exception) {
            Toast.makeText(
                this,
                "cognos assistant unavailable — open the cognos app",
                Toast.LENGTH_LONG
            ).show()
        }
        finish()
    }

    companion object {
        const val EXTRA_ASSIST = "com.cognos.extra.ASSIST"
        // Mirror of MainActivity.DAEMON_URL (kept independent so this
        // file stays self-contained).
        const val DAEMON_URL = "http://127.0.0.1:8080/"
    }
}
