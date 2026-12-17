package com.cognos.ui.memory

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.gestures.detectTransformGestures
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.ime
import androidx.compose.foundation.layout.navigationBars
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.union
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.Pin
import androidx.compose.material3.Button
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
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
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.drawText
import androidx.compose.ui.text.rememberTextMeasurer
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.lifecycle.viewmodel.compose.viewModel
import com.cognos.data.api.Relation
import com.cognos.ui.components.AmbientBackdrop
import com.cognos.ui.components.ConfirmDialog
import com.cognos.ui.components.ContentCard
import com.cognos.ui.components.EmptyState
import com.cognos.ui.components.ErrorState
import com.cognos.ui.components.GlassSearchField
import com.cognos.ui.components.GlassSheet
import com.cognos.ui.components.GlassStrength
import com.cognos.ui.components.GlassToast
import com.cognos.ui.components.LoadingState
import com.cognos.ui.components.LocalContentTopInset
import com.cognos.ui.components.ProvideGlass
import com.cognos.ui.components.SectionLabel
import com.cognos.ui.components.SegmentedTabs
import com.cognos.ui.components.TagChip
import com.cognos.ui.components.glass
import com.cognos.ui.components.glassSource
import com.cognos.ui.components.rememberGlassState
import com.cognos.ui.theme.CognosColors
import kotlinx.coroutines.delay
import kotlin.math.cos
import kotlin.math.sin

