package com.cognos.ui.agent

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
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
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.ArrowUpward
import androidx.compose.material.icons.outlined.AutoAwesome
import androidx.compose.material.icons.outlined.CheckCircle
import androidx.compose.material.icons.outlined.ErrorOutline
import androidx.compose.material.icons.outlined.Lock
import androidx.compose.material.icons.outlined.LockOpen
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TextField
import androidx.compose.material3.TextFieldDefaults
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.lifecycle.viewmodel.compose.viewModel
import com.cognos.data.api.AgentRun
import com.cognos.data.api.CustomTool
import com.cognos.data.api.SkillProposal
import com.cognos.ui.components.AmbientBackdrop
import com.cognos.ui.components.ContentCard
import com.cognos.ui.components.SectionLabel
import com.cognos.ui.components.SegmentedTabs
import com.cognos.ui.components.StatusPill
import com.cognos.ui.components.StatusTone
import com.cognos.ui.components.GlassSheet
import com.cognos.ui.components.GlassStrength
import com.cognos.ui.components.LocalContentTopInset
import com.cognos.ui.components.LoadingState
import com.cognos.ui.components.ProvideGlass
import com.cognos.ui.components.glass
import com.cognos.ui.components.glassSource
import com.cognos.ui.components.relativeTime
import com.cognos.ui.components.rememberGlassState
import com.cognos.ui.theme.CognosColors
import com.cognos.ui.theme.CognosSpacing

