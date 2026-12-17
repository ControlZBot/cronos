package com.cognos.ui.memory

import android.app.Application
import androidx.lifecycle.AndroidViewModel
import androidx.lifecycle.viewModelScope
import com.cognos.CognosApp
import com.cognos.data.api.Relation
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch

data class MemoryUiState(
    val relations: List<Relation> = emptyList(),
    val loading: Boolean = false,
    val error: String? = null,
    val msg: String? = null,
    val busy: Boolean = false,
)

/** Facts list + search (plan Stage 6). Search hits replace the facts list when a query is active. */
class MemoryViewModel(application: Application) : AndroidViewModel(application) {
    private val graph = (application as? CognosApp)?.graph ?: com.cognos.AppGraph(application)
    private val _state = MutableStateFlow(MemoryUiState(loading = true))
    val state: StateFlow<MemoryUiState> = _state.asStateFlow()

    init { refresh() }

    fun refresh() {
        viewModelScope.launch {
            _state.update { it.copy(loading = true, error = null) }
            runCatching { graph.api.relations(active = true, limit = 200) }
                .onSuccess { rows -> _state.update { it.copy(loading = false, relations = rows) } }
                .onFailure { e -> _state.update { it.copy(loading = false, error = e.message) } }
        }
    }

    fun search(query: String) {
        val q = query.trim()
        if (q.isBlank()) {
            refresh()
            return
        }
        viewModelScope.launch {
            _state.update { it.copy(loading = true, error = null) }
            runCatching { graph.api.search(q, limit = 20) }
                .onSuccess { resp ->
                    // Map hits to relation-like rows for the list; keep snippet in provenance.
                    val mapped = resp.hits.mapIndexed { idx, hit ->
                        Relation(
                            id = hit.chunk_id ?: (idx + 1).toLong(),
                            subject = hit.source ?: "search",
                            predicate = "matches",
                            `object` = (hit.preview ?: hit.text ?: "").take(160),
                            confidence = hit.rrf_score ?: hit.score,
                            provenance = "search: $q",
                        )
                    }
                    _state.update { it.copy(loading = false, relations = mapped) }
                }
                .onFailure { e -> _state.update { it.copy(loading = false, error = e.message) } }
        }
    }

    fun clearMsg() = _state.update { it.copy(msg = null) }

    /** Forget a real fact. Never call this for search hits (their ids are chunk ids, not relation ids). */
    fun forget(rel: Relation) {
        viewModelScope.launch {
            _state.update { it.copy(busy = true, msg = null) }
            runCatching { graph.api.deleteRelation(rel.id) }
                .onSuccess {
                    _state.update { s ->
                        s.copy(busy = false, relations = s.relations.filter { it.id != rel.id }, msg = "Fact removed.")
                    }
                }
                .onFailure { e -> _state.update { it.copy(busy = false, msg = "Forget failed: ${e.message}") } }
        }
    }

    /** Append a fact to a core block (read-modify-write, same merge as the Memories screen). */
    fun pin(rel: Relation, blockName: String) {
        val fact = listOfNotNull(rel.subject, rel.predicate, rel.`object`).joinToString(" ")
        viewModelScope.launch {
            _state.update { it.copy(busy = true, msg = null) }
            runCatching {
                val current = graph.api.coreBlocks().blocks.orEmpty().firstOrNull { it.name == blockName }?.text.orEmpty()
                val merged = listOf(current.trim(), "• $fact").filter { it.length > 1 }.joinToString("\n")
                graph.api.saveCoreBlock(blockName, merged)
            }
                .onSuccess {
                    _state.update { it.copy(busy = false, msg = "Pinned to $blockName. Review it there before relying on it.") }
                }
                .onFailure { e -> _state.update { it.copy(busy = false, msg = "Pin failed: ${e.message}") } }
        }
    }
}
