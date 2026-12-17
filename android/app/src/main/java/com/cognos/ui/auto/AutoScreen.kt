package com.cognos.ui.auto

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.asPaddingValues
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.navigationBars
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.Bolt
import androidx.compose.material.icons.outlined.Close
import androidx.compose.material.icons.outlined.Favorite
import androidx.compose.material.icons.outlined.Inbox
import androidx.compose.material.icons.outlined.Notifications
import androidx.compose.material.icons.outlined.SmartToy
import androidx.compose.material.icons.outlined.Snooze
import androidx.compose.material3.Button
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.SwipeToDismissBox
import androidx.compose.material3.SwipeToDismissBoxValue
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
import androidx.compose.material3.rememberSwipeToDismissBoxState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.semantics.CustomAccessibilityAction
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.customActions
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.lifecycle.viewmodel.compose.viewModel
import com.cognos.data.api.Automation
import com.cognos.data.api.InboxNotification
import com.cognos.ui.components.AmbientBackdrop
import com.cognos.ui.components.ContentCard
import com.cognos.ui.components.EmptyState
import com.cognos.ui.components.ErrorState
import com.cognos.ui.components.GlassActionToast
import com.cognos.ui.components.GlassSheet
import com.cognos.ui.components.GlassStrength
import com.cognos.ui.components.GlassToast
import com.cognos.ui.components.GroupCard
import com.cognos.ui.components.InfoRow
import com.cognos.ui.components.InlineNote
import com.cognos.ui.components.LoadingState
import com.cognos.ui.components.LocalContentTopInset
import com.cognos.ui.components.ProvideGlass
import com.cognos.ui.components.RowDivider
import com.cognos.ui.components.SectionLabel
import com.cognos.ui.components.SegmentedTabs
import com.cognos.ui.components.StatusPill
import com.cognos.ui.components.StatusTone
import com.cognos.ui.components.TagChip
import com.cognos.ui.components.glass
import com.cognos.ui.components.glassSource
import com.cognos.ui.components.rememberGlassState
import com.cognos.ui.components.relativeTime
import com.cognos.ui.components.untilTime
import com.cognos.ui.theme.CognosColors
import com.cognos.ui.theme.rememberReducedMotion

