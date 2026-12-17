package com.cognos.ui.theme

import android.content.Context
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.launch

/**
 * One orb-theme truth for the whole process (final UI pass).
 *
 * - Server settings key `orb_theme_v1` is the durable value (written via
 *   the allow-listed /settings endpoint).
 * - A SharedPreferences mirror (`cognos_orb_theme`) lets the overlay
 *   service — which may start before any Compose host — read the same id.
 * - Compose reads [theme] (a State) so a change in the Profile picker
 *   restyles every orb instantly, connected or not.
 *
 * Falls back to Cognos Red on any failure; never blocks the UI thread.
 */
object OrbThemeStore {
    private const val PREFS = "cognos_orb_theme"
    private const val KEY = "orb_theme_id"

    var theme: OrbTheme by mutableStateOf(OrbThemes.CRONOS_BLUE)
        private set

    private var scope: CoroutineScope? = null

    /** Call at app start (MainActivity + CognosApp). Idempotent. */
    fun init(context: Context, loadFromServer: suspend () -> String?) {
        theme = localId(context)?.takeIf { it.isNotBlank() }?.let { OrbThemes.byId(it) } ?: OrbThemes.CRONOS_BLUE
        val s = scope ?: CoroutineScope(SupervisorJob() + Dispatchers.IO).also { scope = it }
        s.launch {
            runCatching { loadFromServer() }
                .getOrNull()
                ?.takeIf { it.isNotBlank() }
                ?.let { id ->
                    theme = OrbThemes.byId(id)
                    saveLocal(context, id)
                }
        }
    }

    /** Persist a new choice: local immediately (instant restyle), server via [saveToServer]. */
    fun select(context: Context, id: String, saveToServer: suspend (String) -> Unit) {
        val t = OrbThemes.byId(id)
        theme = t
        saveLocal(context, t.id)
        val s = scope ?: CoroutineScope(SupervisorJob() + Dispatchers.IO).also { scope = it }
        s.launch { runCatching { saveToServer(t.id) } }
    }

    fun localId(context: Context): String? =
        runCatching {
            context.getSharedPreferences(PREFS, Context.MODE_PRIVATE).getString(KEY, null)
        }.getOrNull()

    private fun saveLocal(context: Context, id: String) {
        runCatching {
            context.getSharedPreferences(PREFS, Context.MODE_PRIVATE).edit().putString(KEY, id).apply()
        }
    }
}
