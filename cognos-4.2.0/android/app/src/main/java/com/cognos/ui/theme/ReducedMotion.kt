package com.cognos.ui.theme

import android.content.Context
import android.os.Build
import android.provider.Settings
import androidx.compose.runtime.Composable
import androidx.compose.runtime.remember
import androidx.compose.ui.platform.LocalContext

/**
 * Reduced-motion + battery-saver detection (Calmwave rule: degrade to
 * crossfades + static orb, never disappear state).
 *
 * Cheap by design: read once per composition root, no polling.
 */
@Composable
fun rememberReducedMotion(): Boolean {
    val context = LocalContext.current
    return remember(context) { isReducedMotion(context) }
}

fun isReducedMotion(context: Context): Boolean {
    val animatorScale = try {
        Settings.Global.getFloat(
            context.contentResolver,
            Settings.Global.ANIMATOR_DURATION_SCALE,
            1f,
        )
    } catch (_: Exception) {
        1f
    }
    if (animatorScale == 0f) return true

    val powerSave = try {
        val pm = context.getSystemService(Context.POWER_SERVICE) as? android.os.PowerManager
        pm?.isPowerSaveMode == true
    } catch (_: Exception) {
        false
    }
    if (powerSave) return true

    // Android 13+ per-app language/motion: no public API yet; animator
    // scale covers the system "remove animations" setting.
    return Build.VERSION.SDK_INT >= 0 && animatorScale < 0.5f
}
