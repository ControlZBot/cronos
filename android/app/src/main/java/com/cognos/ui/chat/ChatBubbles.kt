package com.cognos.ui.chat

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.border
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.asPaddingValues
import androidx.compose.foundation.layout.statusBars
import androidx.compose.foundation.layout.navigationBars
import androidx.compose.foundation.layout.ime
import androidx.compose.foundation.layout.union
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.material.icons.outlined.GridView
import androidx.compose.material3.TextField
import androidx.compose.material3.TextFieldDefaults
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.layout.onSizeChanged
import com.cognos.ui.components.AmbientBackdrop
import com.cognos.ui.components.GlassBackButton
import com.cognos.ui.components.GlassIconButton
import com.cognos.ui.components.GlassPanel
import com.cognos.ui.components.GlassStrength
import com.cognos.ui.components.GlassTopBar
import com.cognos.ui.components.ProvideGlass
import com.cognos.ui.components.glass
import com.cognos.ui.components.glassSource
import com.cognos.ui.components.rememberGlassState
import android.Manifest
import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.content.pm.PackageManager
import android.media.MediaRecorder
import android.os.Build
import android.widget.Toast
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.animateContentSize
import androidx.compose.animation.core.CubicBezierEasing
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.scaleIn
import androidx.compose.animation.scaleOut
import androidx.compose.animation.slideInVertically
import androidx.compose.animation.slideOutVertically
import androidx.compose.animation.togetherWith
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.Image
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.Send
import androidx.compose.material.icons.outlined.AttachFile
import androidx.compose.material.icons.outlined.Check
import androidx.compose.material.icons.outlined.Close
import androidx.compose.material.icons.outlined.ContentCopy
import androidx.compose.material.icons.outlined.Mic
import androidx.compose.material.icons.outlined.Refresh
import androidx.compose.material.icons.outlined.Search
import androidx.compose.material.icons.outlined.Stop
import androidx.compose.material3.AssistChip
import androidx.compose.material3.Button
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.produceState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.graphics.Shadow
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.graphics.TransformOrigin
import androidx.compose.ui.graphics.drawscope.DrawScope
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.ui.layout.positionInRoot
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.IntOffset
import androidx.compose.ui.unit.dp
import androidx.core.content.ContextCompat
import androidx.lifecycle.viewmodel.compose.viewModel
import com.cognos.ui.components.CognosOrb
import com.cognos.ui.components.ErrorState
import com.cognos.ui.components.LoadingState
import com.cognos.ui.components.OrbPhase
import com.cognos.ui.components.TypingDots
import com.cognos.ui.theme.CognosColors
import com.cognos.ui.theme.CognosSpacing
import com.cognos.ui.theme.envelopeStep
import com.cognos.ui.theme.SeamlessMotion
import com.cognos.ui.theme.SmoothShape
import com.cognos.ui.theme.moteSeed
import com.cognos.ui.theme.rememberReducedMotion
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.withContext
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.launch
import java.io.File
import java.time.Instant
import java.time.LocalDate
import java.time.LocalDateTime
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.util.Locale

internal val LocalChatVm = androidx.compose.runtime.staticCompositionLocalOf<ChatViewModel?> { null }

// ---------- rows / grouping ----------

internal sealed interface ChatRow {
    val key: String
    val kind: String
    data class Day(val label: String) : ChatRow {
        override val key get() = "day-$label"
        override val kind get() = "day"
    }
    data class Msg(val message: ChatUiMessage) : ChatRow {
        override val key get() = "m-${message.id}"
        override val kind get() = message.role
    }
}

internal fun buildRows(messages: List<ChatUiMessage>): List<ChatRow> {
    val fmt = DateTimeFormatter.ofPattern("EEE, MMM d, yyyy", Locale.getDefault())
    val out = mutableListOf<ChatRow>()
    var lastLabel: String? = null
    for (m in messages) {
        val labelText = dayLabel(m.createdAt, fmt)
        if (labelText != lastLabel) {
            out += ChatRow.Day(labelText)
            lastLabel = labelText
        }
        out += ChatRow.Msg(m)
    }
    return out
}

