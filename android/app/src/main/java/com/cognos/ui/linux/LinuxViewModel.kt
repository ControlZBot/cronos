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

/** One command and its result in the terminal-style transcript. [target] is "" (quick run) or a session name. */
data class TermEntry(
    val id: Long,
    val target: String,
    val command: String,
    val output: String = "",
    /** Error text from the daemon (rendered as stderr). Null when the command succeeded. */
    val error: String? = null,
    val running: Boolean = false,
)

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
    // --- added in UI-remake step 6 ---
    val transcript: List<TermEntry> = emptyList(),
    val sessions: List<String> = emptyList(),
    /** "" = quick run, [LIVE_TARGET] = live shell view, otherwise a session name. */
    val activeTarget: String = "",
    val history: List<String> = emptyList(),
    val busy: Boolean = false,
    val stoppingId: Long? = null,
    val msg: String? = null,
)

const val LIVE_TARGET = "@live"

/** Linux deck state (plan Stage 7): telemetry polling + PTY over WebSocket. */
class LinuxViewModel(application: Application) : AndroidViewModel(application) {
    private val graph = (application as? CognosApp)?.graph ?: com.cognos.AppGraph(application)
    private val _state = MutableStateFlow(LinuxUiState())
    val state: StateFlow<LinuxUiState> = _state.asStateFlow()

    private var ptyJob: Job? = null
    private var pollJob: Job? = null
    private var nextEntryId = 1L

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
            refreshSessions()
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

    /** Merges the daemon's session list into the chips (local-only names stay until they are ended). */
    private suspend fun refreshSessions() {
        runCatching { graph.api.linuxSession("list", "", null) }
            .onSuccess { r ->
                val remote = r.sessions.mapNotNull { it.name?.takeIf { n -> n.isNotBlank() } }
                _state.update { s -> s.copy(sessions = (s.sessions + remote).distinct()) }
            }
    }

    fun refreshProcesses() {
        viewModelScope.launch {
            runCatching { graph.api.processes() }
                .onSuccess { rows -> _state.update { it.copy(processes = rows) } }
                .onFailure { e -> _state.update { it.copy(msg = "Couldn't load processes: ${e.message}") } }
        }
    }

    fun clearMsg() = _state.update { it.copy(msg = null) }

    // ---- legacy one-shot helpers (kept; the new screen uses run()) ----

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

    // ---- terminal-style flow (step 6) ----

    fun selectTarget(target: String) = _state.update { it.copy(activeTarget = target) }

    /** Runs [raw] in the active target: quick one-shot, a named session, or the live shell view. */
    fun run(raw: String) {
        val c = raw.trim()
        val s0 = _state.value
        if (c.isBlank() || s0.busy) return
        val target = s0.activeTarget
        pushHistory(c)
        if (target == LIVE_TARGET) {
            sendPty(c)
            return
        }
        val id = nextEntryId++
        _state.update {
            it.copy(busy = true, transcript = (it.transcript + TermEntry(id, target, c, running = true)).takeLast(MAX_ENTRIES))
        }
        viewModelScope.launch {
            val result = runCatching {
                if (target.isEmpty()) {
                    val r = graph.api.linuxExec(c)
                    r.output.orEmpty() to (if (r.ok == false) (r.error?.takeIf { it.isNotBlank() } ?: "Command failed.") else null)
                } else {
                    val r = graph.api.linuxSession("exec", target, c)
                    r.output.orEmpty() to r.error?.takeIf { it.isNotBlank() }
                }
            }
            _state.update { s ->
                s.copy(
                    busy = false,
                    transcript = s.transcript.map { e ->
                        if (e.id != id) e else e.copy(
                            running = false,
                            output = result.getOrNull()?.first.orEmpty(),
                            error = result.exceptionOrNull()?.let { it.message ?: "Request failed." } ?: result.getOrNull()?.second,
                        )
                    },
                )
            }
        }
    }

