package com.cognos.ui.linux

import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import androidx.activity.compose.BackHandler
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.EnterTransition
import androidx.compose.animation.ExitTransition
import androidx.compose.animation.core.tween
import androidx.compose.animation.expandVertically
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.shrinkVertically
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.scrollBy
import androidx.compose.foundation.horizontalScroll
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
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.ime
import androidx.compose.foundation.layout.navigationBars
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.union
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListState
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.Add
import androidx.compose.material.icons.outlined.ArrowDownward
import androidx.compose.material.icons.outlined.ArrowUpward
import androidx.compose.material.icons.outlined.ContentCopy
import androidx.compose.material.icons.outlined.ExpandLess
import androidx.compose.material.icons.outlined.ExpandMore
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.derivedStateOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardCapitalization
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.unit.dp
import androidx.lifecycle.viewmodel.compose.viewModel
import com.cognos.data.api.ProcInfo
import com.cognos.ui.components.AmbientBackdrop
import com.cognos.ui.components.ConfirmDialog
import com.cognos.ui.components.ContentCard
import com.cognos.ui.components.GlassSheet
import com.cognos.ui.components.GlassStrength
import com.cognos.ui.components.GlassToast
import com.cognos.ui.components.InlineNote
import com.cognos.ui.components.LocalContentTopInset
import com.cognos.ui.components.ProvideGlass
import com.cognos.ui.components.StatusPill
import com.cognos.ui.components.StatusTone
import com.cognos.ui.components.glass
import com.cognos.ui.components.glassSource
import com.cognos.ui.components.rememberGlassState
import com.cognos.ui.theme.CognosColors
import com.cognos.ui.theme.rememberReducedMotion
import kotlinx.coroutines.launch