/**
 * Auto: what needs you (Inbox) and what runs on its own (Automations).
 * Edge-to-edge under the shell's glass bar; a glass segmented control floats on top.
 * Inbox rows swipe (right = snooze 1 h, left = dismiss) with an Undo toast; every action is also
 * reachable from the detail sheet and via TalkBack custom actions.
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun AutoScreen(modifier: Modifier = Modifier) {
    val vm: AutoViewModel = viewModel()
    val state by vm.state.collectAsState()
    val glass = rememberGlassState()
    val topInset = LocalContentTopInset.current
    val navBottom = WindowInsets.navigationBars.asPaddingValues().calculateBottomPadding()

    var tab by rememberSaveable { mutableIntStateOf(0) }
    var selected by remember { mutableStateOf<InboxNotification?>(null) }
    var shown by remember { mutableStateOf<InboxNotification?>(null) }
    var selectedRule by remember { mutableStateOf<Automation?>(null) }
    var shownRule by remember { mutableStateOf<Automation?>(null) }
    LaunchedEffect(selected) { if (selected != null) shown = selected }
    LaunchedEffect(selectedRule) { if (selectedRule != null) shownRule = selectedRule }

    val visible = remember(state.inbox, state.hidden) { state.inbox.filter { it.id !in state.hidden } }
    val unread = visible.count { it.read == false }

    BackHandler(enabled = selected != null || selectedRule != null) {
        selected = null
        selectedRule = null
    }

    val contentTop = topInset + 52.dp + 8.dp

    ProvideGlass(glass) {
        Box(modifier = modifier.fillMaxSize()) {
            Box(modifier = Modifier.fillMaxSize().glassSource(glass)) {
                AmbientBackdrop()
                if (tab == 0) {
                    InboxPane(
                        state = state,
                        visible = visible,
                        contentPadding = PaddingValues(start = 16.dp, end = 16.dp, top = contentTop, bottom = navBottom + 24.dp),
                        onRefresh = { vm.refresh() },
                        onBand = { vm.setBandFilter(it) },
                        onOpen = { selected = it },
                        onSnooze = { vm.act(it, "snooze") },
                        onDismiss = { vm.act(it, "dismiss") },
                    )
                } else {
                    AutomationsPane(
                        state = state,
                        contentPadding = PaddingValues(start = 16.dp, end = 16.dp, top = contentTop, bottom = navBottom + 24.dp),
                        onRefresh = { vm.refresh() },
                        onOpen = { selectedRule = it },
                    )
                }
            }

            // Sticky glass control (Memory/Memories pattern).
            Box(
                modifier = Modifier
                    .align(Alignment.TopCenter)
                    .fillMaxWidth()
                    .padding(start = 16.dp, end = 16.dp, top = topInset + 4.dp)
                    .glass(RoundedCornerShape(16.dp), GlassStrength.Chip)
                    .padding(2.dp),
            ) {
                SegmentedTabs(
                    labels = listOf("Inbox", "Automations"),
                    badges = listOf(unread, 0),
                    selected = tab,
                    onSelect = { tab = it },
                )
            }

            GlassActionToast(message = state.pending?.label, actionLabel = "Undo", onAction = { vm.undo() })
            GlassToast(message = state.msg, onDismiss = { vm.clearMsg() })

            GlassSheet(visible = selected != null, onDismiss = { selected = null }) {
                shown?.let { n ->
                    NotificationDetail(
                        n = n,
                        onAction = { action ->
                            vm.act(n, action)
                            selected = null
                        },
                    )
                }
            }
            GlassSheet(visible = selectedRule != null, onDismiss = { selectedRule = null }) {
                shownRule?.let { rule ->
                    RuleDetail(
                        rule = rule,
                        fires = state.fires[rule.id],
                        onLoad = { vm.loadFires(rule.id) },
                    )
                }
            }
        }
    }
}

// ---------------------------------------------------------------------------------------------
// Inbox
// ---------------------------------------------------------------------------------------------

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun InboxPane(
    state: AutoUiState,
    visible: List<InboxNotification>,
    contentPadding: PaddingValues,
    onRefresh: () -> Unit,
    onBand: (String) -> Unit,
    onOpen: (InboxNotification) -> Unit,
    onSnooze: (InboxNotification) -> Unit,
    onDismiss: (InboxNotification) -> Unit,
) {
    val reduced = rememberReducedMotion()
    PullToRefreshBox(isRefreshing = state.loading, onRefresh = onRefresh, modifier = Modifier.fillMaxSize()) {
        LazyColumn(
            modifier = Modifier.fillMaxSize(),
            contentPadding = contentPadding,
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            item(key = "bands") { BandRow(selected = state.bandFilter, counts = state.bandCounts, onSelect = onBand) }
            when {
                state.loading && state.inbox.isEmpty() ->
                    item(key = "loading") { LoadingState(modifier = Modifier.height(280.dp)) }
                state.error != null && state.inbox.isEmpty() ->
                    item(key = "error") {
                        ErrorState(
                            title = "Inbox unavailable",
                            message = state.error ?: "Daemon unreachable.",
                            onRetry = onRefresh,
                            modifier = Modifier.height(300.dp),
                        )
                    }
                visible.isEmpty() ->
                    item(key = "empty") {
                        EmptyState(
                            title = if (state.bandFilter.isBlank()) "Inbox empty" else "Nothing in “${state.bandFilter}”",
                            message = if (state.bandFilter.isBlank()) {
                                "Agent completions, rule failures and health digests land here."
                            } else {
                                "Switch to All to see everything."
                            },
                            icon = Icons.Outlined.Inbox,
                            modifier = Modifier.height(300.dp),
                        )
                    }
                else -> {
                    item(key = "hint") {
                        Text(
                            "Swipe right to snooze for an hour · left to dismiss",
                            style = MaterialTheme.typography.labelSmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                            modifier = Modifier.padding(start = 4.dp),
                        )
                    }
                    items(visible, key = { it.id }) { n ->
                        InboxRow(
                            n = n,
                            onOpen = { onOpen(n) },
                            onSnooze = { onSnooze(n) },
                            onDismiss = { onDismiss(n) },
                            modifier = if (reduced) Modifier else Modifier.animateItem(),
                        )
                    }
                }
            }
        }
    }
}

@Composable
private fun BandRow(selected: String, counts: com.cognos.data.api.SignalInboxResponse.BandCounts?, onSelect: (String) -> Unit) {
    val bands = listOf(
        Triple("", "All", null as Color?),
        Triple("now", "Now", CognosColors.Amber),
        Triple("soon", "Soon", CognosColors.Accent),
        Triple("later", "Later", CognosColors.TextMuted),
        Triple("quiet", "Quiet", CognosColors.TextMuted.copy(alpha = 0.6f)),
    )
    Row(
        modifier = Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()),
        horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        bands.forEach { (value, label, dot) ->
            val count = when (value) {
                "now" -> counts?.now
                "soon" -> counts?.soon
                "later" -> counts?.later
                "quiet" -> counts?.quiet
                else -> null
            }
            BandChip(label = label, count = count, dot = dot, selected = selected == value, onClick = { onSelect(value) })
        }
    }
}

@Composable
private fun BandChip(label: String, count: Int?, dot: Color?, selected: Boolean, onClick: () -> Unit) {
    val shape = RoundedCornerShape(20.dp)
    val desc = "Filter inbox: $label" + (if (count != null) ", $count" else "") + (if (selected) ", selected" else "")
    Row(
        modifier = Modifier
            .clip(shape)
            .background(if (selected) CognosColors.Accent.copy(alpha = 0.22f) else Color.White.copy(alpha = 0.07f))
            .border(0.5.dp, if (selected) CognosColors.Accent.copy(alpha = 0.6f) else Color.Transparent, shape)
            .clickable(onClick = onClick)
            .padding(horizontal = 14.dp, vertical = 10.dp)
            .semantics { contentDescription = desc },
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(7.dp),
    ) {
        if (dot != null) Box(Modifier.size(7.dp).clip(CircleShape).background(dot))
        Text(
            label,
            style = MaterialTheme.typography.labelLarge,
            color = if (selected) Color.White else MaterialTheme.colorScheme.onSurfaceVariant,
        )
        if (count != null && count > 0) {
            Text(count.toString(), style = MaterialTheme.typography.labelMedium, color = CognosColors.TextMuted)
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun InboxRow(
    n: InboxNotification,
    onOpen: () -> Unit,
    onSnooze: () -> Unit,
    onDismiss: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val snooze by rememberUpdatedState(onSnooze)
    val dismiss by rememberUpdatedState(onDismiss)
    val swipe = rememberSwipeToDismissBoxState(
        confirmValueChange = { v ->
            when (v) {
                SwipeToDismissBoxValue.StartToEnd -> { snooze(); true }
                SwipeToDismissBoxValue.EndToStart -> { dismiss(); true }
                else -> false
            }
        },
    )
    val band = n.priority_band ?: "later"
    val unread = n.read == false

    SwipeToDismissBox(
        state = swipe,
        modifier = modifier,
        backgroundContent = {
            val dir = swipe.dismissDirection
            val snoozing = dir == SwipeToDismissBoxValue.StartToEnd
            val dismissing = dir == SwipeToDismissBoxValue.EndToStart
            Box(
                modifier = Modifier
                    .fillMaxSize()
                    .clip(RoundedCornerShape(20.dp))
                    .background(
                        when {
                            snoozing -> CognosColors.Accent.copy(alpha = 0.28f)
                            dismissing -> Color.White.copy(alpha = 0.12f)
                            else -> Color.Transparent
                        },
                    )
                    .padding(horizontal = 20.dp),
                contentAlignment = if (snoozing) Alignment.CenterStart else Alignment.CenterEnd,
            ) {
                if (snoozing || dismissing) {
                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        Icon(
                            if (snoozing) Icons.Outlined.Snooze else Icons.Outlined.Close,
                            contentDescription = null,
                            tint = Color.White,
                        )
                        Text(if (snoozing) "Snooze 1 h" else "Dismiss", color = Color.White, style = MaterialTheme.typography.labelLarge)
                    }
                }
            }
        },
    ) {
        ContentCard(
            onClick = onOpen,
            modifier = Modifier.semantics(mergeDescendants = true) {
                stateDescription = (if (unread) "Unread. " else "") + "$band priority"
                customActions = listOf(
                    CustomAccessibilityAction("Snooze for 1 hour") { onSnooze(); true },
                    CustomAccessibilityAction("Dismiss") { onDismiss(); true },
                )
            },
        ) {
            Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                KindTile(n.kind, band)
                Column(Modifier.weight(1f)) {
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        if (unread) {
                            Box(Modifier.size(8.dp).clip(CircleShape).background(CognosColors.Accent))
                            Spacer(Modifier.width(6.dp))
                        }
                        Text(
                            n.title.orEmpty(),
                            style = MaterialTheme.typography.bodyLarge,
                            fontWeight = if (unread) FontWeight.SemiBold else FontWeight.Normal,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.weight(1f),
                        )
                        Spacer(Modifier.width(8.dp))
                        Text(
                            relativeTime(n.created_at),
                            style = MaterialTheme.typography.labelSmall,
                            color = CognosColors.TextMuted,
                        )
                    }
                    n.body?.takeIf { it.isNotBlank() }?.let { body ->
                        Text(
                            body,
                            style = MaterialTheme.typography.bodyMedium,
                            color = CognosColors.TextSecondary,
                            maxLines = 2,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.padding(top = 2.dp),
                        )
                    }
                    if (band == "now" || band == "soon") {
                        Row(
                            modifier = Modifier.padding(top = 8.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            StatusPill(bandTone(band), band.replaceFirstChar { it.uppercase() })
                            n.priority_reasons.firstOrNull()?.let {
                                Text(
                                    it,
                                    style = MaterialTheme.typography.labelSmall,
                                    color = CognosColors.TextMuted,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                            }
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun KindTile(kind: String?, band: String, size: Dp = 40.dp) {
    val k = kind.orEmpty().lowercase()
    val icon = when {
        "agent" in k || "task" in k -> Icons.Outlined.SmartToy
        "rule" in k || "automation" in k || "schedule" in k || "cron" in k -> Icons.Outlined.Bolt
        "health" in k || "digest" in k -> Icons.Outlined.Favorite
        else -> Icons.Outlined.Notifications
    }
    val c = if (band == "now") CognosColors.Amber else CognosColors.Accent
    Box(
        modifier = Modifier.size(size).clip(RoundedCornerShape(12.dp)).background(c.copy(alpha = 0.16f)),
        contentAlignment = Alignment.Center,
    ) { Icon(icon, contentDescription = null, tint = c, modifier = Modifier.size(22.dp)) }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun NotificationDetail(n: InboxNotification, onAction: (String) -> Unit) {
    val band = n.priority_band ?: "later"
    Column(
        modifier = Modifier.fillMaxWidth().heightIn(max = 480.dp).verticalScroll(rememberScrollState()),
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
            KindTile(n.kind, band)
            Column(Modifier.weight(1f)) {
                Text(n.title.orEmpty(), style = MaterialTheme.typography.titleMedium.copy(fontWeight = FontWeight.SemiBold))
                Text(relativeTime(n.created_at), style = MaterialTheme.typography.labelMedium, color = CognosColors.TextMuted)
            }
        }
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            StatusPill(bandTone(band), band.replaceFirstChar { it.uppercase() })
            n.priority_score?.let { TagChip("score $it", CognosColors.TextMuted) }
        }
        if (n.priority_reasons.isNotEmpty()) {
            FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                n.priority_reasons.forEach { TagChip(it) }
            }
        }
        n.body?.takeIf { it.isNotBlank() }?.let { body ->
            SelectionContainer { Text(body, style = MaterialTheme.typography.bodyLarge) }
        }
        Button(onClick = { onAction("done") }, modifier = Modifier.fillMaxWidth()) { Text("Mark done") }
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            OutlinedButton(onClick = { onAction("snooze") }, modifier = Modifier.weight(1f)) { Text("Snooze 1 h") }
            OutlinedButton(onClick = { onAction("dismiss") }, modifier = Modifier.weight(1f)) { Text("Dismiss") }
        }
    }
}

// ---------------------------------------------------------------------------------------------
// Automations
// ---------------------------------------------------------------------------------------------

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun AutomationsPane(
    state: AutoUiState,
    contentPadding: PaddingValues,
    onRefresh: () -> Unit,
    onOpen: (Automation) -> Unit,
) {
    val reduced = rememberReducedMotion()
    PullToRefreshBox(isRefreshing = state.automationsLoading, onRefresh = onRefresh, modifier = Modifier.fillMaxSize()) {
        LazyColumn(
            modifier = Modifier.fillMaxSize(),
            contentPadding = contentPadding,
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            when {
                state.automationsLoading && state.automations.isEmpty() ->
                    item(key = "loading") { LoadingState(modifier = Modifier.height(280.dp)) }
                state.automationsError != null && state.automations.isEmpty() ->
                    item(key = "error") {
                        ErrorState(
                            title = "Automations unavailable",
                            message = state.automationsError,
                            onRetry = onRefresh,
                            modifier = Modifier.height(300.dp),
                        )
                    }
                state.automations.isEmpty() ->
                    item(key = "empty") {
                        EmptyState(
                            title = "No rules yet",
                            message = "Ask Cronos in chat to schedule something and it will show up here.",
                            icon = Icons.Outlined.Bolt,
                            modifier = Modifier.height(300.dp),
                        )
                    }
                else -> {
                    item(key = "count") { SectionLabel("Rules · ${state.automations.size}") }
                    items(state.automations, key = { it.id }) { rule ->
                        RuleCard(
                            rule = rule,
                            onOpen = { onOpen(rule) },
                            modifier = if (reduced) Modifier else Modifier.animateItem(),
                        )
                    }
                }
            }
        }
    }
}

@Composable
private fun RuleCard(rule: Automation, onOpen: () -> Unit, modifier: Modifier = Modifier) {
    val on = rule.enabled == true
    Box(modifier) {
        ContentCard(
            onClick = onOpen,
            modifier = Modifier.semantics(mergeDescendants = true) {
                stateDescription = if (on) "Enabled" else "Paused"
            },
        ) {
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text(
                        rule.name.orEmpty().ifBlank { "Untitled rule" },
                        style = MaterialTheme.typography.titleSmall.copy(fontWeight = FontWeight.SemiBold),
                        maxLines = 2,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.weight(1f),
                    )
                    StatusPill(if (on) StatusTone.Active else StatusTone.Neutral, if (on) "On" else "Paused")
                }
                Row(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
                    val trigger = listOfNotNull(rule.trigger_kind, rule.trigger_expr?.takeIf { it.isNotBlank() }).joinToString(" · ")
                    if (trigger.isNotBlank()) TagChip(trigger, modifier = Modifier.weight(1f, fill = false))
                    rule.action?.takeIf { it.isNotBlank() }?.let { TagChip("→ $it", CognosColors.TextMuted, Modifier.weight(1f, fill = false)) }
                }
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    if (rule.last_status.isNullOrBlank()) {
                        Text("Hasn't fired yet", style = MaterialTheme.typography.labelMedium, color = CognosColors.TextMuted)
                    } else {
                        StatusPill(fireTone(rule.last_status), rule.last_status)
                        Text(relativeTime(rule.last_fire_at), style = MaterialTheme.typography.labelMedium, color = CognosColors.TextMuted)
                    }
                    if (on && !rule.next_fire_at.isNullOrBlank()) {
                        Spacer(Modifier.weight(1f))
                        Text(
                            "Next " + untilTime(rule.next_fire_at),
                            style = MaterialTheme.typography.labelMedium,
                            color = CognosColors.AccentSoft,
                        )
                    }
                }
                rule.last_error?.takeIf { it.isNotBlank() }?.let {
                    Text(
                        it,
                        style = MaterialTheme.typography.labelMedium,
                        color = CognosColors.ErrorRed,
                        maxLines = 2,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun RuleDetail(rule: Automation, fires: FiresUi?, onLoad: () -> Unit) {
    LaunchedEffect(rule.id) { onLoad() }
    val on = rule.enabled == true
    Column(
        modifier = Modifier.fillMaxWidth().heightIn(max = 480.dp).verticalScroll(rememberScrollState()),
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
            Box(
                modifier = Modifier.size(40.dp).clip(RoundedCornerShape(12.dp)).background(CognosColors.Accent.copy(alpha = 0.16f)),
                contentAlignment = Alignment.Center,
            ) { Icon(Icons.Outlined.Bolt, contentDescription = null, tint = CognosColors.Accent, modifier = Modifier.size(22.dp)) }
            Text(
                rule.name.orEmpty().ifBlank { "Untitled rule" },
                style = MaterialTheme.typography.titleMedium.copy(fontWeight = FontWeight.SemiBold),
                modifier = Modifier.weight(1f),
            )
            StatusPill(if (on) StatusTone.Active else StatusTone.Neutral, if (on) "On" else "Paused")
        }
        GroupCard {
            InfoRow("Trigger", listOfNotNull(rule.trigger_kind, rule.trigger_expr?.takeIf { it.isNotBlank() }).joinToString(" · ").ifBlank { "—" })
            RowDivider()
            InfoRow("Action", rule.action?.ifBlank { null } ?: "—")
            RowDivider()
            InfoRow("Next run", if (on) untilTime(rule.next_fire_at).ifBlank { "—" } else "Paused")
            RowDivider()
            InfoRow("Last run", relativeTime(rule.last_fire_at).ifBlank { "Never" })
        }
        rule.action_payload?.takeIf { it.isNotBlank() && it != "{}" && it != "null" }?.let { payload ->
            SectionLabel("Payload")
            SelectionContainer {
                Text(
                    payload.take(1200),
                    style = MaterialTheme.typography.labelMedium.copy(fontFamily = FontFamily.Monospace),
                    color = CognosColors.TextSecondary,
                    modifier = Modifier
                        .fillMaxWidth()
                        .clip(RoundedCornerShape(12.dp))
                        .background(CognosColors.SurfaceLowest)
                        .padding(12.dp),
                )
            }
        }
        rule.last_error?.takeIf { it.isNotBlank() }?.let { InlineNote(it, isError = true) }

        SectionLabel("History")
        when {
            fires == null || fires.loading -> Text("Loading…", style = MaterialTheme.typography.bodyMedium, color = CognosColors.TextMuted)
            fires.error != null -> Row(verticalAlignment = Alignment.CenterVertically) {
                Text(
                    fires.error,
                    style = MaterialTheme.typography.bodyMedium,
                    color = CognosColors.ErrorRed,
                    modifier = Modifier.weight(1f),
                )
                TextButton(onClick = onLoad) { Text("Retry") }
            }
            fires.rows.isEmpty() -> Text("It hasn't fired yet.", style = MaterialTheme.typography.bodyMedium, color = CognosColors.TextMuted)
            else -> Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                fires.rows.take(20).forEach { f ->
                    Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
                        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            StatusPill(fireTone(f.status), f.status.orEmpty().ifBlank { "fired" })
                            Text(relativeTime(f.fired_at), style = MaterialTheme.typography.labelMedium, color = CognosColors.TextMuted)
                        }
                        f.detail?.takeIf { it.isNotBlank() }?.let {
                            Text(
                                it,
                                style = MaterialTheme.typography.labelMedium.copy(fontFamily = FontFamily.Monospace),
                                color = CognosColors.TextSecondary,
                                maxLines = 3,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                    }
                }
            }
        }
        InlineNote("Editing or removing rules from this screen isn't available yet.", isError = false)
    }
}

// ---------------------------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------------------------

private fun bandTone(band: String) = when (band) {
    "now" -> StatusTone.Waiting
    "soon" -> StatusTone.Active
    else -> StatusTone.Neutral
}

/** Heuristic (see plan §9): real fire statuses should be confirmed against the daemon. */
private fun fireTone(status: String?): StatusTone {
    val s = status.orEmpty().trim().lowercase()
    return when {
        s.isBlank() -> StatusTone.Neutral
        s.contains("fail") || s.contains("error") -> StatusTone.Failed
        s == "ok" || s.startsWith("ok") || s.contains("success") || s == "done" || s == "fired" -> StatusTone.Done
        s.contains("skip") || s.contains("wait") || s.contains("pending") -> StatusTone.Waiting
        else -> StatusTone.Neutral
    }
}
