package com.cognos.ui.memory

import android.app.Application
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.asPaddingValues
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBars
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.material3.Button
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TextField
import androidx.compose.material3.TextFieldDefaults
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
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
import com.cognos.ui.components.AmbientBackdrop
import com.cognos.ui.components.ConfirmDialog
import com.cognos.ui.components.ContentCard
import com.cognos.ui.components.EmptyState
import com.cognos.ui.components.ErrorState
import com.cognos.ui.components.GlassStrength
import com.cognos.ui.components.GlassToast
import com.cognos.ui.components.GroupCard
import com.cognos.ui.components.InlineNote
import com.cognos.ui.components.LoadingState
import com.cognos.ui.components.LocalContentTopInset
import com.cognos.ui.components.ProvideGlass
import com.cognos.ui.components.SectionLabel
import com.cognos.ui.components.Segmented
import com.cognos.ui.components.SegmentedTabs
import com.cognos.ui.components.SwitchRow
import com.cognos.ui.components.TagChip
import com.cognos.ui.components.glass
import com.cognos.ui.components.glassSource
import com.cognos.ui.components.relativeTime
import com.cognos.ui.components.rememberGlassState
import com.cognos.ui.theme.CognosColors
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

    fun clearMsg() = _state.update { it.copy(msg = null) }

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
 * Memories = what Cronos is pinned to know, what it learned, and when.
 * Pinned (core blocks) / Facts / Timeline / Capture. Every control maps 1:1 to an existing
 * daemon endpoint. Sticky glass tab control under the shell bar; content scrolls beneath it.
 */
@Composable
fun MemoriesScreen(modifier: Modifier = Modifier) {
    val vm: MemoriesViewModel = viewModel()
    val state by vm.state.collectAsState()
    val glass = rememberGlassState()
    val topInset = LocalContentTopInset.current
    val navBottom = WindowInsets.navigationBars.asPaddingValues().calculateBottomPadding()
    var tabIndex by rememberSaveable { mutableIntStateOf(0) }
    val tab = MemoriesTab.values()[tabIndex.coerceIn(0, MemoriesTab.values().size - 1)]
    var confirmForget by remember { mutableStateOf<Relation?>(null) }

    LaunchedEffect(tab) {
        if (tab == MemoriesTab.Timeline && state.timeline.isEmpty()) vm.loadTimeline(null)
    }

    val contentTop = topInset + 52.dp + 8.dp

    ProvideGlass(glass) {
        Box(modifier = modifier.fillMaxSize()) {
            Box(modifier = Modifier.fillMaxSize().glassSource(glass)) {
                AmbientBackdrop()
                when {
                    state.loading && state.blocks.isEmpty() ->
                        LoadingState(modifier = Modifier.padding(top = contentTop))
                    state.error != null && state.blocks.isEmpty() && tab == MemoriesTab.Pinned ->
                        ErrorState(
                            title = "Memories unavailable",
                            message = state.error ?: "Daemon unreachable.",
                            onRetry = { vm.refreshAll() },
                            modifier = Modifier.padding(top = contentTop),
                        )
                    else -> LazyColumn(
                        modifier = Modifier.fillMaxSize().imePadding(),
                        contentPadding = PaddingValues(start = 16.dp, end = 16.dp, top = contentTop, bottom = navBottom + 28.dp),
                        verticalArrangement = Arrangement.spacedBy(12.dp),
                    ) {
                        when (tab) {
                            MemoriesTab.Pinned -> pinnedItems(state, vm)
                            MemoriesTab.Facts -> factItems(state, vm, onForget = { confirmForget = it })
                            MemoriesTab.Timeline -> timelineItems(state, vm)
                            MemoriesTab.Capture -> captureItems(state, vm)
                        }
                    }
                }
            }

            Box(
                modifier = Modifier
                    .align(Alignment.TopCenter)
                    .padding(top = topInset + 4.dp, start = 16.dp, end = 16.dp)
                    .fillMaxWidth()
                    .glass(RoundedCornerShape(16.dp), GlassStrength.Chip)
                    .padding(2.dp),
            ) {
                SegmentedTabs(
                    labels = MemoriesTab.values().map { it.name },
                    badges = MemoriesTab.values().map { 0 },
                    selected = tabIndex,
                    onSelect = { tabIndex = it },
                )
            }

            GlassToast(state.msg, onDismiss = { vm.clearMsg() })
        }
    }

    confirmForget?.let { rel ->
        ConfirmDialog(
            title = "Forget this fact?",
            text = "“${listOfNotNull(rel.subject, rel.predicate, rel.`object`).joinToString(" ")}” will be removed from memory. This can't be undone from here.",
            confirm = "Forget",
            destructive = true,
            onConfirm = { confirmForget = null; vm.forgetRelation(rel.id) },
            onDismiss = { confirmForget = null },
        )
    }
}

