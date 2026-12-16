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
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.flow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch

data class AutoUiState(
    val inbox: List<InboxNotification> = emptyList(),
    val bandCounts: SignalInboxResponse.BandCounts? = null,
    val bandFilter: String = "",
    val automations: List<Automation> = emptyList(),
    val loading: Boolean = false,
    val error: String? = null,
)

/** Inbox + automations state (plan Stage 6). */
class AutoViewModel(application: Application) : AndroidViewModel(application) {
    private val graph = (application as? CognosApp)?.graph ?: com.cognos.AppGraph(application)
    private val _state = MutableStateFlow(AutoUiState(loading = true))
    val state: StateFlow<AutoUiState> = _state.asStateFlow()

    init { refresh() }

    fun setBandFilter(band: String) {
        _state.update { it.copy(bandFilter = band) }
        refreshInbox()
    }

    fun refresh() {
        refreshInbox()
        viewModelScope.launch {
            runCatching { graph.api.automations() }
                .onSuccess { rows -> _state.update { it.copy(automations = rows) } }
                .onFailure { e -> _state.update { it.copy(error = e.message) } }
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
                .onFailure { e -> _state.update { it.copy(loading = false, error = e.message) } }
        }
    }

    fun firesFor(id: Long): Flow<List<AutomationFire>> = flow {
        val rows = runCatching { graph.api.automationFires(id) }.getOrDefault(emptyList())
        emit(rows)
    }

    fun actOnNotification(n: InboxNotification, action: String) {
        viewModelScope.launch {
            val mapped = when (action) {
                "open" -> "done"
                "snooze" -> "snooze"
                "dismiss" -> "dismiss"
                else -> action
            }
            runCatching {
                graph.api.notificationAction(
                    NotificationActionRequest(
                        kind = "notification",
                        id = n.id,
                        action = mapped,
                        minutes = if (mapped == "snooze") 60 else null,
                    ),
                )
            }.onSuccess { refreshInbox() }
                .onFailure { e -> _state.update { it.copy(error = e.message) } }
        }
    }
}