/**
 * Linux: a terminal-style page.
 *  - top glass capsule switches the target: Quick run · Live shell · named sessions · + New,
 *  - a collapsible status card (install state, telemetry, processes) scrolls with the transcript,
 *  - commands and results are a monospace card stream (stderr/error = ErrorRed),
 *  - the glass composer sits at the bottom with recent-command chips and a blue run button.
 * Honest about limits: quick runs don't persist state, sessions do (vars + cwd), the live shell
 * view is output-only (typed commands run as one-shot commands).
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun LinuxScreen(modifier: Modifier = Modifier) {
    val vm: LinuxViewModel = viewModel()
    val state by vm.state.collectAsState()
    val glass = rememberGlassState()
    val density = LocalDensity.current
    val topInset = LocalContentTopInset.current
    val context = LocalContext.current
    val haptic = LocalHapticFeedback.current
    val reduced = rememberReducedMotion()
    val scope = rememberCoroutineScope()
    val listState = rememberLazyListState()

    var input by rememberSaveable { mutableStateOf("") }
    var headerOpen by rememberSaveable { mutableStateOf(false) }
    var procsOpen by remember { mutableStateOf(false) }
    var newSessionOpen by remember { mutableStateOf(false) }
    var confirmEnd by remember { mutableStateOf<String?>(null) }
    var confirmStop by remember { mutableStateOf<ProcInfo?>(null) }
    var localMsg by remember { mutableStateOf<String?>(null) }
    var bottomH by remember { mutableStateOf(0.dp) }

    val live = state.activeTarget == LIVE_TARGET
    val session = state.activeTarget.takeIf { it.isNotEmpty() && it != LIVE_TARGET }
    val notInstalled = state.linuxStatus?.installed == false
    val entries = remember(state.transcript, state.activeTarget) {
        state.transcript.filter { it.target == state.activeTarget }
    }

    val copy: (String) -> Unit = { text ->
        val cm = context.getSystemService(Context.CLIPBOARD_SERVICE) as ClipboardManager
        cm.setPrimaryClip(ClipData.newPlainText("Cronos terminal output", text))
        localMsg = "Copied"
    }

    BackHandler(enabled = procsOpen) { procsOpen = false }
    LaunchedEffect(procsOpen) { if (procsOpen) vm.refreshProcesses() }

    // ---- follow-the-tail behaviour (same idea as chat: stick unless the person scrolled away) ----
    var stick by remember { mutableStateOf(true) }
    LaunchedEffect(listState) {
        snapshotFlow { listState.isScrollInProgress to listState.canScrollForward }
            .collect { (moving, canForward) -> if (moving) stick = !canForward }
    }
    val last = entries.lastOrNull()
    val tailKey = listOf(
        live,
        state.activeTarget,
        if (live) state.ptyBuffer.length else entries.size,
        last?.output?.length,
        last?.running,
    )
    var lastCount by remember { mutableIntStateOf(0) }
    // bottomH is a key too, so opening the keyboard keeps the tail visible above the composer.
    LaunchedEffect(tailKey, bottomH) {
        val count = if (live) 0 else entries.size
        if (count > lastCount) stick = true
        lastCount = count
        if (stick) listState.scrollToEnd()
    }
    val canScrollForward by remember { derivedStateOf { listState.canScrollForward } }
    val hasContent = if (live) state.ptyBuffer.isNotBlank() else entries.isNotEmpty()

    val contentTop = topInset + 4.dp + 48.dp + 8.dp

    ProvideGlass(glass) {
        Box(modifier = modifier.fillMaxSize()) {
            Box(modifier = Modifier.fillMaxSize().glassSource(glass)) {
                AmbientBackdrop()
                LazyColumn(
                    state = listState,
                    modifier = Modifier.fillMaxSize(),
                    contentPadding = PaddingValues(start = 16.dp, end = 16.dp, top = contentTop, bottom = bottomH + 12.dp),
                    verticalArrangement = Arrangement.spacedBy(10.dp),
                ) {
                    item(key = "header") {
                        StatusHeader(
                            state = state,
                            expanded = headerOpen,
                            reduced = reduced,
                            onToggle = { headerOpen = !headerOpen },
                            onProcesses = { procsOpen = true },
                            onRefresh = { vm.refreshAll() },
                        )
                    }
                    when {
                        live -> item(key = "pty") {
                            PtyCard(
                                connected = state.ptyConnected,
                                buffer = state.ptyBuffer,
                                onConnect = { vm.connectPty() },
                                onDisconnect = { vm.disconnectPty() },
                                onCopy = copy,
                            )
                        }
                        entries.isEmpty() -> item(key = "empty") { EmptyTerminal(notInstalled = notInstalled, session = session) }
                        else -> items(entries, key = { it.id }) { e -> TermEntryCard(e, onCopy = copy) }
                    }
                }
            }

            // Target switcher (top glass capsule).
            Box(
                modifier = Modifier
                    .align(Alignment.TopCenter)
                    .fillMaxWidth()
                    .padding(start = 16.dp, end = 16.dp, top = topInset + 4.dp)
                    .glass(RoundedCornerShape(28.dp), GlassStrength.Chip),
            ) {
                Row(
                    modifier = Modifier.horizontalScroll(rememberScrollState()).padding(4.dp),
                    horizontalArrangement = Arrangement.spacedBy(4.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    TargetChip("Quick run", state.activeTarget.isEmpty(), mono = false) { vm.selectTarget("") }
                    TargetChip(
                        if (state.ptyConnected) "Live shell ●" else "Live shell",
                        live,
                        mono = false,
                        desc = "Live shell" + if (state.ptyConnected) ", connected" else "",
                    ) { vm.selectTarget(LIVE_TARGET) }
                    state.sessions.forEach { name ->
                        TargetChip(name, state.activeTarget == name, mono = true, desc = "Session $name") { vm.selectTarget(name) }
                    }
                    Box(
                        modifier = Modifier
                            .size(40.dp)
                            .clip(CircleShape)
                            .clickable(role = Role.Button) { newSessionOpen = true }
                            .semantics { contentDescription = "New session" },
                        contentAlignment = Alignment.Center,
                    ) { Icon(Icons.Outlined.Add, contentDescription = null, tint = CognosColors.AccentSoft) }
                }
            }

            // "↓ Latest" chip.
            if (canScrollForward && hasContent) {
                Row(
                    modifier = Modifier
                        .align(Alignment.BottomEnd)
                        .padding(end = 16.dp, bottom = bottomH + 8.dp)
                        .glass(RoundedCornerShape(20.dp), GlassStrength.Chip)
                        .clickable(role = Role.Button) {
                            stick = true
                            scope.launch { listState.scrollToEnd() }
                        }
                        .padding(horizontal = 14.dp, vertical = 10.dp)
                        .semantics { contentDescription = "Scroll to latest output" },
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    Icon(Icons.Outlined.ArrowDownward, contentDescription = null, modifier = Modifier.size(16.dp), tint = CognosColors.AccentSoft)
                    Text("Latest", style = MaterialTheme.typography.labelLarge, color = MaterialTheme.colorScheme.onSurface)
                }
            }

            // Composer (insets pattern from the plan, §4.2).
            Column(
                modifier = Modifier
                    .align(Alignment.BottomCenter)
                    .fillMaxWidth()
                    .onSizeChanged { bottomH = with(density) { it.height.toDp() } }
                    .windowInsetsPadding(WindowInsets.ime.union(WindowInsets.navigationBars))
                    .padding(start = 12.dp, end = 12.dp, top = 4.dp, bottom = 8.dp),
                verticalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                if (session != null) {
                    Row(
                        modifier = Modifier
                            .glass(RoundedCornerShape(20.dp), GlassStrength.Chip)
                            .padding(start = 14.dp, end = 4.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Text(
                            session,
                            style = MaterialTheme.typography.labelMedium.copy(fontFamily = FontFamily.Monospace),
                            color = CognosColors.TextSecondary,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.widthIn(max = 120.dp),
                        )
                        TextButton(onClick = { vm.readSession(session) }) { Text("Read output") }
                        TextButton(onClick = { confirmEnd = session }) { Text("End", color = MaterialTheme.colorScheme.error) }
                    }
                }
                if (state.history.isNotEmpty()) {
                    Row(
                        modifier = Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()),
                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        state.history.forEach { h ->
                            Text(
                                h,
                                style = MaterialTheme.typography.labelMedium.copy(fontFamily = FontFamily.Monospace),
                                color = CognosColors.TextSecondary,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                                modifier = Modifier
                                    .widthIn(max = 220.dp)
                                    .glass(RoundedCornerShape(16.dp), GlassStrength.Chip)
                                    .clickable(role = Role.Button) { input = h }
                                    .padding(horizontal = 12.dp, vertical = 10.dp)
                                    .semantics { contentDescription = "Reuse command: $h" },
                            )
                        }
                    }
                }

                val canRun = input.isNotBlank() && !state.busy && !notInstalled
                val submit = {
                    if (canRun) {
                        haptic.performHapticFeedback(HapticFeedbackType.TextHandleMove)
                        vm.run(input)
                        input = ""
                    }
                }
                val placeholder = when {
                    notInstalled -> "Install Local Linux to run commands"
                    live -> "Send to live shell"
                    session != null -> "Run in session $session"
                    else -> "Run once in Local Linux"
                }
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    Box(
                        modifier = Modifier
                            .weight(1f)
                            .glass(RoundedCornerShape(26.dp), GlassStrength.Panel)
                            .padding(horizontal = 16.dp, vertical = 14.dp),
                    ) {
                        BasicTextField(
                            value = input,
                            onValueChange = { input = it },
                            enabled = !notInstalled,
                            singleLine = true,
                            textStyle = MaterialTheme.typography.bodyMedium.copy(
                                fontFamily = FontFamily.Monospace,
                                color = MaterialTheme.colorScheme.onSurface,
                            ),
                            cursorBrush = SolidColor(CognosColors.Accent),
                            keyboardOptions = KeyboardOptions(
                                capitalization = KeyboardCapitalization.None,
                                autoCorrectEnabled = false,
                                imeAction = ImeAction.Send,
                            ),
                            keyboardActions = KeyboardActions(onSend = { submit() }),
                            modifier = Modifier
                                .fillMaxWidth()
                                .semantics { contentDescription = "Command to run" },
                            decorationBox = { inner ->
                                Row(verticalAlignment = Alignment.CenterVertically) {
                                    Text(
                                        "$ ",
                                        style = MaterialTheme.typography.bodyMedium.copy(fontFamily = FontFamily.Monospace),
                                        color = CognosColors.Accent,
                                    )
                                    Box(Modifier.weight(1f)) {
                                        if (input.isEmpty()) {
                                            Text(
                                                placeholder,
                                                style = MaterialTheme.typography.bodyMedium.copy(fontFamily = FontFamily.Monospace),
                                                color = CognosColors.TextMuted,
                                                maxLines = 1,
                                                overflow = TextOverflow.Ellipsis,
                                            )
                                        }
                                        inner()
                                    }
                                }
                            },
                        )
                    }
                    Box(
                        modifier = Modifier
                            .size(48.dp)
                            .clip(CircleShape)
                            .background(if (canRun || state.busy) CognosColors.Accent else CognosColors.Accent.copy(alpha = 0.35f))
                            .clickable(enabled = canRun, role = Role.Button) { submit() }
                            .semantics { contentDescription = if (state.busy) "Running" else "Run command" },
                        contentAlignment = Alignment.Center,
                    ) {
                        if (state.busy) {
                            CircularProgressIndicator(Modifier.size(22.dp), color = Color.White, strokeWidth = 2.dp)
                        } else {
                            Icon(Icons.Outlined.ArrowUpward, contentDescription = null, tint = Color.White)
                        }
                    }
                }
            }

            // Toasts sit just above the composer (it already accounts for the insets).
            Box(Modifier.fillMaxSize().padding(bottom = bottomH)) {
                GlassToast(message = state.msg, onDismiss = { vm.clearMsg() }, respectInsets = false)
                GlassToast(message = localMsg, onDismiss = { localMsg = null }, respectInsets = false)
            }

            GlassSheet(visible = procsOpen, onDismiss = { procsOpen = false }) {
                ProcessList(
                    processes = state.processes,
                    stoppingId = state.stoppingId,
                    onRefresh = { vm.refreshProcesses() },
                    onStop = { confirmStop = it },
                )
            }
        }
    }

    if (newSessionOpen) {
        var name by remember { mutableStateOf("") }
        AlertDialog(
            onDismissRequest = { newSessionOpen = false },
            title = { Text("New session") },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
                    Text("Variables and the working directory persist between commands in a session.", style = MaterialTheme.typography.bodyMedium)
                    OutlinedTextField(
                        value = name,
                        onValueChange = { name = it },
                        label = { Text("Name") },
                        singleLine = true,
                    )
                }
            },
            confirmButton = {
                TextButton(
                    enabled = name.isNotBlank(),
                    onClick = {
                        vm.startSession(name)
                        newSessionOpen = false
                    },
                ) { Text("Start", color = CognosColors.Accent) }
            },
            dismissButton = { TextButton(onClick = { newSessionOpen = false }) { Text("Cancel") } },
        )
    }
    confirmEnd?.let { name ->
        ConfirmDialog(
            title = "End session “$name”?",
            text = "Its saved variables and working directory are lost. Commands already run are not undone.",
            confirm = "End session",
            destructive = true,
            onConfirm = {
                vm.endSession(name)
                confirmEnd = null
            },
            onDismiss = { confirmEnd = null },
        )
    }
    confirmStop?.let { p ->
        ConfirmDialog(
            title = "Stop ${p.name ?: "process ${p.id}"}?",
            text = "It ends immediately, so anything it was doing is cut off.",
            confirm = "Stop",
            destructive = true,
            onConfirm = {
                vm.stopProcess(p)
                confirmStop = null
            },
            onDismiss = { confirmStop = null },
        )
    }
}

// ---------------------------------------------------------------------------------------------
// Pieces
// ---------------------------------------------------------------------------------------------

@Composable
private fun TargetChip(label: String, selected: Boolean, mono: Boolean, desc: String = label, onClick: () -> Unit) {
    Box(
        modifier = Modifier
            .height(40.dp)
            .clip(RoundedCornerShape(20.dp))
            .background(if (selected) CognosColors.Accent else Color.Transparent)
            .clickable(role = Role.Tab, onClick = onClick)
            .padding(horizontal = 14.dp)
            .semantics { contentDescription = desc + if (selected) ", selected" else "" },
        contentAlignment = Alignment.Center,
    ) {
        Text(
            label,
            style = MaterialTheme.typography.labelLarge.let { if (mono) it.copy(fontFamily = FontFamily.Monospace) else it },
            color = if (selected) Color.White else MaterialTheme.colorScheme.onSurfaceVariant,
            maxLines = 1,
        )
    }
}

@Composable
private fun StatusHeader(
    state: LinuxUiState,
    expanded: Boolean,
    reduced: Boolean,
    onToggle: () -> Unit,
    onProcesses: () -> Unit,
    onRefresh: () -> Unit,
) {
    val ls = state.linuxStatus
    val t = state.telemetry
    val unreachable = state.error != null && ls == null && t == null
    val (tone, pill) = when {
        unreachable -> StatusTone.Failed to "Unreachable"
        ls == null -> StatusTone.Neutral to "Checking"
        ls.installed == true -> StatusTone.Done to "Installed"
        else -> StatusTone.Waiting to "Not installed"
    }
    val summary = buildList {
        if (unreachable) add(state.error ?: "Daemon unreachable")
        else {
            when {
                ls == null -> add("Checking Local Linux…")
                ls.installed == true -> {
                    add(ls.mode ?: "installed")
                    ls.size_bytes?.let { add(readableBytes(it)) }
                }
                else -> add("Mode would be ${ls.mode ?: "unknown"}")
            }
            if (t?.battery_known == true) add("battery ${t.battery_pct ?: "?"}%${if (t.charging == true) " · charging" else ""}")
            t?.mem_avail_mb?.let { add("$it MB free") }
        }
    }.joinToString(" · ")
    val running = state.processes.count { it.status == "running" }

    ContentCard(
        onClick = onToggle,
        modifier = Modifier.semantics { stateDescription = if (expanded) "Expanded" else "Collapsed" },
    ) {
        Column {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                Text(
                    "Local Linux",
                    style = MaterialTheme.typography.titleSmall.copy(fontWeight = FontWeight.SemiBold),
                    modifier = Modifier.weight(1f),
                )
                StatusPill(tone, pill)
                Icon(
                    if (expanded) Icons.Outlined.ExpandLess else Icons.Outlined.ExpandMore,
                    contentDescription = if (expanded) "Collapse status" else "Expand status",
                    tint = CognosColors.TextMuted,
                )
            }
            Text(
                summary,
                style = MaterialTheme.typography.labelMedium,
                color = if (unreachable) CognosColors.ErrorRed else CognosColors.TextMuted,
                maxLines = 2,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.padding(top = 4.dp),
            )
            TextButton(onClick = onProcesses) {
                Text(
                    if (running > 0) "Processes · $running running" else "Processes · ${state.processes.size}",
                    style = MaterialTheme.typography.labelLarge,
                )
            }
            AnimatedVisibility(
                visible = expanded,
                enter = if (reduced) EnterTransition.None else fadeIn(tween(150)) + expandVertically(tween(200)),
                exit = if (reduced) ExitTransition.None else fadeOut(tween(120)) + shrinkVertically(tween(160)),
            ) {
                Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    if (ls != null && ls.installed != true) {
                        InlineNote("Not installed. Install Local Linux from Vault → Store to run commands.", isError = false)
                    }
                    if (ls != null) Kv("packs", ls.packs.joinToString(", ").ifBlank { "none" })
                    if (t == null) {
                        Kv("telemetry", state.error ?: "Reading…")
                    } else {
                        Kv("thermal max", if (t.has_thermal == true) "%.1f °C".format(t.thermal_max_c ?: 0.0) else "unknown")
                        Kv("memory", "${t.mem_avail_mb ?: "?"} / ${t.mem_total_mb ?: "?"} MB avail")
                        Kv("storage free", t.storage_free_bytes?.let { readableBytes(it) } ?: "unknown")
                        Kv("battery", if (t.battery_known == true) "${t.battery_pct ?: "?"}%${if (t.charging == true) " · charging" else ""}" else "unknown (no bridge)")
                        Kv("uptime", if (t.uptime_known == true) "${t.uptime_sec ?: 0}s" else "unknown")
                        Kv("cpus", t.cpus?.toString() ?: "—")
                        Kv("load avg", if (t.load_known == true) "readable" else "hidden")
                    }
                    TextButton(onClick = onRefresh) { Text("Refresh") }
                }
            }
        }
    }
}

@Composable
private fun Kv(k: String, v: String) {
    Row(modifier = Modifier.fillMaxWidth().padding(vertical = 3.dp)) {
        Text(k, style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant, modifier = Modifier.weight(0.4f))
        Text(v, style = MaterialTheme.typography.bodyMedium, fontFamily = FontFamily.Monospace, modifier = Modifier.weight(0.6f))
    }
}

@Composable
private fun EmptyTerminal(notInstalled: Boolean, session: String?) {
    val (title, body) = when {
        notInstalled -> "Local Linux isn't installed" to "Install it from Vault → Store, then come back to run commands here."
        session != null -> "Session $session" to "Variables and the working directory persist between commands. Use Read output to see the session's scrollback."
        else -> "Quick run" to "Each command runs once in Local Linux and nothing carries over. Start a session (+) when you need variables or a working directory to persist."
    }
    ContentCard {
        Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
            Text(title, style = MaterialTheme.typography.titleSmall.copy(fontWeight = FontWeight.SemiBold))
            Text(body, style = MaterialTheme.typography.bodyMedium, color = CognosColors.TextSecondary)
        }
    }
}

private const val MAX_SHOWN = 8000

/** Keeps long outputs cheap to render; Copy still gets everything. */
private fun clipForDisplay(s: String): String {
    val t = s.trimEnd()
    return if (t.length <= MAX_SHOWN) t
    else "… (${t.length - MAX_SHOWN} earlier characters hidden — Copy has everything)\n" + t.takeLast(MAX_SHOWN)
}

