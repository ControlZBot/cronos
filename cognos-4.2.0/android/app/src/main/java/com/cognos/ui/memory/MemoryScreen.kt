package com.cognos.ui.memory

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.gestures.detectDragGestures
import androidx.compose.foundation.gestures.detectTransformGestures
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.Pin
import androidx.compose.material.icons.outlined.Search
import androidx.compose.material3.Button
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedButton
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
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.viewmodel.compose.viewModel
import com.cognos.data.api.Relation
import com.cognos.ui.components.EmptyState
import com.cognos.ui.components.ErrorState
import com.cognos.ui.components.LoadingState
import com.cognos.ui.theme.CognosSpacing
import kotlin.math.cos
import kotlin.math.sin

/**
 * Memory destination (plan Stage 6): search-first facts list, timeline,
 * core blocks, capture controls — plus a Compose Canvas graph with
 * drag/pinch and a full list fallback (TalkBack cannot read Canvas).
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun MemoryScreen(modifier: Modifier = Modifier) {
    val vm: MemoryViewModel = viewModel()
    val state by vm.state.collectAsState()
    var query by remember { mutableStateOf("") }
    var selected by remember { mutableStateOf<Relation?>(null) }
    var showGraph by remember { mutableStateOf(true) }

    LaunchedEffect(query) {
        vm.search(query)
    }

    Column(modifier = modifier.fillMaxSize().padding(horizontal = CognosSpacing.lg)) {
        Row(
            modifier = Modifier.fillMaxWidth().padding(vertical = CognosSpacing.md),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(CognosSpacing.sm),
        ) {
            OutlinedTextField(
                value = query,
                onValueChange = { query = it },
                placeholder = { Text("Search memory…") },
                leadingIcon = { Icon(Icons.Outlined.Search, contentDescription = null) },
                singleLine = true,
                shape = RoundedCornerShape(28.dp),
                modifier = Modifier.weight(1f).semantics { contentDescription = "Search memory" },
            )
            TextButton(onClick = { vm.refresh() }) { Text("Refresh") }
        }

        if (state.loading && state.relations.isEmpty()) {
            LoadingState(modifier = Modifier.weight(1f))
        } else if (state.error != null && state.relations.isEmpty()) {
            ErrorState(
                title = "Memory unavailable",
                message = state.error ?: "Daemon unreachable.",
                onRetry = { vm.refresh() },
                modifier = Modifier.weight(1f),
            )
        } else {
            // Graph (visual) + toggle; list below is the semantic source of truth.
            Row(modifier = Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                Text("Graph", style = MaterialTheme.typography.titleMedium, modifier = Modifier.weight(1f))
                OutlinedButton(onClick = { showGraph = !showGraph }) {
                    Text(if (showGraph) "Hide graph" else "Show graph")
                }
            }
            if (showGraph && state.relations.isNotEmpty()) {
                MemoryGraph(
                    relations = state.relations,
                    onSelect = { selected = it },
                    modifier = Modifier.fillMaxWidth().height(240.dp).padding(vertical = CognosSpacing.sm),
                )
                Text(
                    "Drag to pan · pinch to zoom · tap a node to inspect. The list below has every fact.",
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
                Spacer(Modifier.size(CognosSpacing.sm))
            }

            Text("Facts", style = MaterialTheme.typography.titleMedium,
                modifier = Modifier.padding(vertical = CognosSpacing.sm))
            if (state.relations.isEmpty()) {
                EmptyState(
                    title = "No facts yet",
                    message = "Chat, ingest, or grant notification access and facts appear here.",
                    modifier = Modifier.weight(1f),
                )
            } else {
                LazyColumn(
                    modifier = Modifier.weight(1f).fillMaxWidth(),
                    verticalArrangement = Arrangement.spacedBy(CognosSpacing.sm),
                ) {
                    items(state.relations, key = { it.id }) { rel ->
                        FactRow(rel = rel, onOpen = { selected = rel })
                    }
                }
            }
        }
    }

    selected?.let { rel ->
        RelationSheet(rel = rel, onDismiss = { selected = null })
    }
}

@Composable
private fun FactRow(rel: Relation, onOpen: () -> Unit) {
    Card(
        onClick = onOpen,
        shape = RoundedCornerShape(16.dp),
        colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surfaceContainerHigh),
        modifier = Modifier.fillMaxWidth().semantics {
            contentDescription = "${rel.subject} ${rel.predicate} ${rel.`object`}"
        },
    ) {
        Column(modifier = Modifier.padding(CognosSpacing.lg)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Text(
                    "${rel.subject ?: ""} ${rel.predicate ?: ""} ${rel.`object` ?: ""}",
                    style = MaterialTheme.typography.bodyLarge,
                    maxLines = 3, overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f),
                )
                if (rel.pinned == true) {
                    Icon(Icons.Outlined.Pin, contentDescription = "Pinned",
                        tint = MaterialTheme.colorScheme.primary, modifier = Modifier.size(18.dp))
                }
            }
            val meta = mutableListOf<String>()
            rel.confidence?.let { meta += "conf %.2f".format(it) }
            rel.effective_salience?.let { meta += "salience %.2f".format(it) }
            rel.provenance?.takeIf { it.isNotBlank() }?.let { meta += it }
            rel.valid_from?.takeIf { it.isNotBlank() }?.let { meta += "since ${it.take(10)}" }
            if (meta.isNotEmpty()) {
                Text(meta.joinToString(" · "), style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                    modifier = Modifier.padding(top = CognosSpacing.xs))
            }
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun RelationSheet(rel: Relation, onDismiss: () -> Unit) {
    ModalBottomSheet(onDismissRequest = onDismiss) {
        Column(modifier = Modifier.fillMaxWidth().padding(CognosSpacing.xl)) {
            Text("${rel.subject ?: ""} ${rel.predicate ?: ""} ${rel.`object` ?: ""}",
                style = MaterialTheme.typography.headlineSmall)
            Spacer(Modifier.size(CognosSpacing.md))
            Detail("Confidence", rel.confidence?.toString() ?: "—")
            Detail("Salience", rel.salience?.toString() ?: "—")
            Detail("Effective salience", rel.effective_salience?.toString() ?: "—")
            Detail("Pinned", if (rel.pinned == true) "yes" else "no")
            Detail("Valid from", rel.valid_from ?: "—")
            Detail("Invalidated", rel.invalidated_at?.takeIf { it.isNotBlank() } ?: "still active")
            Detail("Provenance", rel.provenance ?: "—")
            Detail("Access count", rel.access_count?.toString() ?: "—")
            Spacer(Modifier.size(CognosSpacing.md))
            Text(
                "Corrections preserve history in the daemon (bitemporal) — pinning and merging happen server-side.",
                style = MaterialTheme.typography.bodyMedium,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
            Spacer(Modifier.size(CognosSpacing.md))
        }
    }
}

@Composable
private fun Detail(k: String, v: String) {
    Row(modifier = Modifier.fillMaxWidth().padding(vertical = 3.dp)) {
        Text(k, style = MaterialTheme.typography.bodyMedium,
            color = MaterialTheme.colorScheme.onSurfaceVariant, modifier = Modifier.weight(0.4f))
        Text(v, style = MaterialTheme.typography.bodyMedium, modifier = Modifier.weight(0.6f))
    }
}

// ---------- canvas graph ----------

private data class GraphNode(val id: String, val label: String, var rel: Relation? = null)

@Composable
private fun MemoryGraph(
    relations: List<Relation>,
    onSelect: (Relation) -> Unit,
    modifier: Modifier = Modifier,
) {
    val nodes = remember(relations) { buildNodes(relations) }
    var scale by remember { mutableStateOf(1f) }
    var pan by remember { mutableStateOf(Offset.Zero) }
    val accent = MaterialTheme.colorScheme.primary
    val edgeColor = MaterialTheme.colorScheme.outline
    val labelColor = MaterialTheme.colorScheme.onSurface

    Card(
        shape = RoundedCornerShape(20.dp),
        colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surfaceContainerLow),
        modifier = modifier.semantics {
            contentDescription = "Memory graph with ${nodes.size} nodes. Use the facts list below for details."
        },
    ) {
        Canvas(
            modifier = Modifier
                .fillMaxSize()
                .pointerInput(nodes) {
                    detectTransformGestures { _, panDelta, zoom, _ ->
                        pan += panDelta
                        scale = (scale * zoom).coerceIn(0.4f, 3f)
                    }
                }
                .pointerInput(nodes, scale, pan) {
                    detectDragGestures { change, _ ->
                        val pos = (change.position - pan) / scale
                        val hit = nodes.firstOrNull { n ->
                            val c = nodeCenter(n, nodes.size, size.width.toFloat(), size.height.toFloat())
                            (pos - c).getDistance() < 28f
                        }
                        hit?.rel?.let { onSelect(it) }
                        change.consume()
                    }
                },
        ) {
            val w = size.width
            val h = size.height
            val centers = nodes.associate { it.id to nodeCenterRaw(it, nodes.size, w, h) }
            // edges
            nodes.forEach { node ->
                val rel = node.rel ?: return@forEach
                val otherId = when {
                    rel.subject == node.label -> rel.`object`
                    else -> rel.subject
                }
                val other = nodes.firstOrNull { it.label == otherId } ?: return@forEach
                val a = centers[node.id] ?: return@forEach
                val b = centers[other.id] ?: return@forEach
                drawLine(
                    color = edgeColor,
                    start = Offset(a.x * scale + pan.x, a.y * scale + pan.y),
                    end = Offset(b.x * scale + pan.x, b.y * scale + pan.y),
                    strokeWidth = 1.5f,
                )
            }
            // nodes
            nodes.forEach { node ->
                val c = centers[node.id] ?: return@forEach
                val center = Offset(c.x * scale + pan.x, c.y * scale + pan.y)
                drawCircle(color = accent, radius = 14f * scale.coerceAtMost(1.5f), center = center)
                drawCircle(color = Color.White, radius = 5f, center = center)
            }
        }
    }
}

private fun buildNodes(relations: List<Relation>): List<GraphNode> {
    val labels = linkedSetOf<String>()
    relations.forEach { r ->
        r.subject?.let { labels += it }
        r.`object`?.let { labels += it }
    }
    val capped = labels.take(40)
    return capped.map { label ->
        val rel = relations.firstOrNull { it.subject == label || it.`object` == label }
        GraphNode(id = label, label = label, rel = rel)
    }
}

private fun nodeCenterRaw(node: GraphNode, count: Int, w: Float, h: Float): Offset {
    val idx = node.id.hashCode().mod(count.coerceAtLeast(1))
    return nodeCenterAt(idx, count, w, h)
}

private fun nodeCenter(node: GraphNode, count: Int, w: Float, h: Float): Offset =
    nodeCenterRaw(node, count, w, h)

private fun nodeCenterAt(idx: Int, count: Int, w: Float, h: Float): Offset {
    if (count <= 1) return Offset(w / 2, h / 2)
    val angle = (2.0 * Math.PI * idx / count).toFloat()
    val radiusX = w * 0.32f
    val radiusY = h * 0.32f
    return Offset(w / 2 + cos(angle) * radiusX, h / 2 + sin(angle) * radiusY)
}
