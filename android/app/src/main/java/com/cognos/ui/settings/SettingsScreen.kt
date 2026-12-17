package com.cognos.ui.settings

import android.app.Application
import android.content.Intent
import android.net.Uri
import android.provider.Settings as AndroidSettings
import androidx.activity.compose.BackHandler
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.slideInVertically
import androidx.compose.animation.slideOutVertically
import androidx.compose.animation.togetherWith
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.asPaddingValues
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.ime
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBars
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.union
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.Backup
import androidx.compose.material.icons.outlined.Description
import androidx.compose.material.icons.outlined.Extension
import androidx.compose.material.icons.outlined.History
import androidx.compose.material.icons.outlined.Info
import androidx.compose.material.icons.outlined.Key
import androidx.compose.material.icons.outlined.Link
import androidx.compose.material.icons.outlined.Person
import androidx.compose.material.icons.outlined.PhoneAndroid
import androidx.compose.material.icons.outlined.Shield
import androidx.compose.material.icons.outlined.Tune
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.Icon
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TextField
import androidx.compose.material3.TextFieldDefaults
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.Stable
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.lifecycle.AndroidViewModel
import androidx.lifecycle.viewModelScope
import androidx.lifecycle.viewmodel.compose.viewModel
import com.cognos.CognosApp
import com.cognos.data.api.ConnectorInfo
import com.cognos.data.api.ModeResponse
import com.cognos.data.api.PairedDevice
import com.cognos.data.api.PendingDecision
import com.cognos.data.api.SkillLifecycle
import com.cognos.data.api.SnapshotsResponse
import com.cognos.data.api.TrustOverview
import com.cognos.ui.components.AmbientBackdrop
import com.cognos.ui.components.ActionRow
import com.cognos.ui.components.ConfirmDialog
import com.cognos.ui.components.DirtyField
import com.cognos.ui.components.GlassToast
import com.cognos.ui.components.GroupCard
import com.cognos.ui.components.InfoRow
import com.cognos.ui.components.InlineNote
import com.cognos.ui.components.NavRow
import com.cognos.ui.components.RowDivider
import com.cognos.ui.components.SectionLabel
import com.cognos.ui.components.Segmented
import com.cognos.ui.components.SwitchRow
import com.cognos.ui.components.CognosOrb
import com.cognos.ui.components.ErrorState
import com.cognos.ui.components.GlassStrength
import com.cognos.ui.components.LoadingState
import com.cognos.ui.components.LocalContentTopInset
import com.cognos.ui.components.LocalShellBack
import com.cognos.ui.components.OrbPhase
import com.cognos.ui.components.ProvideGlass
import com.cognos.ui.components.glass
import com.cognos.ui.components.glassSource
import com.cognos.ui.components.rememberGlassState
import com.cognos.ui.theme.CognosColors
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import java.io.File

data class SettingsState(
    val loading: Boolean = true,
    val error: String? = null,
    val values: Map<String, String> = emptyMap(),
    val drafts: Map<String, String> = emptyMap(),
    val devices: List<PairedDevice> = emptyList(),
    val msg: String? = null,
    val busy: Boolean = false,
    val version: String? = null,
    val updateStatus: String? = null,
)

/**
 * Settings = how the system runs (Profile owns identity; Vault owns
 * providers/store). Every control here writes a daemon-allow-listed
 * settings key and re-reads it — unknown keys are rejected server-side.
 * The danger zone contains only actions with real endpoints.
 */
class SettingsViewModel(application: Application) : AndroidViewModel(application) {
    private val graph = (application as? CognosApp)?.graph ?: com.cognos.AppGraph(application)
    private val _state = MutableStateFlow(SettingsState())
    val state: StateFlow<SettingsState> = _state.asStateFlow()

    init { refresh() }

    fun refresh() {
        viewModelScope.launch {
            _state.update { it.copy(loading = true, error = null) }
            val all = runCatching { graph.api.settings() }.getOrNull()
            if (all == null) {
                _state.update { it.copy(loading = false, error = "Settings unavailable — is the daemon running?") }
                return@launch
            }
            val devices = runCatching { graph.api.pairingDevices() }.getOrDefault(emptyList())
            val health = runCatching { graph.api.health() }.getOrNull()
            _state.update {
                it.copy(
                    loading = false,
                    values = all.mapValues { (_, v) -> v.trim('"') },
                    drafts = all.mapValues { (_, v) -> v.trim('"') },
                    devices = devices,
                    version = health?.version,
                )
            }
        }
    }

    fun clearMsg() = _state.update { it.copy(msg = null) }

    fun report(message: String) = _state.update { it.copy(msg = message) }

    fun setDraft(key: String, value: String) =
        _state.update { it.copy(drafts = it.drafts + (key to value), msg = null) }

