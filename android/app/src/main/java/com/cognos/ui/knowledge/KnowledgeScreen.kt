package com.cognos.ui.knowledge

import android.app.Application
import android.content.Context
import android.net.Uri
import android.provider.OpenableColumns
import androidx.activity.compose.BackHandler
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.ime
import androidx.compose.foundation.layout.navigationBars
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.union
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.Add
import androidx.compose.material.icons.outlined.ContentPaste
import androidx.compose.material.icons.outlined.Delete
import androidx.compose.material.icons.outlined.Description
import androidx.compose.material.icons.outlined.Language
import androidx.compose.material3.Button
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TextField
import androidx.compose.material3.TextFieldDefaults
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.AndroidViewModel
import androidx.lifecycle.viewModelScope
import androidx.lifecycle.viewmodel.compose.viewModel
import com.cognos.CognosApp
import com.cognos.data.api.Cartridge
import com.cognos.data.api.DocumentInfo
import com.cognos.ui.components.AmbientBackdrop
import com.cognos.ui.components.ConfirmDialog
import com.cognos.ui.components.ContentCard
import com.cognos.ui.components.EmptyState
import com.cognos.ui.components.ErrorState
import com.cognos.ui.components.GlassSearchField
import com.cognos.ui.components.GlassSheet
import com.cognos.ui.components.GlassToast
import com.cognos.ui.components.GroupCard
import com.cognos.ui.components.InlineNote
import com.cognos.ui.components.LoadingState
import com.cognos.ui.components.LocalContentTopInset
import com.cognos.ui.components.ProvideGlass
import com.cognos.ui.components.SectionLabel
import com.cognos.ui.components.Segmented
import com.cognos.ui.components.StatusPill
import com.cognos.ui.components.StatusTone
import com.cognos.ui.components.SwitchRow
import com.cognos.ui.components.glassSource
import com.cognos.ui.components.rememberGlassState
import com.cognos.ui.components.relativeTime
import com.cognos.ui.theme.CognosColors
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.io.File
import java.io.IOException

data class KnowledgeState(
    val loading: Boolean = true,
    val error: String? = null,
    val documents: List<DocumentInfo> = emptyList(),
    val cartridges: List<Cartridge> = emptyList(),
    val embeddedPct: String? = null,
    val embeddingMode: String? = null,
    val warning: String? = null,
    val msg: String? = null,
    val busy: Boolean = false,
    val addOpen: Boolean = false,
    val searchHits: List<String> = emptyList(),
    /** The (trimmed) query [searchHits] belong to; "" when no search is active. */
    val searchQuery: String = "",
    val searching: Boolean = false,
    /** Bumped on every successful ingest so the Add sheet can clear its drafts. */
    val ingestSeq: Int = 0,
)

class KnowledgeViewModel(application: Application) : AndroidViewModel(application) {
    private val graph = (application as? CognosApp)?.graph ?: com.cognos.AppGraph(application)
    private val _state = MutableStateFlow(KnowledgeState())
    val state: StateFlow<KnowledgeState> = _state.asStateFlow()

    init { refresh() }

    fun refresh() {
        viewModelScope.launch {
            _state.update { it.copy(loading = true, error = null) }
            val docs = runCatching { graph.api.documents() }.getOrNull()
            if (docs == null) {
                _state.update { it.copy(loading = false, error = "Knowledge unavailable — is the daemon running?") }
                return@launch
            }
            val emb = runCatching { graph.api.embeddingsStatus() }.getOrNull()
            val dbg = runCatching { graph.api.searchDebug() }.getOrNull()
            val carts = runCatching { graph.api.cartridges() }.getOrDefault(emptyList())
            val subscribed = runCatching { graph.api.stats() }.getOrNull()
            _state.update {
                it.copy(
                    loading = false,
                    documents = docs,
                    cartridges = carts,
                    embeddedPct = emb?.let { e ->
                        val total = e.total_chunks ?: 0
                        val done = e.embedded_chunks ?: 0
                        if (total > 0) "${(done * 100 / total)}% embedded ($done/$total chunks)" else "0 chunks yet"
                    },
                    embeddingMode = emb?.mode?.takeIf { m -> m.isNotBlank() }
                        ?: emb?.active_tag?.let { t -> "tag: $t" }
                        ?: subscribed?.embedding_model?.let { m -> "fallback: $m" },
                    warning = dbg?.warning,
                )
            }
        }
    }

