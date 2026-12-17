package com.cognos.ui.shell

import androidx.activity.compose.BackHandler
import androidx.compose.material3.HorizontalDivider
import androidx.navigation.NavType
import androidx.navigation.navArgument
import com.cognos.ui.chats.ChatsScreen
import com.cognos.ui.chats.ChatsViewModel
import com.cognos.ui.components.AmbientBackdrop
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.asPaddingValues
import androidx.compose.foundation.layout.ime
import androidx.compose.foundation.layout.navigationBars
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.statusBars
import androidx.compose.material.icons.outlined.GridView
import androidx.compose.material.icons.outlined.Today
import androidx.compose.animation.core.animateDpAsState
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.rememberScrollState
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.graphics.Brush
import com.cognos.ui.components.GlassBackButton
import com.cognos.ui.components.GlassIconButton
import com.cognos.ui.components.GlassSheet
import com.cognos.ui.components.GlassTab
import com.cognos.ui.components.GlassTabBar
import com.cognos.ui.components.GlassTopBar
import com.cognos.ui.components.ProvideGlass
import com.cognos.ui.components.glassSource
import com.cognos.ui.components.rememberGlassState
import com.cognos.ui.theme.CognosColors
import android.content.Context
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.AnimatedVisibilityScope
import androidx.compose.animation.ExperimentalSharedTransitionApi
import androidx.compose.animation.SharedTransitionLayout
import androidx.compose.animation.SharedTransitionScope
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
import androidx.compose.foundation.layout.BoxScope
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.wrapContentSize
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
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.layout.Measurable
import androidx.compose.ui.layout.MeasureResult
import androidx.compose.ui.layout.MeasureScope
import androidx.compose.ui.layout.layout
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.ui.layout.positionInRoot
import androidx.compose.ui.unit.Constraints
import androidx.compose.ui.unit.Density
import androidx.compose.ui.unit.IntOffset
import androidx.compose.ui.unit.dp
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
    const val Chats = "chats"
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
    val all = listOf(Chats, Memory, Agent, Auto, Linux, More)

    /** Secondary four reachable via the section sheet morph + pill overflow. */
    val secondary = listOf(Profile, Memories, Knowledge, Settings)

    val everything = all + secondary

    /** Map a cognos:// host (or assist flag) to a destination. */
    fun fromHost(host: String?): String? = when (host?.lowercase()) {
        "today", "chat", "assist" -> Chat
        "chats", "history" -> Chats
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
    Routes.Chats -> "Chats"
    Routes.Memory -> "Memory"
    Routes.Agent -> "Agent"
    Routes.Auto -> "Auto"
    Routes.Linux -> "Linux"
    Routes.Profile -> "Profile"
    Routes.Memories -> "Memories"
    Routes.Knowledge -> "Knowledge"
    Routes.Settings -> "Settings"
    Routes.More -> "Vault"
    else -> "More"
}