    private fun pushHistory(c: String) {
        _state.update { it.copy(history = (listOf(c) + it.history.filter { h -> h != c }).take(MAX_HISTORY)) }
    }

    /** Starts (or re-attaches to) a named session and makes it active. */
    fun startSession(rawName: String) {
        val name = rawName.trim()
        if (name.isBlank()) return
        viewModelScope.launch {
            runCatching { graph.api.linuxSession("start", name, null) }
                .onSuccess { r ->
                    if (!r.error.isNullOrBlank()) {
                        _state.update { it.copy(msg = "Couldn't start “$name”: ${r.error}") }
                    } else {
                        val real = r.session?.name?.takeIf { it.isNotBlank() } ?: name
                        _state.update { it.copy(sessions = (it.sessions + real).distinct(), activeTarget = real, msg = "Session “$real” ready") }
                    }
                }
                .onFailure { e -> _state.update { it.copy(msg = "Couldn't start “$name”: ${e.message}") } }
        }
    }

    /** Appends the session's scrollback tail to its transcript. */
    fun readSession(name: String) {
        val id = nextEntryId++
        _state.update { it.copy(transcript = (it.transcript + TermEntry(id, name, "(read scrollback)", running = true)).takeLast(MAX_ENTRIES)) }
        viewModelScope.launch {
            val result = runCatching { graph.api.linuxSession("read", name, null) }
            _state.update { s ->
                s.copy(
                    transcript = s.transcript.map { e ->
                        if (e.id != id) e else e.copy(
                            running = false,
                            output = result.getOrNull()?.output.orEmpty(),
                            error = result.exceptionOrNull()?.let { it.message ?: "Request failed." } ?: result.getOrNull()?.error?.takeIf { it.isNotBlank() },
                        )
                    },
                )
            }
        }
    }

    fun endSession(name: String) {
        viewModelScope.launch {
            runCatching { graph.api.linuxSession("kill", name, null) }
                .onSuccess { r ->
                    if (!r.error.isNullOrBlank()) {
                        _state.update { it.copy(msg = "Couldn't end “$name”: ${r.error}") }
                    } else {
                        _state.update {
                            it.copy(
                                sessions = it.sessions - name,
                                activeTarget = if (it.activeTarget == name) "" else it.activeTarget,
                                msg = "Session “$name” ended",
                            )
                        }
                    }
                }
                .onFailure { e -> _state.update { it.copy(msg = "Couldn't end “$name”: ${e.message}") } }
        }
    }

    fun clearTranscript() = _state.update { s ->
        if (s.activeTarget == LIVE_TARGET) s.copy(ptyBuffer = "")
        else s.copy(transcript = s.transcript.filter { it.target != s.activeTarget })
    }

    fun stopProcess(p: ProcInfo) {
        _state.update { it.copy(stoppingId = p.id) }
        viewModelScope.launch {
            runCatching { graph.api.stopProcess(p.id) }
                .onSuccess {
                    _state.update { it.copy(stoppingId = null, msg = "Stopped ${p.name ?: "process ${p.id}"}") }
                    refreshProcesses()
                }
                .onFailure { e -> _state.update { it.copy(stoppingId = null, msg = "Couldn't stop it: ${e.message}") } }
        }
    }

    // ---- PTY (unchanged behaviour) ----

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
        s.replace(ANSI_REGEX, "")
            .replace("\r\n", "\n")

    private companion object {
        const val MAX_ENTRIES = 200
        const val MAX_HISTORY = 12
        val ANSI_REGEX = Regex("\u001B\\[[0-9;?]*[ -/]*[@-~]|\u001B\\][^\u0007]*(\u0007|\u001B\\\\)|\u001B[@-Z\\\\-_]")
    }

    override fun onCleared() {
        ptyJob?.cancel()
        pollJob?.cancel()
        super.onCleared()
    }
}
