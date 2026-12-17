package com.cognos

import android.app.Activity
import android.content.Intent
import android.os.Bundle
import android.widget.Toast

/**
 * Power-button assistant entry (native redesign).
 *
 * No UI of its own: forwards ACTION_ASSIST / ACTION_VOICE_COMMAND /
 * cognos://assist into [MainActivity] with a typed route extra. There is no
 * wake-word, no always-on microphone, and no browser URL — the native
 * Chat destination opens in assist presentation.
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
            addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_SINGLE_TOP or Intent.FLAG_ACTIVITY_CLEAR_TOP)
            putExtra(MainActivity.EXTRA_ASSIST, true)
            putExtra(MainActivity.EXTRA_ROUTE, "assist")
        }
        try {
            startActivity(target)
        } catch (e: Exception) {
            Toast.makeText(
                this,
                "Cronos assistant unavailable — open the Cronos app",
                Toast.LENGTH_LONG,
            ).show()
        }
        finish()
    }

    companion object {
        const val EXTRA_ASSIST = "com.cognos.extra.ASSIST"
    }
}