@Composable
private fun TermEntryCard(e: TermEntry, onCopy: (String) -> Unit) {
    val shape = RoundedCornerShape(16.dp)
    val mono = MaterialTheme.typography.bodySmall.copy(fontFamily = FontFamily.Monospace)
    Column(
        modifier = Modifier
            .fillMaxWidth()
            .clip(shape)
            .background(CognosColors.SurfaceLowest.copy(alpha = 0.92f))
            .border(0.5.dp, Color.White.copy(alpha = 0.07f), shape)
            .padding(start = 14.dp, top = 4.dp, bottom = 12.dp),
    ) {
        Row(verticalAlignment = Alignment.Top) {
            Text(
                buildAnnotatedString {
                    withStyle(SpanStyle(color = CognosColors.Accent)) { append("$ ") }
                    append(e.command)
                },
                style = mono.copy(fontWeight = FontWeight.SemiBold),
                color = CognosColors.TextPrimary,
                modifier = Modifier.weight(1f).padding(top = 12.dp),
            )
            IconButton(
                onClick = { onCopy(e.output + (e.error?.let { "\n$it" } ?: "")) },
                enabled = !e.running,
            ) {
                Icon(
                    Icons.Outlined.ContentCopy,
                    contentDescription = "Copy output of ${e.command}",
                    tint = CognosColors.TextMuted,
                    modifier = Modifier.size(18.dp),
                )
            }
        }
        Column(Modifier.padding(end = 14.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
            when {
                e.running -> Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    CircularProgressIndicator(Modifier.size(14.dp), color = CognosColors.Accent, strokeWidth = 2.dp)
                    Text("running…", style = mono, color = CognosColors.TextMuted)
                }
                else -> {
                    if (e.output.isNotBlank()) {
                        SelectionContainer { Text(clipForDisplay(e.output), style = mono, color = CognosColors.TextPrimary) }
                    }
                    if (!e.error.isNullOrBlank()) {
                        SelectionContainer { Text(clipForDisplay(e.error), style = mono, color = CognosColors.ErrorRed) }
                    }
                    if (e.output.isBlank() && e.error.isNullOrBlank()) {
                        Text("(no output)", style = mono, color = CognosColors.TextMuted)
                    }
                }
            }
        }
    }
}

