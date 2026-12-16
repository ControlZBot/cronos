package com.cognos.ui.auto

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.Inbox
import androidx.compose.material3.AssistChip
import androidx.compose.material3.Button
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedButton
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
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp
import androidx.lifecycle.viewmodel.compose.viewModel
import com.cognos.data.api.Automation
import com.cognos.data.api.InboxNotification
import com.cognos.ui.components.EmptyState
import com.cognos.ui.components.ErrorState
import com.cognos.ui.components.LoadingState
import com.cognos.ui.theme.CognosSpacing

/**
 * Auto destination (plan Stage 6): signal inbox with priority bands,
 * automation rules + fires, eco/quiet/proactive controls.
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun AutoScreen(modifier: Modifier = Modifier) {
    val vm: AutoViewModel = viewModel()
    val state by vm.state.collectAsState()
    var selected by remember { mutableStateOf<InboxNotification?>(null) }
    var expandedRule by remember { mutableStateOf<Automation?>(null) }

    Column(modifier = modifier.fillMaxSize().padding(horizontal = CognosSpacing.lg)) {
        Row(
            modifier = Modifier.fillMaxWidth().padding(top = CognosSpacing.md, bottom = CognosSpacing.xs),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(CognosSpacing.sm),
        ) {
            Text(
                "Inbox",
                style = MaterialTheme.typography.titleSmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
                modifier = Modifier.weight(1f),
            )
            TextButton(onClick = { vm.refresh() }) { Text("Refresh") }
        }

        // Band filter chips
        Row(
            modifier = Modifier.fillMaxWidth().padding(bottom = CognosSpacing.sm),
            horizontalArrangement = Arrangement.spacedBy(CognosSpacing.sm),
        ) {
            val bands = listOf("" to "All", "now" to "🔴 now", "soon" to "🟠 soon", "later" to "⚪ later", "quiet" to "🌙 quiet")
            bands.forEach { (value, label) ->
                AssistChip(
                    onClick = { vm.setBandFilter(value) },
                    label = { Text(label) },
                    modifier = Modifier.semantics { contentDescription = "Filter inbox: $label" },
                )
            }
        }
        state.bandCounts?.let { c ->
            Text(
                "now ${c.now ?: 0} · soon ${c.soon ?: 0} · later ${c.later ?: 0} · quiet ${c.quiet ?: 0}",
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
                modifier = Modifier.padding(bottom = CognosSpacing.sm),
            )
        }

        when {
            state.loading && state.inbox.isEmpty() -> LoadingState(modifier = Modifier.weight(1f))
            state.error != null && state.inbox.isEmpty() -> ErrorState(
                title = "Inbox unavailable",
                message = state.error ?: "Daemon unreachable.",
                onRetry = { vm.refresh() },
                modifier = Modifier.weight(1f),
            )
            state.inbox.isEmpty() -> EmptyState(
                title = "Inbox empty",
                message = "Agent completions, rule failures and health digests land here.",
                icon = Icons.Outlined.Inbox,
                modifier = Modifier.weight(1f),
            )
            else -> LazyColumn(
                modifier = Modifier.weight(1f).fillMaxWidth(),
                verticalArrangement = Arrangement.spacedBy(CognosSpacing.sm),
            ) {
                items(state.inbox, key = { it.id }) { n ->
                    InboxCard(n = n, onOpen = { selected = n })
                }
            }
        }

        Spacer(Modifier.size(CognosSpacing.lg))
        Text("Automations", style = MaterialTheme.typography.titleMedium)
        Spacer(Modifier.size(CognosSpacing.sm))
        if (state.automations.isEmpty()) {
            Text("No rules yet.", style = MaterialTheme.typography.bodyMedium,
                color = MaterialTheme.colorScheme.onSurfaceVariant)
        } else {
            LazyColumn(
                modifier = Modifier.weight(1f).fillMaxWidth(),
                verticalArrangement = Arrangement.spacedBy(CognosSpacing.sm),
            ) {
                items(state.automations, key = { it.id }) { rule ->
                    AutomationCard(rule = rule, onOpen = { expandedRule = rule })
                }
            }
        }
    }

    selected?.let { n ->
        NotificationSheet(
            n = n,
            onDismiss = { selected = null },
            onAction = { action ->
                vm.actOnNotification(n, action)
                selected = null
            },
        )
    }
    expandedRule?.let { rule ->
        AutomationSheet(rule = rule, onDismiss = { expandedRule = null })
    }
}

@Composable
private fun InboxCard(n: InboxNotification, onOpen: () -> Unit) {
    val band = n.priority_band ?: "later"
    val glyph = when (band) { "now" -> "🔴"; "soon" -> "🟠"; "quiet" -> "🌙"; else -> "⚪" }
    Card(
        onClick = onOpen,
        shape = RoundedCornerShape(16.dp),
        colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surfaceContainerHigh),
        modifier = Modifier.fillMaxWidth().semantics {
            contentDescription = "$band priority: ${n.title}"
        },
    ) {
        Column(modifier = Modifier.padding(CognosSpacing.lg)) {
            Text(
                (if (n.read == false) "● " else "") + (n.title ?: ""),
                style = MaterialTheme.typography.bodyLarge,
            )
            Text(
                "$glyph $band · ${n.priority_score ?: 0}" +
                    (if (n.priority_reasons.isNotEmpty()) " · " + n.priority_reasons.joinToString(" · ") else ""),
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
                modifier = Modifier.padding(top = CognosSpacing.xs),
            )
            n.body?.takeIf { it.isNotBlank() }?.let { body ->
                Text(body, style = MaterialTheme.typography.bodyMedium,
                    modifier = Modifier.padding(top = CognosSpacing.sm), maxLines = 3)
            }
        }
    }
}

@Composable
private fun AutomationCard(rule: Automation, onOpen: () -> Unit) {
    Card(
        onClick = onOpen,
        shape = RoundedCornerShape(16.dp),
        colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surfaceContainerHigh),
        modifier = Modifier.fillMaxWidth(),
    ) {
        Column(modifier = Modifier.padding(CognosSpacing.lg)) {
            Text((if (rule.enabled == true) "● " else "○ ") + (rule.name ?: ""), style = MaterialTheme.typography.bodyLarge)
            Text(
                "${rule.trigger_kind ?: ""} ${rule.trigger_expr ?: ""} → ${rule.action ?: ""}" +
                    (rule.last_status?.let { " · last: $it" } ?: ""),
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
                modifier = Modifier.padding(top = CognosSpacing.xs),
            )
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun NotificationSheet(n: InboxNotification, onDismiss: () -> Unit, onAction: (String) -> Unit) {
    ModalBottomSheet(onDismissRequest = onDismiss) {
        Column(modifier = Modifier.fillMaxWidth().padding(CognosSpacing.xl)) {
            Text(n.title ?: "", style = MaterialTheme.typography.headlineSmall)
            Spacer(Modifier.size(CognosSpacing.sm))
            Text(
                "band ${n.priority_band ?: "later"} · score ${n.priority_score ?: 0}",
                style = MaterialTheme.typography.bodyMedium,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
            if (n.priority_reasons.isNotEmpty()) {
                Text(n.priority_reasons.joinToString(" · "), style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                    modifier = Modifier.padding(top = CognosSpacing.xs))
            }
            Spacer(Modifier.size(CognosSpacing.md))
            Text(n.body ?: "", style = MaterialTheme.typography.bodyLarge)
            Spacer(Modifier.size(CognosSpacing.lg))
            Row(horizontalArrangement = Arrangement.spacedBy(CognosSpacing.sm)) {
                Button(onClick = { onAction("open") }) { Text("Open") }
                OutlinedButton(onClick = { onAction("snooze") }) { Text("Snooze") }
                TextButton(onClick = { onAction("dismiss") }) { Text("Dismiss") }
            }
            Spacer(Modifier.size(CognosSpacing.md))
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun AutomationSheet(rule: Automation, onDismiss: () -> Unit) {
    val vm: AutoViewModel = viewModel()
    val fires by vm.firesFor(rule.id).collectAsState(initial = emptyList())
    ModalBottomSheet(onDismissRequest = onDismiss) {
        Column(modifier = Modifier.fillMaxWidth().padding(CognosSpacing.xl)) {
            Text(rule.name ?: "", style = MaterialTheme.typography.headlineSmall)
            Spacer(Modifier.size(CognosSpacing.sm))
            Text("${rule.trigger_kind ?: ""} ${rule.trigger_expr ?: ""} → ${rule.action ?: ""}",
                style = MaterialTheme.typography.bodyMedium)
            Spacer(Modifier.size(CognosSpacing.md))
            Text("Fires", style = MaterialTheme.typography.titleMedium)
            Spacer(Modifier.size(CognosSpacing.sm))
            if (fires.isEmpty()) {
                Text("(no fires yet — tap to load)", style = MaterialTheme.typography.bodyMedium,
                    color = MaterialTheme.colorScheme.onSurfaceVariant)
            } else {
                fires.take(20).forEach { f ->
                    Text("${f.fired_at ?: ""} ${f.status ?: ""} — ${f.detail ?: ""}",
                        style = MaterialTheme.typography.bodySmall,
                        modifier = Modifier.padding(vertical = 2.dp))
                }
            }
            Spacer(Modifier.size(CognosSpacing.md))
        }
    }
}