    fun saveKey(key: String) {
        val value = (_state.value.drafts[key] ?: "").trim()
        viewModelScope.launch {
            _state.update { it.copy(busy = true, msg = null) }
            runCatching { graph.api.putSettings(mapOf(key to value)) }
                .onSuccess {
                    _state.update { s ->
                        s.copy(busy = false, values = s.values + (key to value), msg = "Saved $key.")
                    }
                }
                .onFailure { e -> _state.update { it.copy(busy = false, msg = "Save failed: ${e.message}") } }
        }
    }

    fun consolidate() {
        viewModelScope.launch {
            _state.update { it.copy(busy = true, msg = "Consolidating…") }
            runCatching { graph.api.consolidateNow() }
                .onSuccess { _state.update { it.copy(busy = false, msg = "Consolidation done.") } }
                .onFailure { e -> _state.update { it.copy(busy = false, msg = "Consolidate failed: ${e.message}") } }
        }
    }

    fun reembed() {
        viewModelScope.launch {
            _state.update { it.copy(busy = true, msg = "Re-embedding chunks…") }
            runCatching { graph.api.reembed() }
                .onSuccess { _state.update { it.copy(busy = false, msg = "Re-embed queued/done.") } }
                .onFailure { e -> _state.update { it.copy(busy = false, msg = "Re-embed failed: ${e.message}") } }
        }
    }

    fun annRebuild() {
        viewModelScope.launch {
            _state.update { it.copy(busy = true, msg = "Rebuilding ANN index…") }
            runCatching { graph.api.annRebuild() }
                .onSuccess { _state.update { it.copy(busy = false, msg = "ANN index rebuilt.") } }
                .onFailure { e -> _state.update { it.copy(busy = false, msg = "ANN rebuild failed: ${e.message}") } }
        }
    }

    fun backup(file: File) {
        viewModelScope.launch {
            _state.update { it.copy(busy = true, msg = "Writing backup…") }
            runCatching { graph.api.backupTo(file) }
                .onSuccess { n -> _state.update { it.copy(busy = false, msg = "Backup written: ${file.name} ($n bytes). Treat it as secret — it contains provider keys.") } }
                .onFailure { e -> _state.update { it.copy(busy = false, msg = "Backup failed: ${e.message}") } }
        }
    }

    /** Encrypted backup v2 (passphrase ≥8 enforced server-side too). */
    fun backupEncrypted(file: File, passphrase: String) {
        if (passphrase.length < 8) {
            _state.update { it.copy(msg = "Passphrase must be at least 8 characters.") }
            return
        }
        viewModelScope.launch {
            _state.update { it.copy(busy = true, msg = "Writing encrypted backup…") }
            runCatching { graph.api.backupEncryptedTo(file, passphrase) }
                .onSuccess { n -> _state.update { it.copy(busy = false, msg = "Encrypted backup written: ${file.name} ($n bytes). Keep the passphrase — without it the vault can't be restored.") } }
                .onFailure { e -> _state.update { it.copy(busy = false, msg = "Encrypted backup failed: ${e.message}") } }
        }
    }

    fun importBackup(file: File, passphrase: String? = null) {
        // Preflight: daemon caps imports at 512 MB (honest 413 beyond).
        if (file.length() > 512L * 1024 * 1024) {
            _state.update { it.copy(msg = "That file is over the 512 MB restore cap — the daemon would reject it.") }
            return
        }
        viewModelScope.launch {
            _state.update { it.copy(busy = true, msg = "Importing backup…") }
            runCatching { graph.api.backupImport(file, passphrase) }
                .onSuccess { r ->
                    val counts = listOfNotNull(
                        r.attachments_restored?.let { "$it attachment file(s)" },
                        r.workspace_files_restored?.let { "$it workspace file(s)" },
                        r.entries_skipped?.takeIf { it > 0 }?.let { "$it unsafe entr(ies) skipped" },
                    ).joinToString(" · ")
                    _state.update {
                        it.copy(
                            busy = false,
                            msg = buildString {
                                append("Backup restored.")
                                if (counts.isNotBlank()) append(" $counts.")
                                append(" Restart cognos to load the restored vault (previous vault kept as cognos.db.pre-restore-*).")
                            },
                        )
                    }
                    refresh()
                }
                .onFailure { e -> _state.update { it.copy(busy = false, msg = "Import failed: ${e.message} — your current vault is untouched.") } }
        }
    }

    fun revokeDevice(index: Int) {
        viewModelScope.launch {
            _state.update { it.copy(busy = true, msg = null) }
            runCatching { graph.api.revokePairedDevice(index) }
                .onSuccess {
                    _state.update { s ->
                        s.copy(busy = false, devices = s.devices.filter { d -> d.index != index }, msg = "Device revoked.")
                    }
                }
                .onFailure { e -> _state.update { it.copy(busy = false, msg = "Revoke failed: ${e.message}") } }
        }
    }