// ---------------------------------------------------------------- tabs (LazyListScope)

private fun androidx.compose.foundation.lazy.LazyListScope.pinnedItems(state: MemoriesState, vm: MemoriesViewModel) {
    item(key = "pinned-intro") {
        Text(
            "These blocks ride first in every prompt: 8% of the budget, with truncations recorded in the trace and never silent.",
            style = MaterialTheme.typography.bodySmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
            modifier = Modifier.padding(horizontal = 4.dp),
        )
    }
    if (state.blocks.isEmpty()) {
        item(key = "pinned-empty") {
            EmptyState(title = "No pinned blocks", message = "Blocks appear after the first save.", modifier = Modifier.fillMaxWidth())
        }
    }
    items(state.blocks, key = { "block-" + (it.name ?: it.hashCode().toString()) }) { block ->
        val name = block.name ?: return@items
        val saved = block.text ?: ""
        val draft = state.drafts[name] ?: saved
        val dirty = draft != saved
        ContentCard {
            Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Text(block.title ?: name, style = MaterialTheme.typography.titleSmall, modifier = Modifier.weight(1f))
                    Text(
                        "${draft.length}/2000",
                        style = MaterialTheme.typography.labelSmall,
                        color = if (draft.length > 1800) CognosColors.Amber else MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
                TextField(
                    value = draft,
                    onValueChange = { vm.setDraft(name, it) },
                    placeholder = { Text("Write what Cronos should always know here…") },
                    shape = RoundedCornerShape(14.dp),
                    colors = TextFieldDefaults.colors(
                        focusedContainerColor = Color.White.copy(alpha = 0.06f),
                        unfocusedContainerColor = Color.White.copy(alpha = 0.06f),
                        focusedIndicatorColor = Color.Transparent,
                        unfocusedIndicatorColor = Color.Transparent,
                    ),
                    modifier = Modifier
                        .fillMaxWidth()
                        .heightIn(min = 110.dp)
                        .semantics { contentDescription = "${block.title ?: name} editor" },
                )
                AnimatedVisibility(visible = dirty) {
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        Text(
                            "Unsaved change",
                            style = MaterialTheme.typography.labelSmall,
                            color = CognosColors.Amber,
                            modifier = Modifier.weight(1f),
                        )
                        TextButton(onClick = { vm.setDraft(name, saved) }) { Text("Revert") }
                        Button(onClick = { vm.saveBlock(name) }, enabled = !state.busy) { Text("Save") }
                    }
                }
            }
        }
    }
}

private fun androidx.compose.foundation.lazy.LazyListScope.factItems(
    state: MemoriesState,
    vm: MemoriesViewModel,
    onForget: (Relation) -> Unit,
) {
    if (state.relations.isEmpty()) {
        item(key = "facts-empty") {
            EmptyState(
                title = "No facts yet",
                message = "Chat, ingest, or grant notification access and facts appear here. The full graph lives in Memory.",
                modifier = Modifier.fillMaxWidth(),
            )
        }
        return
    }
    item(key = "facts-count") { SectionLabel("Facts · ${state.relations.size}") }
    items(state.relations, key = { "fact-${it.id}-${it.subject}-${it.predicate}" }) { rel ->
        ContentCard {
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Text(rel.subject ?: "", style = MaterialTheme.typography.titleSmall, maxLines = 2, overflow = TextOverflow.Ellipsis)
                rel.predicate?.takeIf { it.isNotBlank() }?.let { TagChip(it) }
                rel.`object`?.takeIf { it.isNotBlank() }?.let {
                    Text(it, style = MaterialTheme.typography.bodyMedium, maxLines = 4, overflow = TextOverflow.Ellipsis)
                }
                Text(
                    "confidence ${rel.confidence?.let { "%.2f".format(it) } ?: "?"}" +
                        (relativeTime(rel.created_at).takeIf { it.isNotBlank() }?.let { " · $it" } ?: ""),
                    style = MaterialTheme.typography.labelSmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
                Row(horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                    TextButton(onClick = { vm.pinFactToCore(rel, "active_project") }, enabled = !state.busy) { Text("Pin to project") }
                    TextButton(onClick = { vm.pinFactToCore(rel, "user_model") }, enabled = !state.busy) { Text("Pin to about-you") }
                    TextButton(onClick = { onForget(rel) }, enabled = !state.busy) {
                        Text("Forget", color = MaterialTheme.colorScheme.error)
                    }
                }
            }
        }
    }
}