    fun setAddOpen(v: Boolean) = _state.update { it.copy(addOpen = v) }

    fun ingestFile(file: File) {
        viewModelScope.launch {
            _state.update { it.copy(busy = true, msg = "Indexing ${file.name}…") }
            runCatching { graph.api.ingestFile(file) }
                .onSuccess { r ->
                    _state.update { it.copy(busy = false, msg = "Indexed “${r.title ?: file.name}” · ${r.chunks} chunks — searchable now.", addOpen = false, ingestSeq = it.ingestSeq + 1) }
                    refresh()
                }
                .onFailure { e ->
                    _state.update { it.copy(busy = false, msg = "Ingest failed: ${e.message}") }
                }
        }
    }

    fun ingestText(title: String, text: String) {
        if (text.isBlank()) return
        viewModelScope.launch {
            _state.update { it.copy(busy = true, msg = "Indexing…") }
            runCatching { graph.api.ingestText(title.ifBlank { "paste" }, text) }
                .onSuccess { r ->
                    _state.update { it.copy(busy = false, msg = "Indexed · ${r.chunks} chunks — searchable now.", addOpen = false, ingestSeq = it.ingestSeq + 1) }
                    refresh()
                }
                .onFailure { e -> _state.update { it.copy(busy = false, msg = "Ingest failed: ${e.message}") } }
        }
    }

    fun ingestUrl(url: String) {
        if (url.isBlank()) return
        viewModelScope.launch {
            _state.update { it.copy(busy = true, msg = "Fetching $url…") }
            runCatching { graph.api.ingestUrl(url) }
                .onSuccess { r ->
                    _state.update { it.copy(busy = false, msg = "Indexed · ${r.chunks} chunks — searchable now.", addOpen = false, ingestSeq = it.ingestSeq + 1) }
                    refresh()
                }
                .onFailure { e -> _state.update { it.copy(busy = false, msg = "Ingest failed: ${e.message}") } }
        }
    }

    fun deleteDocument(id: Long) {
        viewModelScope.launch {
            _state.update { it.copy(busy = true, msg = null) }
            runCatching { graph.api.deleteDocument(id) }
                .onSuccess { r ->
                    _state.update {
                        it.copy(
                            busy = false,
                            documents = it.documents.filter { d -> d.id != id },
                            msg = "Deleted ${r.deleted_chunks} chunks. ${r.ann_rebuild_hint ?: ""}".trim(),
                        )
                    }
                }
                .onFailure { e -> _state.update { it.copy(busy = false, msg = "Delete failed: ${e.message}") } }
        }
    }

    fun annRebuild() {
        viewModelScope.launch {
            _state.update { it.copy(busy = true, msg = "Rebuilding ANN index…") }
            runCatching { graph.api.annRebuild() }
                .onSuccess { _state.update { it.copy(busy = false, msg = "ANN index rebuilt.") }; refresh() }
                .onFailure { e -> _state.update { it.copy(busy = false, msg = "ANN rebuild failed: ${e.message}") } }
        }
    }

    fun toggleCartridge(cart: Cartridge) {
        viewModelScope.launch {
            _state.update { it.copy(busy = true, msg = null) }
            runCatching { graph.api.toggleCartridge(cart.id, !cart.enabled) }
                .onSuccess {
                    _state.update { s ->
                        s.copy(
                            busy = false,
                            cartridges = s.cartridges.map { c -> if (c.id == cart.id) c.copy(enabled = !cart.enabled) else c },
                        )
                    }
                }
                .onFailure { e -> _state.update { it.copy(busy = false, msg = "Cartridge toggle failed: ${e.message}") } }
        }
    }

    fun trySearch(query: String) {
        val q = query.trim()
        if (q.isBlank()) {
            _state.update { it.copy(searchHits = emptyList(), searchQuery = "", searching = false) }
            return
        }
        _state.update { it.copy(searchQuery = q, searching = true) }
        viewModelScope.launch {
            runCatching { graph.api.search(q, limit = 8) }
                .onSuccess { resp ->
                    _state.update { s ->
                        if (s.searchQuery != q) s // a newer query superseded this one
                        else s.copy(
                            searching = false,
                            searchHits = resp.hits.map { h -> (h.preview ?: h.text ?: "").take(280) }.filter { it.isNotBlank() },
                        )
                    }
                }
                .onFailure { e ->
                    _state.update { s ->
                        if (s.searchQuery != q) s else s.copy(searching = false, searchHits = emptyList(), msg = "Search failed: ${e.message}")
                    }
                }
        }
    }

