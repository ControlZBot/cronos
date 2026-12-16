package com.cognos.ui.memory

import android.app.Application
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.AndroidViewModel
import androidx.lifecycle.viewModelScope
import androidx.lifecycle.viewmodel.compose.viewModel
import com.cognos.CognosApp
import com.cognos.data.api.CoreBlocksResponse
import com.cognos.data.api.Relation
import com.cognos.ui.components.EmptyState
import com.cognos.ui.components.ErrorState
import com.cognos.ui.components.LoadingState
import com.cognos.ui.theme.CognosSpacing
import com.cognos.ui.theme.GlassSurface
import com.cognos.ui.theme.SmoothShape
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch

enum class MemoriesTab { Pinned, Facts, Timeline, Capture }

data class MemoriesState(
    val loading: Boolean = true,
    val error: String? = null,
    val blocks: List<CoreBlocksResponse.CoreBlock> = emptyList(),
    val drafts: Map<String, String> = emptyMap(),
    val relations: List<Relation> = emptyList(),
    val timeline: List<String> = emptyList(),
    val capturePaused: Boolean? = null,
    val captureUntil: String? = null,
    val msg: String? = null,
    val busy: Boolean = false,
)

class MemoriesViewModel(application: Application) : AndroidViewModel(application) {
    private val graph = (application as? CognosApp)?.graph ?: com.cognos.AppGraph(application)
    private val _state = MutableStateFlow(MemoriesState())
    val state: StateFlow<MemoriesState> = _state.asStateFlow()

    init { refreshAll() }

    fun refreshAll() {
        viewModelScope.launch {
            _state.update { it.copy(loading = true, error = null) }
            val blocks = runCatching { graph.api.coreBlocks() }.getOrNull()
            val rels = runCatching { graph.api.relations(active = true, limit = 200) }.getOrDefault(emptyList())
            val cap = runCatching { graph.api.captureState() }.getOrNull()
            _state.update {
                it.copy(
                    loading = false,
                    error = if (blocks == null) "Core blocks unavailable" else null,
                    blocks = blocks?.blocks ?: emptyList(),
                    drafts = (blocks?.blocks ?: emptyList()).associate { b -> (b.name ?: "") to (b.text ?: "") },
                    relations = rels,
                    capturePaused = cap?.paused,
                    captureUntil = cap?.paused_until,
                )
            }
        }
    }

    fun setDraft(name: String, text: String) =
        _state.update { it.copy(drafts = it.drafts + (name to text.take(2000)), msg = null) }

    fun saveBlock(name: String) {
        val text = _state.value.drafts[name] ?: return
        viewModelScope.launch {
            _state.update { it.copy(busy = true, msg = null) }
            runCatching { graph.api.saveCoreBlock(name, text) }
                .onSuccess {
                    _state.update { s ->
                        s.copy(
                            busy = false,
                            msg = "Saved — packed into every chat from now on.",
                            blocks = s.blocks.map { b -> if (b.name == name) b.copy(text = text) else b },
                        )
                    }
                }
                .onFailure { e -> _state.update { it.copy(busy = false, msg = "Save failed: ${e.message}") } }
        }
    }

    fun pinFactToCore(rel: Relation, blockName: String) {
        val fact = listOfNotNull(rel.subject, rel.predicate, rel.`object`).joinToString(" ")
        viewModelScope.launch {
            _state.update { it.copy(busy = true, msg = null) }
            val current = _state.value.drafts[blockName].orEmpty()
            val merged = (listOf(current.trim(), "• $fact").filter { it.length > 1 }).joinToString("\n")
            runCatching { graph.api.saveCoreBlock(blockName, merged) }
                .onSuccess {
                    _state.update { s ->
                        s.copy(busy = false, drafts = s.drafts + (blockName to merged), msg = "Pinned to $blockName. Review it there before relying on it.")
                    }
                }
                .onFailure { e -> _state.update { it.copy(busy = false, msg = "Pin failed: ${e.message}") } }
        }
    }

