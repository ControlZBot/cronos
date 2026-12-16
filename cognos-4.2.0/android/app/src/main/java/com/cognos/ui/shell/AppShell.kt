package com.cognos.ui.shell

import android.content.Context
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.SharedTransitionLayout
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.slideInHorizontally
import androidx.compose.animation.slideInVertically
import androidx.compose.animation.slideOutHorizontally
import androidx.compose.animation.slideOutVertically
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.detectDragGestures
import androidx.compose.foundation.gestures.detectVerticalDragGestures
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.verticalScroll
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.AutoAwesome
import androidx.compose.material.icons.outlined.Chat
import androidx.compose.material.icons.outlined.Inbox
import androidx.compose.material.icons.outlined.Memory
import androidx.compose.material.icons.outlined.MenuBook
import androidx.compose.material.icons.outlined.MoreHoriz
import androidx.compose.material.icons.outlined.Person
import androidx.compose.material.icons.outlined.PushPin
import androidx.compose.material.icons.outlined.Settings
import androidx.compose.material.icons.outlined.Terminal
import androidx.compose.material3.Badge
import androidx.compose.material3.BadgedBox
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.NavigationRail
import androidx.compose.material3.NavigationRailItem
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.ui.layout.positionInRoot
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.viewmodel.compose.viewModel
import androidx.navigation.NavGraph.Companion.findStartDestination
import androidx.navigation.compose.NavHost
import androidx.navigation.compose.composable
import androidx.navigation.compose.currentBackStackEntryAsState
import androidx.navigation.compose.rememberNavController
import com.cognos.data.connection.ConnectionKind
import com.cognos.ui.agent.AgentScreen
import com.cognos.ui.auto.AutoScreen
import com.cognos.ui.chat.ChatScreen
import com.cognos.ui.components.CognosOrb
import com.cognos.ui.components.OrbPhase
import com.cognos.ui.linux.LinuxScreen
import com.cognos.ui.memory.MemoryScreen
import com.cognos.ui.theme.CognosMotion
import com.cognos.ui.theme.CognosSpacing
import com.cognos.ui.theme.GlassSurface
import com.cognos.ui.theme.SeamlessMotion
import com.cognos.ui.theme.SmoothShape
import com.cognos.ui.theme.rememberReducedMotion
import com.cognos.ui.knowledge.KnowledgeScreen
import com.cognos.ui.memory.MemoriesScreen
import com.cognos.ui.profile.ProfileScreen
import com.cognos.ui.settings.SettingsScreen
import com.cognos.ui.vault.MoreScreen
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

/** Top-level destinations. Routes double as deep-link targets. */
object Routes {
    const val Chat = "chat"
    const val Memory = "memory"
    const val Agent = "agent"
    const val Auto = "auto"
    const val Linux = "linux"
    const val More = "more"
    const val Profile = "profile"
    const val Memories = "memories"
    const val Knowledge = "knowledge"
    const val Settings = "settings"
    const val Onboarding = "onboarding"

    /** Primary six shown in the transient pill / expanded rail. */
    val all = listOf(Chat, Memory, Agent, Auto, Linux, More)

    /** Secondary four reachable via the section sheet morph + pill overflow. */
    val secondary = listOf(Profile, Memories, Knowledge, Settings)

    val everything = all + secondary

    /** Map a cognos:// host (or assist flag) to a destination. */
    fun fromHost(host: String?): String? = when (host?.lowercase()) {
        "today", "chat", "assist" -> Chat
        "inbox", "auto" -> Auto
        "memory" -> Memory
        "agent" -> Agent
        "linux" -> Linux
        "vault", "more", "console", "store" -> More
        "profile" -> Profile
        "memories" -> Memories
        "knowledge" -> Knowledge
        "settings" -> Settings
        "onboarding", "setup", "welcome" -> Onboarding
        else -> null
    }
}

/** Expanded-window proxy (stable pre-WindowSizeClass helper). */
@Composable
private fun rememberExpandedWindow(): Boolean {
    val config = LocalConfiguration.current
    return remember(config) { config.smallestScreenWidthDp >= 600 }
}

private fun label(route: String): String = when (route) {
    Routes.Chat -> "Chat"
    Routes.Memory -> "Memory"
    Routes.Agent -> "Agent"
    Routes.Auto -> "Auto"
    Routes.Linux -> "Linux"
    Routes.Profile -> "Profile"
    Routes.Memories -> "Memories"
    Routes.Knowledge -> "Knowledge"
    Routes.Settings -> "Settings"
    else -> "More"
}

private fun iconFor(route: String) = when (route) {
    Routes.Chat -> Icons.Outlined.Chat
    Routes.Memory -> Icons.Outlined.Memory
    Routes.Agent -> Icons.Outlined.AutoAwesome
    Routes.Auto -> Icons.Outlined.Inbox
    Routes.Linux -> Icons.Outlined.Terminal
    Routes.Profile -> Icons.Outlined.Person
    Routes.Memories -> Icons.Outlined.PushPin
    Routes.Knowledge -> Icons.Outlined.MenuBook
    Routes.Settings -> Icons.Outlined.Settings
    else -> Icons.Outlined.MoreHoriz
}