private fun iconFor(route: String) = when (route) {
    Routes.Chat -> Icons.Outlined.Chat
    Routes.Chats -> Icons.Outlined.Chat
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



private val TopBarHeight = 56.dp

/** Screens already migrated to draw under the shell's glass bar (they read LocalContentTopInset). */
private val EdgeToEdgeRoutes = setOf(
    Routes.Agent, Routes.Settings, Routes.Memory, Routes.Memories, Routes.Auto, Routes.Linux,
    Routes.More, Routes.Knowledge, Routes.Profile,
)
private const val CHAT_ROUTE = "chat?session={session}"

private fun connectionSubtitle(kind: ConnectionKind): String? = when (kind) {
    ConnectionKind.Unreachable -> "Daemon unreachable"
    ConnectionKind.Unauthorized -> "Not authorized"
    ConnectionKind.EmbeddedFailed -> "Embedded daemon failed"
    ConnectionKind.NotConfigured -> "Setup needed"
    ConnectionKind.Connecting, ConnectionKind.EmbeddedStarting, ConnectionKind.EmbeddedRunning -> "Connecting…"
    else -> null
}

@Composable
fun AppShell(
    initialRoute: String? = null,
    assistMode: Boolean = false,
    modifier: Modifier = Modifier,
) {
    val navController = rememberNavController()
    val connectionVm: ConnectionViewModel = viewModel()
    val connection by connectionVm.state.collectAsState()
    // Activity-scoped on purpose: streaming survives leaving the conversation.
    val chatVm: com.cognos.ui.chat.ChatViewModel = viewModel()
    val chatState by chatVm.state.collectAsState()
    val chatsVm: ChatsViewModel = viewModel()
    val chats by chatsVm.state.collectAsState()
    val reducedMotion = rememberReducedMotion()
    val glass = rememberGlassState()

    val backStack by navController.currentBackStackEntryAsState()
    val currentRoute = backStack?.destination?.route?.substringBefore('?') ?: Routes.Chats
    val isExpandedWindow = LocalConfiguration.current.smallestScreenWidthDp >= 600
    val onChats = currentRoute == Routes.Chats
    val onChat = currentRoute == Routes.Chat
    val ownsChrome = onChats || onChat
    // Chats/Chat draw their own chrome; Agent draws edge to edge under the shell bar.
    val edgeToEdge = ownsChrome || currentRoute in EdgeToEdgeRoutes

    val shellBack = remember { com.cognos.ui.components.ShellBack() }
    var sectionsOpen by remember { mutableStateOf(false) }
    var todayOpen by remember { mutableStateOf(false) }
    var terminalOpen by remember { mutableStateOf(false) }

    BackHandler(enabled = sectionsOpen || todayOpen || terminalOpen) {
        sectionsOpen = false; todayOpen = false; terminalOpen = false
    }

    fun openChat(session: Long) {
        navController.navigate("chat?session=$session") { launchSingleTop = true }
    }

    fun go(route: String) {
        when (route) {
            Routes.Chat -> openChat(-1L)
            Routes.Chats -> {
                if (!navController.popBackStack(Routes.Chats, inclusive = false)) {
                    navController.navigate(Routes.Chats) { launchSingleTop = true }
                }
            }
            else -> navController.navigate(route) {
                popUpTo(navController.graph.findStartDestination().id) { saveState = true }
                launchSingleTop = true
                restoreState = true
            }
        }
    }

    LaunchedEffect(initialRoute, assistMode) {
        val target = initialRoute?.let { Routes.fromHost(it) } ?: if (assistMode) Routes.Chat else null
        if (target != null && target != Routes.Chats) go(target)
    }

    // Keep the history list honest: refresh when it is shown and when a reply finishes.
    LaunchedEffect(onChats, chatState.sending, chatState.sessionId) {
        if (onChats && !chatState.sending) chatsVm.refresh()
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

    val problem = connection.kind == ConnectionKind.Unreachable ||
        connection.kind == ConnectionKind.Unauthorized ||
        connection.kind == ConnectionKind.EmbeddedFailed ||
        connection.kind == ConnectionKind.NotConfigured

    val orbPhase = when {
        connection.kind == ConnectionKind.Unreachable ||
            connection.kind == ConnectionKind.EmbeddedFailed ||
            connection.kind == ConnectionKind.NotConfigured -> OrbPhase.Offline
        chatState.ecoState == "eco" || chatState.ecoMode == "quiet" && chatState.ecoState != null -> OrbPhase.Eco
        approvalCount > 0 -> OrbPhase.AwaitingApproval
        chatState.sending -> OrbPhase.Thinking
        else -> OrbPhase.Idle
    }

    val statusTop = WindowInsets.statusBars.asPaddingValues().calculateTopPadding()
    val navBottom = WindowInsets.navigationBars.asPaddingValues().calculateBottomPadding()
    val fade = tween<Float>(if (reducedMotion) 0 else 180)

    ProvideGlass(glass) {
        Box(modifier = modifier.fillMaxSize().background(CognosColors.Backdrop)) {
            Box(modifier = Modifier.fillMaxSize().glassSource(glass)) {
                AmbientBackdrop()
                Box(
                    modifier = Modifier
                        .fillMaxSize()
                        // Chats + conversation draw their own glass chrome edge to edge.
                        .padding(
                            top = if (edgeToEdge) 0.dp else statusTop + TopBarHeight,
                            bottom = if (edgeToEdge) 0.dp else navBottom,
                        ),
                ) {
                    androidx.compose.runtime.CompositionLocalProvider(
                        com.cognos.ui.components.LocalContentTopInset provides (statusTop + TopBarHeight),
                        com.cognos.ui.components.LocalShellBack provides shellBack,
                    ) {
                    NavHost(
                        navController = navController,
                        startDestination = Routes.Chats,
                        modifier = Modifier.fillMaxSize(),
                        enterTransition = { fadeIn(fade) },
                        exitTransition = { fadeOut(tween(if (reducedMotion) 0 else 120)) },
                        popEnterTransition = { fadeIn(fade) },
                        popExitTransition = { fadeOut(tween(if (reducedMotion) 0 else 120)) },
                    ) {
                        composable(Routes.Chats) {
                            if (isExpandedWindow) {
                                Row(modifier = Modifier.fillMaxSize()) {
                                    ChatsScreen(
                                        state = chats,
                                        activeSessionId = chatState.sessionId,
                                        streaming = chatState.sending,
                                        orbPhase = orbPhase,
                                        approvalCount = approvalCount,
                                        inboxCount = inboxCount,
                                        onOpen = { id -> chatVm.openSession(id) },
                                        onNew = { chatVm.startBlank() },
                                        onOpenSections = { sectionsOpen = true },
                                        onOpenToday = { todayOpen = true },
                                        onRetry = { chatsVm.refresh() },
                                        modifier = Modifier.width(360.dp),
                                    )
                                    ChatScreen(
                                        assistMode = assistMode,
                                        approvalCount = approvalCount,
                                        onOpenToday = { todayOpen = true },
                                        onOpenApprovals = { go(Routes.Agent) },
                                        vm = chatVm,
                                        sessionArg = -1L,
                                        onOpenSections = { sectionsOpen = true },
                                        modifier = Modifier.weight(1f).fillMaxSize(),
                                    )
                                }
                            } else {
                                ChatsScreen(
                                    state = chats,
                                    activeSessionId = chatState.sessionId,
                                    streaming = chatState.sending,
                                    orbPhase = orbPhase,
                                    approvalCount = approvalCount,
                                    inboxCount = inboxCount,
                                    onOpen = { id -> openChat(id) },
                                    onNew = { openChat(0L) },
                                    onOpenSections = { sectionsOpen = true },
                                    onOpenToday = { todayOpen = true },
                                    onRetry = { chatsVm.refresh() },
                                )
                            }
                        }
                        composable(
                            route = CHAT_ROUTE,
                            arguments = listOf(
                                navArgument("session") {
                                    type = NavType.LongType
                                    defaultValue = -1L
                                },
                            ),
                        ) { entry ->
                            if (isExpandedWindow) {
                                Row(modifier = Modifier.fillMaxSize()) {
                                    ChatsScreen(
                                        state = chats,
                                        activeSessionId = chatState.sessionId,
                                        streaming = chatState.sending,
                                        orbPhase = orbPhase,
                                        approvalCount = approvalCount,
                                        inboxCount = inboxCount,
                                        onOpen = { id -> chatVm.openSession(id) },
                                        onNew = { chatVm.startBlank() },
                                        onOpenSections = { sectionsOpen = true },
                                        onOpenToday = { todayOpen = true },
                                        onRetry = { chatsVm.refresh() },
                                        modifier = Modifier.width(360.dp),
                                    )
                                    ChatScreen(
                                        assistMode = assistMode,
                                        approvalCount = approvalCount,
                                        onOpenToday = { todayOpen = true },
                                        onOpenApprovals = { go(Routes.Agent) },
                                        vm = chatVm,
                                        sessionArg = entry.arguments?.getLong("session") ?: -1L,
                                        onOpenSections = { sectionsOpen = true },
                                        modifier = Modifier.weight(1f).fillMaxSize(),
                                    )
                                }
                            } else {
                                ChatScreen(
                                    assistMode = assistMode,
                                    approvalCount = approvalCount,
                                    onOpenToday = { todayOpen = true },
                                    onOpenApprovals = { go(Routes.Agent) },
                                    vm = chatVm,
                                    sessionArg = entry.arguments?.getLong("session") ?: -1L,
                                    onBack = { if (!navController.popBackStack()) go(Routes.Chats) },
                                    onOpenSections = { sectionsOpen = true },
                                )
                            }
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
                                onFinished = { go(Routes.Chats) },
                            )
                        }
                    }
                    }
                }
            }

            // Every other section gets one glass bar: back, title, sections, today.
            if (!ownsChrome) {
                GlassTopBar(
                    title = shellBack.title ?: label(currentRoute),
                    subtitle = connectionSubtitle(connection.kind),
                    leading = {
                        GlassBackButton {
                            if (shellBack.handler?.invoke() != true) {
                                if (!navController.popBackStack()) go(Routes.Chats)
                            }
                        }
                    },
                    trailing = {
                        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            GlassIconButton(Icons.Outlined.GridView, "Sections", { sectionsOpen = true })
                            GlassIconButton(
                                Icons.Outlined.Today, "Today", { todayOpen = true },
                                badge = approvalCount + inboxCount,
                            )
                        }
                    },
                    modifier = Modifier.align(Alignment.TopCenter),
                )
            }

            if (problem) {
                Box(
                    modifier = Modifier
                        .align(Alignment.TopCenter)
                        .fillMaxWidth()
                        .padding(
                            top = statusTop + TopBarHeight + CognosSpacing.sm,
                            start = CognosSpacing.lg,
                            end = CognosSpacing.lg,
                        ),
                ) {
                    ConnectionBanner(
                        kind = connection.kind,
                        detail = connection.detail,
                        onRetry = { connectionVm.refresh() },
                        onOpenSetup = { go(Routes.More) },
                    )
                }
            }

            // ---- sheets ----
            GlassSheet(visible = sectionsOpen, onDismiss = { sectionsOpen = false }, maxHeight = 640.dp) {
                SectionsSheetContent(
                    currentRoute = currentRoute,
                    badgeFor = badgeFor,
                    onSelect = { route -> sectionsOpen = false; go(route) },
                    onToday = { sectionsOpen = false; todayOpen = true },
                    onTerminal = { sectionsOpen = false; terminalOpen = true },
                )
            }
            GlassSheet(visible = todayOpen, onDismiss = { todayOpen = false }, maxHeight = 620.dp) {
                Column(
                    modifier = Modifier.verticalScroll(rememberScrollState()),
                    verticalArrangement = Arrangement.spacedBy(CognosSpacing.md),
                ) {
                    Text(
                        "Today",
                        style = MaterialTheme.typography.titleLarge,
                        color = MaterialTheme.colorScheme.onSurface,
                    )
                    TodayContent(
                        today = today,
                        ecoMode = chatState.ecoMode,
                        ecoState = chatState.ecoState,
                        onOpenInbox = { todayOpen = false; go(Routes.Auto) },
                        onOpenApprovals = { todayOpen = false; go(Routes.Agent) },
                        onOpenMemory = { todayOpen = false; go(Routes.Memory) },
                    )
                }
            }
            GlassSheet(visible = terminalOpen, onDismiss = { terminalOpen = false }, maxHeight = 560.dp) {
                QuickTerminalContent(contentAlpha = 1f)
            }

            // First-run gate covers everything, chrome included.
            com.cognos.ui.onboarding.OnboardingGateOverlay(
                onFinished = { /* gate state flips internally */ },
            )
        }
    }
}

