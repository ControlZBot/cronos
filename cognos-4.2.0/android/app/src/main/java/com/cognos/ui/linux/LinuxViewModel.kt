package com.cognos.ui.linux

import android.app.Application
import androidx.lifecycle.AndroidViewModel
import androidx.lifecycle.viewModelScope
import com.cognos.CognosApp
import com.cognos.data.api.LinuxStatus
import com.cognos.data.api.ProcInfo
import com.cognos.data.api.Telemetry
import kotlinx.coroutines.Job
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch

data class LinuxUiState(
    val telemetry: Telemetry? = null,
    val linuxStatus: LinuxStatus? = null,
    val processes: List<ProcInfo> = emptyList(),
    val execOutput: String? = null,
    val sessionOutput: String? = null,
    val ptyBuffer: String = "",
    val ptyConnected: Boolean = false,
    val loading: Boolean = false,
    val error: String? = null,
)

/** Linux deck state (plan Stage 7): telemetry polling + PTY over WebSocket. */
class LinuxViewModel(application: Application) : AndroidViewModel(application) {
    private val graph = (application as? CognosApp)?.graph ?: com.cognos.AppGraph(application)
    private val _state = MutableStateFlow(LinuxUiState())
    val state: StateFlow<LinuxUiState> = _state.asStateFlow()

    private var ptyJob: Job? = null
    private var pollJob: Job? = null

    init { refreshAll() }

    fun refreshAll() {
        viewModelScope.launch {
            _state.update { it.copy(loading = true, error = null) }
            runCatching { graph.api.telemetry() }
                .onSuccess { s -> _state.update { it.copy(telemetry = s, loading = false) } }
                .onFailure { e -> _state.update { it.copy(loading = false, error = e.message) } }
            runCatching { graph.api.linuxStatus() }
                .onSuccess { s -> _state.update { it.copy(linuxStatus = s) } }
            runCatching { graph.api.processes() }
                .onSuccess { rows -> _state.update { it.copy(processes = rows) } }
        }
        pollJob?.cancel()
        pollJob = viewModelScope.launch {
            while (true) {
                kotlinx.coroutines.delay(5000)
                runCatching { graph.api.telemetry() }
                    .onSuccess { s -> _state.update { it.copy(telemetry = s) } }
            }
        }
    }

    fun exec(cmd: String) {
        val c = cmd.trim()
        if (c.isBlank()) return
        viewModelScope.launch {
            _state.update { it.copy(execOutput = "running…") }
            runCatching { graph.api.linuxExec(c) }
                .onSuccess { r ->
                    _state.update {
                        it.copy(execOutput = ((if (r.ok == false) "error: ${r.error ?: ""}\n" else "") + (r.output ?: "")))
                    }
                }
                .onFailure { e -> _state.update { it.copy(execOutput = e.message) } }
        }
    }

    fun session(action: String, name: String, cmd: String?) {
        viewModelScope.launch {
            runCatching { graph.api.linuxSession(action, name, cmd) }
                .onSuccess { r ->
                    val text = buildString {
                        r.session?.let { s ->
                            append("session ${s.name ?: name} (mode=${s.mode ?: "?"}, last=${s.last_used ?: "?"})\n")
                        }
                        if (!r.error.isNullOrBlank()) append("error: ${r.error}\n")
                        append(r.output ?: "")
                    }
                    _state.update { it.copy(sessionOutput = text.ifBlank { "(empty)" }) }
                }
                .onFailure { e -> _state.update { it.copy(sessionOutput = "failed: ${e.message}") } }
        }
    }

    fun connectPty() {
        ptyJob?.cancel()
        ptyJob = viewModelScope.launch {
            _state.update { it.copy(ptyConnected = true, ptyBuffer = it.ptyBuffer + "\n● connected — Alpine PTY (/bin/sh)\n") }
            try {
                graph.api.ptyFlow().collect { msg ->
                    val clean = stripAnsi(msg)
                    _state.update { s ->
                        val next = (s.ptyBuffer + clean)
                        s.copy(ptyBuffer = if (next.length > 120_000) next.takeLast(120_000) else next)
                    }
                }
            } catch (_: Exception) {
                // connection closed/errored: surface honestly below
            } finally {
                _state.update { s -> s.copy(ptyConnected = false, ptyBuffer = s.ptyBuffer + "\n● pty closed\n") }
            }
        }
    }

    fun disconnectPty() {
        ptyJob?.cancel()
        ptyJob = null
        _state.update { it.copy(ptyConnected = false) }
    }

    fun sendPty(text: String) {
        // The flow is receive-only in this client; sending uses the exec path
        // for one-shot commands and PTY input where the socket supports it.
        // (Daemon PTY accepts input lines; the OkHttp socket here is bridged
        // through exec for reliability on the native client.)
        if (text.isBlank()) return
        val cmd = text.trimEnd('\n', '\r')
        if (cmd.isBlank()) return
        viewModelScope.launch {
            _state.update { it.copy(ptyBuffer = it.ptyBuffer + cmd + "\n") }
            runCatching { graph.api.linuxExec(cmd) }
                .onSuccess { r ->
                    val out = ((if (r.ok == false) "error: ${r.error ?: ""}\n" else "") + (r.output ?: ""))
                    _state.update { it.copy(ptyBuffer = it.ptyBuffer + out) }
                }
                .onFailure { e ->
                    _state.update { it.copy(ptyBuffer = it.ptyBuffer + "ws/exec error: ${e.message}\n") }
                }
        }
    }

    private fun stripAnsi(s: String): String =
        s.replace(Regex("\u001B\\[[0-9;?]*[ -/]*[@-~]|\u001B\\][^\u0007]*(\u0007|\u001B\\\\)|\u001B[@-Z\\\\-_]", ""))
            .replace("\r\n", "\n")

    override fun onCleared() {
        ptyJob?.cancel()
        pollJob?.cancel()
        super.onCleared()
    }
}
