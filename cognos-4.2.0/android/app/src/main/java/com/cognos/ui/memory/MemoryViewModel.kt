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
}
