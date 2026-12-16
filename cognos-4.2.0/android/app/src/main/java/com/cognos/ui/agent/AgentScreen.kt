package com.cognos.ui.agent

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
import androidx.compose.material.icons.outlined.AutoAwesome
import androidx.compose.material3.Button
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.Checkbox
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Switch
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
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.unit.dp
import androidx.lifecycle.viewmodel.compose.viewModel
import com.cognos.data.api.AgentRun
import com.cognos.data.api.CustomTool
import com.cognos.data.api.SkillProposal
import com.cognos.ui.components.EmptyState
import com.cognos.ui.components.LoadingState
import com.cognos.ui.theme.CognosSpacing

/**
 * Agent destination (plan Stage 7): start runs, run tree with subagents,
 * inline plan approvals, forged-tool registry, skill proposals, council.
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun AgentScreen(modifier: Modifier = Modifier) {
    val vm: AgentViewModel = viewModel()
    val state by vm.state.collectAsState()
    var goal by remember { mutableStateOf("") }
    var requireApprove by remember { mutableStateOf(false) }
    var selectedRun by remember { mutableStateOf<AgentRun?>(null) }
    var toolResult by remember { mutableStateOf<String?>(null) }

    Column(modifier = modifier.fillMaxSize().padding(horizontal = CognosSpacing.lg)) {
        Text(
            "Agent — plan → tool → observe → verify",
            style = MaterialTheme.typography.titleSmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
            modifier = Modifier.padding(top = CognosSpacing.md, bottom = CognosSpacing.sm),
        )
        Spacer(Modifier.size(CognosSpacing.md))
        OutlinedTextField(
            value = goal,
            onValueChange = { goal = it },
            placeholder = { Text("Goal: e.g. check today's calendar and draft my plan") },
            modifier = Modifier.fillMaxWidth().semantics { contentDescription = "Agent goal" },
            minLines = 2,
        )
        Row(verticalAlignment = Alignment.CenterVertically, modifier = Modifier.padding(vertical = CognosSpacing.sm)) {
            Checkbox(checked = requireApprove, onCheckedChange = { requireApprove = it })
            Text("Require plan approval before acting", style = MaterialTheme.typography.bodyMedium)
        }
        Button(
            onClick = {
                vm.startRun(goal, requireApprove)
                goal = ""
            },
            enabled = goal.isNotBlank(),
            modifier = Modifier.fillMaxWidth(),
        ) { Text("Start run") }

        Spacer(Modifier.size(CognosSpacing.md))
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text("Council auto-trigger", style = MaterialTheme.typography.titleMedium, modifier = Modifier.weight(1f))
            Switch(
                checked = state.councilOn,
                onCheckedChange = { vm.setCouncil(it) },
                modifier = Modifier.semantics { contentDescription = "Council on verifier disagreement" },
            )
        }
        Text(
            "Off by default (auto-spend is never silent). When on, one council (2–3 distinct provider families, dissent shown) fires per top-level run.",
            style = MaterialTheme.typography.bodySmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        state.councilNote?.let { note ->
            Text(note, style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
                fontFamily = FontFamily.Monospace,
                modifier = Modifier.padding(top = CognosSpacing.xs))
        }

        Spacer(Modifier.size(CognosSpacing.lg))
        Text("Run tree", style = MaterialTheme.typography.titleMedium)
        Spacer(Modifier.size(CognosSpacing.sm))
        when {
            state.loading && state.runs.isEmpty() -> LoadingState(modifier = Modifier.weight(1f))
            state.runs.isEmpty() -> EmptyState(
                title = "No runs yet",
                message = "Start one above — subagents will nest under their parent here.",
                icon = Icons.Outlined.AutoAwesome,
                modifier = Modifier.weight(1f),
            )
            else -> LazyColumn(
                modifier = Modifier.weight(1f).fillMaxWidth(),
                verticalArrangement = Arrangement.spacedBy(CognosSpacing.sm),
            ) {
                items(state.runs, key = { it.keyId }) { run ->
                    RunCard(run = run, onOpen = { selectedRun = run }, onApprove = { ok -> vm.approve(run, ok) })
                }
            }
        }

        Spacer(Modifier.size(CognosSpacing.lg))
        Text("Forged tools — registry", style = MaterialTheme.typography.titleMedium)
        toolResult?.let { r ->
            Text(r, style = MaterialTheme.typography.bodySmall, fontFamily = FontFamily.Monospace,
                modifier = Modifier.padding(vertical = CognosSpacing.xs))
        }
        if (state.tools.isEmpty()) {
            Text(
                "No forged tools yet. Ask the agent to forge_tool when a repeated hack deserves a permanent tool — it must pass self-tests first, then waits for YOUR approval.",
                style = MaterialTheme.typography.bodyMedium,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
        } else {
            state.tools.take(6).forEach { tool ->
                ToolCard(
                    tool = tool,
                    onApprove = { vm.toolAction(tool.name ?: "", "approve") },
                    onRevoke = { vm.toolAction(tool.name ?: "", "revoke") },
                    onTest = {
                        vm.testTool(tool.name ?: "") { out -> toolResult = out }
                    },
                    onDelete = { vm.deleteTool(tool.name ?: "") },
                )
                Spacer(Modifier.size(CognosSpacing.sm))
            }
        }

        Spacer(Modifier.size(CognosSpacing.lg))
        Text("Skill proposals", style = MaterialTheme.typography.titleMedium)
        val pending = state.proposals.filter { it.status == "proposed" || it.status == null }
        if (pending.isEmpty()) {
            Text("No pending skill proposals.", style = MaterialTheme.typography.bodyMedium,
                color = MaterialTheme.colorScheme.onSurfaceVariant)
        } else {
            pending.take(4).forEach { p ->
                ProposalCard(
                    p = p,
                    onApprove = { vm.proposalAction(p.name ?: "", "approve") },
                    onReject = { vm.proposalAction(p.name ?: "", "reject") },
                )
                Spacer(Modifier.size(CognosSpacing.sm))
            }
        }
        Spacer(Modifier.size(CognosSpacing.lg))
    }

    selectedRun?.let { run ->
        RunSheet(run = run, onDismiss = { selectedRun = null }, onApprove = { ok -> vm.approve(run, ok) })
    }
}

@Composable
private fun RunCard(run: AgentRun, onOpen: () -> Unit, onApprove: (Boolean) -> Unit) {
    val depth = (run.depth ?: 0).coerceIn(0, 2)
    Card(
        onClick = onOpen,
        shape = RoundedCornerShape(16.dp),
        colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surfaceContainerHigh),
        modifier = Modifier.fillMaxWidth().padding(start = (depth * 16).dp),
    ) {
        Column(modifier = Modifier.padding(CognosSpacing.lg)) {
            Text(run.keyId, style = MaterialTheme.typography.bodySmall, fontFamily = FontFamily.Monospace,
                color = MaterialTheme.colorScheme.onSurfaceVariant)
            Text((run.goal ?: "").take(120), style = MaterialTheme.typography.bodyLarge,
                modifier = Modifier.padding(top = CognosSpacing.xs))
            run.role?.let {
                Text("role: $it", style = MaterialTheme.typography.labelMedium,
                    color = MaterialTheme.colorScheme.primary)
            }
            val meta = buildString {
                append("status: ${run.status ?: "?"}")
                run.parent_run_id?.let { append(" · parent $it") }
                run.error?.let { append(" · $it") }
            }
            Text(meta, style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant)
            if (run.awaiting_approval == true) {
                Row(
                    modifier = Modifier.padding(top = CognosSpacing.sm),
                    horizontalArrangement = Arrangement.spacedBy(CognosSpacing.sm),
                ) {
                    Button(onClick = { onApprove(true) }) { Text("Approve plan") }
                    OutlinedButton(onClick = { onApprove(false) }) { Text("Reject") }
                }
            }
            if (run.steps.isNotEmpty()) {
                Text(
                    run.steps.joinToString("\n") { s -> "${if (s.success == true) "✓" else "✗"} ${s.tool ?: ""}${s.err?.let { " — $it" } ?: ""}" },
                    style = MaterialTheme.typography.bodySmall, fontFamily = FontFamily.Monospace,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                    modifier = Modifier.padding(top = CognosSpacing.xs),
                )
            }
        }
    }
}

@Composable
private fun ToolCard(tool: CustomTool, onApprove: () -> Unit, onRevoke: () -> Unit, onTest: () -> Unit, onDelete: () -> Unit) {
    Card(
        shape = RoundedCornerShape(16.dp),
        colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surfaceContainerHigh),
        modifier = Modifier.fillMaxWidth(),
    ) {
        Column(modifier = Modifier.padding(CognosSpacing.lg)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Text(tool.name ?: "", style = MaterialTheme.typography.titleMedium, modifier = Modifier.weight(1f))
                Text(
                    if (tool.approved == true) "approved" else "restricted",
                    style = MaterialTheme.typography.labelMedium,
                    color = if (tool.approved == true) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.tertiary,
                )
            }
            tool.description?.let {
                Text(it, style = MaterialTheme.typography.bodyMedium,
                    color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
            Text(
                "runtime ${tool.runtime ?: ""} · perms ${tool.permissions.joinToString(", ")} · hash ${(tool.hash ?: "").take(12)} · tests ${tool.tests ?: 0}",
                style = MaterialTheme.typography.bodySmall, fontFamily = FontFamily.Monospace,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
            Row(
                modifier = Modifier.padding(top = CognosSpacing.sm),
                horizontalArrangement = Arrangement.spacedBy(CognosSpacing.sm),
            ) {
                if (tool.approved != true) {
                    Button(onClick = onApprove) { Text("Approve") }
                } else {
                    OutlinedButton(onClick = onRevoke) { Text("Revoke") }
                }
                OutlinedButton(onClick = onTest) { Text("Run tests") }
                TextButton(onClick = onDelete) { Text("Delete") }
            }
        }
    }
}

@Composable
private fun ProposalCard(p: SkillProposal, onApprove: () -> Unit, onReject: () -> Unit) {
    Card(
        shape = RoundedCornerShape(16.dp),
        colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surfaceContainerHigh),
        modifier = Modifier.fillMaxWidth(),
    ) {
        Column(modifier = Modifier.padding(CognosSpacing.lg)) {
            Text(p.name ?: "", style = MaterialTheme.typography.titleMedium)
            Text(p.goal ?: "", style = MaterialTheme.typography.bodyMedium,
                color = MaterialTheme.colorScheme.onSurfaceVariant)
            Text("from run ${p.run_id ?: ""} · ${p.created_at ?: ""}",
                style = MaterialTheme.typography.bodySmall, fontFamily = FontFamily.Monospace,
                color = MaterialTheme.colorScheme.onSurfaceVariant)
            Row(
                modifier = Modifier.padding(top = CognosSpacing.sm),
                horizontalArrangement = Arrangement.spacedBy(CognosSpacing.sm),
            ) {
                Button(onClick = onApprove) { Text("Approve skill") }
                OutlinedButton(onClick = onReject) { Text("Reject") }
            }
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun RunSheet(run: AgentRun, onDismiss: () -> Unit, onApprove: (Boolean) -> Unit) {
    ModalBottomSheet(onDismissRequest = onDismiss) {
        Column(modifier = Modifier.fillMaxWidth().padding(CognosSpacing.xl)) {
            Text(run.keyId, style = MaterialTheme.typography.bodySmall, fontFamily = FontFamily.Monospace,
                color = MaterialTheme.colorScheme.onSurfaceVariant)
            Text(run.goal ?: "", style = MaterialTheme.typography.headlineSmall)
            Spacer(Modifier.size(CognosSpacing.sm))
            Text("status: ${run.status ?: "?"}", style = MaterialTheme.typography.bodyMedium)
            run.plan?.let { plan ->
                Spacer(Modifier.size(CognosSpacing.md))
Text("Plan", style = MaterialTheme.typography.titleMedium)
                Text(plan, style = MaterialTheme.typography.bodyMedium, fontFamily = FontFamily.Monospace)
            }
            if (run.steps.isNotEmpty()) {
                Spacer(Modifier.size(CognosSpacing.md))
                Text("Steps", style = MaterialTheme.typography.titleMedium)
                run.steps.forEach { s ->
                    Text("${if (s.success == true) "✓" else "✗"} ${s.tool ?: ""}${s.err?.let { " — $it" } ?: ""}",
                        style = MaterialTheme.typography.bodyMedium, fontFamily = FontFamily.Monospace,
                        modifier = Modifier.padding(vertical = 2.dp))
                }
            }
            run.error?.let {
                Spacer(Modifier.size(CognosSpacing.sm))
                Text(it, style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.error)
            }
            if (run.awaiting_approval == true) {
                Spacer(Modifier.size(CognosSpacing.md))
                Row(horizontalArrangement = Arrangement.spacedBy(CognosSpacing.sm)) {
                    Button(onClick = { onApprove(true) }) { Text("Approve plan") }
                    OutlinedButton(onClick = { onApprove(false) }) { Text("Reject") }
                }
            }
            Spacer(Modifier.size(CognosSpacing.md))
        }
    }
}
