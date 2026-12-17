package com.cognos

import android.annotation.SuppressLint
import android.app.PendingIntent
import android.content.Intent
import android.os.Build
import android.service.quicksettings.Tile
import android.service.quicksettings.TileService

/**
 * Quick Settings tile (v3.7): "Ask cognos" fallback for OEMs that
 * ignore the default-assistant role (e.g. Samsung side-key → Bixby).
 * Tapping the tile starts AssistActivity, which forwards to the native
 * Chat assist presentation. No microphone here either.
 *
 * v4: long-press routes to the assist session (startVoiceActivity via
 * an explicit intent to our AssistActivity label — the tile can only
 * launch activities; the session sheet itself is reached via the
 * power-button/assist gesture. OEMs honoring the role get the sheet.)
 */
class CognosTileService : TileService() {

    override fun onStartListening() {
        super.onStartListening()
        val tile = qsTile ?: return
        tile.label = "Ask Cronos"
        if (Build.VERSION.SDK_INT >= 29) {
            tile.subtitle = "assistant"
            tile.state = Tile.STATE_INACTIVE
        }
        tile.updateTile()
    }

    /**
     * Long-press handling: Android QS tiles have no long-press callback;
     * the system opens the app's app-info page. The subtitle/label copy
     * below points long-press users at the default-assistant assignment.
     * (v4 plan note: session routing happens via power-button/gesture.)
     */
    @SuppressLint("StartActivityAndCollapseDeprecated")
    override fun onClick() {
        super.onClick()
        val intent = Intent(this, AssistActivity::class.java).apply {
            action = Intent.ACTION_ASSIST
            addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        }
        if (Build.VERSION.SDK_INT >= 34) {
            // Android 14+: use the non-deprecated PendingIntent overload.
            val pendingIntent = PendingIntent.getActivity(
                this,
                0,
                intent,
                PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
            )
            startActivityAndCollapse(pendingIntent)
        } else {
            startActivityAndCollapse(intent)
        }
        CognosService.recordAssistTest(this, "launched")
    }
}