@Composable
private fun PtyCard(
    connected: Boolean,
    buffer: String,
    onConnect: () -> Unit,
    onDisconnect: () -> Unit,
    onCopy: (String) -> Unit,
) {
    val shape = RoundedCornerShape(16.dp)
    val mono = MaterialTheme.typography.bodySmall.copy(fontFamily = FontFamily.Monospace)
    Column(
        modifier = Modifier
            .fillMaxWidth()
            .clip(shape)
            .background(CognosColors.SurfaceLowest.copy(alpha = 0.92f))
            .border(0.5.dp, Color.White.copy(alpha = 0.07f), shape)
            .padding(14.dp),
        verticalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            StatusPill(if (connected) StatusTone.Active else StatusTone.Neutral, if (connected) "Connected" else "Disconnected")
            Spacer(Modifier.weight(1f))
            if (buffer.isNotBlank()) {
                IconButton(onClick = { onCopy(buffer) }) {
                    Icon(Icons.Outlined.ContentCopy, contentDescription = "Copy live shell output", tint = CognosColors.TextMuted, modifier = Modifier.size(18.dp))
                }
            }
            if (connected) OutlinedButton(onClick = onDisconnect) { Text("Disconnect") } else Button(onClick = onConnect) { Text("Connect") }
        }
        Text(
            "Streams the Alpine /bin/sh output. This stream is view-only here: commands you type run as one-shot commands.",
            style = MaterialTheme.typography.labelMedium,
            color = CognosColors.TextMuted,
        )
        SelectionContainer {
            Text(
                if (buffer.isBlank()) "Tap Connect to stream the live shell." else clipForDisplay(buffer),
                style = mono,
                color = if (buffer.isBlank()) CognosColors.TextMuted else CognosColors.TextPrimary,
            )
        }
    }
}