    /** Surfaces a client-side message (e.g. a file that couldn't be read) as a toast. */
    fun report(message: String) = _state.update { it.copy(msg = message) }

    fun clearMsg() = _state.update { it.copy(msg = null) }
}

/**
 * Knowledge (route `knowledge`): documents the daemon chunks + embeds so Cronos can search them in
 * every chat. Edge-to-edge: cards scroll under the shell's glass bar; a glass capsule at the bottom
 * holds search + a blue Add button that opens a glass sheet (File | Paste | URL).
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun KnowledgeScreen(modifier: Modifier = Modifier) {
    val vm: KnowledgeViewModel = viewModel()
    val state by vm.state.collectAsState()
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val density = LocalDensity.current
    val glass = rememberGlassState()
    val topInset = LocalContentTopInset.current

    var bottomH by remember { mutableStateOf(0.dp) }
    var query by rememberSaveable { mutableStateOf("") }
    var addTab by rememberSaveable { mutableStateOf("file") }
    var pasteTitle by rememberSaveable { mutableStateOf("") }
    var pasteText by rememberSaveable { mutableStateOf("") }
    var urlText by rememberSaveable { mutableStateOf("") }
    var confirmDelete by remember { mutableStateOf<DocumentInfo?>(null) }
    var confirmRebuild by remember { mutableStateOf(false) }

    // Debounced "try it" search (also restores the list when cleared).
    LaunchedEffect(query) {
        if (query.isNotBlank()) delay(300)
        vm.trySearch(query)
    }
    // Clear the Add drafts only after a successful ingest (failures keep what was typed).
    LaunchedEffect(state.ingestSeq) {
        if (state.ingestSeq > 0) { pasteTitle = ""; pasteText = ""; urlText = "" }
    }
    BackHandler(enabled = state.addOpen) { vm.setAddOpen(false) }

    val filePicker = rememberLauncherForActivityResult(ActivityResultContracts.OpenDocument()) { uri: Uri? ->
        if (uri == null) return@rememberLauncherForActivityResult
        scope.launch {
            withContext(Dispatchers.IO) { runCatching { copyToCache(context, uri) } }
                .onSuccess { vm.ingestFile(it) }
                .onFailure { vm.report("Couldn't read that file: ${it.message ?: "unreadable"}") }
        }
    }

    ProvideGlass(glass) {
        Box(modifier = modifier.fillMaxSize()) {
            Box(modifier = Modifier.fillMaxSize().glassSource(glass)) {
                AmbientBackdrop()
                when {
                    state.loading && state.documents.isEmpty() ->
                        LoadingState(modifier = Modifier.padding(top = topInset))
                    state.error != null && state.documents.isEmpty() -> ErrorState(
                        title = "Knowledge unavailable",
                        message = state.error ?: "Daemon unreachable.",
                        onRetry = { vm.refresh() },
                        modifier = Modifier.padding(top = topInset),
                    )
                    else -> PullToRefreshBox(
                        isRefreshing = state.loading,
                        onRefresh = { vm.refresh() },
                        modifier = Modifier.fillMaxSize(),
                    ) {
                        KnowledgeList(
                            state = state,
                            query = query,
                            topInset = topInset,
                            bottomInset = bottomH,
                            onDelete = { confirmDelete = it },
                            onRebuild = { confirmRebuild = true },
                            onToggleCartridge = { vm.toggleCartridge(it) },
                        )
                    }
                }
            }

            // Bottom glass capsule: search + Add. Measured so content/toast clear it.
            Row(
                modifier = Modifier
                    .align(Alignment.BottomCenter)
                    .fillMaxWidth()
                    .onSizeChanged { bottomH = with(density) { it.height.toDp() } }
                    .windowInsetsPadding(WindowInsets.ime.union(WindowInsets.navigationBars))
                    .padding(horizontal = 16.dp, vertical = 10.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(10.dp),
            ) {
                GlassSearchField(
                    value = query,
                    onValueChange = { query = it },
                    placeholder = "Search your knowledge",
                    modifier = Modifier.weight(1f),
                )
                Box(
                    modifier = Modifier
                        .size(52.dp)
                        .clip(CircleShape)
                        .background(CognosColors.Accent)
                        .clickable(role = Role.Button) { vm.setAddOpen(true) }
                        .semantics { contentDescription = "Add knowledge" },
                    contentAlignment = Alignment.Center,
                ) { Icon(Icons.Outlined.Add, contentDescription = null, tint = Color.White) }
            }

            GlassSheet(visible = state.addOpen, onDismiss = { vm.setAddOpen(false) }, maxHeight = 600.dp) {
                AddSheet(
                    state = state,
                    tab = addTab,
                    onTab = { addTab = it },
                    pasteTitle = pasteTitle, onPasteTitle = { pasteTitle = it },
                    pasteText = pasteText, onPasteText = { pasteText = it },
                    urlText = urlText, onUrlText = { urlText = it },
                    onPickFile = { filePicker.launch(arrayOf("*/*")) },
                    onIndexText = { vm.ingestText(pasteTitle, pasteText) },
                    onIndexUrl = { vm.ingestUrl(urlText.trim()) },
                )
            }

            Box(Modifier.fillMaxSize().padding(bottom = bottomH)) {
                GlassToast(state.msg, onDismiss = { vm.clearMsg() }, respectInsets = false)
            }
        }
    }

    confirmDelete?.let { doc ->
        ConfirmDialog(
            title = "Delete this document?",
            text = "“${doc.title.ifBlank { "Untitled" }}” and its ${doc.chunk_count} chunks will be removed from search. This can't be undone.",
            confirm = "Delete",
            destructive = true,
            onConfirm = { vm.deleteDocument(doc.id); confirmDelete = null },
            onDismiss = { confirmDelete = null },
        )
    }
    if (confirmRebuild) {
        ConfirmDialog(
            title = "Rebuild the search index?",
            text = "Cronos rebuilds its approximate-search index from the chunks it already stores. Search may be slower while it runs. Nothing is deleted.",
            confirm = "Rebuild",
            destructive = false,
            onConfirm = { confirmRebuild = false; vm.annRebuild() },
            onDismiss = { confirmRebuild = false },
        )
    }
}