/**
 * Memory: "what Cronos knows". Two views of the same facts:
 *  - Facts: cards (the semantic list; TalkBack reads this),
 *  - Graph: pan/zoom canvas, tap a node to see its facts.
 * Search is a glass capsule at the bottom (thumb reach), debounced.
 * Pin/Forget are offered only on real facts, never on search hits (their ids are chunk ids).
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun MemoryScreen(modifier: Modifier = Modifier) {
    val vm: MemoryViewModel = viewModel()
    val state by vm.state.collectAsState()
    val glass = rememberGlassState()
    val density = LocalDensity.current
    val topInset = LocalContentTopInset.current

    var query by rememberSaveable { mutableStateOf("") }
    var tab by rememberSaveable { mutableIntStateOf(0) }
    var selected by remember { mutableStateOf<Relation?>(null) }
    var shownRel by remember { mutableStateOf<Relation?>(null) }
    var selectedNode by remember { mutableStateOf<String?>(null) }
    var shownNode by remember { mutableStateOf<String?>(null) }
    var confirmForget by remember { mutableStateOf<Relation?>(null) }
    var bottomH by remember { mutableStateOf(0.dp) }
    var searched by remember { mutableStateOf(false) }

    LaunchedEffect(selected) { if (selected != null) shownRel = selected }
    LaunchedEffect(selectedNode) { if (selectedNode != null) shownNode = selectedNode }

    // Debounced search; clearing the box restores the full list once.
    LaunchedEffect(query) {
        if (query.isNotBlank()) {
            delay(300)
            searched = true
            vm.search(query)
        } else if (searched) {
            searched = false
            vm.refresh()
        }
    }

    val tabsHeight = 52.dp
    val contentTop = topInset + tabsHeight + 8.dp
    val isSearch = query.isNotBlank()

    ProvideGlass(glass) {
        Box(modifier = modifier.fillMaxSize()) {
            Box(modifier = Modifier.fillMaxSize().glassSource(glass)) {
                AmbientBackdrop()
                when {
                    state.loading && state.relations.isEmpty() ->
                        LoadingState(modifier = Modifier.padding(top = contentTop))
                    state.error != null && state.relations.isEmpty() ->
                        ErrorState(
                            title = "Memory unavailable",
                            message = state.error ?: "Daemon unreachable.",
                            onRetry = { vm.refresh() },
                            modifier = Modifier.padding(top = contentTop),
                        )
                    state.relations.isEmpty() ->
                        EmptyState(
                            title = if (isSearch) "Nothing matches" else "No facts yet",
                            message = if (isSearch) "Try different words." else "Chat, ingest, or grant notification access and facts appear here.",
                            modifier = Modifier.padding(top = contentTop),
                        )
                    tab == 0 -> PullToRefreshBox(
                        isRefreshing = state.loading,
                        onRefresh = { vm.refresh() },
                        modifier = Modifier.fillMaxSize(),
                    ) {
                        LazyColumn(
                            modifier = Modifier.fillMaxSize(),
                            contentPadding = PaddingValues(
                                start = 16.dp, end = 16.dp,
                                top = contentTop, bottom = bottomH + 16.dp,
                            ),
                            verticalArrangement = Arrangement.spacedBy(10.dp),
                        ) {
                            item(key = "count") {
                                SectionLabel(
                                    (if (isSearch) "Results · " else "Facts · ") + state.relations.size,
                                )
                            }
                            items(state.relations, key = { "f-${it.id}-${it.subject}-${it.predicate}" }) { rel ->
                                FactCard(rel = rel, onOpen = { selected = rel })
                            }
                        }
                    }
                    else -> Box(
                        modifier = Modifier
                            .fillMaxSize()
                            .padding(top = contentTop, bottom = bottomH),
                    ) {
                        MemoryGraph(
                            relations = state.relations,
                            onNode = { selectedNode = it },
                            modifier = Modifier.fillMaxSize(),
                        )
                        Text(
                            "Drag to pan · pinch to zoom · tap a node. The Facts view has everything in readable form.",
                            style = MaterialTheme.typography.labelSmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                            modifier = Modifier.align(Alignment.BottomCenter).padding(horizontal = 24.dp, vertical = 8.dp),
                        )
                    }
                }
            }

            // sticky glass segmented control under the shell bar
            Box(
                modifier = Modifier
                    .align(Alignment.TopCenter)
                    .padding(top = topInset + 4.dp, start = 16.dp, end = 16.dp)
                    .fillMaxWidth()
                    .glass(RoundedCornerShape(16.dp), GlassStrength.Chip)
                    .padding(2.dp),
            ) {
                SegmentedTabs(
                    labels = listOf("Facts", "Graph"),
                    badges = listOf(0, 0),
                    selected = tab,
                    onSelect = { tab = it },
                )
            }

            // bottom: search capsule
            Column(
                modifier = Modifier
                    .align(Alignment.BottomCenter)
                    .fillMaxWidth()
                    .onSizeChanged { bottomH = with(density) { it.height.toDp() } }
                    .windowInsetsPadding(WindowInsets.ime.union(WindowInsets.navigationBars)),
            ) {
                GlassSearchField(
                    value = query,
                    onValueChange = { query = it },
                    placeholder = "Search memory…",
                    modifier = Modifier.padding(horizontal = 12.dp, vertical = 8.dp),
                )
            }

            GlassSheet(visible = selected != null, onDismiss = { selected = null }, maxHeight = 620.dp) {
                shownRel?.let { rel ->
                    RelationDetail(
                        rel = rel,
                        canAct = rel.provenance?.startsWith("search: ") != true,
                        busy = state.busy,
                        onPin = { block -> vm.pin(rel, block) },
                        onForget = { confirmForget = rel },
                    )
                }
            }
            GlassSheet(visible = selectedNode != null, onDismiss = { selectedNode = null }, maxHeight = 560.dp) {
                shownNode?.let { label ->
                    NodeDetail(
                        label = label,
                        facts = state.relations.filter { it.subject == label || it.`object` == label },
                        onOpen = { rel -> selectedNode = null; selected = rel },
                    )
                }
            }
            GlassToast(state.msg, onDismiss = { vm.clearMsg() })
        }
    }

    confirmForget?.let { rel ->
        ConfirmDialog(
            title = "Forget this fact?",
            text = "“${factText(rel)}” will be removed from memory. This can't be undone from here.",
            confirm = "Forget",
            destructive = true,
            onConfirm = { confirmForget = null; selected = null; vm.forget(rel) },
            onDismiss = { confirmForget = null },
        )
    }
}

private fun factText(rel: Relation): String =
    listOfNotNull(rel.subject, rel.predicate, rel.`object`).joinToString(" ")

@Composable
private fun FactCard(rel: Relation, onOpen: () -> Unit) {
    ContentCard(
        onClick = onOpen,
        modifier = Modifier.semantics { contentDescription = factText(rel) },
    ) {
        Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Text(
                    rel.subject ?: "",
                    style = MaterialTheme.typography.titleSmall,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f),
                )
                if (rel.pinned == true) {
                    Icon(
                        Icons.Outlined.Pin,
                        contentDescription = "Pinned",
                        tint = CognosColors.Accent,
                        modifier = Modifier.size(18.dp),
                    )
                }
            }
            rel.predicate?.takeIf { it.isNotBlank() }?.let { TagChip(it) }
            rel.`object`?.takeIf { it.isNotBlank() }?.let {
                Text(it, style = MaterialTheme.typography.bodyMedium, maxLines = 4, overflow = TextOverflow.Ellipsis)
            }
            val meta = mutableListOf<String>()
            rel.confidence?.let { meta += "conf %.2f".format(it) }
            rel.effective_salience?.let { meta += "salience %.2f".format(it) }
            rel.provenance?.takeIf { it.isNotBlank() }?.let { meta += it }
            rel.valid_from?.takeIf { it.isNotBlank() }?.let { meta += "since ${it.take(10)}" }
            if (meta.isNotEmpty()) {
                Text(
                    meta.joinToString(" · "),
                    style = MaterialTheme.typography.labelSmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                )
            }
        }
    }
}

@Composable
private fun RelationDetail(
    rel: Relation,
    canAct: Boolean,
    busy: Boolean,
    onPin: (String) -> Unit,
    onForget: () -> Unit,
) {
    Column(
        modifier = Modifier.fillMaxWidth().verticalScroll(rememberScrollState()),
        verticalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        Text(factText(rel), style = MaterialTheme.typography.titleLarge)
        Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
            DetailRow("Confidence", rel.confidence?.toString() ?: "—")
            DetailRow("Salience", rel.salience?.toString() ?: "—")
            DetailRow("Effective salience", rel.effective_salience?.toString() ?: "—")
            DetailRow("Pinned", if (rel.pinned == true) "yes" else "no")
            DetailRow("Valid from", rel.valid_from ?: "—")
            DetailRow("Invalidated", rel.invalidated_at?.takeIf { it.isNotBlank() } ?: "still active")
            DetailRow("Provenance", rel.provenance ?: "—")
            DetailRow("Access count", rel.access_count?.toString() ?: "—")
        }
        if (canAct) {
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                Button(onClick = { onPin("active_project") }, enabled = !busy) { Text("Pin to project") }
                OutlinedButton(onClick = { onPin("user_model") }, enabled = !busy) { Text("Pin to about-you") }
            }
            TextButton(onClick = onForget, enabled = !busy) {
                Text("Forget this fact", color = MaterialTheme.colorScheme.error)
            }
        } else {
            Text(
                "This is a search hit, not a stored fact, so it can't be pinned or forgotten from here.",
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
        }
        Text(
            "Corrections keep history in the daemon (bitemporal). Merging happens server-side.",
            style = MaterialTheme.typography.labelSmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        Spacer(Modifier.height(4.dp))
    }
}

@Composable
private fun NodeDetail(label: String, facts: List<Relation>, onOpen: (Relation) -> Unit) {
    Column(
        modifier = Modifier.fillMaxWidth().verticalScroll(rememberScrollState()),
        verticalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        Text(label, style = MaterialTheme.typography.titleLarge, maxLines = 3, overflow = TextOverflow.Ellipsis)
        SectionLabel("${facts.size} connected fact" + if (facts.size == 1) "" else "s")
        facts.forEach { rel -> FactCard(rel = rel, onOpen = { onOpen(rel) }) }
        Spacer(Modifier.height(4.dp))
    }
}

@Composable
private fun DetailRow(k: String, v: String) {
    Row(modifier = Modifier.fillMaxWidth()) {
        Text(k, style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant, modifier = Modifier.weight(0.4f))
        Text(v, style = MaterialTheme.typography.bodyMedium, modifier = Modifier.weight(0.6f))
    }
}

// ---------------------------------------------------------------- graph

private data class GraphNode(val label: String, val degree: Int)
private data class GraphEdge(val a: Int, val b: Int)

private fun buildGraph(relations: List<Relation>): Pair<List<GraphNode>, List<GraphEdge>> {
    val labels = linkedSetOf<String>()
    relations.forEach { r ->
        r.subject?.takeIf { it.isNotBlank() }?.let { labels += it }
        r.`object`?.takeIf { it.isNotBlank() }?.let { labels += it }
    }
    val capped = labels.take(40)
    val index = capped.withIndex().associate { it.value to it.index }
    val edges = relations.mapNotNull { r ->
        val a = index[r.subject]
        val b = index[r.`object`]
        if (a != null && b != null && a != b) GraphEdge(a, b) else null
    }.distinct()
    val degree = IntArray(capped.size)
    edges.forEach { degree[it.a]++; degree[it.b]++ }
    return capped.mapIndexed { i, l -> GraphNode(l, degree[i]) } to edges
}

/** One ring up to 12 nodes; beyond that two alternating rings so labels don't pile up. */
private fun ringCenters(count: Int, w: Float, h: Float): List<Offset> {
    if (count == 0) return emptyList()
    if (count == 1) return listOf(Offset(w / 2f, h / 2f))
    val r = minOf(w, h)
    return List(count) { i ->
        val (ring, slot, slots) = if (count <= 12) Triple(0.36f, i, count) else {
            if (i % 2 == 0) Triple(0.42f, i / 2, (count + 1) / 2) else Triple(0.2f, i / 2, count / 2)
        }
        val angle = (2.0 * Math.PI * slot / slots + if (i % 2 == 1 && count > 12) Math.PI / slots else 0.0).toFloat()
        Offset(w / 2f + cos(angle) * r * ring * (w / r), h / 2f + sin(angle) * r * ring * (h / r))
    }
}