    fun checkUpdate() {
        viewModelScope.launch {
            _state.update { it.copy(busy = true, msg = "Checking for updates…") }
            runCatching {
                graph.api.updateCheck()
                graph.api.updateStatus()
            }.onSuccess { st ->
                _state.update {
                    it.copy(
                        busy = false,
                        updateStatus = when {
                            st.available == true -> "Update available${st.version?.let { v -> ": $v" } ?: ""} — stage it below."
                            st.available == false -> "You're up to date${st.version?.let { v -> " ($v)" } ?: ""}."
                            else -> st.status ?: "Update status unknown."
                        },
                    )
                }
            }.onFailure { e -> _state.update { it.copy(busy = false, msg = "Update check failed: ${e.message}") } }
        }
    }

    fun stageUpdate() {
        viewModelScope.launch {
            _state.update { it.copy(busy = true, msg = "Staging update…") }
            runCatching { graph.api.updateStage() }
                .onSuccess { _state.update { it.copy(busy = false, msg = "Update staged. It applies on next daemon start (rollback-safe).") } }
                .onFailure { e -> _state.update { it.copy(busy = false, msg = "Stage failed: ${e.message}") } }
        }
    }
}

private val routingModes = listOf("auto_hybrid", "local_only", "cloud_only")

// =====================================================================
// UI
// =====================================================================

private enum class Page(val title: String) {
    Routing("Model & routing"),
    ModeTrust("Mode & trust"),
    Safety("Decisions & snapshots"),
    Skills("Skills & connectors"),
    Connections("Connections"),
    Backup("Backup & restore"),
    Devices("Devices & access"),
    About("About & updates"),
}

/** Cronos operator panel state (mode, trust, decisions, snapshots, connectors, skills). */
@Stable
private class CronosPanel(private val graph: com.cognos.AppGraph, private val scope: CoroutineScope) {
    var mode by mutableStateOf<ModeResponse?>(null)
    var trust by mutableStateOf<TrustOverview?>(null)
    var decisions by mutableStateOf<List<PendingDecision>>(emptyList())
    var snapshots by mutableStateOf<SnapshotsResponse?>(null)
    var connectors by mutableStateOf<List<ConnectorInfo>>(emptyList())
    var skills by mutableStateOf<List<SkillLifecycle>>(emptyList())
    var error by mutableStateOf<String?>(null)

    fun reload() {
        scope.launch {
            runCatching {
                mode = graph.api.cronosMode()
                trust = graph.api.trustOverview()
                decisions = runCatching { graph.api.pendingDecisions(10) }.getOrDefault(emptyList())
                snapshots = runCatching { graph.api.snapshots() }.getOrNull()
                connectors = runCatching { graph.api.connectors() }.getOrDefault(emptyList())
                skills = runCatching { graph.api.skillsLifecycle() }.getOrDefault(emptyList())
                error = null
            }.onFailure { error = "Cronos panel unavailable: ${it.message}" }
        }
    }

    /** Run a write, then re-read so the screen shows what the daemon really has. */
    val api get() = graph.api

    fun act(block: suspend () -> Unit) {
        scope.launch {
            runCatching { block() }
                .onSuccess { reload() }
                .onFailure { error = "That didn't go through: ${it.message}" }
        }
    }

}