private fun sectionSubtitle(route: String): String = when (route) {
    Routes.Chats -> "Conversations"
    Routes.Memory -> "What I know"
    Routes.Agent -> "Runs & approvals"
    Routes.Auto -> "Inbox & automations"
    Routes.Linux -> "Terminal & sandbox"
    Routes.More -> "Providers, models, setup"
    Routes.Profile -> "About you"
    Routes.Memories -> "Pinned facts"
    Routes.Knowledge -> "Documents"
    Routes.Settings -> "Preferences"
    else -> ""
}

@Composable
private fun SectionsSheetContent(
    currentRoute: String,
    badgeFor: (String) -> Int,
    onSelect: (String) -> Unit,
    onToday: () -> Unit,
    onTerminal: () -> Unit,
) {
    Column(
        modifier = Modifier.verticalScroll(rememberScrollState()),
        verticalArrangement = Arrangement.spacedBy(CognosSpacing.sm),
    ) {
        Text(
            "Cronos",
            style = MaterialTheme.typography.titleLarge,
            color = MaterialTheme.colorScheme.onSurface,
            modifier = Modifier.padding(bottom = CognosSpacing.xs),
        )
        Routes.everything.filter { it != Routes.Chat }.chunked(2).forEach { pair ->
            Row(horizontalArrangement = Arrangement.spacedBy(CognosSpacing.sm), modifier = Modifier.fillMaxWidth()) {
                pair.forEach { route ->
                    SectionTile(
                        title = label(route),
                        subtitle = sectionSubtitle(route),
                        icon = iconFor(route),
                        badge = badgeFor(route),
                        selected = route == currentRoute || (route == Routes.Chats && currentRoute == Routes.Chat),
                        onClick = { onSelect(route) },
                        modifier = Modifier.weight(1f),
                    )
                }
                if (pair.size == 1) Spacer(Modifier.weight(1f))
            }
        }
        Row(horizontalArrangement = Arrangement.spacedBy(CognosSpacing.sm), modifier = Modifier.fillMaxWidth()) {
            SectionTile("Today", "Brief & approvals", Icons.Outlined.Today, 0, false, onToday, Modifier.weight(1f))
            SectionTile("Terminal", "Quick command", Icons.Outlined.Terminal, 0, false, onTerminal, Modifier.weight(1f))
        }
    }
}

