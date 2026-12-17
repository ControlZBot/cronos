package com.cognos.ui.auto

import android.app.Application
import androidx.lifecycle.AndroidViewModel
import androidx.lifecycle.viewModelScope
import com.cognos.CognosApp
import com.cognos.data.api.Automation
import com.cognos.data.api.AutomationFire
import com.cognos.data.api.InboxNotification
import com.cognos.data.api.NotificationActionRequest
import com.cognos.data.api.SignalInboxResponse
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.flow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch

/** A snooze/dismiss/done that is hidden locally and committed to the daemon after the undo window. */
data class PendingAction(val id: Long, val label: String)

/** Lazily loaded "Fires" history for one automation. */
data class FiresUi(
    val loading: Boolean = false,
    val rows: List<AutomationFire> = emptyList(),
    val error: String? = null,
)

data class AutoUiState(
    val inbox: List<InboxNotification> = emptyList(),
    val bandCounts: SignalInboxResponse.BandCounts? = null,
    val bandFilter: String = "",
    val automations: List<Automation> = emptyList(),
    val loading: Boolean = false,
    val error: String? = null,
    // --- added in UI-remake step 6 ---
    val automationsLoading: Boolean = false,
    val automationsError: String? = null,
    val msg: String? = null,
    /** Inbox ids hidden while their action waits out the undo window. */
    val hidden: Set<Long> = emptySet(),
    val pending: PendingAction? = null,
    val fires: Map<Long, FiresUi> = emptyMap(),
)

/** Inbox + automations state (plan Stage 6). */
class AutoViewModel(application: Application) : AndroidViewModel(application) {
    private val graph = (application as? CognosApp)?.graph ?: com.cognos.AppGraph(application)
    private val _state = MutableStateFlow(AutoUiState(loading = true, automationsLoading = true))
    val state: StateFlow<AutoUiState> = _state.asStateFlow()

    /**
     * Deferred commits deliberately outlive this ViewModel: if the person swipes and immediately leaves
     * the screen, the action must still reach the daemon (the toast promised it).
     */
    private val commitScope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    private val pendingJobs = HashMap<Long, Job>()

    init { refresh() }

    fun setBandFilter(band: String) {
        _state.update { it.copy(bandFilter = band) }
        refreshInbox()
    }

    fun refresh() {
        refreshInbox()
        viewModelScope.launch {
            _state.update { it.copy(automationsLoading = true, automationsError = null) }
            runCatching { graph.api.automations() }
                .onSuccess { rows ->
                    _state.update { it.copy(automations = rows, automationsLoading = false) }
                }
                .onFailure { e ->
                    _state.update {
                        it.copy(
                            automationsLoading = false,
                            automationsError = e.message ?: "Couldn't load automations.",
                            error = e.message,
                            msg = if (it.automations.isNotEmpty()) "Couldn't refresh automations: ${e.message}" else it.msg,
                        )
                    }
                }
        }
    }

    private fun refreshInbox() {
        viewModelScope.launch {
            _state.update { it.copy(loading = true, error = null) }
            val band = _state.value.bandFilter.takeIf { it.isNotBlank() }
            runCatching { graph.api.signalInbox(band) }
                .onSuccess { r ->
                    _state.update { it.copy(loading = false, inbox = r.notifications, bandCounts = r.band_counts) }
                }
                .onFailure { e ->
                    _state.update {
                        it.copy(
                            loading = false,
                            error = e.message,
                            msg = if (it.inbox.isNotEmpty()) "Couldn't refresh inbox: ${e.message}" else it.msg,
                        )
                    }
                }
        }
    }

    fun clearMsg() = _state.update { it.copy(msg = null) }

    fun firesFor(id: Long): Flow<List<AutomationFire>> = flow {
        val rows = runCatching { graph.api.automationFires(id) }.getOrDefault(emptyList())
        emit(rows)
    }

    /** Loads one automation's fire history into [AutoUiState.fires] (with honest loading/error). */
    fun loadFires(id: Long) {
        _state.update { it.copy(fires = it.fires + (id to FiresUi(loading = true))) }
        viewModelScope.launch {
            runCatching { graph.api.automationFires(id) }
                .onSuccess { rows -> _state.update { it.copy(fires = it.fires + (id to FiresUi(rows = rows))) } }
                .onFailure { e ->
                    _state.update {
                        it.copy(fires = it.fires + (id to FiresUi(error = e.message ?: "Couldn't load history.")))
                    }
                }
        }
    }

    /** Immediate (non-undoable) action; kept from the original screen. */
    fun actOnNotification(n: InboxNotification, action: String) {
        viewModelScope.launch {
            val mapped = serverAction(action)
            runCatching { graph.api.notificationAction(request(n, mapped)) }
                .onSuccess { refreshInbox() }
                .onFailure { e -> _state.update { it.copy(error = e.message) } }
        }
    }

    /**
     * Snooze / dismiss / done with an undo window: the row is hidden now, the daemon call happens after
     * [UNDO_WINDOW_MS] unless [undo] is called. [action] is "snooze" | "dismiss" | "done" (or "open").
     */
    fun act(n: InboxNotification, action: String) {
        val mapped = serverAction(action)
        val label = when (mapped) {
            "snooze" -> "Snoozed for 1 hour"
            "dismiss" -> "Dismissed"
            else -> "Marked done"
        }
        _state.update { it.copy(hidden = it.hidden + n.id, pending = PendingAction(n.id, label)) }
        val job = commitScope.launch {
            delay(UNDO_WINDOW_MS)
            synchronized(pendingJobs) { pendingJobs.remove(n.id) }
            _state.update { s -> if (s.pending?.id == n.id) s.copy(pending = null) else s }
            runCatching { graph.api.notificationAction(request(n, mapped)) }
                .onSuccess {
                    _state.update { s ->
                        s.copy(
                            inbox = s.inbox.filter { it.id != n.id },
                            hidden = s.hidden - n.id,
                        )
                    }
                    refreshInbox()
                }
                .onFailure { e ->
                    _state.update { s ->
                        s.copy(hidden = s.hidden - n.id, msg = "Couldn't apply that: ${e.message ?: "daemon unreachable"}")
                    }
                }
        }
        synchronized(pendingJobs) {
            pendingJobs.put(n.id, job)?.cancel()
        }
    }

    /** Cancels the most recent pending action and brings its row back. */
    fun undo() {
        val p = _state.value.pending ?: return
        synchronized(pendingJobs) { pendingJobs.remove(p.id)?.cancel() }
        _state.update { it.copy(hidden = it.hidden - p.id, pending = null) }
    }

    private fun serverAction(action: String) = when (action) {
        "open" -> "done"
        else -> action
    }

    private fun request(n: InboxNotification, mapped: String) = NotificationActionRequest(
        kind = "notification",
        id = n.id,
        action = mapped,
        minutes = if (mapped == "snooze") 60 else null,
    )

    private companion object {
        const val UNDO_WINDOW_MS = 4500L
    }
}