@Composable
fun SettingsScreen(
    onOpenProfile: () -> Unit = {},
    onOpenVault: () -> Unit = {},
    onOpenKnowledge: () -> Unit = {},
    modifier: Modifier = Modifier,
) {
    val vm: SettingsViewModel = viewModel()
    val state by vm.state.collectAsState()
    val context = LocalContext.current
    val graph = (context.applicationContext as? CognosApp)?.graph ?: com.cognos.AppGraph(context.applicationContext)
    val scope = rememberCoroutineScope()
    val panel = remember { CronosPanel(graph, scope).also { it.reload() } }
    val glass = rememberGlassState()
    val topInset = LocalContentTopInset.current
    val shellBack = LocalShellBack.current

    var pageName by rememberSaveable { mutableStateOf<String?>(null) }
    val page = pageName?.let { n -> Page.entries.firstOrNull { it.name == n } }

    // Back arrow + system back step out of a sub-page first.
    SideEffect {
        shellBack.title = page?.title
        shellBack.handler = if (page != null) ({ pageName = null; true }) else null
    }
    DisposableEffect(Unit) { onDispose { shellBack.title = null; shellBack.handler = null } }
    BackHandler(enabled = page != null) { pageName = null }

    var pendingRestore by remember { mutableStateOf<File?>(null) }
    var restorePass by remember { mutableStateOf("") }
    val backupPicker = rememberLauncherForActivityResult(ActivityResultContracts.OpenDocument()) { uri: Uri? ->
        if (uri == null) return@rememberLauncherForActivityResult
        val tmp = File(context.cacheDir, "backup-import.zip")
        runCatching {
            context.contentResolver.openInputStream(uri)?.use { input ->
                tmp.outputStream().use { out -> input.copyTo(out) }
            }
        }.onSuccess { restorePass = ""; pendingRestore = tmp }
            .onFailure { vm.report("Couldn't read that file: ${it.message}") }
    }

    ProvideGlass(glass) {
        Box(modifier = modifier.fillMaxSize()) {
            Box(modifier = Modifier.fillMaxSize().glassSource(glass)) {
                AmbientBackdrop()
                when {
                    state.loading && state.values.isEmpty() ->
                        LoadingState(modifier = Modifier.padding(top = topInset))
                    state.error != null && state.values.isEmpty() ->
                        ErrorState(
                            title = "Settings unavailable",
                            message = state.error ?: "Daemon unreachable.",
                            onRetry = { vm.refresh() },
                            modifier = Modifier.padding(top = topInset),
                        )
                    else -> AnimatedContent(
                        targetState = page,
                        transitionSpec = { fadeIn(tween(160)) togetherWith fadeOut(tween(100)) },
                        label = "settings-page",
                    ) { p ->
                        PageColumn(topInset) {
                            if (state.busy) {
                                LinearProgressIndicator(modifier = Modifier.fillMaxWidth().clip(CircleShape))
                            }
                            when (p) {
                                null -> HomePage(
                                    state = state,
                                    panel = panel,
                                    onPage = { pageName = it.name },
                                    onOpenProfile = onOpenProfile,
                                    onOpenKnowledge = onOpenKnowledge,
                                    onOpenVault = onOpenVault,
                                )
                                Page.Routing -> RoutingPage(state, vm, onOpenVault)
                                Page.ModeTrust -> ModeTrustPage(panel)
                                Page.Safety -> SafetyPage(panel)
                                Page.Skills -> SkillsPage(panel)
                                Page.Connections -> ConnectionsPage(state, vm)
                                Page.Backup -> BackupPage(state, vm, onRestore = {
                                    backupPicker.launch(arrayOf("application/zip", "application/octet-stream", "*/*"))
                                })
                                Page.Devices -> DevicesPage(state, vm, graph)
                                Page.About -> AboutPage(state, vm)
                            }
                        }
                    }
                }
            }

            GlassToast(state.msg, onDismiss = { vm.clearMsg() })
        }
    }

    pendingRestore?.let { file ->
        AlertDialog(
            onDismissRequest = { pendingRestore = null },
            title = { Text("Restore this backup?") },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    Text(
                        "This replaces your current vault. The old one is kept as cognos.db.pre-restore-* and you'll need to restart Cronos afterwards. " +
                            "A wrong passphrase or a bad file leaves your current vault untouched.",
                    )
                    OutlinedTextField(
                        value = restorePass,
                        onValueChange = { restorePass = it },
                        label = { Text("Passphrase (encrypted backups only)") },
                        visualTransformation = PasswordVisualTransformation(),
                        singleLine = true,
                        modifier = Modifier.fillMaxWidth(),
                    )
                }
            },
            confirmButton = {
                TextButton(onClick = {
                    vm.importBackup(file, restorePass.ifBlank { null })
                    pendingRestore = null
                }) { Text("Restore", color = MaterialTheme.colorScheme.error) }
            },
            dismissButton = { TextButton(onClick = { pendingRestore = null }) { Text("Cancel") } },
        )
    }
}

@Composable
private fun PageColumn(topInset: Dp, content: @Composable ColumnScope.() -> Unit) {
    val navBottom = WindowInsets.navigationBars.asPaddingValues().calculateBottomPadding()
    Column(
        modifier = Modifier
            .fillMaxSize()
            .verticalScroll(rememberScrollState())
            .imePadding()
            .padding(start = 16.dp, end = 16.dp, top = topInset + 8.dp, bottom = navBottom + 28.dp),
        verticalArrangement = Arrangement.spacedBy(14.dp),
        content = content,
    )
}

// ---------------------------------------------------------------- home