/** Coach-mark persistence (first-launch gesture hints, shown once). */
private object CoachMarks {
    private const val PREFS = "cognos_calmwave"
    private const val KEY_SEEN = "coach_seen"
    fun seen(ctx: Context): Boolean = runCatching {
        ctx.getSharedPreferences(PREFS, Context.MODE_PRIVATE).getBoolean(KEY_SEEN, false)
    }.getOrDefault(false)
    fun markSeen(ctx: Context) {
        runCatching {
            ctx.getSharedPreferences(PREFS, Context.MODE_PRIVATE).edit().putBoolean(KEY_SEEN, true).apply()
        }
    }
}

@OptIn(androidx.compose.animation.ExperimentalSharedTransitionApi::class)
@Composable
fun AppShell(
    initialRoute: String? = null,
    assistMode: Boolean = false,
    modifier: Modifier = Modifier,
) {
    val navController = rememberNavController()
    val connectionVm: ConnectionViewModel = viewModel()
    val connection by connectionVm.state.collectAsState()
    val chatVm: com.cognos.ui.chat.ChatViewModel = viewModel()
    val chatState by chatVm.state.collectAsState()
    val context = LocalContext.current
    val density = LocalDensity.current
    val haptics = LocalHapticFeedback.current
    val reducedMotion = rememberReducedMotion()

    LaunchedEffect(initialRoute, assistMode) {
        val target = initialRoute?.let { Routes.fromHost(it) } ?: if (assistMode) Routes.Chat else null
        if (target != null && target != Routes.Chat) {
            navController.navigate(target) { launchSingleTop = true }
        }
    }

    val backStack by navController.currentBackStackEntryAsState()
    val currentRoute = backStack?.destination?.route ?: Routes.Chat
    val expanded = rememberExpandedWindow()

    // Morph-surface state: one surface at a time, anchored to its trigger.
    var sectionsOpen by remember { mutableStateOf(false) }
    var quickOpen by remember { mutableStateOf(false) }
    var terminalOpen by remember { mutableStateOf(false) }
    var todayOpen by remember { mutableStateOf(false) }
    var pillVisible by remember { mutableStateOf(false) }
    var coachVisible by remember { mutableStateOf(!CoachMarks.seen(context)) }
    var pullProgress by remember { mutableFloatStateOf(0f) } // 0..1 finger-driven Today morph
    val orbBounds = remember { mutableStateOf<Rect?>(null) }

    fun go(route: String) {
        navController.navigate(route) {
            popUpTo(navController.graph.findStartDestination().id) { saveState = true }
            launchSingleTop = true
            restoreState = true
        }
    }

    val today = chatState.today
    val approvalCount = today?.approvals?.size ?: 0
    val inboxCount = today?.inbox?.unread ?: 0
    val badgeFor = { route: String ->
        when (route) {
            Routes.Agent -> approvalCount
            Routes.Auto -> inboxCount
            else -> 0
        }
    }
    val totalBadge = approvalCount + inboxCount

    val orbPhase = when {
        connection.kind == ConnectionKind.Unreachable ||
            connection.kind == ConnectionKind.EmbeddedFailed ||
            connection.kind == ConnectionKind.NotConfigured -> OrbPhase.Offline
        chatState.ecoState == "eco" || chatState.ecoMode == "quiet" && chatState.ecoState != null -> OrbPhase.Eco
        approvalCount > 0 -> OrbPhase.AwaitingApproval
        chatState.sending -> OrbPhase.Thinking
        else -> OrbPhase.Idle
    }

    LaunchedEffect(pillVisible) {
        if (pillVisible) {
            delay(CognosMotion.PillFadeMs)
            pillVisible = false
        }
    }
    LaunchedEffect(chatState.sending) {
        if (chatState.sending) pillVisible = false
    }

    SharedTransitionLayout {
        Box(modifier = modifier.fillMaxSize().background(MaterialTheme.colorScheme.background)) {
            Row(modifier = Modifier.fillMaxSize()) {
                if (expanded) {
                    NavigationRail(containerColor = MaterialTheme.colorScheme.surfaceContainerLow) {
                        Spacer(Modifier.height(CognosSpacing.lg))
                        Box(
                            modifier = Modifier
                                .size(48.dp)
                                .sharedElement(
                                    sharedContentState = rememberSharedContentState(key = "header-orb"),
                                    animatedVisibilityScope = this@SharedTransitionLayout,
                                )
                                .onGloballyPositioned { coords ->
                                    val p = coords.positionInRoot()
                                    orbBounds.value = Rect(p.x, p.y, p.x + coords.size.width, p.y + coords.size.height)
                                }
                                .semantics { contentDescription = "Cognos sections" }
                                .clickable {
                                    haptics.performHapticFeedback(HapticFeedbackType.TextHandleMove)
                                    sectionsOpen = true
                                },
                        ) {
                            CognosOrb(
                                phase = orbPhase,
                                size = 40.dp,
                                modifier = Modifier.align(Alignment.Center),
                                badgeCount = totalBadge,
                                staticMode = reducedMotion,
                            )
                        }
                        Spacer(Modifier.height(CognosSpacing.md))
                        Routes.all.forEach { route ->
                            NavigationRailItem(
                                selected = currentRoute == route,
                                onClick = { go(route) },
                                icon = {
                                    BadgedBox(badge = {
                                        val n = badgeFor(route)
                                        if (n > 0) Badge { Text(if (n > 9) "9+" else "$n") }
                                    }) {
                                        Icon(iconFor(route), contentDescription = label(route))
                                    }
                                },
                                label = { Text(label(route), maxLines = 1, overflow = TextOverflow.Ellipsis) },
                                modifier = Modifier.semantics { contentDescription = label(route) },
                            )
                        }
                    }
                }
                Box(modifier = Modifier.weight(1f).fillMaxSize()) {
                    NavHost(
                        navController = navController,
                        startDestination = Routes.Chat,
                        modifier = Modifier.fillMaxSize(),
                        enterTransition = {
                            if (reducedMotion) fadeIn(tween(140))
                            else (slideInHorizontally(tween(300)) { it / 3 } + fadeIn(tween(240)))
                        },
                        exitTransition = {
                            if (reducedMotion) fadeOut(tween(140))
                            else (slideOutHorizontally(tween(260)) { -it / 4 } + fadeOut(tween(200)))
                        },
                        popEnterTransition = {
                            if (reducedMotion) fadeIn(tween(140))
                            else (slideInHorizontally(tween(300)) { -it / 3 } + fadeIn(tween(240)))
                        },
                        popExitTransition = {
                            if (reducedMotion) fadeOut(tween(140))
                            else (slideOutHorizontally(tween(260)) { it / 4 } + fadeOut(tween(200)))
                        },
                    ) {
                        composable(Routes.Chat) {
                            ChatScreen(
                                assistMode = assistMode,
                                approvalCount = approvalCount,
                                onOpenToday = { todayOpen = true },
                                onOpenApprovals = { go(Routes.Agent) },
                            )
                        }
                        composable(Routes.Memory) { MemoryScreen() }
                        composable(Routes.Agent) { AgentScreen() }
                        composable(Routes.Auto) { AutoScreen() }
                        composable(Routes.Linux) { LinuxScreen() }
                        composable(Routes.More) { MoreScreen() }
                        composable(Routes.Profile) {
                            ProfileScreen(
                                onOpenMemories = { go(Routes.Memories) },
                                onOpenSettings = { go(Routes.Settings) },
                            )
                        }
                        composable(Routes.Memories) { MemoriesScreen() }
                        composable(Routes.Knowledge) { KnowledgeScreen() }
                        composable(Routes.Settings) {
                            SettingsScreen(
                                onOpenProfile = { go(Routes.Profile) },
                                onOpenVault = { go(Routes.More) },
                                onOpenKnowledge = { go(Routes.Knowledge) },
                            )
                        }
                        composable(Routes.Onboarding) {
                            com.cognos.ui.onboarding.OnboardingScreen(
                                gated = false,
                                onFinished = { go(Routes.Chat) },
                            )
                        }
                    }

                    // Release pass: first-run gate (overlay above NavHost
                    // until onboarding_v1 is done server-side or the local
                    // mirror + a ready setup both say skip).
                    com.cognos.ui.onboarding.OnboardingGateOverlay(
                        onFinished = { /* gate state flips internally */ },
                    )

                    // Pull-down at the top of chat = Today, finger-driven:
                    // drag distance IS the morph progress (no threshold cut).
                    if (currentRoute == Routes.Chat && !sectionsOpen && !todayOpen) {
                        Box(
                            modifier = Modifier
                                .align(Alignment.TopCenter)
                                .fillMaxWidth()
                                .height(28.dp)
                                .pointerInput(Unit) {
                                    detectVerticalDragGestures(
                                        onVerticalDrag = { change, dragAmount ->
                                            change.consume()
                                            pullProgress = (pullProgress + dragAmount / 260f).coerceIn(0f, 1f)
                                        },
                                        onDragEnd = {
                                            if (pullProgress > 0.45f) todayOpen = true
                                            pullProgress = 0f
                                        },
                                        onDragCancel = { pullProgress = 0f },
                                    )
                                }
                                .semantics { contentDescription = "Pull down for Today" },
                        )
                        if (pullProgress > 0.03f) {
                            Box(
                                modifier = Modifier
                                    .align(Alignment.TopCenter)
                                    .padding(top = 10.dp)
                                    .graphicsLayer { alpha = 0.35f + pullProgress * 0.65f },
                            ) {
                                Text(
                                    "Today ↓",
                                    style = MaterialTheme.typography.labelMedium,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                                )
                            }
                        }
                    }

                    if (!expanded) {
                        Box(
                            modifier = Modifier
                                .align(Alignment.TopStart)
                                .padding(start = CognosSpacing.md, top = CognosSpacing.md),
                        ) {
                            Box(
                                modifier = Modifier
                                    .sharedElement(
                                        sharedContentState = rememberSharedContentState(key = "header-orb"),
                                        animatedVisibilityScope = this@SharedTransitionLayout,
                                    )
                                    .onGloballyPositioned { coords ->
                                        val p = coords.positionInRoot()
                                        orbBounds.value = Rect(p.x, p.y, p.x + coords.size.width, p.y + coords.size.height)
                                    },
                            ) {
                                CognosOrb(
                                    phase = orbPhase,
                                    size = 40.dp,
                                    badgeCount = totalBadge,
                                    staticMode = reducedMotion,
                                    onClick = {
                                        haptics.performHapticFeedback(HapticFeedbackType.TextHandleMove)
                                        sectionsOpen = true
                                    },
                                    onLongClick = {
                                        haptics.performHapticFeedback(HapticFeedbackType.LongPress)
                                        quickOpen = true
                                    },
                                    contentDescriptionOverride =
                                        "Cognos sections. $totalBadge waiting." +
                                            if (totalBadge > 0) " $totalBadge items need attention." else "",
                                )
                            }
                        }
                    }

                    if (!expanded && (connection.kind == ConnectionKind.Unreachable ||
                            connection.kind == ConnectionKind.Unauthorized ||
                            connection.kind == ConnectionKind.EmbeddedFailed)
                    ) {
                        Box(
                            modifier = Modifier
                                .align(Alignment.TopStart)
                                .padding(start = 40.dp, top = 52.dp)
                                .size(8.dp)
                                .clip(androidx.compose.foundation.shape.CircleShape)
                                .background(MaterialTheme.colorScheme.error)
                                .semantics { contentDescription = "Daemon unreachable. Open sections for setup." },
                        )
                    }

                    if (!expanded && currentRoute != Routes.More) {
                        Box(
                            modifier = Modifier
                                .align(Alignment.BottomCenter)
                                .fillMaxWidth()
                                .height(36.dp)
                                .pointerInput(Unit) {
                                    detectDragGestures(
                                        onDragEnd = { pillVisible = true },
                                        onDrag = { change, _ -> change.consume() },
                                    )
                                }
                                .semantics { contentDescription = "Swipe up for sections" },
                        )
                    }
                    AnimatedVisibility(
                        visible = pillVisible && !expanded,
                        enter = if (reducedMotion) fadeIn(tween(120))
                        else fadeIn(tween(160)) + slideInVertically(tween(220)) { it },
                        exit = if (reducedMotion) fadeOut(tween(120))
                        else fadeOut(tween(140)) + slideOutVertically(tween(180)) { it },
                        modifier = Modifier.align(Alignment.BottomCenter),
                    ) {
                        TransientNavPill(
                            currentRoute = currentRoute,
                            badgeFor = badgeFor,
                            onSelect = { route ->
                                pillVisible = false
                                if (route == Routes.More && currentRoute in Routes.secondary) {
                                    // Already in the "your cognos" world: More
                                    // opens the section morph instead of cutting.
                                    sectionsOpen = true
                                } else {
                                    go(route)
                                }
                            },
                            onOverflow = {
                                pillVisible = false
                                sectionsOpen = true
                            },
                            modifier = Modifier.padding(bottom = 84.dp),
                        )
                    }

                    // Connection honesty as a one-line glass strip (compact,
                    // dismissible by tapping setup actions inside it).
                    if (connection.kind == ConnectionKind.Unreachable ||
                        connection.kind == ConnectionKind.Unauthorized ||
                        connection.kind == ConnectionKind.EmbeddedFailed ||
                        connection.kind == ConnectionKind.NotConfigured
                    ) {
                        Box(
                            modifier = Modifier
                                .align(Alignment.TopCenter)
                                .fillMaxWidth()
                                .padding(top = 64.dp, start = CognosSpacing.lg, end = CognosSpacing.lg),
                        ) {
                            ConnectionBanner(
                                kind = connection.kind,
                                detail = connection.detail,
                                onRetry = { connectionVm.refresh() },
                                onOpenSetup = { go(Routes.More) },
                            )
                        }
                    }
                }
            }

            // Sections morph-surface: grows from the header orb (shared
            // element), never a modal cut. Content fades in after 40%.
            if (sectionsOpen) {
                MorphScrim(onDismiss = { sectionsOpen = false })
                MorphSurface(
                    visible = sectionsOpen,
                    anchor = orbBounds.value,
                    reducedMotion = reducedMotion,
                    anchorTop = true,
                    onDismiss = { sectionsOpen = false },
                ) { progress ->
                    SectionContent(
                        currentRoute = currentRoute,
                        approvalCount = approvalCount,
                        inboxCount = inboxCount,
                        orbPhase = orbPhase,
                        reducedMotion = reducedMotion,
                        contentAlpha = contentAlpha(progress),
                        sharedOrb = {
                            CognosOrb(phase = orbPhase, size = 36.dp, staticMode = reducedMotion)
                        },
                        onDismiss = { sectionsOpen = false },
                        onSelect = { route ->
                            sectionsOpen = false
                            go(route)
                        },
                        onToday = {
                            sectionsOpen = false
                            todayOpen = true
                        },
                        connectionKind = connection.kind,
                    )
                }
            }

            // Today morph-surface: anchored top-center; pull-driven open
            // animates progress to 1, dismiss reverses into the top edge.
            if (todayOpen) {
                MorphScrim(onDismiss = { todayOpen = false })
                MorphSurface(
                    visible = todayOpen,
                    anchor = null,
                    reducedMotion = reducedMotion,
                    anchorTop = true,
                    onDismiss = { todayOpen = false },
                ) { progress ->
                    Box(modifier = Modifier.graphicsLayer { alpha = contentAlpha(progress) }) {
                        TodayContent(
                            today = today,
                            ecoMode = chatState.ecoMode,
                            ecoState = chatState.ecoState,
                            onOpenInbox = {
                                todayOpen = false
                                go(Routes.Auto)
                            },
                            onOpenApprovals = {
                                todayOpen = false
                                go(Routes.Agent)
                            },
                            onOpenMemory = {
                                todayOpen = false
                                go(Routes.Memory)
                            },
                        )
                    }
                }
            }

            // Quick-actions morph (orb long-press): everything one tap away
            // without leaving the conversation. Terminal included.
            if (quickOpen) {
                MorphScrim(onDismiss = { quickOpen = false })
                MorphSurface(
                    visible = quickOpen,
                    anchor = orbBounds.value,
                    reducedMotion = reducedMotion,
                    anchorTop = true,
                    onDismiss = { quickOpen = false },
                ) { progress ->
                    QuickActionsContent(
                        contentAlpha = contentAlpha(progress),
                        onToday = { quickOpen = false; todayOpen = true },
                        onTerminal = { quickOpen = false; terminalOpen = true },
                        onOpenLinux = { quickOpen = false; go(Routes.Linux) },
                        onOpenProfile = { quickOpen = false; go(Routes.Profile) },
                        onOpenKnowledge = { quickOpen = false; go(Routes.Knowledge) },
                        onOpenSettings = { quickOpen = false; go(Routes.Settings) },
                        onOpenMore = { quickOpen = false; go(Routes.More) },
                    )
                }
            }

            // Quick terminal (orb long-press → Terminal): compact PTY sheet
            // over the chat. exec-bridge labelled honestly (see panel).
            if (terminalOpen) {
                MorphScrim(onDismiss = { terminalOpen = false })
                MorphSurface(
                    visible = terminalOpen,
                    anchor = orbBounds.value,
                    reducedMotion = reducedMotion,
                    anchorTop = false,
                    onDismiss = { terminalOpen = false },
                ) { progress ->
                    QuickTerminalContent(contentAlpha = contentAlpha(progress))
                }
            }

            if (coachVisible && !expanded) {
                Box(
                    modifier = Modifier
                        .align(Alignment.BottomCenter)
                        .padding(bottom = 180.dp, start = CognosSpacing.xl, end = CognosSpacing.xl)
                        .clickable {
                            coachVisible = false
                            CoachMarks.markSeen(context)
                        }
                        .semantics { contentDescription = "Tap to dismiss tips" },
                ) {
                    GlassSurface(shape = SmoothShape(20f), alpha = 0.96f) {
                        Column(
                            modifier = Modifier.padding(CognosSpacing.lg),
                            verticalArrangement = Arrangement.spacedBy(CognosSpacing.sm),
                        ) {
                            Text(
                                "No navbar. Just talk.",
                                style = MaterialTheme.typography.titleSmall,
                                color = MaterialTheme.colorScheme.onSurface,
                            )
                            Text(
                                "Tap the orb for sections · Swipe up here for quick sections · Pull down for Today.",
                                style = MaterialTheme.typography.bodySmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                            )
                        }
                    }
                }
            }
        }
    }
}