@Composable
private fun SectionTile(
    title: String,
    subtitle: String,
    icon: androidx.compose.ui.graphics.vector.ImageVector,
    badge: Int,
    selected: Boolean,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val shape = androidx.compose.foundation.shape.RoundedCornerShape(20.dp)
    Row(
        modifier = modifier
            .clip(shape)
            .background(if (selected) CognosColors.Accent.copy(alpha = 0.20f) else Color.White.copy(alpha = 0.06f))
            .clickable(onClick = onClick)
            .padding(horizontal = CognosSpacing.lg, vertical = 14.dp)
            .semantics { contentDescription = "$title. $subtitle" },
        horizontalArrangement = Arrangement.spacedBy(CognosSpacing.md),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        BadgedBox(badge = { if (badge > 0) Badge { Text(if (badge > 9) "9+" else "$badge") } }) {
            Icon(
                icon,
                contentDescription = null,
                tint = if (selected) CognosColors.Accent else MaterialTheme.colorScheme.onSurfaceVariant,
            )
        }
        Column {
            Text(
                title,
                style = MaterialTheme.typography.titleSmall,
                color = MaterialTheme.colorScheme.onSurface,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
            Text(
                subtitle,
                style = MaterialTheme.typography.labelSmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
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
                title = "${approvalCountLabel(approvals)} waiting for approval",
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
                                status = if (r.ok == true) "done" else (r.error ?: "failed")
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