/**
 * Agent: approvals first, then activity. Native layout, one scrolling page.
 *  - "Activity": everything waiting on YOU (plans, forged tools, skills), then the run tree.
 *  - "Tools & skills": forged-tool registry, skill proposals, council.
 * Goals are typed into a floating glass composer, like a message.
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun AgentScreen(modifier: Modifier = Modifier) {
    val vm: AgentViewModel = viewModel()
    val state by vm.state.collectAsState()
    val glass = rememberGlassState()
    val density = LocalDensity.current
    val topInset = LocalContentTopInset.current

    var tab by remember { mutableIntStateOf(0) }
    var goal by remember { mutableStateOf("") }
    var askFirst by remember { mutableStateOf(false) }
    var selectedId by remember { mutableStateOf<String?>(null) }
    var shownRun by remember { mutableStateOf<AgentRun?>(null) }
    var toolResult by remember { mutableStateOf<String?>(null) }
    var confirmDelete by remember { mutableStateOf<String?>(null) }
    var bottomH by remember { mutableStateOf(0.dp) }

    val awaiting = state.runs.filter { it.awaiting_approval == true }
    val pendingTools = state.tools.filter { it.approved != true }
    val pendingSkills = state.proposals.filter { it.status == "proposed" || it.status == null }
    val pendingCount = awaiting.size + pendingTools.size + pendingSkills.size

    val liveSelected = selectedId?.let { id -> state.runs.firstOrNull { it.keyId == id } }
    LaunchedEffect(liveSelected) { if (liveSelected != null) shownRun = liveSelected }

    ProvideGlass(glass) {
        Box(modifier = modifier.fillMaxSize()) {
            Box(modifier = Modifier.fillMaxSize().glassSource(glass)) {
                AmbientBackdrop()
                PullToRefreshBox(
                    isRefreshing = state.loading && state.runs.isNotEmpty(),
                    onRefresh = { vm.refresh() },
                    modifier = Modifier.fillMaxSize(),
                ) {
                    if (state.loading && state.runs.isEmpty() && state.tools.isEmpty()) {
                        LoadingState(modifier = Modifier.padding(top = topInset))
                    } else {
                        LazyColumn(
                            modifier = Modifier.fillMaxSize(),
                            contentPadding = PaddingValues(
                                start = 16.dp, end = 16.dp,
                                top = topInset + 8.dp,
                                bottom = bottomH + 16.dp,
                            ),
                            verticalArrangement = Arrangement.spacedBy(12.dp),
                        ) {
                            item(key = "tabs") {
                                SegmentedTabs(
                                    labels = listOf("Activity", "Tools & skills"),
                                    badges = listOf(pendingCount, 0),
                                    selected = tab,
                                    onSelect = { tab = it },
                                )
                            }
                            state.error?.let { err ->
                                item(key = "error") {
                                    Text(
                                        err,
                                        style = MaterialTheme.typography.bodySmall,
                                        color = MaterialTheme.colorScheme.error,
                                        modifier = Modifier
                                            .fillMaxWidth()
                                            .clip(RoundedCornerShape(14.dp))
                                            .background(CognosColors.RedContainer.copy(alpha = 0.5f))
                                            .padding(12.dp),
                                    )
                                }
                            }
                            if (tab == 0) {
                                activityItems(
                                    awaiting = awaiting,
                                    pendingTools = pendingTools,
                                    pendingSkills = pendingSkills,
                                    runs = state.runs,
                                    onOpenRun = { selectedId = it.keyId },
                                    onApproveRun = { run, ok -> vm.approve(run, ok) },
                                    onToolAction = { name, action -> vm.toolAction(name, action) },
                                    onTestTool = { name -> vm.testTool(name) { toolResult = it } },
                                    onSkillAction = { name, action -> vm.proposalAction(name, action) },
                                )
                            } else {
                                libraryItems(
                                    state = state,
                                    toolResult = toolResult,
                                    onDismissResult = { toolResult = null },
                                    onCouncil = { vm.setCouncil(it) },
                                    onToolAction = { name, action -> vm.toolAction(name, action) },
                                    onTestTool = { name -> vm.testTool(name) { toolResult = it } },
                                    onDeleteTool = { confirmDelete = it },
                                    onSkillAction = { name, action -> vm.proposalAction(name, action) },
                                )
                            }
                        }
                    }
                }
            }

            // ---- goal composer: a glass capsule, like a message ----
            Column(
                modifier = Modifier
                    .align(Alignment.BottomCenter)
                    .fillMaxWidth()
                    .onSizeChanged { bottomH = with(density) { it.height.toDp() } }
                    .windowInsetsPadding(WindowInsets.ime.union(WindowInsets.navigationBars)),
            ) {
                if (askFirst) {
                    Text(
                        "I'll show the plan and wait for your OK before acting.",
                        style = MaterialTheme.typography.labelSmall,
                        color = CognosColors.AccentSoft,
                        modifier = Modifier.padding(start = 28.dp, bottom = 4.dp),
                    )
                }
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(horizontal = 12.dp, vertical = 8.dp)
                        .glass(RoundedCornerShape(28.dp), GlassStrength.Panel)
                        .padding(4.dp),
                    verticalAlignment = Alignment.Bottom,
                ) {
                    IconButton(
                        onClick = { askFirst = !askFirst },
                        modifier = Modifier.semantics {
                            contentDescription = if (askFirst) "Plan approval required. Tap to turn off." else "Plan approval off. Tap to require."
                        },
                    ) {
                        Icon(
                            if (askFirst) Icons.Outlined.Lock else Icons.Outlined.LockOpen,
                            contentDescription = null,
                            tint = if (askFirst) CognosColors.Accent else MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                    }
                    TextField(
                        value = goal,
                        onValueChange = { goal = it },
                        placeholder = { Text("Give the agent a goal…") },
                        modifier = Modifier.weight(1f).semantics { contentDescription = "Agent goal" },
                        maxLines = 4,
                        colors = TextFieldDefaults.colors(
                            focusedContainerColor = Color.Transparent,
                            unfocusedContainerColor = Color.Transparent,
                            disabledContainerColor = Color.Transparent,
                            focusedIndicatorColor = Color.Transparent,
                            unfocusedIndicatorColor = Color.Transparent,
                            disabledIndicatorColor = Color.Transparent,
                        ),
                    )
                    val canSend = goal.isNotBlank()
                    Box(
                        modifier = Modifier
                            .padding(bottom = 4.dp)
                            .size(40.dp)
                            .clip(CircleShape)
                            .background(if (canSend) CognosColors.Accent else Color.White.copy(alpha = 0.08f)),
                        contentAlignment = Alignment.Center,
                    ) {
                        IconButton(
                            onClick = {
                                vm.startRun(goal, askFirst)
                                goal = ""
                                tab = 0
                            },
                            enabled = canSend,
                            modifier = Modifier.semantics { contentDescription = "Start run" },
                        ) {
                            Icon(
                                Icons.Outlined.ArrowUpward,
                                contentDescription = null,
                                tint = if (canSend) Color.White else MaterialTheme.colorScheme.onSurfaceVariant,
                            )
                        }
                    }
                }
            }

            GlassSheet(visible = liveSelected != null, onDismiss = { selectedId = null }, maxHeight = 640.dp) {
                shownRun?.let { run ->
                    RunDetail(
                        run = state.runs.firstOrNull { it.keyId == run.keyId } ?: run,
                        onApprove = { ok -> vm.approve(run, ok) },
                    )
                }
            }
        }
    }

    confirmDelete?.let { name ->
        AlertDialog(
            onDismissRequest = { confirmDelete = null },
            title = { Text("Delete “$name”?") },
            text = { Text("This removes the forged tool. The agent would have to forge and pass tests again to get it back.") },
            confirmButton = {
                TextButton(onClick = { vm.deleteTool(name); confirmDelete = null }) {
                    Text("Delete", color = MaterialTheme.colorScheme.error)
                }
            },
            dismissButton = { TextButton(onClick = { confirmDelete = null }) { Text("Cancel") } },
        )
    }
}

// ---------------------------------------------------------------- lists

private fun androidx.compose.foundation.lazy.LazyListScope.activityItems(
    awaiting: List<AgentRun>,
    pendingTools: List<CustomTool>,
    pendingSkills: List<SkillProposal>,
    runs: List<AgentRun>,
    onOpenRun: (AgentRun) -> Unit,
    onApproveRun: (AgentRun, Boolean) -> Unit,
    onToolAction: (String, String) -> Unit,
    onTestTool: (String) -> Unit,
    onSkillAction: (String, String) -> Unit,
) {
    val pending = awaiting.size + pendingTools.size + pendingSkills.size
    item(key = "needs-header") {
        SectionLabel(
            if (pending == 0) "Needs you" else "Needs you · $pending",
            tint = if (pending == 0) null else CognosColors.Amber,
        )
    }
    if (pending == 0) {
        item(key = "all-clear") {
            ContentCard {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                    Icon(Icons.Outlined.CheckCircle, contentDescription = null, tint = CognosColors.Green)
                    Column {
                        Text("All clear", style = MaterialTheme.typography.titleSmall)
                        Text(
                            "Nothing is waiting for your approval.",
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                    }
                }
            }
        }
    }
    items(awaiting, key = { "ap-run-" + it.keyId.ifBlank { it.hashCode().toString() } }) { run ->
        ApprovalCard(
            kind = "Plan needs approval",
            title = (run.goal ?: "").ifBlank { "Untitled goal" },
            body = run.plan,
            mono = true,
            primary = "Approve" to { onApproveRun(run, true) },
            secondary = "Reject" to { onApproveRun(run, false) },
            onOpen = { onOpenRun(run) },
        )
    }
    items(pendingTools, key = { "ap-tool-" + (it.name ?: it.hash ?: it.hashCode().toString()) }) { tool ->
        ApprovalCard(
            kind = "Forged tool is restricted",
            title = tool.name ?: "tool",
            body = listOfNotNull(
                tool.description,
                "perms: " + tool.permissions.joinToString(", ").ifBlank { "none" } + " · tests ${tool.tests ?: 0}",
            ).joinToString("\n"),
            mono = false,
            primary = "Approve" to { onToolAction(tool.name ?: "", "approve") },
            secondary = "Run tests" to { onTestTool(tool.name ?: "") },
            onOpen = null,
        )
    }
    items(pendingSkills, key = { "ap-skill-" + (it.name ?: it.run_id ?: it.hashCode().toString()) }) { p ->
        ApprovalCard(
            kind = "New skill proposed",
            title = p.name ?: "skill",
            body = p.goal,
            mono = false,
            primary = "Approve" to { onSkillAction(p.name ?: "", "approve") },
            secondary = "Reject" to { onSkillAction(p.name ?: "", "reject") },
            onOpen = null,
        )
    }

    item(key = "runs-header") { SectionLabel("Runs", tint = null) }
    if (runs.isEmpty()) {
        item(key = "runs-empty") {
            ContentCard {
                Column(horizontalAlignment = Alignment.CenterHorizontally, modifier = Modifier.fillMaxWidth().padding(vertical = 12.dp)) {
                    Icon(Icons.Outlined.AutoAwesome, contentDescription = null, tint = CognosColors.AccentSoft)
                    Spacer(Modifier.height(8.dp))
                    Text("No runs yet", style = MaterialTheme.typography.titleSmall)
                    Text(
                        "Give the agent a goal below. Subagents nest under their parent.",
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
            }
        }
    } else {
        items(runs, key = { "run-" + it.keyId.ifBlank { it.hashCode().toString() } }) { run -> RunRow(run = run, onClick = { onOpenRun(run) }) }
    }
}

private fun androidx.compose.foundation.lazy.LazyListScope.libraryItems(
    state: AgentUiState,
    toolResult: String?,
    onDismissResult: () -> Unit,
    onCouncil: (Boolean) -> Unit,
    onToolAction: (String, String) -> Unit,
    onTestTool: (String) -> Unit,
    onDeleteTool: (String) -> Unit,
    onSkillAction: (String, String) -> Unit,
) {
    item(key = "council") {
        ContentCard {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Column(Modifier.weight(1f)) {
                    Text("Council on disagreement", style = MaterialTheme.typography.titleSmall)
                    Text(
                        "Off by default; spending is never silent. When on, one council of 2–3 provider families " +
                            "fires per top-level run and dissent is shown.",
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                    state.councilNote?.let {
                        Text(
                            it,
                            style = MaterialTheme.typography.labelSmall,
                            fontFamily = FontFamily.Monospace,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                            modifier = Modifier.padding(top = 4.dp),
                        )
                    }
                }
                Spacer(Modifier.width(12.dp))
                Switch(
                    checked = state.councilOn,
                    onCheckedChange = onCouncil,
                    modifier = Modifier.semantics { contentDescription = "Council on verifier disagreement" },
                )
            }
        }
    }

    item(key = "tools-header") { SectionLabel("Forged tools", tint = null) }
    toolResult?.let { r ->
        item(key = "tool-result") {
            ContentCard {
                Row(verticalAlignment = Alignment.Top) {
                    Text(
                        r,
                        style = MaterialTheme.typography.bodySmall,
                        fontFamily = FontFamily.Monospace,
                        modifier = Modifier.weight(1f),
                    )
                    TextButton(onClick = onDismissResult) { Text("Dismiss") }
                }
            }
        }
    }
    if (state.tools.isEmpty()) {
        item(key = "tools-empty") {
            Text(
                "No forged tools yet. When a repeated hack deserves a permanent tool the agent forges one, " +
                    "it must pass its own tests, then it waits for your approval.",
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
                modifier = Modifier.padding(horizontal = 4.dp),
            )
        }
    } else {
        items(state.tools, key = { "tool-" + (it.name ?: it.hash ?: it.hashCode().toString()) }) { tool ->
            ToolCardNew(
                tool = tool,
                onApprove = { onToolAction(tool.name ?: "", "approve") },
                onRevoke = { onToolAction(tool.name ?: "", "revoke") },
                onTest = { onTestTool(tool.name ?: "") },
                onDelete = { onDeleteTool(tool.name ?: "") },
            )
        }
    }

    item(key = "skills-header") { SectionLabel("Skill proposals", tint = null) }
    val pending = state.proposals.filter { it.status == "proposed" || it.status == null }
    if (pending.isEmpty()) {
        item(key = "skills-empty") {
            Text(
                "No pending skill proposals.",
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
                modifier = Modifier.padding(horizontal = 4.dp),
            )
        }
    } else {
        items(pending, key = { "skill-" + (it.name ?: it.run_id ?: it.hashCode().toString()) }) { p ->
            ApprovalCard(
                kind = "from run ${p.run_id ?: "?"} · ${relativeTime(p.created_at)}",
                title = p.name ?: "skill",
                body = p.goal,
                mono = false,
                primary = "Approve skill" to { onSkillAction(p.name ?: "", "approve") },
                secondary = "Reject" to { onSkillAction(p.name ?: "", "reject") },
                onOpen = null,
            )
        }
    }
}

// ---------------------------------------------------------------- pieces


private fun toneOf(run: AgentRun): StatusTone {
    if (run.awaiting_approval == true) return StatusTone.Waiting
    val s = (run.status ?: "").lowercase()
    return when {
        listOf("fail", "error", "reject", "cancel", "abort").any { s.contains(it) } -> StatusTone.Failed
        listOf("done", "complete", "success", "finish").any { s.contains(it) } -> StatusTone.Done
        listOf("run", "plan", "work", "pending", "start").any { s.contains(it) } -> StatusTone.Active
        else -> StatusTone.Neutral
    }
}


@Composable
private fun ApprovalCard(
    kind: String,
    title: String,
    body: String?,
    mono: Boolean,
    primary: Pair<String, () -> Unit>,
    secondary: Pair<String, () -> Unit>,
    onOpen: (() -> Unit)?,
) {
    ContentCard(accent = CognosColors.Amber, onClick = onOpen) {
        Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
            Text(kind, style = MaterialTheme.typography.labelMedium, color = CognosColors.Amber)
            Text(title, style = MaterialTheme.typography.titleSmall, maxLines = 3, overflow = TextOverflow.Ellipsis)
            if (!body.isNullOrBlank()) {
                Text(
                    body.take(260),
                    style = MaterialTheme.typography.bodySmall,
                    fontFamily = if (mono) FontFamily.Monospace else FontFamily.Default,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                    maxLines = 6,
                    overflow = TextOverflow.Ellipsis,
                )
            }
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp), modifier = Modifier.padding(top = 6.dp)) {
                Button(onClick = primary.second) { Text(primary.first) }
                OutlinedButton(onClick = secondary.second) { Text(secondary.first) }
            }
        }
    }
}

@Composable
private fun RunRow(run: AgentRun, onClick: () -> Unit) {
    val depth = (run.depth ?: 0).coerceIn(0, 2)
    val tone = toneOf(run)
    val failedSteps = run.steps.count { it.success == false }
    Row(modifier = Modifier.fillMaxWidth().padding(start = (depth * 18).dp)) {
        if (depth > 0) {
            // thin connector so subagents read as children of the run above
            Box(
                Modifier
                    .padding(end = 8.dp)
                    .width(2.dp)
                    .height(48.dp)
                    .clip(CircleShape)
                    .background(Color.White.copy(alpha = 0.12f)),
            )
        }
        ContentCard(modifier = Modifier.weight(1f), onClick = onClick) {
            Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    StatusPill(
                        tone,
                        if (run.awaiting_approval == true) "Needs approval" else (run.status ?: "unknown").replaceFirstChar { it.uppercase() },
                    )
                    run.role?.let {
                        Text(it, style = MaterialTheme.typography.labelSmall, color = CognosColors.AccentSoft)
                    }
                    Spacer(Modifier.weight(1f))
                    Text(
                        relativeTime(run.started_at),
                        style = MaterialTheme.typography.labelSmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
                Text(
                    (run.goal ?: "").ifBlank { "Untitled goal" },
                    style = MaterialTheme.typography.bodyMedium,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                )
                val meta = buildList {
                    if (run.steps.isNotEmpty()) add("${run.steps.size} steps")
                    if (failedSteps > 0) add("$failedSteps failed")
                    run.error?.takeIf { it.isNotBlank() }?.let { add(it.take(60)) }
                }
                if (meta.isNotEmpty()) {
                    Text(
                        meta.joinToString(" · "),
                        style = MaterialTheme.typography.bodySmall,
                        color = if (failedSteps > 0 || run.error != null) CognosColors.ErrorRed else MaterialTheme.colorScheme.onSurfaceVariant,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }
        }
    }
}

@Composable
private fun ToolCardNew(
    tool: CustomTool,
    onApprove: () -> Unit,
    onRevoke: () -> Unit,
    onTest: () -> Unit,
    onDelete: () -> Unit,
) {
    val approved = tool.approved == true
    ContentCard {
        Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Text(tool.name ?: "", style = MaterialTheme.typography.titleSmall, modifier = Modifier.weight(1f))
                StatusPill(if (approved) StatusTone.Done else StatusTone.Waiting, if (approved) "Approved" else "Restricted")
            }
            tool.description?.takeIf { it.isNotBlank() }?.let {
                Text(it, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
            Text(
                "${tool.runtime ?: "?"} · perms ${tool.permissions.joinToString(", ").ifBlank { "none" }} · " +
                    "tests ${tool.tests ?: 0} · ${(tool.hash ?: "").take(10)}",
                style = MaterialTheme.typography.labelSmall,
                fontFamily = FontFamily.Monospace,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp), modifier = Modifier.padding(top = 4.dp)) {
                if (!approved) Button(onClick = onApprove) { Text("Approve") }
                else OutlinedButton(onClick = onRevoke) { Text("Revoke") }
                OutlinedButton(onClick = onTest) { Text("Run tests") }
                TextButton(onClick = onDelete) { Text("Delete", color = MaterialTheme.colorScheme.error) }
            }
        }
    }
}

@Composable
private fun RunDetail(run: AgentRun, onApprove: (Boolean) -> Unit) {
    val tone = toneOf(run)
    Column(
        modifier = Modifier.fillMaxWidth().verticalScroll(rememberScrollState()),
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            StatusPill(
                tone,
                if (run.awaiting_approval == true) "Needs approval" else (run.status ?: "unknown").replaceFirstChar { it.uppercase() },
            )
            Text(
                relativeTime(run.started_at),
                style = MaterialTheme.typography.labelSmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
        }
        Text((run.goal ?: "").ifBlank { "Untitled goal" }, style = MaterialTheme.typography.titleLarge)
        Text(
            run.keyId + (run.parent_run_id?.let { " · parent $it" } ?: ""),
            style = MaterialTheme.typography.labelSmall,
            fontFamily = FontFamily.Monospace,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        run.plan?.takeIf { it.isNotBlank() }?.let { plan ->
            SectionLabel("Plan", tint = null)
            Text(
                plan,
                style = MaterialTheme.typography.bodySmall,
                fontFamily = FontFamily.Monospace,
                modifier = Modifier
                    .fillMaxWidth()
                    .clip(RoundedCornerShape(14.dp))
                    .background(Color.White.copy(alpha = 0.06f))
                    .padding(12.dp),
            )
        }
        if (run.steps.isNotEmpty()) {
            SectionLabel("Steps", tint = null)
            run.steps.forEach { s ->
                Row(horizontalArrangement = Arrangement.spacedBy(10.dp), verticalAlignment = Alignment.Top) {
                    Icon(
                        if (s.success == true) Icons.Outlined.CheckCircle else Icons.Outlined.ErrorOutline,
                        contentDescription = if (s.success == true) "Succeeded" else "Failed",
                        tint = if (s.success == true) CognosColors.Green else CognosColors.ErrorRed,
                        modifier = Modifier.size(18.dp),
                    )
                    Column {
                        Text(s.tool ?: "step", style = MaterialTheme.typography.bodyMedium, fontFamily = FontFamily.Monospace)
                        s.err?.takeIf { it.isNotBlank() }?.let {
                            Text(it, style = MaterialTheme.typography.bodySmall, color = CognosColors.ErrorRed)
                        }
                    }
                }
            }
        }
        run.error?.takeIf { it.isNotBlank() }?.let {
            Text(it, style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.error)
        }
        if (run.awaiting_approval == true) {
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                Button(onClick = { onApprove(true) }) { Text("Approve plan") }
                OutlinedButton(onClick = { onApprove(false) }) { Text("Reject") }
            }
        }
        Spacer(Modifier.height(8.dp))
    }
}