private fun contentAlpha(progress: Float): Float =
    ((progress - 0.4f) / 0.6f).coerceIn(0f, 1f)

/** Soft radial dim that follows the morph surface (no hard sheet edge). */
@Composable
private fun MorphScrim(onDismiss: () -> Unit) {
    val cs = MaterialTheme.colorScheme
    Box(
        modifier = Modifier
            .fillMaxSize()
            .background(cs.scrim.copy(alpha = 0.42f))
            .clickable { onDismiss() }
            .semantics { contentDescription = "Dismiss" },
    )
}

/**
 * The one morph-surface primitive (Final Seamless Pass): a glass surface
 * that grows from its trigger with a spring + continuous-corner shape,
 * content fading in past 40% growth, dismissing by reversing into the
 * trigger. [anchor] is the trigger rect in root coordinates (null =
 * top-center edge, used by pull-down Today).
 */
@Composable
private fun MorphSurface(
    visible: Boolean,
    anchor: Rect?,
    reducedMotion: Boolean,
    anchorTop: Boolean,
    onDismiss: () -> Unit,
    content: @Composable (progress: Float) -> Unit,
) {
    val density = LocalDensity.current
    val target = if (visible) 1f else 0f
    val progress by animateFloatAsState(
        targetValue = target,
        animationSpec = if (reducedMotion) tween(160) else SeamlessMotion.morph<Float>(),
        label = "morphProgress",
    )
    if (progress <= 0.001f && !visible) return

    BoxWithConstraints(modifier = Modifier.fillMaxSize()) {
        val maxW = with(density) { maxWidth.toPx() }
        val maxH = with(density) { maxHeight.toPx() }
        val p = progress
        val eased = p * p * (3f - 2f * p)

        // Target rect: inset sheet (sections) or top sheet (Today).
        val sheetInset = with(density) { 12.dp.toPx() }
        val targetW = maxW - sheetInset * 2f
        val targetX = sheetInset
        val targetY = if (anchorTop && anchor == null) 10.dp.toPxCompat(density) else sheetInset + with(density) { 8.dp.toPx() }
        val targetH = (maxH * 0.72f).coerceAtMost(maxH - sheetInset * 2f)

        val anchorCx = anchor?.center?.x ?: (maxW / 2f)
        val anchorCy = anchor?.top ?: 0f
        val anchorW = anchor?.width ?: 120f
        val anchorH = anchor?.height ?: 40f

        val anchorX = anchorCx - anchorW / 2f
        val curX = anchorX + (targetX - anchorX) * eased
        val curW = anchorW + (targetW - anchorW) * eased
        val curH = anchorH + (targetH - anchorH) * eased
        val curY = anchorCy + (targetY - anchorCy) * eased

        Box(
            modifier = Modifier
                .offsetPx(curX, curY)
                .sizePx(curW, curH)
                .graphicsLayer {
                    alpha = if (reducedMotion) progress else 1f
                },
        ) {
            GlassSurface(shape = SmoothShape(28f), alpha = 0.98f) {
                Box(
                    modifier = Modifier
                        .fillMaxSize()
                        .padding(CognosSpacing.lg)
                        .graphicsLayer { alpha = if (reducedMotion) progress else contentAlpha(p) },
                ) {
                    content(p)
                }
            }
        }
    }
}

