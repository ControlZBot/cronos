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

/**
 * Messenger chat v2 (Final Seamless Pass): one living surface.
 *  - Send morph: the composer text lifts out as a ghost bubble and flies
 *    (ζ≈0.65 spring feel via emphasized tween on measured rects) into the
 *    thread tail while the real bubble springs in beneath it — the
 *    iMessage moment, no clear-and-pop.
 *  - Streaming answer lives in the SAME bubble from the first token:
 *    typing dots → word-resolve reveal (newest word glows sharp) →
 *    Markdown crossfade on completion, height gliding via
 *    animateContentSize. No hard swaps, no jumps.
 *  - Composer is one glass pill (continuous corners); the attach tray and
 *    task composer grow *inside* it (animateContentSize), never as modals.
 *  - Bubbles pop with Apple's measured spring (ζ≈0.65), list items reflow
 *    with animateItem(), and a capped mote burst sheds on send landing.
 */
@OptIn(ExperimentalMaterial3Api::class, ExperimentalFoundationApi::class)
@Composable
fun ChatScreen(
    assistMode: Boolean = false,
    approvalCount: Int = 0,
    onOpenToday: () -> Unit = {},
    onOpenApprovals: () -> Unit = {},
    vm: ChatViewModel = viewModel(),
    /** >0 open that session, 0 blank new chat, <0 keep whatever is current. */
    sessionArg: Long = -1L,
    onBack: (() -> Unit)? = null,
    onOpenSections: () -> Unit = {},
    modifier: Modifier = Modifier,
) {
    val state by vm.state.collectAsState()
    LaunchedEffect(sessionArg) {
        if (sessionArg > 0) vm.openSession(sessionArg) else if (sessionArg == 0L) vm.startBlank()
    }
    val context = LocalContext.current
    val density = LocalDensity.current
    val haptics = LocalHapticFeedback.current
    val listState = rememberLazyListState()
    val reducedMotion = rememberReducedMotion()

    var composer by remember { mutableStateOf("") }
    var trayOpen by remember { mutableStateOf(false) }
    var taskOpen by remember { mutableStateOf(false) }
    var findOpen by remember { mutableStateOf(false) }
    var chatSearchOpen by remember { mutableStateOf(false) }
    var chatSearchQuery by remember { mutableStateOf("") }
    // Release pass: per-tap camera (one photo → attachment pipeline).
    val camera = com.cognos.ui.components.rememberCameraCapture(
        onPhoto = { f -> vm.attachFile(f) },
        onDenied = {
            Toast.makeText(context, "Camera permission denied — tap again to allow.", Toast.LENGTH_LONG).show()
        },
    )
    var taskText by remember { mutableStateOf("") }
    var followTail by remember { mutableStateOf(true) }
    var recording by remember { mutableStateOf(false) }
    var recordSeconds by remember { mutableIntStateOf(0) }
    var recordEnv by remember { mutableFloatStateOf(0f) }
    val recorderBox = remember { mutableStateOf<MediaRecorder?>(null) }
    val recordFileBox = remember { mutableStateOf<File?>(null) }
    val composerBounds = remember { mutableStateOf<Rect?>(null) }
    var ghost by remember { mutableStateOf<GhostSend?>(null) }

    val fileLauncher = rememberLauncherForActivityResult(ActivityResultContracts.OpenDocument()) { uri ->
        if (uri != null) {
            val file = copyUriToTemp(context, uri)
            if (file != null) vm.attachFile(file)
        }
        trayOpen = false
    }
    val micPermission = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { granted ->
        if (!granted) {
            Toast.makeText(context, "Microphone permission denied — voice notes unavailable.", Toast.LENGTH_LONG).show()
        }
    }

    // Live level while recording: envelope-shaped (~90ms samples).
    LaunchedEffect(recording) {
        if (recording) {
            recordSeconds = 0
            recordEnv = 0f
            var elapsedMs = 0L
            while (recording) {
                val amp = runCatching { recorderBox.value?.maxAmplitude ?: 0 }.getOrDefault(0)
                recordEnv = envelopeStep(recordEnv, (amp / 32767f).coerceIn(0f, 1f), 90f)
                elapsedMs += 90
                recordSeconds = (elapsedMs / 1000).toInt()
                delay(90)
            }
            recordEnv = 0f
        }
    }

    // Polite auto-scroll: follow the tail only while already near it.
    LaunchedEffect(state.messages.size, state.messages.lastOrNull()?.text) {
        if (followTail && state.messages.isNotEmpty()) {
            runCatching { listState.animateScrollToItem(state.messages.lastIndex) }
        }
    }
    LaunchedEffect(listState) {
        snapshotFlow {
            val layout = listState.layoutInfo
            val lastVisible = layout.visibleItemsInfo.lastOrNull()?.index ?: 0
            lastVisible >= layout.totalItemsCount - 2
        }.distinctUntilChanged().collect { nearBottom -> followTail = nearBottom }
    }

    // Back dismisses the attach tray / inline tools before it leaves the conversation.
    BackHandler(enabled = trayOpen || taskOpen || findOpen) {
        trayOpen = false; taskOpen = false; findOpen = false
    }

    fun sendNow(raw: String) {
        val text = raw.trim()
        if (text.isBlank()) return
        // Ghost morph starts from the measured composer pill rect.
        ghost = if (reducedMotion) null else GhostSend(text = text, from = composerBounds.value)
        composer = ""
        trayOpen = false
        haptics.performHapticFeedback(HapticFeedbackType.TextHandleMove)
        vm.send(text)
    }

    if (state.loading && state.messages.isEmpty()) {
        LoadingState(modifier = modifier)
        return
    }
    if (state.error != null && state.messages.isEmpty() && state.today == null) {
        ErrorState(
            title = "Chat unavailable",
            message = state.error ?: "Daemon unreachable.",
            onRetry = { vm.loadLatestSession(); vm.refreshToday() },
            modifier = modifier,
        )
        return
    }

    val rows = remember(state.messages) { buildRows(state.messages) }
    val visibleRows = remember(state.messages, chatSearchQuery) {
        val query = chatSearchQuery.trim()
        if (query.isBlank()) rows else buildRows(
            state.messages.filter { it.text.contains(query, ignoreCase = true) },
        )
    }
    val showJump = !followTail && state.messages.isNotEmpty()
    val orbPhase = when {
        state.sending -> OrbPhase.Thinking
        state.ecoState == "sentinel" || state.ecoState == "catching_up" -> OrbPhase.Eco
        approvalCount > 0 -> OrbPhase.AwaitingApproval
        else -> OrbPhase.Idle
    }

    val topInset = WindowInsets.statusBars.asPaddingValues().calculateTopPadding() + 56.dp
    var bottomBarH by remember { mutableStateOf(0.dp) }
    val glass = rememberGlassState()
    val subtitle = when {
        state.sending -> "Thinking…"
        state.ecoState == "sentinel" -> "Quiet"
        state.ecoState == "catching_up" -> "Catching up"
        else -> null
    }

    CompositionLocalProvider(LocalChatVm provides vm) {
    ProvideGlass(glass) {
    BoxWithConstraints(modifier = modifier.fillMaxSize()) {
        val containerW = with(density) { maxWidth.toPx() }
        val containerH = with(density) { maxHeight.toPx() }

        // ---- source: backdrop + conversation (what the glass chrome blurs) ----
        Box(modifier = Modifier.fillMaxSize().glassSource(glass)) {
            AmbientBackdrop()
            if (state.messages.isEmpty()) {
                EmptyConversation(
                    assistMode = assistMode,
                    orbPhase = if (state.today == null) OrbPhase.Offline else orbPhase,
                    reducedMotion = reducedMotion,
                    onPick = { composer = it },
                    modifier = Modifier.fillMaxSize().padding(top = topInset, bottom = bottomBarH),
                )
            } else {
                LazyColumn(
                    state = listState,
                    modifier = Modifier.fillMaxSize().padding(horizontal = CognosSpacing.md),
                    verticalArrangement = Arrangement.spacedBy(2.dp),
                    contentPadding = androidx.compose.foundation.layout.PaddingValues(
                        top = topInset + CognosSpacing.sm,
                        bottom = bottomBarH + CognosSpacing.sm,
                    ),
                ) {
                    if (chatSearchQuery.isNotBlank() && visibleRows.isEmpty()) {
                        item(key = "chat-search-empty") {
                            Text(
                                "No messages match “${chatSearchQuery.trim()}”.",
                                style = MaterialTheme.typography.bodyMedium,
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                                modifier = Modifier.fillMaxWidth().padding(CognosSpacing.xl),
                            )
                        }
                    }
                    itemsIndexed(visibleRows, key = { _, r -> r.key }, contentType = { _, r -> r.kind }) { index, row ->
                        Box(modifier = Modifier.animateItem()) {
                            when (row) {
                                is ChatRow.Day -> DaySeparator(row.label)
                                is ChatRow.Msg -> {
                                    val prev = visibleRows.getOrNull(index - 1) as? ChatRow.Msg
                                    val next = visibleRows.getOrNull(index + 1) as? ChatRow.Msg
                                    val firstOfGroup = prev == null || prev.message.role != row.message.role
                                    val lastOfGroup = next == null || next.message.role != row.message.role
                                    Bubble(
                                        message = row.message,
                                        firstOfGroup = firstOfGroup,
                                        lastOfGroup = lastOfGroup,
                                        reducedMotion = reducedMotion,
                                        canRegenerate = !state.sending && row.message.role == "assistant",
                                        onRegenerate = { vm.regenerate(row.message) },
                                        onReact = { r -> vm.setReaction(row.message, r) },
                                    )
                                }
                            }
                        }
                    }
                }
            }
        }

        // ---- glass top bar (sibling AFTER the source) ----
        GlassTopBar(
            title = "Cronos",
            subtitle = subtitle,
            leading = {
                if (onBack != null) GlassBackButton(onBack)
                else CognosOrb(phase = orbPhase, size = 32.dp, staticMode = reducedMotion, motes = false)
            },
            trailing = {
                Row(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalAlignment = Alignment.CenterVertically) {
                    if (chatSearchOpen) {
                        OutlinedTextField(
                            value = chatSearchQuery,
                            onValueChange = { chatSearchQuery = it },
                            modifier = Modifier.widthIn(min = 112.dp, max = 184.dp),
                            singleLine = true,
                            placeholder = { Text("Find in chat", maxLines = 1) },
                            trailingIcon = {
                                IconButton(onClick = {
                                    chatSearchQuery = ""
                                    chatSearchOpen = false
                                }) {
                                    Icon(Icons.Outlined.Close, contentDescription = "Close chat search")
                                }
                            },
                        )
                    } else {
                        GlassIconButton(Icons.Outlined.Search, "Find in chat") {
                            chatSearchOpen = true
                        }
                    }
                    EcoMiniChip(mode = state.ecoMode, ecoState = state.ecoState, onClick = { vm.cycleEco() })
                    GlassIconButton(Icons.Outlined.GridView, "Sections", onOpenSections)
                }
            },
            modifier = Modifier.align(Alignment.TopCenter),
        )

        // ---- bottom stack: approvals, attachments, composer ----
        Column(
            modifier = Modifier
                .align(Alignment.BottomCenter)
                .fillMaxWidth()
                .onSizeChanged { bottomBarH = with(density) { it.height.toDp() } }
                .windowInsetsPadding(WindowInsets.ime.union(WindowInsets.navigationBars)),
        ) {
            AnimatedVisibility(
                visible = approvalCount > 0,
                enter = slideInVertically { it } + fadeIn(),
                exit = slideOutVertically { it } + fadeOut(),
            ) {
                Box(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(horizontal = CognosSpacing.lg, vertical = CognosSpacing.xs)
                        .combinedClickable(onClick = onOpenApprovals)
                        .semantics { contentDescription = "$approvalCount waiting for approval. Tap to review." },
                ) {
                    GlassPanel(modifier = Modifier.fillMaxWidth(), shape = RoundedCornerShape(24.dp), strength = GlassStrength.Bar) {
                        Row(
                            modifier = Modifier.padding(horizontal = CognosSpacing.lg, vertical = CognosSpacing.sm),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            CognosOrb(phase = OrbPhase.AwaitingApproval, size = 28.dp, staticMode = reducedMotion)
                            Spacer(Modifier.size(CognosSpacing.md))
                            Text(
                                if (approvalCount == 1) "1 approval waiting" else "$approvalCount approvals waiting",
                                style = MaterialTheme.typography.labelLarge,
                                color = MaterialTheme.colorScheme.onSurface,
                                modifier = Modifier.weight(1f),
                            )
                            Text(
                                "Review →",
                                style = MaterialTheme.typography.labelLarge,
                                color = MaterialTheme.colorScheme.primary,
                            )
                        }
                    }
                }
            }

            if (state.pendingAttachments.isNotEmpty()) {
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .horizontalScroll(rememberScrollState())
                        .padding(horizontal = CognosSpacing.lg, vertical = CognosSpacing.xs),
                    horizontalArrangement = Arrangement.spacedBy(CognosSpacing.sm),
                ) {
                    state.pendingAttachments.forEach { att ->
                        AttachmentPreviewChip(
                            attachment = att,
                            onRemove = { vm.removeAttachment(att.id) },
                        )
                    }
                }
            }

            // The composer: one glass capsule. Tray + task grow inside it.
            Box(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(horizontal = CognosSpacing.md, vertical = CognosSpacing.sm)
                    .onGloballyPositioned { coords ->
                        val p = coords.positionInRoot()
                        composerBounds.value = Rect(p.x, p.y, p.x + coords.size.width, p.y + coords.size.height)
                    }
                    .glass(RoundedCornerShape(28.dp), GlassStrength.Panel),
            ) {
                Column(
                    modifier = Modifier
                        .padding(CognosSpacing.xs)
                        .animateContentSize(SeamlessMotion.morph<androidx.compose.ui.unit.IntSize>()),
                ) {
                    if (recording) {
                        RecordIndicator(seconds = recordSeconds, amplitude = recordEnv)
                    }
                    if (taskOpen) {
                        TaskInline(
                            text = taskText,
                            onText = { taskText = it },
                            onClose = { taskOpen = false },
                            onCreate = { t ->
                                vm.createTask(t)
                                taskText = ""
                                taskOpen = false
                            },
                        )
                    } else if (findOpen) {
                        FindFileInline(
                            onClose = { findOpen = false },
                            onPick = { opt ->
                                findOpen = false
                                vm.sendChoice(opt)
                            },
                        )
                    } else if (trayOpen) {
                        TrayInline(
                            onPickFile = { fileLauncher.launch(arrayOf("image/*", "audio/*", "text/*", "application/pdf")) },
                            onTask = { trayOpen = false; taskOpen = true },
                            onToday = { trayOpen = false; onOpenToday() },
                            onNewChat = { trayOpen = false; vm.startBlank() },
                            onClose = { trayOpen = false },
                            onCamera = { trayOpen = false; camera.launch() },
                            onFindFile = { trayOpen = false; findOpen = true },
                        )
                    }
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.Bottom,
                        horizontalArrangement = Arrangement.spacedBy(CognosSpacing.xs),
                    ) {
                        IconButton(
                            onClick = {
                                if (taskOpen) taskOpen = false else trayOpen = !trayOpen
                            },
                            modifier = Modifier.semantics { contentDescription = "Attach — file, voice task, photo, Today, new chat" },
                        ) {
                            Icon(if (trayOpen || taskOpen) Icons.Outlined.Close else Icons.Outlined.AttachFile, contentDescription = null)
                        }
                        TextField(
                            value = composer,
                            onValueChange = { composer = it },
                            placeholder = { Text("Message Cronos…") },
                            modifier = Modifier.weight(1f),
                            maxLines = 5,
                            colors = TextFieldDefaults.colors(
                                focusedContainerColor = Color.Transparent,
                                unfocusedContainerColor = Color.Transparent,
                                disabledContainerColor = Color.Transparent,
                                focusedIndicatorColor = Color.Transparent,
                                unfocusedIndicatorColor = Color.Transparent,
                                disabledIndicatorColor = Color.Transparent,
                            ),
                        )
                        val hasText = composer.isNotBlank()
                        val actionKey = when {
                            state.sending -> "stop"
                            hasText -> "send"
                            recording -> "stoprec"
                            else -> "mic"
                        }
                        Box(
                            modifier = Modifier
                                .padding(bottom = 4.dp)
                                .size(40.dp)
                                .clip(CircleShape)
                                .background(if (hasText && !state.sending) CognosColors.Accent else Color.Transparent),
                            contentAlignment = Alignment.Center,
                        ) {
                            IconButton(
                                onClick = {
                                    when {
                                        state.sending -> vm.stop()
                                        hasText -> sendNow(composer)
                                        recording -> {
                                            stopRecording(recorderBox.value, recordFileBox.value, vm)
                                            recorderBox.value = null
                                            recording = false
                                        }
                                        hasMicPermission(context) -> {
                                            val started = startRecording(context, recorderBox, recordFileBox)
                                            recording = started
                                            if (!started) Toast.makeText(context, "Microphone unavailable.", Toast.LENGTH_LONG).show()
                                        }
                                        else -> micPermission.launch(Manifest.permission.RECORD_AUDIO)
                                    }
                                },
                                modifier = Modifier.semantics {
                                    contentDescription = when {
                                        state.sending -> "Stop generating"
                                        hasText -> "Send message"
                                        recording -> "Stop recording and transcribe"
                                        else -> "Record voice note"
                                    }
                                    stateDescription = when {
                                        state.sending -> "generating"
                                        recording -> "recording"
                                        else -> "idle"
                                    }
                                },
                            ) {
                                AnimatedContent(
                                    targetState = actionKey,
                                    transitionSpec = {
                                        (fadeIn(tween(140)) + scaleIn(tween(160), initialScale = 0.65f)) togetherWith
                                            (fadeOut(tween(110)) + scaleOut(tween(120), targetScale = 0.65f))
                                    },
                                    label = "composerAction",
                                ) { key ->
                                    when (key) {
                                        "send" -> Icon(Icons.AutoMirrored.Outlined.Send, contentDescription = null, tint = Color.White)
                                        "stop" -> Icon(Icons.Outlined.Stop, contentDescription = null, tint = MaterialTheme.colorScheme.primary)
                                        "stoprec" -> Icon(Icons.Outlined.Stop, contentDescription = null, tint = MaterialTheme.colorScheme.error)
                                        else -> Icon(Icons.Outlined.Mic, contentDescription = null)
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }

        // Jump-to-latest: glass chip above the composer.
        AnimatedVisibility(
            visible = showJump,
            enter = fadeIn() + slideInVertically(initialOffsetY = { it }),
            exit = fadeOut() + slideOutVertically(targetOffsetY = { it }),
            modifier = Modifier.align(Alignment.BottomCenter).padding(bottom = bottomBarH + 8.dp),
        ) {
            Box(
                modifier = Modifier
                    .glass(RoundedCornerShape(20.dp), GlassStrength.Chip)
                    .combinedClickable(onClick = { followTail = true })
                    .semantics { contentDescription = "Jump to latest message" },
            ) {
                Text(
                    "↓ latest",
                    style = MaterialTheme.typography.labelMedium,
                    color = MaterialTheme.colorScheme.onSurface,
                    modifier = Modifier.padding(horizontal = CognosSpacing.lg, vertical = CognosSpacing.sm),
                )
            }
        }

        // Send ghost: text lifts from the composer and lands in the thread.
        ghost?.let { g ->
            GhostBubble(
                send = g,
                containerW = containerW,
                containerH = containerH,
                density = density,
                onDone = { ghost = null },
            )
        }
    }
    }
    }
}

/** Lets nested composables (answer blocks) talk to the SAME ChatViewModel the screen uses. */
private val LocalChatVm = androidx.compose.runtime.staticCompositionLocalOf<ChatViewModel?> { null }

// ---------- rows / grouping ----------

private sealed interface ChatRow {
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

private fun buildRows(messages: List<ChatUiMessage>): List<ChatRow> {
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
private fun DaySeparator(label: String) {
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

private data class GhostSend(val text: String, val from: Rect?)

/**
 * The iMessage moment: the exact typed text lifts out of the composer as a
 * ghost bubble and flies (emphasized spring-feel tween on measured rects)
 * to the thread tail, where the real bubble springs in beneath it. The
 * ghost fades as it lands; the real (user) bubble with the ζ≈0.65 pop is
 * already there. Reduced motion never spawns a ghost (see sendNow).
 */
@Composable
private fun GhostBubble(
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
private fun Bubble(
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
private fun EmptyConversation(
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
private fun EcoMiniChip(mode: String, ecoState: String?, onClick: () -> Unit) {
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

@Composable
private fun AttachmentPreviewChip(
    attachment: PendingAttachment,
    onRemove: () -> Unit,
) {
    val isImage = remember(attachment.name) {
        attachment.name.substringAfterLast('.', "").lowercase() in setOf("jpg", "jpeg", "png", "webp", "heic", "heif")
    }
    val preview by produceState<androidx.compose.ui.graphics.ImageBitmap?>(
        initialValue = null,
        key1 = attachment.localPath,
        key2 = isImage,
    ) {
        val path = attachment.localPath
        value = if (isImage && !path.isNullOrBlank()) {
            withContext(Dispatchers.IO) {
                runCatching {
                    val options = android.graphics.BitmapFactory.Options().apply { inSampleSize = 4 }
                    android.graphics.BitmapFactory.decodeFile(path, options)?.asImageBitmap()
                }.getOrNull()
            }
        } else null
    }
    Row(
        modifier = Modifier
            .clip(RoundedCornerShape(14.dp))
            .background(MaterialTheme.colorScheme.surfaceContainerHigh)
            .border(0.5.dp, MaterialTheme.colorScheme.outlineVariant, RoundedCornerShape(14.dp))
            .padding(start = 6.dp, end = 2.dp, top = 6.dp, bottom = 6.dp)
            .semantics { contentDescription = "Attachment ${attachment.name}" },
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        if (preview != null) {
            Image(
                bitmap = preview!!,
                contentDescription = "Image preview: ${attachment.name}",
                contentScale = ContentScale.Crop,
                modifier = Modifier.size(44.dp).clip(RoundedCornerShape(10.dp)),
            )
        } else {
            Icon(
                Icons.Outlined.AttachFile,
                contentDescription = null,
                tint = MaterialTheme.colorScheme.primary,
                modifier = Modifier.padding(horizontal = 10.dp).size(20.dp),
            )
        }
        Text(
            attachment.name,
            style = MaterialTheme.typography.labelMedium,
            color = MaterialTheme.colorScheme.onSurface,
            maxLines = 1,
            overflow = androidx.compose.ui.text.style.TextOverflow.Ellipsis,
            modifier = Modifier.widthIn(max = 132.dp),
        )
        IconButton(onClick = onRemove, modifier = Modifier.size(40.dp)) {
            Icon(Icons.Outlined.Close, contentDescription = "Remove ${attachment.name}")
        }
    }
}

@Composable
private fun RecordIndicator(seconds: Int, amplitude: Float) {
    val mm = seconds / 60
    val ss = seconds % 60
    Row(
        modifier = Modifier.fillMaxWidth().padding(horizontal = CognosSpacing.md, vertical = CognosSpacing.xs),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(CognosSpacing.md),
    ) {
        Box(
            modifier = Modifier.size(10.dp)
                .background(MaterialTheme.colorScheme.error, androidx.compose.foundation.shape.CircleShape)
                .semantics { contentDescription = "Recording" },
        )
        Canvas(modifier = Modifier.weight(1f).height(28.dp)) {
            val bars = 24
            val w = size.width
            val barW = w / bars
            for (i in 0 until bars) {
                val phase = ((i * 37) % 10) / 9f
                val hgt = (size.height * (0.25f + amplitude * 0.75f) * (0.5f + phase * 0.5f)).coerceAtLeast(4f)
                val x = i * barW + barW * 0.25f
                val y = (size.height - hgt) / 2f
                drawRoundRect(
                    color = Color(0xFFFF3B30),
                    topLeft = Offset(x, y),
                    size = androidx.compose.ui.geometry.Size(barW * 0.5f, hgt),
                    cornerRadius = androidx.compose.ui.geometry.CornerRadius(barW * 0.25f, barW * 0.25f),
                )
            }
        }
        Text(
            "%d:%02d".format(mm, ss),
            style = MaterialTheme.typography.labelLarge,
            color = MaterialTheme.colorScheme.onSurface,
            modifier = Modifier.semantics { contentDescription = "Recording time $mm minutes $ss seconds" },
        )
    }
}

/** Tray that grows inside the composer (animateContentSize on the parent). */
@Composable
private fun TrayInline(
    onPickFile: () -> Unit,
    onTask: () -> Unit,
    onToday: () -> Unit,
    onNewChat: () -> Unit,
    onClose: () -> Unit,
    onCamera: () -> Unit = {},
    onFindFile: () -> Unit = {},
) {
    Column(
        modifier = Modifier.fillMaxWidth().padding(horizontal = CognosSpacing.md, vertical = CognosSpacing.sm),
        verticalArrangement = Arrangement.spacedBy(CognosSpacing.xs),
    ) {
        TrayRow("📎  File or photo", "Document, image, audio, PDF", onPickFile)
        TrayRow("📷  Camera", "Take a photo for cognos to see", onCamera)
        TrayRow("🔎  Find a past file", "Recall something you sent before", onFindFile)
        TrayRow("＋  One-sentence task", "“in 10 minutes ping me to …”", onTask)
        TrayRow("☀  Today", "Clock, signals, approvals", onToday)
        TrayRow("＋  New chat", "Fresh conversation", onNewChat)
        TextButtonCompat("Close", onClose)
    }
}

@Composable
private fun TextButtonCompat(label: String, onClick: () -> Unit) {
    Box(
        modifier = Modifier
            .clickable { onClick() }
            .padding(horizontal = CognosSpacing.md, vertical = CognosSpacing.sm)
            .semantics { contentDescription = label },
    ) {
        Text(label, style = MaterialTheme.typography.labelLarge, color = MaterialTheme.colorScheme.primary)
    }
}

@Composable
private fun TrayRow(title: String, subtitle: String, onClick: () -> Unit) {
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .combinedClickable(onClick = onClick)
            .padding(horizontal = CognosSpacing.lg, vertical = CognosSpacing.md)
            .semantics { contentDescription = "$title. $subtitle" },
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Column {
            Text(title, style = MaterialTheme.typography.titleSmall, color = MaterialTheme.colorScheme.onSurface)
            Text(subtitle, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
    }
}

/**
 * Release pass: "find a past file" — searches the same recall endpoint
 * the agent tool uses and offers candidates as tappable rows.
 */
@Composable
private fun FindFileInline(
    onClose: () -> Unit,
    onPick: (com.cognos.data.api.BlockOption) -> Unit,
) {
    val ctx = LocalContext.current
    val scope = androidx.compose.runtime.rememberCoroutineScope()
    var query by remember { mutableStateOf("") }
    var candidates by remember { mutableStateOf<List<com.cognos.data.api.BlockOption>>(emptyList()) }
    var searched by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    Column(
        modifier = Modifier.fillMaxWidth().padding(horizontal = CognosSpacing.md, vertical = CognosSpacing.sm),
        verticalArrangement = Arrangement.spacedBy(CognosSpacing.xs),
    ) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text(
                "Find a past file",
                style = MaterialTheme.typography.titleSmall,
                color = MaterialTheme.colorScheme.onSurface,
                modifier = Modifier.weight(1f),
            )
            IconButton(onClick = onClose, modifier = Modifier.size(36.dp)) {
                Icon(Icons.Outlined.Close, contentDescription = "Close find file")
            }
        }
        Row(horizontalArrangement = Arrangement.spacedBy(CognosSpacing.sm), verticalAlignment = Alignment.CenterVertically) {
            OutlinedTextField(
                value = query,
                onValueChange = { query = it },
                placeholder = { Text("e.g. portfolio zip, March notes…") },
                singleLine = true,
                modifier = Modifier.weight(1f).semantics { contentDescription = "Search past files" },
            )
            Button(
                onClick = {
                    val q = query.trim()
                    if (q.isBlank()) return@Button
                    scope.launch {
                        runCatching {
                            (ctx.applicationContext as com.cognos.CognosApp).graph.api.recallFiles(q)
                        }.onSuccess { r ->
                            searched = true
                            error = null
                            candidates = r.blocks.flatMap { it.items.ifEmpty { it.options } }
                        }.onFailure { e ->
                            searched = true
                            error = e.message
                        }
                    }
                },
            ) { Text("Find") }
        }
        error?.let {
            Text("Search failed: $it", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error)
        }
        if (searched && candidates.isEmpty() && error == null) {
            Text(
                "Nothing matched. Files cognos has never seen can't be found — attach it with 📎 instead.",
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
        }
        candidates.forEach { opt ->
            Row(
                modifier = Modifier.fillMaxWidth()
                    .clickable { onPick(opt) }
                    .semantics { contentDescription = "Attach: ${opt.label}" }
                    .padding(vertical = CognosSpacing.xs),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Icon(Icons.Outlined.AttachFile, contentDescription = null,
                    tint = MaterialTheme.colorScheme.primary, modifier = Modifier.size(18.dp))
                Column(modifier = Modifier.weight(1f).padding(horizontal = CognosSpacing.sm)) {
                    Text(opt.label, style = MaterialTheme.typography.bodyMedium, maxLines = 1)
                    opt.preview?.takeIf { it.isNotBlank() }?.let {
                        Text(it, style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant, maxLines = 1)
                    }
                }
            }
        }
    }
}

/** Task composer that replaces the old modal sheet — grows inside the pill. */
@Composable
private fun TaskInline(
    text: String,
    onText: (String) -> Unit,
    onClose: () -> Unit,
    onCreate: (String) -> Unit,
) {
    Column(modifier = Modifier.fillMaxWidth().padding(horizontal = CognosSpacing.md, vertical = CognosSpacing.sm)) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text(
                "One-sentence task",
                style = MaterialTheme.typography.titleSmall,
                color = MaterialTheme.colorScheme.onSurface,
                modifier = Modifier.weight(1f),
            )
            IconButton(onClick = onClose, modifier = Modifier.size(36.dp)) {
                Icon(Icons.Outlined.Close, contentDescription = "Close task composer")
            }
        }
        Text(
            "“remind me tomorrow at 9 to call Ali” · “when I plug in tonight, back up”",
            style = MaterialTheme.typography.bodySmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        Spacer(Modifier.size(CognosSpacing.sm))
        Row(horizontalArrangement = Arrangement.spacedBy(CognosSpacing.sm)) {
            listOf("in 10 minutes ping me to ", "in 1 hours ping me to ", "tonight at 21:00 ping me to ", "tomorrow at 9 ping me to ").forEach { p ->
                AssistChip(
                    onClick = { onText(p + text.replace(Regex("^(in \\d+ minutes? ping me to |in 1 hours? ping me to |tonight at \\d+:\\d+ ping me to |tomorrow at \\d+ ping me to )"), "")) },
                    label = { Text(p.trim()) },
                    modifier = Modifier.semantics { contentDescription = "Preset: $p" },
                )
            }
        }
        Spacer(Modifier.size(CognosSpacing.sm))
        OutlinedTextField(
            value = text,
            onValueChange = onText,
            label = { Text("Task") },
            modifier = Modifier.fillMaxWidth(),
            minLines = 2,
            shape = SmoothShape(20f),
        )
        Spacer(Modifier.size(CognosSpacing.sm))
        Button(
            onClick = { onCreate(text) },
            enabled = text.isNotBlank(),
            modifier = Modifier.fillMaxWidth(),
            shape = SmoothShape(24f),
        ) {
            Icon(Icons.Outlined.Check, contentDescription = null)
            Spacer(Modifier.size(CognosSpacing.sm))
            Text("Create task")
        }
    }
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

private fun hasMicPermission(context: Context): Boolean =
    ContextCompat.checkSelfPermission(context, Manifest.permission.RECORD_AUDIO) == PackageManager.PERMISSION_GRANTED

private fun startRecording(
    context: Context,
    recorderBox: androidx.compose.runtime.MutableState<MediaRecorder?>,
    fileBox: androidx.compose.runtime.MutableState<File?>,
): Boolean {
    return try {
        val recorder = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) MediaRecorder(context) else @Suppress("DEPRECATION") MediaRecorder()
        val file = File(context.cacheDir, "voice-note.m4a")
        recorder.setAudioSource(MediaRecorder.AudioSource.MIC)
        recorder.setOutputFormat(MediaRecorder.OutputFormat.MPEG_4)
        recorder.setAudioEncoder(MediaRecorder.AudioEncoder.AAC)
        recorder.setOutputFile(file.absolutePath)
        recorder.prepare()
        recorder.start()
        recorderBox.value = recorder
        fileBox.value = file
        true
    } catch (_: Exception) {
        false
    }
}

private fun stopRecording(
    recorder: MediaRecorder?,
    file: File?,
    vm: ChatViewModel,
) {
    try {
        recorder?.stop()
    } catch (_: Exception) {
    } finally {
        recorder?.release()
    }
    val f = file
    if (f == null || !f.exists() || f.length() == 0L) {
        vm.appendComposerHint("(voice note was empty — try again)")
        return
    }
    vm.transcribeAndFill(f) { text ->
        if (text.isNotBlank()) {
            vm.appendComposerHint(text)
        }
    }
}

private fun copyUriToTemp(context: Context, uri: android.net.Uri): File? {
    return try {
        val extension = when (context.contentResolver.getType(uri)?.lowercase()) {
            "image/jpeg", "image/jpg" -> ".jpg"
            "image/png" -> ".png"
            "image/webp" -> ".webp"
            "image/heic", "image/heif" -> ".heic"
            else -> ""
        }
        val name = "attach-" + System.currentTimeMillis() + extension
        val file = File(context.cacheDir, name)
        context.contentResolver.openInputStream(uri)?.use { input ->
            file.outputStream().use { output -> input.copyTo(output) }
        }
        if (file.length() > 0) file else null
    } catch (_: Exception) {
        null
    }
}