@Composable
private fun KnowledgeList(
    state: KnowledgeState,
    query: String,
    topInset: androidx.compose.ui.unit.Dp,
    bottomInset: androidx.compose.ui.unit.Dp,
    onDelete: (DocumentInfo) -> Unit,
    onRebuild: () -> Unit,
    onToggleCartridge: (Cartridge) -> Unit,
) {
    val searching = query.isNotBlank()
    if (!searching && state.documents.isEmpty() && state.cartridges.isEmpty()) {
        EmptyState(
            title = "Nothing here yet",
            message = "Tap + to index a file, some pasted text, or a web page. Cronos can then search it in every chat.",
            modifier = Modifier.padding(top = topInset, bottom = bottomInset),
        )
        return
    }
    LazyColumn(
        modifier = Modifier.fillMaxSize(),
        contentPadding = androidx.compose.foundation.layout.PaddingValues(
            start = 16.dp, end = 16.dp, top = topInset + 8.dp, bottom = bottomInset + 16.dp,
        ),
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        if (state.busy) {
            item(key = "busy") { LinearProgressIndicator(modifier = Modifier.fillMaxWidth().clip(CircleShape)) }
        }
        if (searching) {
            item(key = "results-label") { SectionLabel("Search results") }
            when {
                state.searching && state.searchHits.isEmpty() ->
                    item(key = "searching") { InlineNote("Searching…", isError = false) }
                state.searchHits.isEmpty() ->
                    item(key = "no-hits") { InlineNote("No matches for “${query.trim()}”.", isError = false) }
                else -> items(state.searchHits.size, key = { "hit-$it" }) { i ->
                    ContentCard {
                        Text(
                            state.searchHits[i],
                            style = MaterialTheme.typography.bodyMedium,
                            color = MaterialTheme.colorScheme.onSurface,
                            maxLines = 5,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                }
            }
            return@LazyColumn
        }

        item(key = "stats") { StatsCard(state, onRebuild) }

        if (state.documents.isNotEmpty()) {
            item(key = "docs-label") { SectionLabel("Documents · ${state.documents.size}") }
            items(state.documents, key = { "doc-${it.id}" }) { doc ->
                DocCard(doc, busy = state.busy, onDelete = { onDelete(doc) })
            }
        }

        if (state.cartridges.isNotEmpty()) {
            item(key = "cart-label") { SectionLabel("Cartridges") }
            item(key = "cart-note") {
                Text(
                    "Read-only packs. Mounted ones are searchable in chat.",
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                    modifier = Modifier.padding(horizontal = 4.dp),
                )
            }
            item(key = "cart-group") {
                GroupCard {
                    state.cartridges.forEach { cart ->
                        SwitchRow(
                            title = cart.title.ifBlank { cart.path },
                            subtitle = "${cart.chunk_count} chunks · ${if (cart.enabled) "mounted" else "off"}",
                            checked = cart.enabled,
                            enabled = !state.busy,
                            onChange = { onToggleCartridge(cart) },
                        )
                    }
                }
            }
        }
    }
}

@Composable
private fun StatsCard(state: KnowledgeState, onRebuild: () -> Unit) {
    ContentCard {
        Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
            Text(
                "${state.documents.size} documents · ${state.documents.sumOf { it.chunk_count }} chunks",
                style = MaterialTheme.typography.titleSmall,
            )
            val line = listOfNotNull(state.embeddedPct, state.embeddingMode).joinToString(" · ")
            if (line.isNotBlank()) {
                Text(line, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
            state.warning?.takeIf { it.isNotBlank() }?.let { w ->
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.Top) {
                    StatusPill(StatusTone.Waiting, "Heads up")
                    Text(w, style = MaterialTheme.typography.bodySmall, color = CognosColors.Amber, modifier = Modifier.weight(1f))
                }
            }
            TextButton(onClick = onRebuild, enabled = !state.busy) { Text("Rebuild search index") }
        }
    }
}

@Composable
private fun DocCard(doc: DocumentInfo, busy: Boolean, onDelete: () -> Unit) {
    val (icon, tile, label) = when (doc.source_type.lowercase()) {
        "url", "web", "rss" -> Triple(Icons.Outlined.Language, Color(0xFF3AA6B9), "Web page")
        "paste", "text", "note" -> Triple(Icons.Outlined.ContentPaste, Color(0xFF7A8699), "Pasted text")
        "file", "upload" -> Triple(Icons.Outlined.Description, Color(0xFF5E7CE2), "File")
        else -> Triple(Icons.Outlined.Description, Color(0xFF5E7CE2), doc.source_type.replaceFirstChar { it.uppercase() }.ifBlank { "Document" })
    }
    val title = doc.title.ifBlank { "Untitled" }
    ContentCard {
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
            Box(
                modifier = Modifier.size(34.dp).clip(RoundedCornerShape(9.dp)).background(tile),
                contentAlignment = Alignment.Center,
            ) { Icon(icon, contentDescription = null, tint = Color.White, modifier = Modifier.size(20.dp)) }
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Text(title, style = MaterialTheme.typography.bodyLarge, maxLines = 2, overflow = TextOverflow.Ellipsis)
                Text(
                    "$label · ${doc.chunk_count} chunks · ${relativeTime(doc.created_at)}",
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
                if (doc.source_uri.isNotBlank() && label == "Web page") {
                    Text(
                        doc.source_uri,
                        style = MaterialTheme.typography.labelSmall,
                        fontFamily = FontFamily.Monospace,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }
            IconButton(onClick = onDelete, enabled = !busy) {
                Icon(Icons.Outlined.Delete, contentDescription = "Delete $title", tint = CognosColors.ErrorRed)
            }
        }
    }
}

@Composable
private fun AddSheet(
    state: KnowledgeState,
    tab: String,
    onTab: (String) -> Unit,
    pasteTitle: String, onPasteTitle: (String) -> Unit,
    pasteText: String, onPasteText: (String) -> Unit,
    urlText: String, onUrlText: (String) -> Unit,
    onPickFile: () -> Unit,
    onIndexText: () -> Unit,
    onIndexUrl: () -> Unit,
) {
    Column(
        modifier = Modifier
            .fillMaxWidth()
            .verticalScroll(rememberScrollState())
            .windowInsetsPadding(WindowInsets.ime.union(WindowInsets.navigationBars)),
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        Text("Add to knowledge", style = MaterialTheme.typography.titleMedium)
        Segmented(
            options = listOf("file" to "File", "paste" to "Paste", "url" to "URL"),
            selected = tab,
            enabled = !state.busy,
            onSelect = onTab,
        )
        if (state.busy) {
            LinearProgressIndicator(modifier = Modifier.fillMaxWidth().clip(CircleShape))
            state.msg?.let {
                Text(it, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
        }
        when (tab) {
            "paste" -> {
                SheetField(pasteTitle, onPasteTitle, "Title (optional)", singleLine = true)
                SheetField(pasteText, onPasteText, "Text to index", singleLine = false)
                Button(
                    onClick = onIndexText,
                    enabled = !state.busy && pasteText.isNotBlank(),
                    modifier = Modifier.fillMaxWidth(),
                ) { Text("Index text") }
            }
            "url" -> {
                SheetField(
                    urlText, onUrlText, "https://…", singleLine = true,
                    keyboard = KeyboardType.Uri, ime = ImeAction.Go,
                    onGo = { if (!state.busy && urlText.isNotBlank()) onIndexUrl() },
                )
                Button(
                    onClick = onIndexUrl,
                    enabled = !state.busy && urlText.isNotBlank(),
                    modifier = Modifier.fillMaxWidth(),
                ) { Text("Index page") }
            }
            else -> {
                Text(
                    "Pick a text, PDF or document file from your phone. It's copied, chunked and embedded on this device.",
                    style = MaterialTheme.typography.bodyMedium,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
                Button(onClick = onPickFile, enabled = !state.busy, modifier = Modifier.fillMaxWidth()) {
                    Text("Choose file…")
                }
            }
        }
        Text(
            "Chunks are ~800 tokens, overlapping, and searchable right away. Duplicates are detected by content hash.",
            style = MaterialTheme.typography.bodySmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
    }
}

@Composable
private fun SheetField(
    value: String,
    onValueChange: (String) -> Unit,
    label: String,
    singleLine: Boolean,
    keyboard: KeyboardType = KeyboardType.Text,
    ime: ImeAction = ImeAction.Default,
    onGo: () -> Unit = {},
) {
    TextField(
        value = value,
        onValueChange = onValueChange,
        singleLine = singleLine,
        minLines = if (singleLine) 1 else 4,
        maxLines = if (singleLine) 1 else 8,
        placeholder = { Text(label) },
        keyboardOptions = KeyboardOptions(keyboardType = keyboard, imeAction = if (singleLine && ime == ImeAction.Default) ImeAction.Next else ime),
        keyboardActions = KeyboardActions(onGo = { onGo() }),
        shape = RoundedCornerShape(14.dp),
        colors = TextFieldDefaults.colors(
            focusedContainerColor = Color.White.copy(alpha = 0.07f),
            unfocusedContainerColor = Color.White.copy(alpha = 0.07f),
            focusedIndicatorColor = Color.Transparent,
            unfocusedIndicatorColor = Color.Transparent,
        ),
        modifier = Modifier.fillMaxWidth().semantics { contentDescription = label },
    )
}

/**
 * Copies the picked document into the cache under its real display name (so the daemon titles it
 * "report.pdf", not "ingest-1734-…"), inside a per-ingest folder to avoid name clashes.
 */
private fun copyToCache(context: Context, uri: Uri): File {
    val display = runCatching {
        context.contentResolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null)?.use { c ->
            if (c.moveToFirst()) c.getString(0) else null
        }
    }.getOrNull() ?: uri.lastPathSegment?.substringAfterLast('/') ?: "upload"
    val safe = display.replace(Regex("[\\\\/:*?\"<>|\\u0000-\\u001f]"), "_").take(120).ifBlank { "upload" }
    val dir = File(context.cacheDir, "ingest-${System.currentTimeMillis()}").also { it.mkdirs() }
    val out = File(dir, safe)
    val input = context.contentResolver.openInputStream(uri) ?: throw IOException("the file couldn't be opened")
    input.use { src -> out.outputStream().use { dst -> src.copyTo(dst) } }
    out.deleteOnExit()
    dir.deleteOnExit()
    return out
}