@Composable
private fun HomePage(
    state: SettingsState,
    panel: CronosPanel,
    onPage: (Page) -> Unit,
    onOpenProfile: () -> Unit,
    onOpenKnowledge: () -> Unit,
    onOpenVault: () -> Unit,
) {
    // Identity strip
    GroupCard {
        Row(
            modifier = Modifier.fillMaxWidth().padding(16.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(14.dp),
        ) {
            CognosOrb(phase = OrbPhase.Idle, size = 48.dp, motes = false)
            Column {
                Text("Cronos", style = MaterialTheme.typography.titleMedium)
                Text(
                    buildString {
                        append("Version ${state.version ?: "unknown"}")
                        panel.mode?.let { append(" · ${it.effective} mode") }
                    },
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
            }
        }
    }

    if (panel.decisions.isNotEmpty()) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .clip(RoundedCornerShape(18.dp))
                .background(CognosColors.Amber.copy(alpha = 0.16f))
                .clickable { onPage(Page.Safety) }
                .padding(horizontal = 16.dp, vertical = 14.dp)
                .semantics { contentDescription = "${panel.decisions.size} decisions waiting. Open." },
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Text(
                if (panel.decisions.size == 1) "1 decision is waiting for you" else "${panel.decisions.size} decisions are waiting for you",
                style = MaterialTheme.typography.titleSmall,
                modifier = Modifier.weight(1f),
            )
            Text("Review ›", style = MaterialTheme.typography.labelLarge, color = CognosColors.Amber)
        }
    }

    GroupCard {
        NavRow(Icons.Outlined.Person, CognosColors.Accent, "Profile", "Name, tone, instructions, orb theme", onClick = onOpenProfile)
        RowDivider()
        NavRow(Icons.Outlined.Description, Color(0xFF5E7CE2), "Knowledge base", "Documents Cronos can search", onClick = onOpenKnowledge)
        RowDivider()
        NavRow(Icons.Outlined.Key, Color(0xFF7A8699), "Providers & models", "Keys, local models, store (Vault)", onClick = onOpenVault)
    }

    GroupCard {
        NavRow(Icons.Outlined.Tune, Color(0xFF3D8EFF), "Model & routing", state.values["routing_mode"]?.let(::routingLabel), onClick = { onPage(Page.Routing) })
        RowDivider()
        NavRow(Icons.Outlined.Shield, Color(0xFF30A46C), "Mode & trust", panel.mode?.mode?.replaceFirstChar { it.uppercase() }, onClick = { onPage(Page.ModeTrust) })
        RowDivider()
        NavRow(
            Icons.Outlined.History, Color(0xFFE8912D), "Decisions & snapshots",
            if (panel.decisions.isNotEmpty()) "${panel.decisions.size} waiting" else null,
            onClick = { onPage(Page.Safety) },
        )
        RowDivider()
        NavRow(Icons.Outlined.Extension, Color(0xFF8E6CE8), "Skills & connectors", null, onClick = { onPage(Page.Skills) })
        RowDivider()
        NavRow(Icons.Outlined.Link, Color(0xFF3AA6B9), "Connections", "Search, bridge, push, webhook", onClick = { onPage(Page.Connections) })
    }

    GroupCard {
        NavRow(Icons.Outlined.Backup, Color(0xFF5B6B80), "Backup & restore", "No account, no cloud", onClick = { onPage(Page.Backup) })
        RowDivider()
        NavRow(Icons.Outlined.PhoneAndroid, Color(0xFF5B6B80), "Devices & access", "Token, paired devices, permissions", onClick = { onPage(Page.Devices) })
        RowDivider()
        NavRow(Icons.Outlined.Info, Color(0xFF5B6B80), "About & updates", state.version, onClick = { onPage(Page.About) })
    }
}

private fun routingLabel(mode: String): String = when (mode) {
    "auto_hybrid" -> "Auto (local + cloud)"
    "local_only" -> "Local only"
    "cloud_only" -> "Cloud only"
    else -> mode.replace('_', ' ')
}

// ---------------------------------------------------------------- pages

@Composable
private fun RoutingPage(state: SettingsState, vm: SettingsViewModel, onOpenVault: () -> Unit) {
    val current = state.values["routing_mode"] ?: "auto_hybrid"
    SectionLabel("Where answers come from")
    GroupCard {
        Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Segmented(
                options = routingModes.map { it to routingShort(it) },
                selected = current,
                enabled = !state.busy,
                onSelect = { mode ->
                    vm.setDraft("routing_mode", mode)
                    vm.saveKey("routing_mode")
                },
            )
            Text(
                when (current) {
                    "local_only" -> "Everything stays on this phone. Nothing is sent to a cloud provider."
                    "cloud_only" -> "Always uses a cloud provider. Needs an API key in Vault."
                    else -> "Uses the local model when it can and a cloud provider when it can't."
                },
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
        }
    }
    SectionLabel("Limits")
    GroupCard {
        Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(16.dp)) {
            SettingField(state, vm, "context_budget_tokens", "Context budget (tokens, min 512)", KeyboardType.Number)
            SettingField(state, vm, "local_server_port", "Local llama-server port", KeyboardType.Number)
        }
    }
    GroupCard {
        InfoRow("Local model", state.values["local_model_id"]?.takeIf { it.isNotBlank() } ?: "Not set")
        RowDivider()
        NavRow(Icons.Outlined.Key, Color(0xFF7A8699), "Providers & models", "Manage in Vault", onClick = onOpenVault)
    }
}

private fun routingShort(mode: String) = when (mode) {
    "auto_hybrid" -> "Auto"
    "local_only" -> "Local"
    "cloud_only" -> "Cloud"
    else -> mode
}

