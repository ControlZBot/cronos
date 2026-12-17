package com.cognos.ui.shell

import android.app.Application
import androidx.lifecycle.AndroidViewModel
import androidx.lifecycle.viewModelScope
import com.cognos.AppGraph
import com.cognos.CognosService
import com.cognos.data.api.HealthProbe
import com.cognos.data.connection.ConnectionKind
import com.cognos.data.connection.ConnectionState
import com.cognos.data.daemon.NativeDaemon
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.withContext
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.launch

/**
 * Owns the daemon connection state machine for the shell.
 *
 * Startup order (honest at every step):
 * 1. If the embedded daemon is available, ask CognosService/NativeDaemon to
 *    start it and show EmbeddedStarting until health answers.
 * 2. Otherwise probe the external base URL.
 * 3. Map probe outcomes to NotConfigured / Connecting / Connected /
 *    Unreachable / Unauthorized without faking any state.
 */
class ConnectionViewModel(application: Application) : AndroidViewModel(application) {

    private val graph: AppGraph = (application as? com.cognos.CognosApp)?.graph
        ?: AppGraph(application)

    private val _state = MutableStateFlow(
        ConnectionState(
            kind = if (graph.tokenStore.hasToken()) ConnectionKind.Connecting
            else ConnectionKind.NotConfigured,
            embedded = NativeDaemon.isAvailable(),
        ),
    )
    val state: StateFlow<ConnectionState> = _state.asStateFlow()

    init {
        refresh()
    }

    /** Re-probe from scratch (Retry buttons, returning to foreground). */
    fun refresh() {
        viewModelScope.launch {
            val embedded = NativeDaemon.isAvailable()
            if (embedded) {
                _state.value = _state.value.copy(
                    kind = ConnectionKind.EmbeddedStarting,
                    embedded = true,
                    detail = "Starting embedded daemon…",
                )
                // Off the main thread (Go Start opens SQLite + migrates), idempotent
                // if CognosService already started it, then adopt the daemon token.
                withContext(Dispatchers.IO) {
                    runCatching { NativeDaemon.startEmbedded(getApplication()) }
                    if (NativeDaemon.isRunning()) NativeDaemon.adoptToken(getApplication())
                }
                if (NativeDaemon.isRunning()) {
                    _state.value = _state.value.copy(kind = ConnectionKind.EmbeddedRunning)
                } else {
                    // Fall through to probing: an external daemon might answer.
                    _state.value = _state.value.copy(
                        kind = ConnectionKind.Connecting,
                        detail = null,
                    )
                }
            } else if (!graph.tokenStore.hasToken()) {
                _state.value = _state.value.copy(
                    kind = ConnectionKind.NotConfigured,
                    embedded = false,
                )
                return@launch
            } else {
                _state.value = _state.value.copy(kind = ConnectionKind.Connecting, detail = null)
            }
            probeLoop()
        }
    }

    private suspend fun probeLoop() {
        // Brief backoff: embedded boot takes a moment; external may be asleep.
        repeat(6) { attempt ->
            when (val probe = graph.api.probeHealthDetailed()) {
                HealthProbe.Connected -> {
                    _state.value = _state.value.copy(
                        kind = ConnectionKind.Connected,
                        detail = null,
                    )
                    return
                }
                HealthProbe.Unauthorized -> {
                    _state.value = _state.value.copy(
                        kind = ConnectionKind.Unauthorized,
                        detail = "Daemon rejected the token. Re-enter it in Vault → Settings.",
                    )
                    return
                }
                is HealthProbe.Unreachable -> {
                    if (attempt == 5) {
                        _state.value = _state.value.copy(
                            kind = if (NativeDaemon.isRunning()) ConnectionKind.EmbeddedFailed
                            else ConnectionKind.Unreachable,
                            detail = probe.reason,
                        )
                        return
                    }
                    delay(600L * (attempt + 1))
                }
            }
        }
    }

    /** Save a user-entered token (external-daemon mode / reconfigure). */
    fun saveToken(token: String): Boolean {
        val trimmed = token.trim()
        if (trimmed.isBlank()) return false
        graph.tokenStore.set(trimmed)
        refresh()
        return true
    }

    /** Foreground service is the daemon owner; make sure it is awake. */
    fun ensureServiceAwake() {
        runCatching { CognosService.start(getApplication()) }
    }
}