@Composable
private fun MemoryGraph(
    relations: List<Relation>,
    onNode: (String) -> Unit,
    modifier: Modifier = Modifier,
) {
    val (nodes, edges) = remember(relations) { buildGraph(relations) }
    var scale by remember { mutableStateOf(1f) }
    var pan by remember { mutableStateOf(Offset.Zero) }
    val measurer = rememberTextMeasurer()
    val labelColor = MaterialTheme.colorScheme.onSurfaceVariant

    Canvas(
        modifier = modifier
            .semantics { contentDescription = "Memory graph with ${nodes.size} nodes. Use the Facts view for details." }
            .pointerInput(Unit) {
                detectTransformGestures { _, panDelta, zoom, _ ->
                    pan += panDelta
                    scale = (scale * zoom).coerceIn(0.5f, 3.5f)
                }
            }
            .pointerInput(nodes, scale, pan) {
                detectTapGestures { tap ->
                    val cs = ringCenters(nodes.size, size.width.toFloat(), size.height.toFloat())
                    val hit = cs.indices.minByOrNull { i ->
                        (Offset(cs[i].x * scale + pan.x, cs[i].y * scale + pan.y) - tap).getDistance()
                    }
                    if (hit != null) {
                        val c = cs[hit]
                        val d = (Offset(c.x * scale + pan.x, c.y * scale + pan.y) - tap).getDistance()
                        if (d < 56f) onNode(nodes[hit].label)
                    }
                }
            },
    ) {
        val cs = ringCenters(nodes.size, size.width, size.height)
        fun at(i: Int) = Offset(cs[i].x * scale + pan.x, cs[i].y * scale + pan.y)
        edges.forEach { e ->
            drawLine(
                color = Color.White.copy(alpha = 0.16f),
                start = at(e.a), end = at(e.b),
                strokeWidth = 1.5f,
            )
        }
        nodes.forEachIndexed { i, node ->
            val c = at(i)
            val radius = (7f + minOf(node.degree, 6) * 1.4f) * scale.coerceIn(0.7f, 1.5f)
            drawCircle(color = CognosColors.Accent.copy(alpha = 0.22f), radius = radius * 1.9f, center = c)
            drawCircle(color = CognosColors.Accent, radius = radius, center = c)
            drawCircle(color = Color.White, radius = radius * 0.32f, center = c)
            if (scale >= 0.8f) {
                val text = if (node.label.length > 16) node.label.take(15) + "…" else node.label
                drawText(
                    textMeasurer = measurer,
                    text = text,
                    topLeft = Offset(c.x + radius + 4f, c.y - 8f),
                    style = TextStyle(fontSize = 10.sp, color = labelColor),
                )
            }
        }
    }
}
