package com.cognos.ui.knowledge

import android.app.Application
import android.net.Uri
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.background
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
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.Add
import androidx.compose.material.icons.outlined.Delete
import androidx.compose.material.icons.outlined.Description
import androidx.compose.material.icons.outlined.Language
import androidx.compose.material.icons.outlined.Search
import androidx.compose.material3.Button
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.AndroidViewModel
import androidx.lifecycle.viewModelScope
import androidx.lifecycle.viewmodel.compose.viewModel
import com.cognos.CognosApp
import com.cognos.data.api.Cartridge
import com.cognos.data.api.DocumentInfo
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
import java.io.File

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
                    _state.update { it.copy(busy = false, msg = "Indexed “${r.title ?: file.name}” · ${r.chunks} chunks — searchable now.", addOpen = false) }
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
                    _state.update { it.copy(busy = false, msg = "Indexed · ${r.chunks} chunks — searchable now.", addOpen = false) }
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
                    _state.update { it.copy(busy = false, msg = "Indexed · ${r.chunks} chunks — searchable now.", addOpen = false) }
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
            _state.update { it.copy(searchHits = emptyList()) }
            return
        }
        viewModelScope.launch {
            runCatching { graph.api.search(q, limit = 8) }
                .onSuccess { resp ->
                    _state.update { s ->
                        s.copy(searchHits = resp.hits.map { h ->
                            (h.preview ?: h.text ?: "").take(180)
                        }.filter { it.isNotBlank() })
                    }
                }
                .onFailure { e -> _state.update { it.copy(msg = "Search failed: ${e.message}") } }
        }
    }
}

/**
 * Knowledge (RAG) panel — Claude-Projects grammar over the cognos vault:
 * upload/paste/URL → chunked + embedded by the daemon → searchable here
 * immediately. Documents are deletable; embedding mode is labelled
 * honestly (provider vectors vs hash fallback).
 */