    fun forgetRelation(id: Long) {
        viewModelScope.launch {
            _state.update { it.copy(busy = true, msg = null) }
            runCatching { graph.api.deleteRelation(id) }
                .onSuccess {
                    _state.update { s ->
                        s.copy(busy = false, relations = s.relations.filter { it.id != id }, msg = "Fact removed.")
                    }
                }
                .onFailure { e -> _state.update { it.copy(busy = false, msg = "Forget failed: ${e.message}") } }
        }
    }

    fun setCapture(paused: Boolean) {
        viewModelScope.launch {
            _state.update { it.copy(busy = true, msg = null) }
            runCatching { graph.api.capturePause(paused) }
                .onSuccess { cap ->
                    _state.update {
                        it.copy(
                            busy = false, capturePaused = cap.paused, captureUntil = cap.paused_until,
                            msg = if (cap.paused == true) "Capture paused." else "Capture resumed.",
                        )
                    }
                }
                .onFailure { e -> _state.update { it.copy(busy = false, msg = "Capture change failed: ${e.message}") } }
        }
    }

    fun loadTimeline(day: String?) {
        viewModelScope.launch {
            runCatching { graph.api.timeline(day = day, limit = 60) }
                .onSuccess { resp ->
                    _state.update { s ->
                        s.copy(timeline = resp.items.map { item ->
                            listOfNotNull(item.at, item.kind, item.preview ?: item.source).joinToString(" · ")
                        })
                    }
                }
                .onFailure { e -> _state.update { it.copy(msg = "Timeline failed: ${e.message}") } }
        }
    }

    /** Real /memory/onthisday — same-date items from earlier years. */
    fun loadOnThisDay() {
        viewModelScope.launch {
            runCatching { graph.api.onThisDay() }
                .onSuccess { resp ->
                    _state.update { s ->
                        s.copy(timeline = resp.items.map { item ->
                            listOfNotNull(item.at, item.kind, item.preview ?: item.source).joinToString(" · ")
                        })
                    }
                }
                .onFailure { e -> _state.update { it.copy(msg = "On this day failed: ${e.message}") } }
        }
    }
}

/**
 * Memories = what cognos is pinned to know, what it learned, and when.
 * Pinned (core blocks) / Facts (graph) / Timeline / Capture — every
 * control maps 1:1 to an existing daemon endpoint.
 */
