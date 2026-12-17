package com.cognos.ui.chats

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.asPaddingValues
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.navigationBars
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBars
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.Mic
import androidx.compose.material.icons.outlined.Search
import androidx.compose.material.icons.outlined.Today
import androidx.compose.material.icons.outlined.Edit
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import com.cognos.ui.components.AmbientBackdrop
import com.cognos.ui.components.CognosOrb
import com.cognos.ui.components.ErrorState
import com.cognos.ui.components.GlassIconButton
import com.cognos.ui.components.GlassStrength
import com.cognos.ui.components.GlassTopBar
import com.cognos.ui.components.LoadingState
import com.cognos.ui.components.OrbPhase
import com.cognos.ui.components.ProvideGlass
import com.cognos.ui.components.glass
import com.cognos.ui.components.glassSource
import com.cognos.ui.components.rememberGlassState
import com.cognos.ui.theme.CognosColors
import com.cognos.ui.theme.CognosSpacing
import com.cognos.ui.theme.rememberReducedMotion
import java.time.Instant
import java.time.LocalDate
import java.time.LocalDateTime
import java.time.OffsetDateTime
import java.time.ZoneId
import java.time.ZoneOffset
import java.time.format.DateTimeFormatter
import java.time.format.TextStyle
import java.util.Locale

/**
 * The central screen: AI chat history as a normal messaging list (not a drawer).
 * Header orb opens Sections; the bottom pill starts a new chat.
 */
@Composable
fun ChatsScreen(
    state: ChatsUiState,
    activeSessionId: Long,
    streaming: Boolean,
    orbPhase: OrbPhase,
    approvalCount: Int,
    inboxCount: Int,
    onOpen: (Long) -> Unit,
    onNew: () -> Unit,
    onOpenSections: () -> Unit,
    onOpenToday: () -> Unit,
    onRetry: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val glass = rememberGlassState()
    val reduced = rememberReducedMotion()
    var query by remember { mutableStateOf("") }
    val topInset = WindowInsets.statusBars.asPaddingValues().calculateTopPadding() + 56.dp
    val navBottom = WindowInsets.navigationBars.asPaddingValues().calculateBottomPadding()

    ProvideGlass(glass) {
        Box(modifier = modifier.fillMaxSize()) {
            Box(modifier = Modifier.fillMaxSize().glassSource(glass)) {
                AmbientBackdrop()
                when {
                    state.loading && state.items.isEmpty() ->
                        LoadingState(modifier = Modifier.padding(top = topInset))
                    state.error != null && state.items.isEmpty() ->
                        ErrorState(
                            title = "Chats unavailable",
                            message = state.error,
                            onRetry = onRetry,
                            modifier = Modifier.padding(top = topInset),
                        )
                    else -> {
                        val shown = remember(state.items, query) {
                            val q = query.trim()
                            if (q.isEmpty()) state.items
                            else state.items.filter {
                                it.title.contains(q, ignoreCase = true) || it.preview.contains(q, ignoreCase = true)
                            }
                        }
                        LazyColumn(
                            modifier = Modifier.fillMaxSize(),
                            contentPadding = PaddingValues(top = topInset + 4.dp, bottom = 104.dp + navBottom),
                        ) {
                            item(key = "search") { SearchField(query, { query = it }) }
                            if (approvalCount + inboxCount > 0) {
                                item(key = "needs-you") {
                                    NeedsYouCard(approvalCount, inboxCount, onOpenToday)
                                }
                            }
                            if (state.items.isEmpty()) {
                                item(key = "empty") { EmptyChats(onNew) }
                            } else if (shown.isEmpty()) {
                                item(key = "no-match") {
                                    Text(
                                        "No chats match “$query”.",
                                        style = MaterialTheme.typography.bodyMedium,
                                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                                        modifier = Modifier.padding(CognosSpacing.xl),
                                    )
                                }
                            } else {
                                items(shown, key = { it.id }) { item ->
                                    ChatRow(
                                        item = item,
                                        active = item.id == activeSessionId,
                                        streaming = streaming && item.id == activeSessionId,
                                        onClick = { onOpen(item.id) },
                                    )
                                }
                            }
                        }
                    }
                }
            }

            GlassTopBar(
                title = "Chats",
                leading = {
                    Box(
                        modifier = Modifier
                            .size(40.dp)
                            .glass(CircleShape, GlassStrength.Chip)
                            .clickable(onClick = onOpenSections)
                            .semantics { contentDescription = "Sections" },
                        contentAlignment = Alignment.Center,
                    ) {
                        CognosOrb(phase = orbPhase, size = 28.dp, staticMode = reduced, motes = false)
                    }
                },
                trailing = {
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        GlassIconButton(
                            icon = Icons.Outlined.Today,
                            contentDescription = "Today",
                            onClick = onOpenToday,
                            badge = approvalCount + inboxCount,
                        )
                        GlassIconButton(Icons.Outlined.Edit, "New chat", onNew)
                    }
                },
                modifier = Modifier.align(Alignment.TopCenter),
            )

            // One big, obvious way to start talking. Not a nav bar.
            Box(
                modifier = Modifier
                    .align(Alignment.BottomCenter)
                    .navigationBarsPadding()
                    .padding(horizontal = 16.dp, vertical = 12.dp)
                    .fillMaxWidth()
                    .height(56.dp)
                    .glass(RoundedCornerShape(28.dp), GlassStrength.Panel)
                    .clickable(onClick = onNew)
                    .semantics { contentDescription = "Start a new chat" },
            ) {
                Row(
                    modifier = Modifier.fillMaxSize().padding(horizontal = 20.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Text(
                        "Message Cronos…",
                        style = MaterialTheme.typography.bodyLarge,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                        modifier = Modifier.weight(1f),
                    )
                    Icon(Icons.Outlined.Mic, contentDescription = null, tint = MaterialTheme.colorScheme.onSurfaceVariant)
                }
            }
        }
    }
}