@Composable
private fun ProcessList(
    processes: List<ProcInfo>,
    stoppingId: Long?,
    onRefresh: () -> Unit,
    onStop: (ProcInfo) -> Unit,
) {
    Column(
        modifier = Modifier.fillMaxWidth().heightIn(max = 480.dp).verticalScroll(rememberScrollState()),
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text(
                "Supervised processes",
                style = MaterialTheme.typography.titleMedium.copy(fontWeight = FontWeight.SemiBold),
                modifier = Modifier.weight(1f),
            )
            TextButton(onClick = onRefresh) { Text("Refresh") }
        }
        if (processes.isEmpty()) {
            Text("No supervised processes.", style = MaterialTheme.typography.bodyMedium, color = CognosColors.TextMuted)
        } else {
            processes.forEach { p ->
                Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        Text(
                            p.name.orEmpty().ifBlank { "Process ${p.id}" },
                            style = MaterialTheme.typography.bodyLarge,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.weight(1f),
                        )
                        StatusPill(procTone(p), p.status.orEmpty().ifBlank { "unknown" })
                    }
                    Text(
                        "pid ${p.pid ?: "—"} · exit ${p.exit_code ?: "—"}" + (p.command?.takeIf { it.isNotBlank() }?.let { " · $it" } ?: ""),
                        style = MaterialTheme.typography.labelMedium.copy(fontFamily = FontFamily.Monospace),
                        color = CognosColors.TextMuted,
                        maxLines = 2,
                        overflow = TextOverflow.Ellipsis,
                    )
                    if (p.status == "running") {
                        OutlinedButton(onClick = { onStop(p) }, enabled = stoppingId != p.id) {
                            if (stoppingId == p.id) {
                                CircularProgressIndicator(Modifier.size(16.dp), strokeWidth = 2.dp)
                            } else {
                                Text("Stop", color = MaterialTheme.colorScheme.error)
                            }
                        }
                    }
                }
            }
        }
    }
}

// ---------------------------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------------------------

/** Jumps to the very end of the list, including the tail of a tall last item. */
private suspend fun LazyListState.scrollToEnd() {
    val lastIndex = layoutInfo.totalItemsCount - 1
    if (lastIndex < 0) return
    scrollToItem(lastIndex)
    scrollBy(1_000_000f)
}

/** Heuristic status mapping (see plan §9): confirm real strings from the daemon. */
private fun procTone(p: ProcInfo): StatusTone {
    val s = p.status.orEmpty().lowercase()
    return when {
        s == "running" -> StatusTone.Active
        s.contains("fail") || s.contains("error") || (p.exit_code != null && p.exit_code != 0) -> StatusTone.Failed
        p.exit_code == 0 -> StatusTone.Done
        else -> StatusTone.Neutral
    }
}

private fun readableBytes(bytes: Long): String {
    val units = listOf("B", "KiB", "MiB", "GiB", "TiB")
    var v = bytes.toDouble()
    var i = 0
    while (v >= 1024 && i < units.lastIndex) { v /= 1024; i++ }
    return "%.1f %s".format(v, units[i])
}
