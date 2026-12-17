package com.cognos.ui.chats

import android.app.Application
import androidx.lifecycle.AndroidViewModel
import androidx.lifecycle.viewModelScope
import com.cognos.AppGraph
import com.cognos.CognosApp
import com.cognos.data.api.Session
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.async
import kotlinx.coroutines.awaitAll
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Semaphore
import kotlinx.coroutines.sync.withPermit

data class ChatListItem(
    val id: Long,
    val title: String,
    val preview: String,
    val whenIso: String?,
    val lastRole: String,
)

data class ChatsUiState(
    val items: List<ChatListItem> = emptyList(),
    val loading: Boolean = true,
    val error: String? = null,
)

/**
 * Chat history = server sessions. The server has no list-preview endpoint, so
 * each recent session's episodes are fetched (bounded concurrency, loopback)
 * to derive a title + last-message preview. Sessions with no messages are hidden.
 */
class ChatsViewModel(application: Application) : AndroidViewModel(application) {
    private val graph: AppGraph = (application as? CognosApp)?.graph ?: AppGraph(application)
    private val _state = MutableStateFlow(ChatsUiState())
    val state: StateFlow<ChatsUiState> = _state.asStateFlow()
    private var job: Job? = null

    init { refresh() }

    fun refresh() {
        job?.cancel()
        job = viewModelScope.launch {
            _state.update { it.copy(loading = it.items.isEmpty(), error = null) }
            runCatching {
                val sessions = graph.api.sessions()
                    .sortedByDescending { it.updated_at ?: it.created_at ?: "" }
                    .take(60)
                val gate = Semaphore(6)
                coroutineScope {
                    sessions.map { s -> async(Dispatchers.IO) { gate.withPermit { toItem(s) } } }.awaitAll()
                }.filterNotNull()
            }.onSuccess { list ->
                _state.update { it.copy(items = list, loading = false, error = null) }
            }.onFailure { e ->
                _state.update { it.copy(loading = false, error = e.message ?: "History unavailable") }
            }
        }
    }

    private suspend fun toItem(s: Session): ChatListItem? {
        val eps = runCatching { graph.api.episodes(s.id) }.getOrNull() ?: return null
        val msgs = eps.filter { it.role == "user" || it.role == "assistant" }
        val last = msgs.lastOrNull() ?: return null
        val firstUser = msgs.firstOrNull { it.role == "user" }?.content
        val title = s.title?.takeIf { it.isNotBlank() }
            ?: firstUser?.let { clean(it).take(44) }?.takeIf { it.isNotBlank() }
            ?: "New chat"
        val body = clean(last.content).take(140)
        val preview = if (last.role == "user") "You: $body" else body
        return ChatListItem(
            id = s.id,
            title = title,
            preview = preview,
            whenIso = last.created_at ?: s.updated_at ?: s.created_at,
            lastRole = last.role,
        )
    }

    private fun clean(raw: String): String =
        raw.replace(Regex("[#*_`>]+"), "").replace(Regex("\\s+"), " ").trim()
}