@Composable
fun KnowledgeScreen(modifier: Modifier = Modifier) {
    val vm: KnowledgeViewModel = viewModel()
    val state by vm.state.collectAsState()
    val context = LocalContext.current
    var pasteTitle by remember { mutableStateOf("") }
    var pasteText by remember { mutableStateOf("") }
    var urlText by remember { mutableStateOf("") }
    var query by remember { mutableStateOf("") }
    var confirmDeleteId by remember { mutableStateOf<Long?>(null) }

    val filePicker = rememberLauncherForActivityResult(ActivityResultContracts.OpenDocument()) { uri: Uri? ->
        if (uri == null) return@rememberLauncherForActivityResult
        Thread {
            runCatching {
                val name = uri.lastPathSegment?.substringAfterLast('/') ?: "upload"
                val tmp = File(context.cacheDir, "ingest-${System.currentTimeMillis()}-$name")
                context.contentResolver.openInputStream(uri)?.use { input ->
                    tmp.outputStream().use { out -> input.copyTo(out) }
                }
                tmp.deleteOnExit()
                tmp to name
            }.onSuccess { (file, _) -> vm.ingestFile(file) }
                .onFailure { e -> vm.trySearch("__error__:${e.message}") }
        }.start()
    }

    Column(modifier = modifier.fillMaxSize().padding(horizontal = CognosSpacing.lg, vertical = CognosSpacing.md)) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Column(modifier = Modifier.weight(1f)) {
                Text("Knowledge", style = MaterialTheme.typography.titleMedium, color = MaterialTheme.colorScheme.onSurface)
                Text(
                    "Your vault, searchable by cognos in every chat.",
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
            }
            Box(
                modifier = Modifier
                    .clip(SmoothShape(24f))
                    .background(MaterialTheme.colorScheme.primaryContainer, SmoothShape(24f))
                    .clickable { vm.setAddOpen(!state.addOpen) }
                    .padding(horizontal = CognosSpacing.md, vertical = CognosSpacing.sm)
                    .semantics { contentDescription = "Add knowledge" },
            ) {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(CognosSpacing.xs)) {
                    Icon(Icons.Outlined.Add, contentDescription = null, tint = MaterialTheme.colorScheme.onPrimaryContainer, modifier = Modifier.size(18.dp))
                    Text("Add", style = MaterialTheme.typography.labelLarge, color = MaterialTheme.colorScheme.onPrimaryContainer)
                }
            }
        }
        Spacer(Modifier.height(CognosSpacing.md))

        state.msg?.let { msg ->
            Text(msg, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            Spacer(Modifier.height(CognosSpacing.sm))
        }

        when {
            state.loading && state.documents.isEmpty() -> LoadingState(modifier = Modifier.weight(1f).fillMaxWidth())
            state.error != null && state.documents.isEmpty() -> ErrorState(
                title = "Knowledge unavailable",
                message = state.error ?: "Daemon unreachable.",
                onRetry = { vm.refresh() },
                modifier = Modifier.weight(1f).fillMaxWidth(),
            )
            else -> {
                // Stats strip (honest embedding mode).
                GlassSurface(shape = SmoothShape(20f), alpha = 0.97f, modifier = Modifier.fillMaxWidth()) {
                    Column(modifier = Modifier.padding(CognosSpacing.md), verticalArrangement = Arrangement.spacedBy(CognosSpacing.xs)) {
                        Text(
                            "${state.documents.size} documents · ${state.documents.sumOf { it.chunk_count }} chunks",
                            style = MaterialTheme.typography.titleSmall,
                            color = MaterialTheme.colorScheme.onSurface,
                        )
                        Text(
                            listOfNotNull(state.embeddedPct, state.embeddingMode).joinToString(" · "),
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                        state.warning?.let { w ->
                            Text(w, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error)
                        }
                        TextButton(onClick = { vm.annRebuild() }, enabled = !state.busy) { Text("Rebuild ANN index") }
                    }
                }
                Spacer(Modifier.height(CognosSpacing.md))

                // Add surface (morphs from the + button; inline, no sheet).
                if (state.addOpen) {
                    GlassSurface(shape = SmoothShape(20f), alpha = 0.97f, modifier = Modifier.fillMaxWidth()) {
                        Column(modifier = Modifier.padding(CognosSpacing.lg), verticalArrangement = Arrangement.spacedBy(CognosSpacing.sm)) {
                            Text("Add to knowledge", style = MaterialTheme.typography.titleSmall, color = MaterialTheme.colorScheme.onSurface)
                            Text(
                                "Files are chunked (~800 tokens, overlapping), embedded, and searchable immediately. Duplicates are detected by content hash.",
                                style = MaterialTheme.typography.bodySmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                            )
                            Button(
                                onClick = { filePicker.launch(arrayOf("*/*")) },
                                enabled = !state.busy,
                                modifier = Modifier.fillMaxWidth(),
                            ) {
                                Icon(Icons.Outlined.Description, contentDescription = null, modifier = Modifier.size(18.dp))
                                Spacer(Modifier.size(CognosSpacing.sm))
                                Text("Upload a file")
                            }
                            OutlinedTextField(
                                value = pasteTitle, onValueChange = { pasteTitle = it },
                                label = { Text("Paste title (optional)") }, singleLine = true,
                                shape = SmoothShape(16f), modifier = Modifier.fillMaxWidth(),
                            )
                            OutlinedTextField(
                                value = pasteText, onValueChange = { pasteText = it },
                                label = { Text("Paste text to index") },
                                shape = SmoothShape(16f),
                                modifier = Modifier.fillMaxWidth().height(110.dp),
                            )
                            Button(
                                onClick = { vm.ingestText(pasteTitle, pasteText) },
                                enabled = !state.busy && pasteText.isNotBlank(),
                                modifier = Modifier.fillMaxWidth(),
                            ) { Text("Index pasted text") }
                            OutlinedTextField(
                                value = urlText, onValueChange = { urlText = it },
                                label = { Text("https://…") }, singleLine = true,
                                shape = SmoothShape(16f), modifier = Modifier.fillMaxWidth(),
                            )
                            Button(
                                onClick = { vm.ingestUrl(urlText) },
                                enabled = !state.busy && urlText.isNotBlank(),
                                modifier = Modifier.fillMaxWidth(),
                            ) {
                                Icon(Icons.Outlined.Language, contentDescription = null, modifier = Modifier.size(18.dp))
                                Spacer(Modifier.size(CognosSpacing.sm))
                                Text("Index URL")
                            }
                        }
                    }
                    Spacer(Modifier.height(CognosSpacing.md))
                }

                // Try-it search: proves the upload became retrievable.
                OutlinedTextField(
                    value = query,
                    onValueChange = { query = it; vm.trySearch(it) },
                    placeholder = { Text("Try searching your knowledge…") },
                    leadingIcon = { Icon(Icons.Outlined.Search, contentDescription = null) },
                    singleLine = true,
                    shape = SmoothShape(28f),
                    modifier = Modifier.fillMaxWidth().semantics { contentDescription = "Search knowledge" },
                )
                if (state.searchHits.isNotEmpty()) {
                    Spacer(Modifier.height(CognosSpacing.sm))
                    state.searchHits.take(4).forEach { hit ->
                        Text(
                            "• $hit",
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                            maxLines = 2,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.padding(vertical = 2.dp),
                        )
                    }
                }
                Spacer(Modifier.height(CognosSpacing.md))

                if (state.documents.isEmpty()) {
                    EmptyState(
                        title = "Vault is empty",
                        message = "Tap Add to index your first file, paste, or URL.",
                        modifier = Modifier.fillMaxWidth(),
                    )
                } else {
                    LazyColumn(modifier = Modifier.weight(1f).fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(CognosSpacing.sm)) {
                        items(state.documents, key = { "doc-${it.id}" }) { doc ->
                            GlassSurface(shape = SmoothShape(16f), alpha = 0.97f, modifier = Modifier.fillMaxWidth()) {
                                Row(
                                    modifier = Modifier.padding(CognosSpacing.md),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(CognosSpacing.md),
                                ) {
                                    Icon(
                                        Icons.Outlined.Description, contentDescription = null,
                                        tint = MaterialTheme.colorScheme.onSurfaceVariant, modifier = Modifier.size(22.dp),
                                    )
                                    Column(modifier = Modifier.weight(1f)) {
                                        Text(doc.title.ifBlank { "Untitled" }, style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurface, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                        Text(
                                            "${doc.source_type} · ${doc.chunk_count} chunks · ${doc.created_at.take(10)}",
                                            style = MaterialTheme.typography.bodySmall,
                                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                                        )
                                        if (confirmDeleteId == doc.id) {
                                            Row(horizontalArrangement = Arrangement.spacedBy(CognosSpacing.sm)) {
                                                TextButton(onClick = { vm.deleteDocument(doc.id); confirmDeleteId = null }) {
                                                    Text("Delete for sure", color = MaterialTheme.colorScheme.error)
                                                }
                                                TextButton(onClick = { confirmDeleteId = null }) { Text("Keep") }
                                            }
                                        }
                                    }
                                    IconButton(onClick = { confirmDeleteId = doc.id }, enabled = !state.busy) {
                                        Icon(Icons.Outlined.Delete, contentDescription = "Delete ${doc.title}", tint = MaterialTheme.colorScheme.error)
                                    }
                                }
                            }
                        }

                        if (state.cartridges.isNotEmpty()) {
                            item {
                                Spacer(Modifier.height(CognosSpacing.md))
                                Text("Cartridges", style = MaterialTheme.typography.titleSmall, color = MaterialTheme.colorScheme.onSurface)
                                Text(
                                    "Mounted read-only packs. Build new ones in Vault.",
                                    style = MaterialTheme.typography.bodySmall,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                                )
                            }
                            items(state.cartridges, key = { "cart-${it.id}" }) { cart ->
                                GlassSurface(shape = SmoothShape(16f), alpha = 0.97f, modifier = Modifier.fillMaxWidth()) {
                                    Row(
                                        modifier = Modifier.padding(CognosSpacing.md),
                                        verticalAlignment = Alignment.CenterVertically,
                                        horizontalArrangement = Arrangement.spacedBy(CognosSpacing.md),
                                    ) {
                                        Column(modifier = Modifier.weight(1f)) {
                                            Text(cart.title.ifBlank { cart.path }, style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurface, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                            Text("${cart.chunk_count} chunks · ${if (cart.enabled) "mounted" else "off"}", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                                        }
                                        TextButton(onClick = { vm.toggleCartridge(cart) }, enabled = !state.busy) {
                                            Text(if (cart.enabled) "Unmount" else "Mount")
                                        }
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}
