package com.cognos.ui.agent

import android.app.Application
import androidx.lifecycle.AndroidViewModel
import androidx.lifecycle.viewModelScope
import com.cognos.CognosApp
import com.cognos.data.api.AgentRun
import com.cognos.data.api.CustomTool
import com.cognos.data.api.SkillProposal
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch

data class AgentUiState(
    val runs: List<AgentRun> = emptyList(),
    val tools: List<CustomTool> = emptyList(),
    val proposals: List<SkillProposal> = emptyList(),
    val councilOn: Boolean = false,
    val councilNote: String? = null,
    val loading: Boolean = false,
    val error: String? = null,
)

/** Agent deck state (plan Stage 7): polls runs while the screen is alive. */
class AgentViewModel(application: Application) : AndroidViewModel(application) {
    private val graph = (application as? CognosApp)?.graph ?: com.cognos.AppGraph(application)
    private val _state = MutableStateFlow(AgentUiState(loading = true))
    val state: StateFlow<AgentUiState> = _state.asStateFlow()

    private var poll: Job? = null

    init {
        refresh()
        poll = viewModelScope.launch {
            while (true) {
                delay(4000)
                refreshRuns()
            }
        }
    }

    fun refresh() {
        viewModelScope.launch {
            _state.update { it.copy(loading = true, error = null) }
            runCatching {
                val runs = graph.api.agentRuns(30)
                val tools = runCatching { graph.api.toolsRegistry() }.getOrDefault(emptyList())
                val proposals = runCatching { graph.api.skillProposals() }.getOrDefault(emptyList())
                val council = runCatching { graph.api.councilSettings() }.getOrNull()
                Triple(runs, tools, proposals) to council
            }.onSuccess { (triple, council) ->
                val (runs, tools, proposals) = triple
                _state.update {
                    it.copy(
                        loading = false, runs = runs, tools = tools, proposals = proposals,
                        councilOn = council?.settings?.mode == "on_disagreement",
                        councilNote = "mode: ${council?.settings?.mode ?: "off"}",
                    )
                }
            }.onFailure { e -> _state.update { it.copy(loading = false, error = e.message) } }
        }
    }

    private suspend fun refreshRuns() {
        runCatching { graph.api.agentRuns(30) }
            .onSuccess { rows -> _state.update { it.copy(runs = rows) } }
    }

    fun startRun(goal: String, requireApprove: Boolean) {
        val g = goal.trim()
        if (g.isBlank()) return
        viewModelScope.launch {
            runCatching { graph.api.startRun(g, requireApprove) }
                .onSuccess { refresh() }
                .onFailure { e ->
                    _state.update { it.copy(error = "start failed: ${e.message} (agent needs a configured provider)") }
                }
        }
    }

    fun approve(run: AgentRun, ok: Boolean) {
        val id = run.keyId
        if (id.isBlank()) return
        viewModelScope.launch {
            runCatching { graph.api.approveRun(id, ok) }
                .onSuccess { refreshRuns() }
                .onFailure { e -> _state.update { it.copy(error = e.message) } }
        }
    }

    fun setCouncil(on: Boolean) {
        viewModelScope.launch {
            runCatching { graph.api.setCouncilMode(if (on) "on_disagreement" else "off") }
                .onSuccess { _state.update { it.copy(councilOn = on) } }
                .onFailure { e -> _state.update { it.copy(error = e.message) } }
        }
    }

    fun toolAction(name: String, action: String) {
        if (name.isBlank()) return
        viewModelScope.launch {
            runCatching { graph.api.toolAction(name, action) }
                .onSuccess { refreshTools() }
                .onFailure { e -> _state.update { it.copy(error = e.message) } }
        }
    }

    fun testTool(name: String, onResult: (String) -> Unit) {
        if (name.isBlank()) return
        viewModelScope.launch {
            runCatching { graph.api.toolAction(name, "test") }
                .onSuccess { r -> onResult(r?.output ?: "tests passed") }
                .onFailure { e -> onResult("tests failed: ${e.message}") }
        }
    }

    fun deleteTool(name: String) {
        if (name.isBlank()) return
        viewModelScope.launch {
            runCatching { graph.api.deleteTool(name) }
                .onSuccess { refreshTools() }
                .onFailure { e -> _state.update { it.copy(error = e.message) } }
        }
    }

    fun proposalAction(name: String, action: String) {
        if (name.isBlank()) return
        viewModelScope.launch {
            runCatching { graph.api.proposalAction(name, action) }
                .onSuccess { refreshProposals() }
                .onFailure { e -> _state.update { it.copy(error = e.message) } }
        }
    }

    private fun refreshTools() {
        viewModelScope.launch {
            runCatching { graph.api.toolsRegistry() }
                .onSuccess { rows -> _state.update { it.copy(tools = rows) } }
        }
    }

    private fun refreshProposals() {
        viewModelScope.launch {
            runCatching { graph.api.skillProposals() }
                .onSuccess { rows -> _state.update { it.copy(proposals = rows) } }
        }
    }

    override fun onCleared() {
        poll?.cancel()
        super.onCleared()
    }
}