private fun androidx.compose.foundation.lazy.LazyListScope.timelineItems(state: MemoriesState, vm: MemoriesViewModel) {
    item(key = "timeline-controls") {
        var mode by rememberSaveable { mutableStateOf("recent") }
        Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
            Segmented(
                options = listOf("recent" to "Recent", "otd" to "On this day"),
                selected = mode,
                enabled = true,
                onSelect = { m ->
                    mode = m
                    if (m == "recent") vm.loadTimeline(null) else vm.loadOnThisDay()
                },
            )
            Text(
                "Episodes and facts by day. “On this day” surfaces same-date memories from earlier years.",
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
                modifier = Modifier.padding(horizontal = 4.dp),
            )
        }
    }
    if (state.timeline.isEmpty()) {
        item(key = "timeline-empty") {
            EmptyState(title = "Nothing here yet", message = "Recent conversations will appear here.", modifier = Modifier.fillMaxWidth())
        }
    } else {
        items(state.timeline, key = { "tl-$it" }) { line -> TimelineRow(line) }
    }
}

/** Lines arrive as "time · kind · preview"; split them back into a readable row. */
@Composable
private fun TimelineRow(line: String) {
    val parts = line.split(" · ")
    val whenText = parts.getOrNull(0)?.let { relativeTime(it).ifBlank { it.take(16) } } ?: ""
    val kind = if (parts.size >= 3) parts[1] else null
    val preview = if (parts.size >= 3) parts.drop(2).joinToString(" · ") else if (parts.size == 2) parts[1] else line
    Row(horizontalArrangement = Arrangement.spacedBy(12.dp), modifier = Modifier.fillMaxWidth()) {
        Column(horizontalAlignment = Alignment.CenterHorizontally) {
            Box(Modifier.padding(top = 6.dp).size(8.dp).clip(CircleShape).background(CognosColors.Accent))
            Box(Modifier.padding(top = 4.dp).size(width = 2.dp, height = 36.dp).clip(CircleShape).background(Color.White.copy(alpha = 0.10f)))
        }
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(3.dp)) {
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
                Text(whenText, style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                kind?.takeIf { it.isNotBlank() }?.let { TagChip(it) }
            }
            Text(preview, style = MaterialTheme.typography.bodyMedium, maxLines = 3, overflow = TextOverflow.Ellipsis)
        }
    }
}

private fun androidx.compose.foundation.lazy.LazyListScope.captureItems(state: MemoriesState, vm: MemoriesViewModel) {
    item(key = "capture-switch") {
        GroupCard {
            SwitchRow(
                title = "Capture notifications",
                subtitle = when (state.capturePaused) {
                    true -> "Paused" + (state.captureUntil?.let { " until $it" } ?: "")
                    false -> "On. Notifications you allow become memories."
                    null -> "State unknown. The daemon didn't answer."
                },
                checked = state.capturePaused == false,
                enabled = state.capturePaused != null && !state.busy,
                onChange = { on -> vm.setCapture(!on) },
            )
        }
    }
    item(key = "capture-note") {
        Text(
            "Pausing stops notification capture only. Chats and explicit saves keep working.",
            style = MaterialTheme.typography.bodySmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
            modifier = Modifier.padding(horizontal = 4.dp),
        )
    }
    item(key = "capture-hint") {
        InlineNote(
            "Counts and privacy details live in Today. Forget, prune and backfill live in Memory and Settings, not here.",
            isError = false,
        )
    }
}