@Composable
fun MemoriesScreen(modifier: Modifier = Modifier) {
    val vm: MemoriesViewModel = viewModel()
    val state by vm.state.collectAsState()
    var tab by remember { mutableStateOf(MemoriesTab.Pinned) }

    LaunchedEffect(tab) {
        if (tab == MemoriesTab.Timeline && state.timeline.isEmpty()) vm.loadTimeline(null)
    }

    Column(modifier = modifier.fillMaxSize().padding(horizontal = CognosSpacing.lg, vertical = CognosSpacing.md)) {
        Text("Memories", style = MaterialTheme.typography.titleMedium, color = MaterialTheme.colorScheme.onSurface)
        Text(
            "Pinned memory is packed into every chat. Facts are learned. Capture controls what gets learned.",
            style = MaterialTheme.typography.bodySmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        Spacer(Modifier.height(CognosSpacing.md))

        // Quiet segmented tabs (glass).
        GlassSurface(shape = SmoothShape(28f), alpha = 0.95f) {
            Row(
                modifier = Modifier.fillMaxWidth().padding(CognosSpacing.xs),
                horizontalArrangement = Arrangement.spacedBy(2.dp),
            ) {
                MemoriesTab.values().forEach { t ->
                    val selected = tab == t
                    Box(
                        modifier = Modifier
                            .weight(1f)
                            .clip(SmoothShape(24f))
                            .background(
                                if (selected) MaterialTheme.colorScheme.primaryContainer else Color.Transparent,
                                SmoothShape(24f),
                            )
                            .clickable { tab = t }
                            .padding(vertical = CognosSpacing.sm)
                            .semantics { contentDescription = "${t.name} tab" + if (selected) ", selected" else "" },
                        contentAlignment = Alignment.Center,
                    ) {
                        Text(
                            t.name,
                            style = MaterialTheme.typography.labelLarge,
                            color = if (selected) MaterialTheme.colorScheme.onPrimaryContainer else MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                    }
                }
            }
        }
        Spacer(Modifier.height(CognosSpacing.md))

        state.msg?.let { msg ->
            Text(msg, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            Spacer(Modifier.height(CognosSpacing.sm))
        }

        when {
            state.loading && state.blocks.isEmpty() -> LoadingState(modifier = Modifier.weight(1f).fillMaxWidth())
            state.error != null && state.blocks.isEmpty() && tab == MemoriesTab.Pinned -> ErrorState(
                title = "Memories unavailable",
                message = state.error ?: "Daemon unreachable.",
                onRetry = { vm.refreshAll() },
                modifier = Modifier.weight(1f).fillMaxWidth(),
            )
            else -> when (tab) {
                MemoriesTab.Pinned -> PinnedTab(state, vm, Modifier.weight(1f))
                MemoriesTab.Facts -> FactsTab(state, vm, Modifier.weight(1f))
                MemoriesTab.Timeline -> TimelineTab(state, vm, Modifier.weight(1f))
                MemoriesTab.Capture -> CaptureTab(state, vm, Modifier.weight(1f))
            }
        }
    }
}

@Composable
private fun PinnedTab(state: MemoriesState, vm: MemoriesViewModel, modifier: Modifier) {
    Column(modifier = modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(CognosSpacing.md)) {
        Text(
            "These three blocks (plus any you add) ride first in every prompt — 8% of the budget, truncations recorded in the trace, never silent.",
            style = MaterialTheme.typography.bodySmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        if (state.blocks.isEmpty()) {
            EmptyState(title = "No pinned blocks", message = "Blocks appear after the first save.", modifier = Modifier.fillMaxWidth())
        }
        state.blocks.forEach { block ->
            val name = block.name ?: return@forEach
            val draft = state.drafts[name] ?: (block.text ?: "")
            GlassSurface(shape = SmoothShape(20f), alpha = 0.97f, modifier = Modifier.fillMaxWidth()) {
                Column(modifier = Modifier.padding(CognosSpacing.lg), verticalArrangement = Arrangement.spacedBy(CognosSpacing.sm)) {
                    Text(block.title ?: name, style = MaterialTheme.typography.titleSmall, color = MaterialTheme.colorScheme.onSurface)
                    OutlinedTextField(
                        value = draft,
                        onValueChange = { vm.setDraft(name, it) },
                        placeholder = { Text("Write what cognos should always know here…") },
                        shape = SmoothShape(16f),
                        modifier = Modifier.fillMaxWidth().height(110.dp).semantics { contentDescription = "${block.title ?: name} editor" },
                    )
                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(CognosSpacing.sm)) {
                        Button(onClick = { vm.saveBlock(name) }, enabled = !state.busy) { Text("Save") }
                        Text(
                            "${draft.length}/2000",
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                    }
                }
            }
        }
    }
}

@Composable
private fun FactsTab(state: MemoriesState, vm: MemoriesViewModel, modifier: Modifier) {
    if (state.relations.isEmpty()) {
        EmptyState(
            title = "No facts yet",
            message = "Chat, ingest, or grant notification access and facts appear here. The full graph lives in the Memory deck.",
            modifier = modifier.fillMaxWidth(),
        )
        return
    }
    LazyColumn(modifier = modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(CognosSpacing.sm)) {
        items(state.relations, key = { "fact-${it.id}-${it.subject}-${it.predicate}" }) { rel ->
            GlassSurface(shape = SmoothShape(16f), alpha = 0.97f, modifier = Modifier.fillMaxWidth()) {
                Column(modifier = Modifier.padding(CognosSpacing.md), verticalArrangement = Arrangement.spacedBy(CognosSpacing.xs)) {
                    Text(
                        listOfNotNull(rel.subject, rel.predicate, rel.`object`).joinToString(" "),
                        style = MaterialTheme.typography.bodyMedium,
                        color = MaterialTheme.colorScheme.onSurface,
                        maxLines = 3,
                        overflow = TextOverflow.Ellipsis,
                    )
                    Text(
                        "confidence ${rel.confidence?.let { "%.2f".format(it) } ?: "?"} · ${rel.created_at ?: ""}",
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                    Row(horizontalArrangement = Arrangement.spacedBy(CognosSpacing.sm)) {
                        TextButton(onClick = { vm.pinFactToCore(rel, "active_project") }, enabled = !state.busy) {
                            Text("Pin to project")
                        }
                        TextButton(onClick = { vm.pinFactToCore(rel, "user_model") }, enabled = !state.busy) {
                            Text("Pin to about-you")
                        }
                        TextButton(onClick = { vm.forgetRelation(rel.id) }, enabled = !state.busy) {
                            Text("Forget", color = MaterialTheme.colorScheme.error)
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun TimelineTab(state: MemoriesState, vm: MemoriesViewModel, modifier: Modifier) {
    Column(modifier = modifier, verticalArrangement = Arrangement.spacedBy(CognosSpacing.md)) {
        Row(horizontalArrangement = Arrangement.spacedBy(CognosSpacing.sm)) {
            TextButton(onClick = { vm.loadTimeline(null) }) { Text("Recent") }
            TextButton(onClick = { vm.loadOnThisDay() }) { Text("On this day") }
            TextButton(onClick = { vm.refreshAll() }) { Text("Reload") }
        }
        Text(
            "Episodes and facts by day. “On this day” surfaces same-date memories from earlier years.",
            style = MaterialTheme.typography.bodySmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        if (state.timeline.isEmpty()) {
            EmptyState(title = "Nothing here yet", message = "Recent conversations will appear here.", modifier = Modifier.fillMaxWidth())
        } else {
            LazyColumn(modifier = Modifier.weight(1f).fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(CognosSpacing.xs)) {
                items(state.timeline, key = { "tl-$it" }) { line ->
                    Text(line, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurface, maxLines = 2, overflow = TextOverflow.Ellipsis)
                }
            }
        }
    }
}

@Composable
private fun CaptureTab(state: MemoriesState, vm: MemoriesViewModel, modifier: Modifier) {
    Column(modifier = modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(CognosSpacing.md)) {
        GlassSurface(shape = SmoothShape(20f), alpha = 0.97f, modifier = Modifier.fillMaxWidth()) {
            Column(modifier = Modifier.padding(CognosSpacing.lg), verticalArrangement = Arrangement.spacedBy(CognosSpacing.sm)) {
                Text(
                    when (state.capturePaused) {
                        true -> "Capture paused${state.captureUntil?.let { " until $it" } ?: ""}"
                        false -> "Capture on"
                        null -> "Capture state unknown"
                    },
                    style = MaterialTheme.typography.titleSmall,
                    color = MaterialTheme.colorScheme.onSurface,
                )
                Text(
                    "When capture is on, device notifications you allow become memories. Pausing stops that — chats and explicit saves still work.",
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
                Row(horizontalArrangement = Arrangement.spacedBy(CognosSpacing.sm)) {
                    Button(onClick = { vm.setCapture(true) }, enabled = !state.busy) { Text("Pause capture") }
                    androidx.compose.material3.OutlinedButton(onClick = { vm.setCapture(false) }, enabled = !state.busy) { Text("Resume") }
                }
            }
        }
        Text(
            "Counts and privacy details live in Today and the Memory deck — this tab only controls capture itself.",
            style = MaterialTheme.typography.bodySmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        Box(
            modifier = Modifier.fillMaxWidth().border(1.dp, MaterialTheme.colorScheme.outlineVariant, SmoothShape(16f))
                .padding(CognosSpacing.md),
        ) {
            Text(
                "Forget/Prune/Backfill semantics are unchanged and live in the Memory deck and Vault — not duplicated here.",
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
        }
    }
}
