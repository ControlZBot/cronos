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
                        GlassIconButton(
                            Icons.Outlined.Search,
                            "Find in chat",
                            onClick = { chatSearchOpen = true },
                        )
                        EcoMiniChip(mode = state.ecoMode, ecoState = state.ecoState, onClick = { vm.cycleEco() })
                        GlassIconButton(Icons.Outlined.GridView, "Sections", onOpenSections)
                    }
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

            // Shared capsule frame; child controls remain state-driven here.
            ChatComposerFrame(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(horizontal = CognosSpacing.md, vertical = CognosSpacing.sm),
                onBoundsChanged = { bounds -> composerBounds.value = bounds },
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