@Composable
private fun SearchField(query: String, onChange: (String) -> Unit) {
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .padding(horizontal = 16.dp, vertical = 8.dp)
            .clip(RoundedCornerShape(14.dp))
            .background(Color.White.copy(alpha = 0.07f))
            .padding(horizontal = 12.dp, vertical = 10.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Icon(Icons.Outlined.Search, contentDescription = null, tint = MaterialTheme.colorScheme.onSurfaceVariant, modifier = Modifier.size(18.dp))
        Box(Modifier.weight(1f)) {
            if (query.isEmpty()) {
                Text("Search", style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
            BasicTextField(
                value = query,
                onValueChange = onChange,
                singleLine = true,
                textStyle = MaterialTheme.typography.bodyMedium.copy(color = MaterialTheme.colorScheme.onSurface),
                cursorBrush = SolidColor(CognosColors.Accent),
                keyboardOptions = KeyboardOptions.Default,
                modifier = Modifier.fillMaxWidth().semantics { contentDescription = "Search chats" },
            )
        }
    }
}

@Composable
private fun NeedsYouCard(approvals: Int, inbox: Int, onClick: () -> Unit) {
    val parts = buildList {
        if (approvals > 0) add(if (approvals == 1) "1 approval" else "$approvals approvals")
        if (inbox > 0) add("$inbox unread")
    }
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .padding(horizontal = 16.dp, vertical = 6.dp)
            .clip(RoundedCornerShape(18.dp))
            .background(CognosColors.Accent.copy(alpha = 0.16f))
            .clickable(onClick = onClick)
            .padding(horizontal = 16.dp, vertical = 14.dp)
            .semantics { contentDescription = "Needs you: ${parts.joinToString(", ")}. Open Today." },
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Column(Modifier.weight(1f)) {
            Text("Needs you", style = MaterialTheme.typography.titleSmall, color = MaterialTheme.colorScheme.onSurface)
            Text(parts.joinToString(" · "), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
        Text("Today →", style = MaterialTheme.typography.labelLarge, color = CognosColors.Accent)
    }
}

@Composable
private fun EmptyChats(onNew: () -> Unit) {
    Column(
        modifier = Modifier.fillMaxWidth().padding(top = 72.dp, start = 32.dp, end = 32.dp),
        horizontalAlignment = Alignment.CenterHorizontally,
    ) {
        Text("No chats yet", style = MaterialTheme.typography.titleMedium, color = MaterialTheme.colorScheme.onSurface)
        Spacer(Modifier.height(6.dp))
        Text(
            "Start one below. Your conversations will live here.",
            style = MaterialTheme.typography.bodyMedium,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        Spacer(Modifier.height(16.dp))
        Text(
            "New chat",
            style = MaterialTheme.typography.labelLarge,
            color = CognosColors.Accent,
            modifier = Modifier
                .clip(RoundedCornerShape(20.dp))
                .clickable(onClick = onNew)
                .padding(horizontal = 16.dp, vertical = 8.dp),
        )
    }
}

@Composable
private fun ChatRow(item: ChatListItem, active: Boolean, streaming: Boolean, onClick: () -> Unit) {
    Column {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .clickable(onClick = onClick)
                .padding(horizontal = 16.dp, vertical = 10.dp)
                .semantics { contentDescription = "${item.title}. ${item.preview}" },
            horizontalArrangement = Arrangement.spacedBy(12.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Avatar(item.title, active, streaming)
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Text(
                        item.title,
                        style = MaterialTheme.typography.titleSmall.copy(fontWeight = FontWeight.SemiBold),
                        color = MaterialTheme.colorScheme.onSurface,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.weight(1f),
                    )
                    Spacer(Modifier.width(8.dp))
                    Text(
                        listTime(item.whenIso),
                        style = MaterialTheme.typography.labelSmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
                Text(
                    if (streaming) "Thinking…" else item.preview,
                    style = MaterialTheme.typography.bodyMedium,
                    color = if (streaming) CognosColors.Accent else MaterialTheme.colorScheme.onSurfaceVariant,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                )
            }
        }
        // inset hairline, starts under the title like Messages
        Box(
            modifier = Modifier
                .padding(start = 76.dp)
                .fillMaxWidth()
                .height(0.5.dp)
                .background(Color.White.copy(alpha = 0.07f)),
        )
    }
}

@Composable
private fun Avatar(title: String, active: Boolean, streaming: Boolean) {
    val initial = title.firstOrNull { it.isLetterOrDigit() }?.uppercaseChar()?.toString() ?: "C"
    Box(contentAlignment = Alignment.Center) {
        Box(
            modifier = Modifier
                .size(48.dp)
                .clip(CircleShape)
                .background(
                    Brush.verticalGradient(
                        listOf(
                            if (active) CognosColors.AccentSoft else Color(0xFF3A4150),
                            if (active) CognosColors.Accent else Color(0xFF232830),
                        ),
                    ),
                ),
            contentAlignment = Alignment.Center,
        ) {
            Text(initial, style = MaterialTheme.typography.titleMedium, color = Color.White)
        }
        if (streaming) {
            Box(
                modifier = Modifier
                    .align(Alignment.BottomEnd)
                    .size(12.dp)
                    .clip(CircleShape)
                    .background(CognosColors.Backdrop)
                    .padding(2.dp)
                    .clip(CircleShape)
                    .background(CognosColors.Accent),
            )
        }
    }
}

private fun parseWhen(iso: String?): Instant? {
    if (iso.isNullOrBlank()) return null
    return runCatching { Instant.parse(iso) }.getOrNull()
        ?: runCatching { OffsetDateTime.parse(iso).toInstant() }.getOrNull()
        ?: runCatching { LocalDateTime.parse(iso.replace(' ', 'T')).toInstant(ZoneOffset.UTC) }.getOrNull()
}

private fun listTime(iso: String?): String {
    val inst = parseWhen(iso) ?: return ""
    val zone = ZoneId.systemDefault()
    val dt = inst.atZone(zone)
    val today = LocalDate.now(zone)
    val day = dt.toLocalDate()
    return when {
        day == today -> DateTimeFormatter.ofPattern("HH:mm").format(dt)
        day == today.minusDays(1) -> "Yesterday"
        day.isAfter(today.minusDays(7)) -> dt.dayOfWeek.getDisplayName(TextStyle.SHORT, Locale.getDefault())
        else -> DateTimeFormatter.ofPattern("d MMM").format(dt)
    }
}