private fun Float.toPxCompat(density: androidx.compose.ui.unit.Density): Float = with(density) { this.dp.toPx() }

private fun Modifier.offsetPx(x: Float, y: Float): Modifier =
    this.then(androidx.compose.foundation.layout.offset { androidx.compose.ui.unit.IntOffset(x.toInt(), y.toInt()) })

/** px-exact size for morph interpolation (layout pass honors raw px). */
private fun Modifier.sizePx(w: Float, h: Float): Modifier =
    this.then(
        androidx.compose.ui.layout.layout { measurable, constraints ->
            val pw = w.toInt().coerceIn(constraints.minWidth, constraints.maxWidth.coerceAtLeast(0))
            val ph = h.toInt().coerceIn(constraints.minHeight, constraints.maxHeight.coerceAtLeast(0))
            val placeable = measurable.measure(
                androidx.compose.ui.unit.Constraints.fixed(pw, ph)
            )
            layout(pw, ph) { placeable.placeRelative(0, 0) }
        }
    )

@Composable
private fun TransientNavPill(
    currentRoute: String,
    badgeFor: (String) -> Int,
    onSelect: (String) -> Unit,
    onOverflow: () -> Unit,
    modifier: Modifier = Modifier,
) {
    GlassSurface(modifier = modifier, shape = SmoothShape(28f), alpha = 0.92f) {
        Row(
            modifier = Modifier.padding(horizontal = CognosSpacing.sm, vertical = CognosSpacing.xs),
            horizontalArrangement = Arrangement.spacedBy(2.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Routes.all.forEach { route ->
                val selected = route == currentRoute
                val n = badgeFor(route)
                val scale by animateFloatAsState(
                    targetValue = if (selected) 1f else 0.92f,
                    animationSpec = SeamlessMotion.press<Float>(),
                    label = "pillSel",
                )
                Box(
                    modifier = Modifier
                        .clip(androidx.compose.foundation.shape.CircleShape)
                        .background(
                            if (selected) MaterialTheme.colorScheme.primaryContainer else Color.Transparent,
                            androidx.compose.foundation.shape.CircleShape,
                        )
                        .graphicsLayer { scaleX = scale; scaleY = scale }
                        .clickable { onSelect(route) }
                        .padding(horizontal = CognosSpacing.md, vertical = CognosSpacing.sm)
                        .semantics { contentDescription = label(route) + if (n > 0) ", $n waiting" else "" },
                ) {
                    BadgedBox(badge = {
                        if (n > 0) Badge { Text(if (n > 9) "9+" else "$n") }
                    }) {
                        Icon(
                            iconFor(route),
                            contentDescription = label(route),
                            tint = if (selected) MaterialTheme.colorScheme.onPrimaryContainer
                            else MaterialTheme.colorScheme.onSurfaceVariant,
                            modifier = Modifier.size(22.dp),
                        )
                    }
                }
            }
            // Overflow: morphs into the full section sheet (Profile /
            // Memories / Knowledge / Settings live there — no navbar grows).
            Box(
                modifier = Modifier
                    .clip(androidx.compose.foundation.shape.CircleShape)
                    .clickable { onOverflow() }
                    .padding(horizontal = CognosSpacing.sm, vertical = CognosSpacing.sm)
                    .semantics { contentDescription = "More sections" },
            ) {
                Icon(
                    Icons.Outlined.MoreHoriz,
                    contentDescription = "More sections",
                    tint = MaterialTheme.colorScheme.onSurfaceVariant,
                    modifier = Modifier.size(22.dp),
                )
            }
        }
    }
}

@Composable
private fun SectionContent(
    currentRoute: String,
    approvalCount: Int,
    inboxCount: Int,
    orbPhase: OrbPhase,
    reducedMotion: Boolean,
    contentAlpha: Float,
    sharedOrb: @Composable () -> Unit,
    onDismiss: () -> Unit,
    onSelect: (String) -> Unit,
    onToday: () -> Unit,
    connectionKind: ConnectionKind,
) {
    Column(
        modifier = Modifier
            .fillMaxWidth()
            .graphicsLayer { alpha = contentAlpha },
        verticalArrangement = Arrangement.spacedBy(CognosSpacing.xs),
    ) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            sharedOrb()
            Spacer(Modifier.width(CognosSpacing.md))
            Column {
                Text("cognos", style = MaterialTheme.typography.titleMedium)
                Text(
                    when (connectionKind) {
                        ConnectionKind.Connected -> "daemon connected"
                        ConnectionKind.Connecting, ConnectionKind.EmbeddedStarting,
                        ConnectionKind.EmbeddedRunning -> "connecting…"
                        ConnectionKind.Unreachable, ConnectionKind.EmbeddedFailed ->
                            "daemon unreachable — tap for setup"
                        ConnectionKind.Unauthorized -> "token rejected — check More"
                        ConnectionKind.NotConfigured -> "not set up yet"
                    },
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
            }
        }
        Spacer(Modifier.height(CognosSpacing.sm))
        SectionRow(
            title = "Today",
            subtitle = "Clock · eco · signals · approvals",
            count = approvalCount + inboxCount,
            selected = false,
            onClick = onToday,
        )
        Routes.all.forEach { route ->
            val n = when (route) {
                Routes.Agent -> approvalCount
                Routes.Auto -> inboxCount
                else -> 0
            }
            SectionRow(
                title = label(route),
                subtitle = when (route) {
                    Routes.Chat -> "Conversation"
                    Routes.Memory -> "Facts, timeline, graph"
                    Routes.Agent -> if (approvalCount > 0) "$approvalCount waiting for approval" else "Runs, tools, council"
                    Routes.Auto -> if (inboxCount > 0) "$inboxCount in signal inbox" else "Inbox, automations, eco"
                    Routes.Linux -> "Sessions, jobs, terminal"
                    else -> "Providers, store, settings"
                },
                count = n,
                selected = route == currentRoute,
                onClick = { onSelect(route) },
            )
        }
        Spacer(Modifier.height(CognosSpacing.md))
        Text(
            "Your cognos",
            style = MaterialTheme.typography.labelMedium,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        Routes.secondary.forEach { route ->
            SectionRow(
                title = label(route),
                subtitle = when (route) {
                    Routes.Profile -> "Name, tone, orb theme"
                    Routes.Memories -> "Pinned memory, timeline, capture"
                    Routes.Knowledge -> "Upload → indexed → searchable"
                    else -> "Routing, connections, data"
                },
                count = 0,
                selected = route == currentRoute,
                onClick = { onSelect(route) },
            )
        }
    }
}

@Composable
private fun SectionRow(
    title: String,
    subtitle: String,
    count: Int,
    selected: Boolean,
    onClick: () -> Unit,
) {
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .clip(SmoothShape(16f))
            .background(
                if (selected) MaterialTheme.colorScheme.primaryContainer.copy(alpha = 0.55f)
                else Color.Transparent,
                SmoothShape(16f),
            )
            .clickable { onClick() }
            .padding(horizontal = CognosSpacing.lg, vertical = CognosSpacing.md)
            .semantics {
                contentDescription = title + ". " + subtitle +
                    if (count > 0) ". $count waiting" else ""
            },
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Column(modifier = Modifier.weight(1f)) {
            Text(
                title,
                style = MaterialTheme.typography.titleSmall,
                color = MaterialTheme.colorScheme.onSurface,
            )
            Text(
                subtitle,
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
        }
        if (count > 0) {
            Badge { Text(if (count > 9) "9+" else "$count") }
        }
    }
}

@Composable
private fun TodayContent(
    today: com.cognos.data.api.Today?,
    ecoMode: String,
    ecoState: String?,
    onOpenInbox: () -> Unit,
    onOpenApprovals: () -> Unit,
    onOpenMemory: () -> Unit,
) {
    if (today == null) {
        Text(
            "Today is unavailable until the daemon answers.",
            style = MaterialTheme.typography.bodyMedium,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        return
    }
    Column(verticalArrangement = Arrangement.spacedBy(CognosSpacing.sm)) {
        val now = today.now
        Text(
            now?.clock ?: "",
            style = MaterialTheme.typography.headlineSmall,
            color = MaterialTheme.colorScheme.onSurface,
        )
        val ecoLine = listOfNotNull(
            ecoState?.let { "eco: $it" },
            "mode: $ecoMode",
            now?.eco_reasons?.firstOrNull(),
        ).joinToString(" · ")
        if (ecoLine.isNotBlank()) {
            Text(
                ecoLine,
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
        }
        val unread = today.inbox?.unread ?: 0
        val approvals = today.approvals.size
        val topSignals = today.signal?.top.orEmpty()
        if (unread > 0 || topSignals.isNotEmpty()) {
            TodayRow(
                title = if (unread > 0) "$unread in your signal inbox" else "Signal inbox",
                subtitle = topSignals.firstOrNull()?.title ?: "Quiet signals, newest first",
                onClick = onOpenInbox,
            )
        }
        if (approvals > 0) {
            TodayRow(
                title = "$approvalCountLabel(approvals) waiting for approval",
                subtitle = "Nothing runs without your say-so",
                onClick = onOpenApprovals,
            )
        }
        val failed = today.jobs?.failed.orEmpty()
        if (failed.isNotEmpty()) {
            TodayRow(
                title = "${failed.size} job${if (failed.size == 1) "" else "s"} failed",
                subtitle = failed.firstOrNull() ?: "",
                onClick = onOpenMemory,
            )
        }
        val updates = today.memory?.knowledge_updates.orEmpty()
        if (updates.isNotEmpty()) {
            val u = updates.first()
            TodayRow(
                title = "Memory updated",
                subtitle = "${u.subject ?: ""} ${u.predicate ?: ""} → ${u.new_object ?: ""}",
                onClick = onOpenMemory,
            )
        }
        val away = today.away
        if (away?.status == "away") {
            Text(
                away.away_text ?: "While you were away…",
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
        }
    }
}

private fun approvalCountLabel(n: Int): String = n.toString()

/** Orb long-press quick actions — one morph, everything reachable. */
@Composable
private fun QuickActionsContent(
    contentAlpha: Float,
    onToday: () -> Unit,
    onTerminal: () -> Unit,
    onOpenLinux: () -> Unit,
    onOpenProfile: () -> Unit,
    onOpenKnowledge: () -> Unit,
    onOpenSettings: () -> Unit,
    onOpenMore: () -> Unit,
) {
    Column(
        modifier = Modifier.fillMaxWidth().graphicsLayer { alpha = contentAlpha },
        verticalArrangement = Arrangement.spacedBy(CognosSpacing.xs),
    ) {
        Text("Quick actions", style = MaterialTheme.typography.titleMedium, color = MaterialTheme.colorScheme.onSurface)
        Text(
            "Long-press the orb any time. The terminal lives here too — no leaving the chat.",
            style = MaterialTheme.typography.bodySmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        Spacer(Modifier.height(CognosSpacing.sm))
        SectionRow("Today", "Clock · eco · signals · approvals", 0, false, onToday)
        SectionRow("Terminal here", "Quick terminal over this chat", 0, false, onTerminal)
        SectionRow("Linux deck", "Sessions · jobs · full terminal", 0, false, onOpenLinux)
        SectionRow("Profile", "Name · tone · orb theme", 0, false, onOpenProfile)
        SectionRow("Knowledge", "Upload → indexed → searchable", 0, false, onOpenKnowledge)
        SectionRow("Settings", "Routing · connections · data", 0, false, onOpenSettings)
        SectionRow("Vault", "Providers · store · hardware", 0, false, onOpenMore)
    }
}

/**
 * Compact quick terminal (exec-bridge): runs via POST /linux/exec and
 * echoes output; PTY stream tails below. Labelled honestly — input is
 * per-command exec, not a duplex interactive shell.
 */
@Composable
private fun QuickTerminalContent(contentAlpha: Float) {
    val context = LocalContext.current
    val graph = (context.applicationContext as? com.cognos.CognosApp)?.graph
        ?: com.cognos.AppGraph(context.applicationContext)
    var cmd by remember { mutableStateOf("") }
    var out by remember { mutableStateOf("") }
    var busy by remember { mutableStateOf(false) }
    var status by remember { mutableStateOf("") }
    val scope = androidx.compose.runtime.rememberCoroutineScope()
    Column(
        modifier = Modifier.fillMaxWidth().graphicsLayer { alpha = contentAlpha },
        verticalArrangement = Arrangement.spacedBy(CognosSpacing.sm),
    ) {
        Text("Terminal", style = MaterialTheme.typography.titleMedium, color = MaterialTheme.colorScheme.onSurface)
        Text(
            "Quick commands via the Linux exec bridge. Full interactive sessions live in the Linux deck.",
            style = MaterialTheme.typography.bodySmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        OutlinedTextField(
            value = cmd,
            onValueChange = { cmd = it },
            placeholder = { Text("e.g. df -h · ls /workspace") },
            singleLine = true,
            shape = SmoothShape(20f),
            modifier = Modifier.fillMaxWidth(),
        )
        Row(horizontalArrangement = Arrangement.spacedBy(CognosSpacing.sm)) {
            androidx.compose.material3.Button(
                onClick = {
                    val c = cmd.trim()
                    if (c.isBlank() || busy) return@Button
                    busy = true
                    status = "running…"
                    scope.launch {
                        runCatching { graph.api.linuxExec(c) }
                            .onSuccess { r ->
                                out = (out + "\n$ " + c + "\n" + (r.output ?: "")).takeLast(20000)
                                status = if (r.ok == true) "done" else "exit ${r.exit_code ?: "?"}"
                            }
                            .onFailure { e -> status = "failed: ${e.message}" }
                        busy = false
                    }
                },
                enabled = !busy,
            ) { Text(if (busy) "Running…" else "Run") }
            androidx.compose.material3.TextButton(onClick = { out = ""; status = "" }) { Text("Clear") }
        }
        if (status.isNotBlank()) {
            Text(status, style = MaterialTheme.typography.labelMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
        if (out.isNotBlank()) {
            Text(
                out,
                style = MaterialTheme.typography.bodySmall.copy(fontFamily = androidx.compose.ui.text.font.FontFamily.Monospace),
                color = MaterialTheme.colorScheme.onSurface,
                modifier = Modifier.fillMaxWidth().heightIn(max = 260.dp).verticalScroll(androidx.compose.foundation.rememberScrollState())
                    .semantics { contentDescription = "Terminal output" },
            )
        }
    }
}

@Composable
private fun TodayRow(title: String, subtitle: String, onClick: () -> Unit) {
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .clip(SmoothShape(16f))
            .clickable { onClick() }
            .padding(vertical = CognosSpacing.sm)
            .semantics { contentDescription = "$title. $subtitle" },
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Column {
            Text(title, style = MaterialTheme.typography.titleSmall, color = MaterialTheme.colorScheme.onSurface)
            if (subtitle.isNotBlank()) {
                Text(
                    subtitle,
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                )
            }
        }
    }
}