@Composable
internal fun DaySeparator(label: String) {
    Box(modifier = Modifier.fillMaxWidth().padding(vertical = CognosSpacing.sm)) {
        Box(
            modifier = Modifier
                .align(Alignment.Center)
                .glass(RoundedCornerShape(28.dp), GlassStrength.Chip)
                .padding(horizontal = CognosSpacing.md, vertical = 4.dp),
        ) {
            Text(
                label,
                style = MaterialTheme.typography.labelMedium,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
        }
    }
}

// ---------- ghost send morph ----------

internal data class GhostSend(val text: String, val from: Rect?)

/**
 * The iMessage moment: the exact typed text lifts out of the composer as a
 * ghost bubble and flies (emphasized spring-feel tween on measured rects)
 * to the thread tail, where the real bubble springs in beneath it. The
 * ghost fades as it lands; the real (user) bubble with the ζ≈0.65 pop is
 * already there. Reduced motion never spawns a ghost (see sendNow).
 */
@Composable
internal fun GhostBubble(
    send: GhostSend,
    containerW: Float,
    containerH: Float,
    density: androidx.compose.ui.unit.Density,
    onDone: () -> Unit,
) {
    val from = send.from
    if (from == null || containerW <= 0f) {
        LaunchedEffect(Unit) { onDone() }
        return
    }
    val progress = remember(send.text) { androidx.compose.animation.core.Animatable(0f) }
    LaunchedEffect(send.text) {
        progress.animateTo(
            1f,
            tween(420, easing = CubicBezierEasing(0.2f, 0f, 0f, 1f)),
        )
        onDone()
    }
    val p = progress.value
    val eased = p * p * (3f - 2f * p) // smoothstep — gentle in/out
    // Start: composer pill area, right-aligned. End: thread tail, right.
    val startW = (from.width * 0.62f).coerceAtMost(with(density) { 300.dp.toPx() })
    val startX = from.right - startW - with(density) { CognosSpacing.md.toPx() }
    val startY = from.top - with(density) { 8.dp.toPx() }
    val endX = containerW - startW - with(density) { (CognosSpacing.md + 6.dp).toPx() }
    val endY = containerH - with(density) { 190.dp.toPx() } // just above composer
    val x = startX + (endX - startX) * eased
    val y = startY + (endY - startY) * eased
    val scale = 0.9f + eased * 0.1f
    val alpha = if (p > 0.82f) 1f - (p - 0.82f) / 0.18f else 1f

    Box(
        modifier = Modifier
            .offset { IntOffset(x.toInt(), y.toInt()) }
            .widthIn(max = 300.dp)
            .graphicsLayer {
                scaleX = scale
                scaleY = scale
                this.alpha = alpha.coerceIn(0f, 1f)
                transformOrigin = TransformOrigin(1f, 1f)
            },
    ) {
        Box(
            modifier = Modifier
                .background(
                    Brush.verticalGradient(listOf(CognosColors.Accent, Color(0xFF0066D6))),
                    smoothBubbleShape(true, true, true),
                )
                .padding(horizontal = CognosSpacing.lg, vertical = CognosSpacing.md),
        ) {
            Text(
                send.text,
                style = MaterialTheme.typography.bodyLarge,
                color = MaterialTheme.colorScheme.onPrimaryContainer,
                maxLines = 3,
            )
        }
    }
}

// ---------- bubble ----------

private fun smoothBubbleShape(isUser: Boolean, firstOfGroup: Boolean, lastOfGroup: Boolean) =
    com.cognos.ui.theme.smoothGroupShape(
        topStartDp = if (firstOfGroup) 22f else 14f,
        topEndDp = if (firstOfGroup) 22f else 14f,
        bottomStartDp = if (isUser) 14f else (if (lastOfGroup) 7f else 14f),
        bottomEndDp = if (isUser) (if (lastOfGroup) 7f else 14f) else 14f,
    )

@OptIn(ExperimentalFoundationApi::class)
@Composable
internal fun Bubble(
    message: ChatUiMessage,
    firstOfGroup: Boolean,
    lastOfGroup: Boolean,
    reducedMotion: Boolean,
    canRegenerate: Boolean,
    onRegenerate: () -> Unit,
    onReact: (String?) -> Unit = {},
) {
    val context = LocalContext.current
    val isUser = message.role == "user"
    val isSystem = message.role == "system"
    var menuOpen by remember(message.id) { mutableStateOf(false) }
    var selectingText by remember(message.id) { mutableStateOf(false) }
    val bubbleHaptics = LocalHapticFeedback.current

    // Apple-tuned pop: ζ≈0.65 spring on scale+alpha, origin at the tail.
    val pop = remember(message.id) { androidx.compose.animation.core.Animatable(if (reducedMotion) 1f else 0f) }
    LaunchedEffect(message.id) {
        if (!reducedMotion) {
            pop.animateTo(1f, SeamlessMotion.bubblePop<Float>())
        } else {
            pop.snapTo(1f)
        }
    }
    val popP = pop.value
    val scale = 0.92f + popP * 0.08f

    // Mote burst on landing (user send / assistant answer complete edge).
    var burst by remember(message.id) { mutableStateOf(false) }
    LaunchedEffect(message.id) {
        if (!reducedMotion) {
            delay(180)
            burst = true
        }
    }

    val shape = smoothBubbleShape(isUser, firstOfGroup, lastOfGroup)
    val bg = when {
        isUser -> MaterialTheme.colorScheme.primaryContainer
        isSystem -> MaterialTheme.colorScheme.surfaceContainerHighest
        else -> MaterialTheme.colorScheme.surfaceContainerHigh
    }

    Box(
        modifier = Modifier
            .fillMaxWidth()
            .padding(top = if (firstOfGroup) CognosSpacing.sm else 1.dp, bottom = 1.dp),
        contentAlignment = if (isUser) Alignment.CenterEnd else Alignment.CenterStart,
    ) {
        Row(
            verticalAlignment = Alignment.Bottom,
            horizontalArrangement = Arrangement.spacedBy(CognosSpacing.sm),
        ) {
            if (!isUser && firstOfGroup && !isSystem) {
                CognosOrb(
                    phase = if (message.streaming) OrbPhase.Thinking else OrbPhase.Idle,
                    size = 26.dp,
                    modifier = Modifier.semantics { contentDescription = "Cognos" },
                    staticMode = reducedMotion,
                )
            } else if (!isUser) {
                Spacer(Modifier.size(26.dp))
            }
            Box {
                Box(
                    modifier = Modifier
                        .widthIn(max = if (isUser) 320.dp else 360.dp)
                        .graphicsLayer {
                            alpha = popP.coerceIn(0f, 1f)
                            scaleX = scale
                            scaleY = scale
                            transformOrigin = if (isUser) TransformOrigin(1f, 1f) else TransformOrigin(0f, 1f)
                        }
                        .combinedClickable(
                            onClick = {},
                            onLongClick = {
                                bubbleHaptics.performHapticFeedback(HapticFeedbackType.LongPress)
                                menuOpen = true
                            },
                        )
                        .semantics {
                            contentDescription = (if (isUser) "You" else if (isSystem) "Note" else "Cognos") +
                                ": " + message.text.take(200)
                        },
                ) {
                    Column(
                        modifier = Modifier
                            .then(
                                if (isUser) {
                                    Modifier.background(
                                        Brush.verticalGradient(listOf(CognosColors.Accent, Color(0xFF0066D6))),
                                        shape,
                                    )
                                } else {
                                    Modifier
                                        .background(bg, shape)
                                        .border(0.5.dp, Color.White.copy(alpha = 0.07f), shape)
                                },
                            )
                            .padding(horizontal = CognosSpacing.lg, vertical = CognosSpacing.md),
                    ) {
                        if (selectingText) {
                            SelectionContainer {
                                BubbleBody(message = message, isUser = isUser, isSystem = isSystem, reducedMotion = reducedMotion)
                            }
                            Text(
                                "Done selecting",
                                style = MaterialTheme.typography.labelSmall,
                                color = MaterialTheme.colorScheme.primary,
                                modifier = Modifier
                                    .clickable { selectingText = false }
                                    .padding(top = CognosSpacing.xs, vertical = CognosSpacing.xs)
                                    .semantics { contentDescription = "Finish selecting message text" },
                            )
                        } else {
                            BubbleBody(message = message, isUser = isUser, isSystem = isSystem, reducedMotion = reducedMotion)
                        }
                        if (lastOfGroup && !message.streaming) {
                            message.createdAt?.let { whenTxt ->
                                Text(
                                    formatTime(whenTxt),
                                    style = MaterialTheme.typography.labelSmall,
                                    color = if (isUser) Color.White.copy(alpha = 0.7f) else MaterialTheme.colorScheme.onSurfaceVariant.copy(alpha = 0.75f),
                                    modifier = Modifier.padding(top = CognosSpacing.xs),
                                )
                            }
                            message.traceSummary?.let { summary ->
                                Text(
                                    summary,
                                    style = MaterialTheme.typography.labelSmall,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant.copy(alpha = 0.75f),
                                    modifier = Modifier.padding(top = 2.dp),
                                )
                            }
                        }
                    }
                }
                if (burst && !reducedMotion) {
                    MoteBurst(
                        isUser = isUser,
                        color = if (isUser) CognosColors.Accent else CognosColors.Amber,
                        onDone = { burst = false },
                    )
                }
                // Tapback badge: docks on the outer top corner, ζ0.65 pop.
                message.reaction?.let { rid ->
                    ReactionBadge(
                        reactionId = rid,
                        isUser = isUser,
                        reducedMotion = reducedMotion,
                        modifier = Modifier.align(
                            if (isUser) Alignment.TopEnd else Alignment.TopStart,
                        ),
                    )
                }
                // Reaction arc (tapback grammar): six colour-filled glyphs
                // morph out of the bubble corner; chosen one fills on the
                // bubble colour. Copy/Regenerate live below the arc.
                if (menuOpen) {
                    ReactionArc(
                        current = message.reaction,
                        isUser = isUser,
                        reducedMotion = reducedMotion,
                        canRegenerate = canRegenerate,
                        onPick = { picked ->
                            menuOpen = false
                            // Tap the active reaction again = remove (tapback).
                            onReact(if (picked == message.reaction) null else picked)
                        },
                        onCopy = {
                            menuOpen = false
                            val cm = context.getSystemService(Context.CLIPBOARD_SERVICE) as ClipboardManager
                            cm.setPrimaryClip(ClipData.newPlainText("Cronos message", message.text))
                            Toast.makeText(context, "Copied", Toast.LENGTH_SHORT).show()
                        },
                        onRegenerate = {
                            menuOpen = false
                            onRegenerate()
                        },
                        onSelectText = {
                            menuOpen = false
                            selectingText = true
                        },
                        onDismiss = { menuOpen = false },
                    )
                }

            }
        }
    }
}

/** Tapback glyphs: colour-filled, iOS-17 style. Ids match the server set. */
private data class ReactionGlyph(val id: String, val label: String, val emoji: String, val color: Color)

private val reactionGlyphs = listOf(
    ReactionGlyph("heart", "Love this", "♥", Color(0xFFFF3B30)),
    ReactionGlyph("thumb_up", "Helpful", "👍", Color(0xFF5AC8FA)),
    ReactionGlyph("thumb_down", "Not helpful", "👎", Color(0xFF8E8E93)),
    ReactionGlyph("ha", "Funny", "😄", Color(0xFFFFB340)),
    ReactionGlyph("emphasis", "Important", "❗", Color(0xFFFF9500)),
    ReactionGlyph("question", "Unclear — re-ask", "❓", Color(0xFF64D2FF)),
)

private fun glyphFor(id: String?): ReactionGlyph? = reactionGlyphs.firstOrNull { it.id == id }

/**
 * Reaction arc: morphs out of the bubble's outer top corner on a glass
 * lens. Each glyph staggers in with the bubblePop spring; the active one
 * fills with its colour (white glyph), others stay quiet. Tap outside
 * (scrim strip) or the same glyph again to dismiss/remove.
 */
@Composable
private fun ReactionArc(
    current: String?,
    isUser: Boolean,
    reducedMotion: Boolean,
    canRegenerate: Boolean,
    onPick: (String) -> Unit,
    onCopy: () -> Unit,
    onRegenerate: () -> Unit,
    onSelectText: () -> Unit,
    onDismiss: () -> Unit,
) {
    val enter = remember { androidx.compose.animation.core.Animatable(if (reducedMotion) 1f else 0f) }
    LaunchedEffect(Unit) {
        if (reducedMotion) enter.snapTo(1f)
        else enter.animateTo(1f, SeamlessMotion.bubblePop<Float>())
    }
    Box(modifier = Modifier.fillMaxSize()) {
        // Scrim strip: taps outside the arc dismiss without a hard cut.
        Box(
            modifier = Modifier
                .fillMaxSize()
                .clickable(
                    interactionSource = remember { androidx.compose.foundation.interaction.MutableInteractionSource() },
                    indication = null,
                ) { onDismiss() }
                .semantics { contentDescription = "Dismiss reactions" },
        )
        Row(
            modifier = Modifier
                .align(if (isUser) Alignment.TopEnd else Alignment.TopStart)
                .offset(y = (-34).dp)
                .graphicsLayer {
                    val p = enter.value.coerceIn(0f, 1f)
                    alpha = p
                    val s = 0.85f + 0.15f * p
                    scaleX = s; scaleY = s
                    transformOrigin = if (isUser) TransformOrigin(1f, 0f) else TransformOrigin(0f, 0f)
                },
            horizontalArrangement = Arrangement.spacedBy(2.dp),
        ) {
            GlassPanel(
                shape = RoundedCornerShape(24.dp),
                strength = GlassStrength.Panel,
            ) {
                Column(modifier = Modifier.padding(CognosSpacing.xs)) {
                    Row(
                        modifier = Modifier.padding(horizontal = 2.dp, vertical = 2.dp),
                        horizontalArrangement = Arrangement.spacedBy(2.dp),
                    ) {
                        reactionGlyphs.forEach { g ->
                            val active = g.id == current
                            Box(
                                modifier = Modifier
                                    .size(40.dp)
                                    .clip(CircleShape)
                                    .background(
                                        if (active) g.color else Color.Transparent,
                                        CircleShape,
                                    )
                                    .clickable { onPick(g.id) }
                                    .semantics { contentDescription = g.label + if (active) " (selected)" else "" },
                                contentAlignment = Alignment.Center,
                            ) {
                                Text(
                                    g.emoji,
                                    style = MaterialTheme.typography.titleMedium,
                                    color = if (active) Color.White else g.color,
                                )
                            }
                        }
                    }
                    Row(
                        modifier = Modifier.fillMaxWidth().padding(horizontal = 2.dp),
                        horizontalArrangement = Arrangement.spacedBy(2.dp),
                    ) {
                        TextButton(onClick = onCopy, modifier = Modifier.weight(1f)) { Text("Copy") }
                        if (canRegenerate) {
                            TextButton(onClick = onRegenerate, modifier = Modifier.weight(1f)) { Text("Regenerate") }
                        }
                        TextButton(onClick = onSelectText, modifier = Modifier.weight(1f)) { Text("Select text") }
                    }
                }
            }
        }
    }
}

/** Corner badge: the chosen reaction docked on the bubble's outer corner. */
@Composable
private fun ReactionBadge(
    reactionId: String,
    isUser: Boolean,
    reducedMotion: Boolean,
    modifier: Modifier = Modifier,
) {
    val g = glyphFor(reactionId) ?: return
    val pop = remember(reactionId) { androidx.compose.animation.core.Animatable(if (reducedMotion) 1f else 0f) }
    LaunchedEffect(reactionId) {
        if (reducedMotion) pop.snapTo(1f)
        else pop.animateTo(1f, SeamlessMotion.bubblePop<Float>())
    }
    val p = pop.value.coerceIn(0f, 1f)
    Box(
        modifier = modifier
            .offset(x = if (isUser) 6.dp else (-6).dp, y = (-10).dp)
            .size(28.dp)
            .graphicsLayer {
                alpha = p
                val s = 0.6f + 0.4f * p
                scaleX = s; scaleY = s
            }
            .background(g.color, androidx.compose.foundation.shape.CircleShape)
            .semantics { contentDescription = "Reaction: ${g.label}" },
        contentAlignment = Alignment.Center,
    ) {
        Text(g.emoji, style = MaterialTheme.typography.labelMedium, color = Color.White)
    }
}

/**
 * Bubble content across the stream lifecycle — one bubble, three soft
 * phases (no hard swaps):
 *  1. Thinking (streaming, no text yet): grey typing bubble — real trace
 *     label when known, soft dots otherwise.
 *  2. Streaming (text arriving): plain text with word-resolve (newest
 *     word glows), soft pulsing tail dot. Height glides.
 *  3. Done: Markdown crossfades in inside the same bubble.
 */
@Composable
private fun BubbleBody(message: ChatUiMessage, isUser: Boolean, isSystem: Boolean, reducedMotion: Boolean) {
    when {
        message.streaming && message.text.isBlank() -> {
            val labelText = message.traceSummary
            Column {
                TypingDots(label = labelText)
                if (labelText != null) {
                    Text(
                        labelText,
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                        modifier = Modifier.padding(top = CognosSpacing.xs),
                    )
                }
            }
        }
        message.streaming -> {
            StreamingReveal(text = message.text, reducedMotion = reducedMotion)
        }
        isUser || isSystem -> {
            Text(
                message.text,
                style = if (isSystem) MaterialTheme.typography.bodyMedium else MaterialTheme.typography.bodyLarge,
                color = if (isSystem) MaterialTheme.colorScheme.onSurfaceVariant else MaterialTheme.colorScheme.onSurface,
            )
        }
        else -> {
            Column {
                AnimatedContent(
                    targetState = message.text,
                    transitionSpec = {
                        (fadeIn(tween(220)) togetherWith fadeOut(tween(160)))
                    },
                    label = "mdSwap",
                ) { text ->
                    MarkdownText(text)
                }
                // Release pass: structured blocks ride under the text.
                if (message.blocks.isNotEmpty()) {
                    val vm: ChatViewModel = LocalChatVm.current ?: androidx.lifecycle.viewmodel.compose.viewModel()
                    Spacer(Modifier.size(CognosSpacing.sm))
                    AnswerBlocks(
                        blocks = message.blocks,
                        onChoice = { vm.sendChoice(it) },
                        onRetry = { vm.send(message.text) },
                        onQuestionnaireAnswer = { block, answers -> vm.sendQuestionnaireAnswer(block, answers) },
                        onQuestionnaireSkip = { block -> vm.skipQuestionnaire(block) },
                    )
                }
            }
        }
    }
}

/** Word-resolve streaming reveal: newest complete words glow then settle. */
@Composable
private fun StreamingReveal(text: String, reducedMotion: Boolean) {
    val annotated = remember(text, reducedMotion) { wordResolveAnnotated(text, reducedMotion) }
    Row(verticalAlignment = Alignment.Bottom) {
        Text(
            annotated,
            style = MaterialTheme.typography.bodyLarge,
            modifier = Modifier.weight(1f, fill = false),
        )
        Spacer(Modifier.size(6.dp))
        PulsingTailDot(reducedMotion = reducedMotion)
    }
}

/**
 * Pure-ish span builder: the last two complete words carry the soft glow
 * (accent tint + slight shadow = blur-to-sharp feel without a blur pass,
 * which is expensive per-frame on long text). Older words are plain.
 */
private fun wordResolveAnnotated(text: String, reducedMotion: Boolean): androidx.compose.ui.text.AnnotatedString {
    if (reducedMotion || text.isBlank()) {
        return androidx.compose.ui.text.AnnotatedString(text)
    }
    // Find start of the last two whitespace-separated words (complete ones).
    val trimmedEnd = text.trimEnd()
    if (trimmedEnd.length != text.length) {
        // Trailing space/newline: everything is settled; still show glow on last word.
    }
    val words = trimmedEnd.split(Regex("\\s+")).filter { it.isNotEmpty() }
    if (words.size < 2) return androidx.compose.ui.text.AnnotatedString(text)
    val lastTwo = words.takeLast(2).joinToString(" ")
    val glowStart = trimmedEnd.lastIndexOf(lastTwo)
    if (glowStart < 0) return androidx.compose.ui.text.AnnotatedString(text)
    val glowColor = com.cognos.ui.theme.OrbThemeStore.theme.palette(com.cognos.ui.components.OrbPhase.Thinking).core.copy(alpha = 0.85f)
    return buildAnnotatedString {
        append(text.substring(0, glowStart))
        withStyle(
            SpanStyle(
                color = glowColor,
                shadow = Shadow(color = glowColor.copy(alpha = 0.55f), blurRadius = 6f),
            )
        ) {
            append(text.substring(glowStart))
        }
    }
}

@Composable
private fun PulsingTailDot(reducedMotion: Boolean) {
    val pulse = remember { androidx.compose.animation.core.Animatable(0f) }
    LaunchedEffect(Unit) {
        if (!reducedMotion) {
            pulse.animateTo(1f, androidx.compose.animation.core.infiniteRepeatable(tween(900)))
        }
    }
    val p = if (reducedMotion) 0.5f else (pulse.value * 2f * kotlin.math.PI.toFloat()).let { kotlin.math.sin(it) * 0.5f + 0.5f }
    Canvas(modifier = Modifier.size(7.dp)) {
        drawCircle(color = com.cognos.ui.theme.OrbThemeStore.theme.palette(com.cognos.ui.components.OrbPhase.Thinking).core.copy(alpha = 0.35f + p * 0.55f), radius = size.minDimension / 2f * (0.75f + p * 0.35f))
    }
}

/** Capped mote burst (≤14, ~500ms) shed when a bubble lands. */
@Composable
private fun MoteBurst(isUser: Boolean, color: Color, onDone: () -> Unit) {
    val t = remember { androidx.compose.animation.core.Animatable(0f) }
    LaunchedEffect(Unit) {
        t.animateTo(1f, tween(500))
        onDone()
    }
    val p = t.value
    if (p >= 1f) return
    Canvas(modifier = Modifier.size(120.dp)) {
        val cx = if (isUser) size.width * 0.82f else size.width * 0.18f
        val cy = size.height * 0.55f
        val center = Offset(cx, cy)
        for (i in 0 until 14) {
            val seed = moteSeed(i * 3 + 1)
            val ang = seed.angle0 + seed.orbitSpeed * 1.2f
            val dist = (0.35f + p * 0.9f) * size.minDimension * 0.4f * (0.5f + seed.radiusFrac)
            val pos = Offset(cx + kotlin.math.cos(ang) * dist, cy + kotlin.math.sin(ang) * dist * 0.7f)
            val a = (1f - p) * 0.75f
            drawCircle(color = color.copy(alpha = a.coerceIn(0f, 1f)), radius = (1.2f + seed.sizeFrac * 30f) * (1f - p * 0.4f), center = pos)
        }
    }
}

// ---------- pieces ----------

@Composable
internal fun EmptyConversation(
    assistMode: Boolean,
    orbPhase: OrbPhase,
    reducedMotion: Boolean,
    onPick: (String) -> Unit,
    modifier: Modifier = Modifier,
) {
    val hour = java.time.LocalTime.now().hour
    val greeting = when {
        assistMode -> "Ask cognos anything"
        hour < 12 -> "Good morning"
        hour < 18 -> "Good afternoon"
        else -> "Good evening"
    }
    Column(
        modifier = modifier.fillMaxWidth().padding(CognosSpacing.xl),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.Center,
    ) {
        CognosOrb(phase = orbPhase, size = 88.dp, staticMode = reducedMotion)
        Spacer(Modifier.size(CognosSpacing.lg))
        Text(greeting, style = MaterialTheme.typography.headlineSmall, textAlign = TextAlign.Center)
        Spacer(Modifier.size(CognosSpacing.sm))
        Text(
            "I remember, and I know the time.",
            style = MaterialTheme.typography.bodyLarge,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
            textAlign = TextAlign.Center,
        )
        Spacer(Modifier.size(CognosSpacing.xl))
        SuggestionChips(onPick = onPick)
    }
}

@Composable
private fun SuggestionChips(onPick: (String) -> Unit) {
    val suggestions = listOf(
        "What do you remember about me?",
        "What's on my calendar?",
        "Turn on Eco Sentinel",
    )
    Row(horizontalArrangement = Arrangement.spacedBy(CognosSpacing.sm)) {
        suggestions.forEach { s ->
            AssistChip(
                onClick = { onPick(s) },
                label = { Text(s) },
                modifier = Modifier.semantics { contentDescription = "Suggestion: $s" },
            )
        }
    }
}

@Composable
internal fun EcoMiniChip(mode: String, ecoState: String?, onClick: () -> Unit) {
    val label = when (ecoState) {
        "sentinel" -> "🌿 Quiet"
        "catching_up" -> "🔋 Catching up"
        else -> "⚡ $mode"
    }
    AssistChip(
        onClick = onClick,
        label = { Text(label) },
        modifier = Modifier.semantics {
            contentDescription = "Eco mode $mode, state ${ecoState ?: "unknown"}. Tap to cycle."
        },
    )
}


// ---------- helpers ----------

private fun dayLabel(iso: String?, fmt: DateTimeFormatter): String {
    val date = parseInstant(iso)?.atZone(ZoneId.systemDefault())?.toLocalDate() ?: LocalDate.now()
    val today = LocalDate.now()
    return when (date) {
        today -> "Today"
        today.minusDays(1) -> "Yesterday"
        else -> date.format(fmt)
    }
}

fun formatTime(iso: String): String {
    val instant = parseInstant(iso) ?: return iso
    val local = instant.atZone(ZoneId.systemDefault())
    val timeFmt = DateTimeFormatter.ofPattern("h:mm a", Locale.getDefault())
    return local.format(timeFmt)
}

private fun parseInstant(iso: String?): Instant? =
    runCatching { iso?.let { Instant.parse(it) } }.getOrNull()
        ?: runCatching { iso?.let { java.time.OffsetDateTime.parse(it).toInstant() } }.getOrNull()