@Composable
private fun ModeTrustPage(panel: CronosPanel) {
    var confirmHigh by remember { mutableStateOf(false) }
    panel.error?.let { InlineNote(it, isError = true) }

    SectionLabel("Local / API mode")
    GroupCard {
        Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
            Segmented(
                options = listOf("local" to "Local", "api" to "API", "auto" to "Auto"),
                selected = panel.mode?.mode,
                enabled = panel.mode != null,
                onSelect = { v -> panel.act { panel.api.setCronosMode(v) } },
            )
            Text(
                panel.mode?.let { "Selected: ${it.mode} · effective right now: ${it.effective}" }
                    ?: "Mode unknown. The daemon didn't answer.",
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
        }
    }

    SectionLabel("Trust")
    GroupCard {
        SwitchRow(
            title = "High-access mode",
            subtitle = "Widens what Cronos may do without asking. Off is the safe default.",
            checked = panel.trust?.high_access == true,
            enabled = panel.trust != null,
            onChange = { on -> if (on) confirmHigh = true else panel.act { panel.api.setHighAccess(false) } },
        )
    }
    val grants = panel.trust?.grants?.filterValues { it }?.keys?.sorted() ?: emptyList()
    SectionLabel("Remembered grants")
    GroupCard {
        if (grants.isEmpty()) {
            Text(
                "None. Reads and drafts run freely; sends and writes ask first.",
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
                modifier = Modifier.padding(16.dp),
            )
        }
        grants.forEachIndexed { i, grant ->
            if (i > 0) RowDivider()
            Row(
                modifier = Modifier.fillMaxWidth().padding(start = 16.dp, end = 8.dp, top = 4.dp, bottom = 4.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Text(grant, style = MaterialTheme.typography.bodyMedium, modifier = Modifier.weight(1f))
                TextButton(onClick = { panel.act { panel.api.revokeScope(grant) } }) { Text("Revoke") }
            }
        }
    }

    if (confirmHigh) {
        ConfirmDialog(
            title = "Turn on high-access mode?",
            text = "Cronos will be allowed to do more without asking first. You can turn this off at any time.",
            confirm = "Turn on",
            destructive = true,
            onConfirm = { confirmHigh = false; panel.act { panel.api.setHighAccess(true) } },
            onDismiss = { confirmHigh = false },
        )
    }
}

@Composable
private fun SafetyPage(panel: CronosPanel) {
    var restoreId by remember { mutableStateOf<String?>(null) }
    panel.error?.let { InlineNote(it, isError = true) }

    SectionLabel("Waiting for you (${panel.decisions.size})")
    GroupCard {
        if (panel.decisions.isEmpty()) {
            Text(
                "Nothing is waiting for you.",
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
                modifier = Modifier.padding(16.dp),
            )
        }
        panel.decisions.forEachIndexed { i, d ->
            if (i > 0) RowDivider()
            Row(
                modifier = Modifier.fillMaxWidth().padding(start = 16.dp, end = 8.dp, top = 6.dp, bottom = 6.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Column(Modifier.weight(1f)) {
                    Text("${d.kind}", style = MaterialTheme.typography.bodyMedium)
                    Text(
                        "#${d.id}" + (d.scope?.let { " · $it" } ?: ""),
                        style = MaterialTheme.typography.labelSmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
                TextButton(onClick = { panel.act { panel.api.answerDecision(d.id, "skipped", """{"skipped":true}""") } }) { Text("Skip") }
            }
        }
    }

    val snaps = panel.snapshots?.snapshots ?: emptyList()
    SectionLabel("Snapshots")
    GroupCard {
        if (snaps.isEmpty()) {
            Text(
                "No snapshots yet. Cronos takes one automatically before destructive local changes so you can undo them.",
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
                modifier = Modifier.padding(16.dp),
            )
        }
        snaps.take(8).forEachIndexed { i, sn ->
            if (i > 0) RowDivider()
            Row(
                modifier = Modifier.fillMaxWidth().padding(start = 16.dp, end = 8.dp, top = 4.dp, bottom = 4.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Text(sn.id.toString(), style = MaterialTheme.typography.bodyMedium, modifier = Modifier.weight(1f))
                TextButton(onClick = { restoreId = sn.id.toString() }) { Text("Restore") }
            }
        }
    }

    restoreId?.let { id ->
        ConfirmDialog(
            title = "Restore this snapshot?",
            text = "Cronos will roll the files it covers back to how they were at snapshot “$id”. Changes made since will be replaced.",
            confirm = "Restore",
            destructive = true,
            onConfirm = {
                restoreId = null
                val sn = snaps.firstOrNull { it.id.toString() == id }
                if (sn != null) panel.act { panel.api.restoreSnapshot(sn.id) }
            },
            onDismiss = { restoreId = null },
        )
    }
}

@Composable
private fun SkillsPage(panel: CronosPanel) {
    panel.error?.let { InlineNote(it, isError = true) }
    SectionLabel("Skills & tool forging")
    GroupCard {
        if (panel.skills.isEmpty()) {
            Text(
                "No skills yet. Successful, repeatable runs are distilled into sandboxed skills you can promote.",
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
                modifier = Modifier.padding(16.dp),
            )
        }
        panel.skills.forEachIndexed { i, sk ->
            if (i > 0) RowDivider()
            Column(Modifier.fillMaxWidth().padding(start = 16.dp, end = 8.dp, top = 10.dp, bottom = 4.dp)) {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Text("${sk.name}", style = MaterialTheme.typography.bodyMedium, modifier = Modifier.weight(1f))
                    Text(
                        "${sk.state}",
                        style = MaterialTheme.typography.labelSmall.copy(fontWeight = FontWeight.SemiBold),
                        color = if (sk.state == "sandbox") CognosColors.Amber else CognosColors.AccentSoft,
                        modifier = Modifier.padding(end = 8.dp),
                    )
                }
                Text(
                    "${sk.success_count} of ${sk.run_count} runs succeeded",
                    style = MaterialTheme.typography.labelSmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
                Row {
                    if (sk.state == "sandbox" && sk.success_count >= 1 && !sk.approved) {
                        TextButton(onClick = { panel.act { panel.api.promoteSkill(sk.id) } }) { Text("Promote") }
                    }
                    if (sk.state == "sandbox") {
                        TextButton(onClick = { panel.act { panel.api.setSkillState(sk.id, "retired") } }) { Text("Retire") }
                    }
                }
            }
        }
    }
    SectionLabel("Connectors")
    GroupCard {
        if (panel.connectors.isEmpty()) {
            Text(
                "GitHub and Google appear here once the daemon reports them.",
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
                modifier = Modifier.padding(16.dp),
            )
        }
        panel.connectors.forEachIndexed { i, c ->
            if (i > 0) RowDivider()
            InfoRow(c.display.ifBlank { c.provider }, c.default_scopes.joinToString(" ").ifBlank { "no default scopes" })
        }
    }
}

@Composable
private fun ConnectionsPage(state: SettingsState, vm: SettingsViewModel) {
    SectionLabel("Integrations")
    GroupCard {
        Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(16.dp)) {
            SettingField(state, vm, "search_url", "Web search endpoint")
            SettingField(state, vm, "bridge_url", "Device bridge URL")
            SettingField(state, vm, "ntfy_topic", "ntfy topic (push)")
            SettingField(state, vm, "webhook_url", "Webhook URL")
        }
    }
    Text(
        "Leave a field empty to switch that integration off. The daemon rejects any key outside its allow-list.",
        style = MaterialTheme.typography.bodySmall,
        color = MaterialTheme.colorScheme.onSurfaceVariant,
        modifier = Modifier.padding(horizontal = 4.dp),
    )
}

@Composable
private fun BackupPage(state: SettingsState, vm: SettingsViewModel, onRestore: () -> Unit) {
    val context = LocalContext.current
    var encrypted by rememberSaveable { mutableStateOf(false) }
    var pass by remember { mutableStateOf("") }
    var pass2 by remember { mutableStateOf("") }

    SectionLabel("Move to a new phone")
    Text(
        "1 · Create a backup here   2 · Move the file   3 · Restore on the new phone   4 · Restart Cronos.",
        style = MaterialTheme.typography.bodySmall,
        color = MaterialTheme.colorScheme.onSurfaceVariant,
        modifier = Modifier.padding(horizontal = 4.dp),
    )
    GroupCard {
        Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            Text("Included", style = MaterialTheme.typography.labelLarge)
            Text(
                "Memories and facts · chats · documents · attachments · Linux workspace · settings and provider keys.",
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
            Text(
                "Provider keys live inside the backup, so treat the file as secret. Model weights are not included; download them again after restoring.",
                style = MaterialTheme.typography.bodySmall,
                color = CognosColors.Amber,
            )
        }
    }
    GroupCard {
        SwitchRow("Encrypt backup", "Protect the file with a passphrase.", encrypted, true, onChange = { encrypted = it })
        if (encrypted) {
            RowDivider()
            Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                OutlinedTextField(
                    value = pass, onValueChange = { pass = it },
                    label = { Text("Passphrase (8+ characters)") },
                    visualTransformation = PasswordVisualTransformation(),
                    singleLine = true, modifier = Modifier.fillMaxWidth(),
                )
                OutlinedTextField(
                    value = pass2, onValueChange = { pass2 = it },
                    label = { Text("Repeat passphrase") },
                    visualTransformation = PasswordVisualTransformation(),
                    singleLine = true, modifier = Modifier.fillMaxWidth(),
                )
                if (pass.isNotEmpty() && pass != pass2) {
                    Text("Passphrases don't match.", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error)
                } else if (pass.isNotEmpty() && pass.length < 8) {
                    Text("Use at least 8 characters.", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error)
                }
            }
        }
    }
    Row(horizontalArrangement = Arrangement.spacedBy(10.dp), modifier = Modifier.fillMaxWidth()) {
        Button(
            onClick = {
                val dest = File(
                    context.getExternalFilesDir(null) ?: context.filesDir,
                    if (encrypted) "cognos-backup.enc" else "cognos-backup.zip",
                )
                if (encrypted) vm.backupEncrypted(dest, pass) else vm.backup(dest)
            },
            enabled = !state.busy && (!encrypted || (pass.length >= 8 && pass == pass2)),
            modifier = Modifier.weight(1f),
        ) { Text(if (encrypted) "Create encrypted" else "Create backup") }
        OutlinedButton(onClick = onRestore, enabled = !state.busy, modifier = Modifier.weight(1f)) { Text("Restore…") }
    }

    SectionLabel("Maintenance")
    GroupCard {
        ActionRow("Consolidate memory now", "Merge and tidy facts", enabled = !state.busy) { vm.consolidate() }
        RowDivider()
        ActionRow("Re-embed documents", "Rebuild search vectors", enabled = !state.busy) { vm.reembed() }
        RowDivider()
        ActionRow("Rebuild ANN index", "Fixes slow or odd search results", enabled = !state.busy) { vm.annRebuild() }
    }
    Text(
        "There is deliberately no “wipe all memory” button: the daemon has no safe bulk-delete endpoint and this screen won't fake one. Forget individual facts in Memories.",
        style = MaterialTheme.typography.bodySmall,
        color = MaterialTheme.colorScheme.onSurfaceVariant,
        modifier = Modifier.padding(horizontal = 4.dp),
    )
}

@Composable
private fun DevicesPage(state: SettingsState, vm: SettingsViewModel, graph: com.cognos.AppGraph) {
    val context = LocalContext.current
    var tokenInput by remember { mutableStateOf("") }
    var confirmRevoke by remember { mutableStateOf<com.cognos.data.api.PairedDevice?>(null) }

    SectionLabel("Daemon token")
    GroupCard {
        Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
            OutlinedTextField(
                value = tokenInput,
                onValueChange = { tokenInput = it },
                label = { Text("Paste a new token") },
                visualTransformation = PasswordVisualTransformation(),
                singleLine = true,
                modifier = Modifier.fillMaxWidth().semantics { contentDescription = "Daemon token" },
            )
            Text(
                "Stored in the Android Keystore and never logged. Saving reconnects immediately. The built-in daemon sets its own token, so you only need this for an external one.",
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
            Button(
                onClick = {
                    graph.tokenStore.set(tokenInput.trim())
                    tokenInput = ""
                    vm.refresh()
                },
                enabled = tokenInput.isNotBlank(),
            ) { Text("Save & reconnect") }
        }
    }

    SectionLabel("Permissions")
    GroupCard {
        ActionRow("Notification access", "Lets Cronos read and triage notifications", enabled = true) {
            runCatching {
                context.startActivity(
                    Intent(AndroidSettings.ACTION_NOTIFICATION_LISTENER_SETTINGS).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK),
                )
            }
        }
        RowDivider()
        ActionRow("Battery exemption", "Keeps the daemon alive in the background", enabled = true) {
            runCatching {
                context.startActivity(
                    Intent(AndroidSettings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS)
                        .setData(Uri.parse("package:${context.packageName}"))
                        .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK),
                )
            }
        }
    }

    SectionLabel("Paired devices")
    GroupCard {
        if (state.devices.isEmpty()) {
            Text(
                "No paired devices. LAN pairing tokens appear here once issued.",
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
                modifier = Modifier.padding(16.dp),
            )
        }
        state.devices.forEachIndexed { i, dev ->
            if (i > 0) RowDivider()
            Row(
                modifier = Modifier.fillMaxWidth().padding(start = 16.dp, end = 8.dp, top = 6.dp, bottom = 6.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Column(Modifier.weight(1f)) {
                    Text(dev.label.ifBlank { "Device ${dev.index}" }, style = MaterialTheme.typography.bodyMedium)
                    Text(
                        "last seen ${dev.last_seen.take(10)}",
                        style = MaterialTheme.typography.labelSmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
                TextButton(onClick = { confirmRevoke = dev }) { Text("Revoke", color = MaterialTheme.colorScheme.error) }
            }
        }
    }

    confirmRevoke?.let { dev ->
        ConfirmDialog(
            title = "Revoke ${dev.label.ifBlank { "Device ${dev.index}" }}?",
            text = "That device will lose access immediately and would need to pair again.",
            confirm = "Revoke",
            destructive = true,
            onConfirm = { vm.revokeDevice(dev.index); confirmRevoke = null },
            onDismiss = { confirmRevoke = null },
        )
    }
}

@Composable
private fun AboutPage(state: SettingsState, vm: SettingsViewModel) {
    GroupCard {
        InfoRow("Version", state.version ?: "unknown")
    }
    SectionLabel("Updates")
    GroupCard {
        ActionRow("Check for updates", state.updateStatus ?: "See if a newer build is available", enabled = !state.busy) { vm.checkUpdate() }
        RowDivider()
        ActionRow("Stage update", "Applies on the next daemon start and is rollback-safe", enabled = !state.busy) { vm.stageUpdate() }
    }
}

// ---------------------------------------------------------------- building blocks

/** iOS/Android-settings style row: coloured icon tile, title, optional value, chevron. */
/** Text setting with explicit dirty state: Save/Revert only appear when you've changed it; Done saves. */
@Composable
private fun SettingField(
    state: SettingsState,
    vm: SettingsViewModel,
    key: String,
    label: String,
    keyboard: KeyboardType = KeyboardType.Text,
) {
    val saved = state.values[key] ?: ""
    DirtyField(
        label = label,
        value = state.drafts[key] ?: saved,
        saved = saved,
        onChange = { vm.setDraft(key, it) },
        onSave = { vm.saveKey(key) },
        onRevert = { vm.setDraft(key, saved) },
        enabled = !state.busy,
        keyboard = keyboard,
    )
}

