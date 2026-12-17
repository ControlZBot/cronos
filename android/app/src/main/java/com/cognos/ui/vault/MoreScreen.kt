package com.cognos.ui.vault

import android.content.Context
import android.content.Intent
import android.provider.Settings
import androidx.activity.compose.BackHandler
import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.togetherWith
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.asPaddingValues
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBars
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.AutoAwesome
import androidx.compose.material.icons.outlined.BatteryChargingFull
import androidx.compose.material.icons.outlined.Download
import androidx.compose.material.icons.outlined.Key
import androidx.compose.material.icons.outlined.Memory
import androidx.compose.material.icons.outlined.Notifications
import androidx.compose.material.icons.outlined.Person
import androidx.compose.material.icons.outlined.Settings as SettingsIcon
import androidx.compose.material.icons.outlined.Lock
import androidx.compose.material3.Button
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TextField
import androidx.compose.material3.TextFieldDefaults
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.lifecycle.viewmodel.compose.viewModel
import com.cognos.data.api.CatalogItem
import com.cognos.data.api.DownloadJob
import com.cognos.ui.components.ActionRow
import com.cognos.ui.components.AmbientBackdrop
import com.cognos.ui.components.ConfirmDialog
import com.cognos.ui.components.ContentCard
import com.cognos.ui.components.ErrorState
import com.cognos.ui.components.GlassToast
import com.cognos.ui.components.GroupCard
import com.cognos.ui.components.InfoRow
import com.cognos.ui.components.InlineNote
import com.cognos.ui.components.LoadingState
import com.cognos.ui.components.LocalContentTopInset
import com.cognos.ui.components.LocalShellBack
import com.cognos.ui.components.ModelCard
import com.cognos.ui.components.NavRow
import com.cognos.ui.components.ProvideGlass
import com.cognos.ui.components.RowDivider
import com.cognos.ui.components.SectionLabel
import com.cognos.ui.components.Segmented
import com.cognos.ui.components.StatusPill
import com.cognos.ui.components.StatusTone
import com.cognos.ui.components.glassSource
import com.cognos.ui.components.rememberGlassState
import com.cognos.ui.shell.ConnectionViewModel
import com.cognos.ui.theme.CognosColors
import com.cognos.ui.theme.rememberReducedMotion

/**
 * Vault (route `more`): grouped-list home like Settings → Providers · Models · Downloads ·
 * Hardware · Setup. Sub-pages own the shell's back arrow via [LocalShellBack].
 * Edge-to-edge: scrolls under the shell's glass top bar (reads [LocalContentTopInset]).
 */
private enum class VaultPage(val title: String) {
    Providers("Providers"),
    Models("Models"),
    Downloads("Downloads"),
    Hardware("Hardware"),
    Setup("Setup & access"),
}

private val ACTIVE_JOB = setOf("downloading", "queued", "verifying", "installing", "running", "pending")
private val DONE_JOB = setOf("done", "complete", "completed", "installed", "success")
private val FAILED_JOB = setOf("error", "failed")

private fun DownloadJob.isActive() = (status ?: "").lowercase() in ACTIVE_JOB
private fun DownloadJob.canResume() = (status ?: "").lowercase().let { it in FAILED_JOB || it == "cancelled" || it == "paused" }
private fun DownloadJob.tone(): StatusTone = (status ?: "").lowercase().let {
    when {
        it in ACTIVE_JOB -> StatusTone.Active
        it in DONE_JOB -> StatusTone.Done
        it in FAILED_JOB -> StatusTone.Failed
        else -> StatusTone.Neutral
    }
}
private fun DownloadJob.fraction(): Float? =
    if ((total ?: 0L) > 0L) ((bytes_done ?: 0L).toFloat() / (total ?: 1L).toFloat()).coerceIn(0f, 1f) else null

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun MoreScreen(modifier: Modifier = Modifier) {
    val connectionVm: ConnectionViewModel = viewModel()
    val vm: VaultViewModel = viewModel()
    val state by vm.state.collectAsState()
    val context = LocalContext.current
    val glass = rememberGlassState()
    val topInset = LocalContentTopInset.current
    val shellBack = LocalShellBack.current
    val reduced = rememberReducedMotion()

    var pageName by rememberSaveable { mutableStateOf<String?>(null) }
    val page = pageName?.let { n -> VaultPage.entries.firstOrNull { it.name == n } }

    // Shell back arrow + system back step out of a sub-page first.
    SideEffect {
        shellBack.title = page?.title
        shellBack.handler = if (page != null) ({ pageName = null; true }) else null
    }
    DisposableEffect(Unit) { onDispose { shellBack.title = null; shellBack.handler = null } }
    BackHandler(enabled = page != null) { pageName = null }

    var localMsg by remember { mutableStateOf<String?>(null) }
    var confirmInstall by remember { mutableStateOf(false) }
    val toast = localMsg ?: state.actionMessage ?: state.error
    val hasData = state.providers.isNotEmpty() || state.catalog.isNotEmpty() || state.hardware != null

    ProvideGlass(glass) {
        Box(modifier = modifier.fillMaxSize()) {
            Box(modifier = Modifier.fillMaxSize().glassSource(glass)) {
                AmbientBackdrop()
                when {
                    state.loading && !hasData -> LoadingState(modifier = Modifier.padding(top = topInset))
                    state.loadFailed && !hasData -> ErrorState(
                        title = "Vault unavailable",
                        message = "Couldn't reach the daemon. Check the connection, then retry.",
                        onRetry = { vm.refresh() },
                        modifier = Modifier.padding(top = topInset),
                    )
                    else -> PullToRefreshBox(
                        isRefreshing = state.loading,
                        onRefresh = { vm.refresh() },
                        modifier = Modifier.fillMaxSize(),
                    ) {
                        AnimatedContent(
                            targetState = page,
                            transitionSpec = {
                                fadeIn(tween(if (reduced) 0 else 160)) togetherWith fadeOut(tween(if (reduced) 0 else 100))
                            },
                            label = "vault-page",
                        ) { p ->
                            PageColumn(topInset) {
                                when (p) {
                                    null -> HomePage(state, onPage = { pageName = it.name })
                                    VaultPage.Providers -> ProvidersPage(state, vm)
                                    VaultPage.Models -> ModelsPage(state, vm)
                                    VaultPage.Downloads -> DownloadsPage(state, vm)
                                    VaultPage.Hardware -> HardwarePage(state, vm)
                                    VaultPage.Setup -> SetupPage(
                                        state = state,
                                        context = context,
                                        onInstall = { confirmInstall = true },
                                        onSaveToken = { token ->
                                            if (connectionVm.saveToken(token)) {
                                                localMsg = "Token saved — reconnecting…"
                                                true
                                            } else false
                                        },
                                    )
                                }
                            }
                        }
                    }
                }
            }

            GlassToast(toast, onDismiss = { localMsg = null; vm.clearMsg() })
        }
    }

    if (confirmInstall) {
        ConfirmDialog(
            title = "Install local AI?",
            text = "Cronos will download its runtime and a default model in the background. " +
                "This can be several GB — use Wi-Fi if you can. You can cancel from Downloads.",
            confirm = "Install",
            destructive = false,
            onConfirm = { confirmInstall = false; vm.installEverything() },
            onDismiss = { confirmInstall = false },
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
private fun HomePage(state: VaultUiState, onPage: (VaultPage) -> Unit) {
    val active = state.downloads.filter { it.isActive() }
    val loadedId = state.onboarding?.loaded_model_id
    val models = state.catalog.filter { it.kind == "model" }
    val installedModels = models.count { it.installed == true }
    val hw = state.hardware

    if (active.isNotEmpty()) {
        val first = active.first()
        val name = state.catalog.firstOrNull { it.id == first.item_id }?.name ?: first.item_id ?: first.id
        val pct = first.fraction()?.let { " · ${(it * 100).toInt()}%" } ?: ""
        ContentCard(accent = CognosColors.Accent, onClick = { onPage(VaultPage.Downloads) }) {
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Text(
                    if (active.size == 1) "Downloading $name$pct" else "${active.size} downloads running",
                    style = MaterialTheme.typography.titleSmall,
                )
                val f = first.fraction()
                if (f != null) LinearProgressIndicator(progress = { f }, modifier = Modifier.fillMaxWidth().clip(CircleShape))
                else LinearProgressIndicator(modifier = Modifier.fillMaxWidth().clip(CircleShape))
            }
        }
    }

    GroupCard {
        NavRow(
            Icons.Outlined.Key, Color(0xFF7A8699), "Providers",
            if (state.providers.isEmpty()) "None configured" else "${state.providers.count { it.enabled == true }} of ${state.providers.size} on",
            onClick = { onPage(VaultPage.Providers) },
        )
        RowDivider()
        NavRow(
            Icons.Outlined.AutoAwesome, CognosColors.Accent, "Models",
            when {
                loadedId != null -> "Loaded: $loadedId"
                models.isEmpty() -> "Catalog empty"
                else -> "$installedModels downloaded · none loaded"
            },
            onClick = { onPage(VaultPage.Models) },
        )
        RowDivider()
        NavRow(
            Icons.Outlined.Download, Color(0xFF3AA6B9), "Downloads",
            when {
                active.isNotEmpty() -> "${active.size} running"
                state.downloads.isEmpty() -> "Nothing yet"
                else -> "${state.downloads.size} recent"
            },
            onClick = { onPage(VaultPage.Downloads) },
        )
    }

    GroupCard {
        NavRow(
            Icons.Outlined.Memory, Color(0xFF5B6B80), "Hardware",
            hw?.let { "${it.device_class ?: "Unknown"} · ${it.ram_total_mb?.let { mb -> "${mb / 1024} GB RAM" } ?: "RAM unknown"}" }
                ?: "Profile unavailable",
            onClick = { onPage(VaultPage.Hardware) },
        )
        RowDivider()
        NavRow(
            Icons.Outlined.SettingsIcon, Color(0xFF5E7CE2), "Setup & access",
            if (state.onboarding?.ready == false) "Local AI not ready" else "Token, permissions, local AI",
            onClick = { onPage(VaultPage.Setup) },
        )
    }
}

// ---------------------------------------------------------------- providers

@Composable
private fun ProvidersPage(state: VaultUiState, vm: VaultViewModel) {
    if (state.providers.isEmpty()) {
        InlineNote("No providers configured yet.", isError = false)
    } else {
        state.providers.forEach { p ->
            ContentCard {
                Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    Row(verticalAlignment = androidx.compose.ui.Alignment.CenterVertically) {
                        Text(p.name ?: "Unnamed", style = MaterialTheme.typography.titleSmall, modifier = Modifier.weight(1f))
                        if (p.enabled == true) StatusPill(StatusTone.Active, "On") else StatusPill(StatusTone.Neutral, "Off")
                    }
                    Text(
                        listOfNotNull(p.kind, p.base_url?.takeIf { it.isNotBlank() }).joinToString(" · "),
                        style = MaterialTheme.typography.bodySmall,
                        fontFamily = FontFamily.Monospace,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                    val facts = listOfNotNull(
                        p.context_tokens?.takeIf { it > 0 }?.let { "ctx $it" },
                        p.roles.takeIf { it.isNotEmpty() }?.joinToString("/"),
                        p.masked_key?.takeIf { it.isNotBlank() }?.let { "key $it" },
                    )
                    if (facts.isNotEmpty()) {
                        Text(facts.joinToString(" · "), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                    }
                    if (p.models.isNotEmpty()) {
                        Text(p.models.joinToString(", "), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                    }
                }
            }
        }
    }
    InlineNote("Adding or editing providers isn't available in the app yet — use the daemon's web Vault. Keys are masked and never shown here.", isError = false)

    val presets = state.catalog.filter { it.kind == "provider_preset" }
    if (presets.isNotEmpty()) {
        SectionLabel("Presets")
        presets.forEach { item -> CatalogCard(item, state, vm) }
    }
}

// ---------------------------------------------------------------- models

@Composable
private fun ModelsPage(state: VaultUiState, vm: VaultViewModel) {
    var kind by rememberSaveable { mutableStateOf("model") }
    Segmented(
        options = listOf("model" to "Models", "runtime" to "Runtime", "corpus" to "Packs"),
        selected = kind,
        enabled = true,
        onSelect = { kind = it },
    )
    val items = state.catalog.filter { it.kind == kind }
    if (items.isEmpty()) {
        InlineNote(
            if (state.catalog.isEmpty()) "Catalog is empty — the daemon may be too old." else "Nothing in this category.",
            isError = false,
        )
    } else {
        items.forEach { item -> CatalogCard(item, state, vm) }
    }
}

@Composable
private fun CatalogCard(item: CatalogItem, state: VaultUiState, vm: VaultViewModel) {
    val loadedId = state.onboarding?.loaded_model_id
    val job = item.active_job_id?.takeIf { it.isNotBlank() }?.let { id -> state.downloads.firstOrNull { it.id == id } }
    val downloading = !item.active_job_id.isNullOrBlank()
    val isModel = item.kind == "model"
    val loaded = isModel && loadedId != null && loadedId == item.id
    val status: Pair<StatusTone, String> = when {
        downloading -> StatusTone.Active to "Downloading"
        loaded -> StatusTone.Active to "Loaded"
        item.installed == true -> StatusTone.Done to (if (isModel) "Downloaded" else if (item.kind == "provider_preset") "Added" else "Installed")
        else -> StatusTone.Neutral to (if (isModel) "Not downloaded" else "Not installed")
    }
    val footer: @Composable () -> Unit = {
        Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
            item.license?.takeIf { it.isNotBlank() }?.let {
                Text(it, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
            when {
                downloading -> {
                    val f = job?.fraction()
                    if (f != null) LinearProgressIndicator(progress = { f }, modifier = Modifier.fillMaxWidth().clip(CircleShape))
                    else LinearProgressIndicator(modifier = Modifier.fillMaxWidth().clip(CircleShape))
                    Row(verticalAlignment = androidx.compose.ui.Alignment.CenterVertically) {
                        Text(
                            job?.let { "${readableBytes(it.bytes_done ?: 0)} / ${(it.total ?: 0L).takeIf { t -> t > 0 }?.let(::readableBytes) ?: "?"}" } ?: "Starting…",
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                            modifier = Modifier.weight(1f),
                        )
                        if (job != null) TextButton(onClick = { vm.cancelDownload(job.id) }) { Text("Cancel") }
                    }
                }
                item.installed != true -> Button(
                    onClick = { vm.downloadItem(item) },
                    modifier = Modifier.fillMaxWidth(),
                ) { Text(if (item.kind == "provider_preset") "Add" else "Download") }
                isModel && loaded -> OutlinedButton(onClick = { vm.unloadModel() }, modifier = Modifier.fillMaxWidth()) { Text("Unload") }
                isModel -> Button(onClick = { vm.loadModel(item) }, modifier = Modifier.fillMaxWidth()) { Text("Load") }
            }
        }
    }
    if (isModel) {
        ModelCard(item = item, ramTotalMb = state.hardware?.ram_total_mb, status = status, footer = footer)
    } else {
        ContentCard {
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Row(verticalAlignment = androidx.compose.ui.Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text(item.name ?: item.id, style = MaterialTheme.typography.titleSmall, modifier = Modifier.weight(1f))
                    StatusPill(status.first, status.second)
                }
                item.description?.takeIf { it.isNotBlank() }?.let {
                    Text(it, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
                (item.size_bytes ?: 0L).takeIf { it > 0 }?.let {
                    Text("Download ${readableBytes(it)}", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
                footer()
            }
        }
    }
}

// ---------------------------------------------------------------- downloads

@Composable
private fun DownloadsPage(state: VaultUiState, vm: VaultViewModel) {
    if (state.downloads.isEmpty()) {
        InlineNote("No downloads yet. Download a model or runtime from Models, or use Install everything in Setup.", isError = false)
        return
    }
    state.downloads.take(30).forEach { job ->
        val name = state.catalog.firstOrNull { it.id == job.item_id }?.name ?: job.item_id ?: job.id
        val f = job.fraction()
        ContentCard {
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Row(verticalAlignment = androidx.compose.ui.Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text(name, style = MaterialTheme.typography.titleSmall, modifier = Modifier.weight(1f))
                    StatusPill(job.tone(), (job.status ?: "unknown").replaceFirstChar { it.uppercase() })
                }
                if (job.isActive()) {
                    if (f != null) LinearProgressIndicator(progress = { f }, modifier = Modifier.fillMaxWidth().clip(CircleShape))
                    else LinearProgressIndicator(modifier = Modifier.fillMaxWidth().clip(CircleShape))
                }
                Text(
                    "${readableBytes(job.bytes_done ?: 0)} / ${(job.total ?: 0L).takeIf { it > 0 }?.let(::readableBytes) ?: "?"}" +
                        (f?.let { " · ${(it * 100).toInt()}%" } ?: ""),
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
                job.checksum?.takeIf { it.isNotBlank() }?.let {
                    Text("checksum: $it", style = MaterialTheme.typography.bodySmall, fontFamily = FontFamily.Monospace, color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
                job.error?.takeIf { it.isNotBlank() }?.let {
                    Text(it, style = MaterialTheme.typography.bodySmall, color = CognosColors.ErrorRed)
                }
                if (job.isActive()) {
                    OutlinedButton(onClick = { vm.cancelDownload(job.id) }) { Text("Cancel") }
                } else if (job.canResume()) {
                    Button(onClick = { vm.resumeDownload(job.id) }) { Text("Resume") }
                }
            }
        }
    }
}

// ---------------------------------------------------------------- hardware

@Composable
private fun HardwarePage(state: VaultUiState, vm: VaultViewModel) {
    val hw = state.hardware
    if (hw == null) {
        InlineNote("Hardware profile unavailable.", isError = false)
        return
    }
    ContentCard {
        Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
            Text(
                "${hw.device_class ?: "Unknown"} · ${hw.ram_total_mb?.let { "${it / 1024} GB RAM" } ?: "RAM unknown"}",
                style = MaterialTheme.typography.titleMedium,
            )
            hw.recommendation?.takeIf { it.isNotBlank() }?.let {
                Text(it, style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
            Text(
                "thermal ${if (hw.has_thermal == true) "%.0f°C".format(hw.thermal_max_c ?: 0.0) else "unknown"} · " +
                    "storage free ${hw.storage_free?.let { readableBytes(it) } ?: "unknown"}",
                style = MaterialTheme.typography.bodySmall,
                fontFamily = FontFamily.Monospace,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
            hw.estimate_disclaimer?.takeIf { it.isNotBlank() }?.let {
                Text(it, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
        }
    }

    SectionLabel("Accelerators")
    GroupCard {
        InfoRow("NPU (QNN)", (hw.npu?.status ?: "absent") + (hw.npu?.note?.takeIf { it.isNotBlank() }?.let { " — $it" } ?: ""))
        RowDivider()
        val gx = hw.geniex
        InfoRow(
            "GenieX",
            when {
                gx == null || gx.detected != true -> "Not detected"
                gx.model_loaded == true -> "SDK ${gx.sdk_version ?: "?"} · “${gx.model ?: ""}” loaded"
                else -> "SDK ${gx.sdk_version ?: "?"} · no model loaded"
            },
        )
        RowDivider()
        ActionRow("Probe QNN", "Re-check the NPU runtime on this device", enabled = true, onClick = { vm.probeQnn() })
        RowDivider()
        ActionRow("Probe GenieX", "Open the app, place a .gguf, then probe", enabled = true, onClick = { vm.probeGenieX() })
    }

    SectionLabel("Measured on this device")
    if (hw.measured.isEmpty()) {
        InlineNote("No local runs measured yet — the catalog shows estimates. Chat with a local model and its decode rate appears here.", isError = false)
    } else {
        GroupCard {
            hw.measured.take(8).forEachIndexed { i, m ->
                if (i > 0) RowDivider()
                InfoRow(
                    listOfNotNull(m.model, m.provider).joinToString(" · ").ifBlank { "Model" },
                    "%.1f tok/s (n=%d)".format(m.tok_s_median ?: 0.0, m.samples ?: 0),
                )
            }
        }
    }

    if (hw.profiles.isNotEmpty()) {
        SectionLabel("Worker profiles")
        hw.profiles.forEach { p ->
            ContentCard {
                Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    Text(p.name ?: "Profile", style = MaterialTheme.typography.titleSmall)
                    Text(
                        "${p.slots ?: 0} slot(s) · ${p.model_tier ?: ""} · ctx/slot ${p.context_per_slot ?: 0} (shared KV: total ${p.total_context ?: 0}) · ${p.est_tok_s ?: ""}",
                        style = MaterialTheme.typography.bodySmall,
                        fontFamily = FontFamily.Monospace,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                    p.measured_tok_s?.let { m ->
                        Text(
                            "measured %.1f tok/s median (n=%d) — estimate: ${p.est_tok_s ?: ""}".format(m.tok_s_median ?: 0.0, m.samples ?: 0),
                            style = MaterialTheme.typography.bodySmall,
                            fontFamily = FontFamily.Monospace,
                            color = CognosColors.AccentSoft,
                        )
                    }
                    p.recommendation?.takeIf { it.isNotBlank() }?.let {
                        Text(it, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                    }
                }
            }
        }
    }
}

// ---------------------------------------------------------------- setup

@Composable
private fun SetupPage(
    state: VaultUiState,
    context: Context,
    onInstall: () -> Unit,
    onSaveToken: (String) -> Boolean,
) {
    val ob = state.onboarding
    ContentCard {
        Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
            Row(verticalAlignment = androidx.compose.ui.Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                Text("Local AI", style = MaterialTheme.typography.titleSmall, modifier = Modifier.weight(1f))
                when {
                    ob == null -> StatusPill(StatusTone.Neutral, "Checking")
                    ob.ready == true -> StatusPill(StatusTone.Done, "Ready")
                    else -> StatusPill(StatusTone.Waiting, "Not ready")
                }
            }
            Text(
                if (ob == null) "Checking environment…" else buildString {
                    val env = ob.env
                    append("Environment: ${env?.kind ?: "?"} (${env?.os ?: "?"}/${env?.arch ?: "?"})\n")
                    append("Runtime: ${if (env?.has_runtime == true) "ready" else "not installed"}\n")
                    append("Local models: ${ob.installed_models.size} · Providers: ${env?.providers_configured ?: "?"}")
                    ob.loaded_model_id?.let { append("\nLoaded: $it") }
                    if (ob.next_steps.isNotEmpty()) append("\n" + ob.next_steps.joinToString("\n"))
                },
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
            Button(onClick = onInstall, enabled = !state.installing, modifier = Modifier.fillMaxWidth()) {
                Text(if (state.installing) "Starting install…" else "Install everything")
            }
        }
    }

    SectionLabel("Permissions")
    GroupCard {
        NavRow(Icons.Outlined.Notifications, Color(0xFF3D8EFF), "Notification access", "Capture phone notifications into memory (optional)", onClick = { openNotificationAccess(context) })
        RowDivider()
        NavRow(Icons.Outlined.BatteryChargingFull, Color(0xFF30A46C), "Battery exemption", "Stops the OS from killing the background service", onClick = { openBatterySettings(context) })
        RowDivider()
        NavRow(Icons.Outlined.Person, Color(0xFF8E6CE8), "Default assistant", "Digital assistant app → Cronos. No wake-word, no always-on mic", onClick = { openDefaultApps(context) })
    }

    SectionLabel("Daemon access")
    TokenCard(onSaveToken)
}

@Composable
private fun TokenCard(onSave: (String) -> Boolean) {
    var token by remember { mutableStateOf("") }
    ContentCard {
        Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
            Row(verticalAlignment = androidx.compose.ui.Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                androidx.compose.material3.Icon(Icons.Outlined.Lock, contentDescription = null, tint = CognosColors.AccentSoft)
                Text("Daemon token", style = MaterialTheme.typography.titleSmall)
            }
            Text(
                "Only for an external daemon: paste the token from its data/token file. The embedded daemon provisions its own.",
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
            TextField(
                value = token,
                onValueChange = { token = it },
                singleLine = true,
                label = { Text("Bearer token") },
                visualTransformation = PasswordVisualTransformation(),
                keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Password, imeAction = ImeAction.Done),
                keyboardActions = KeyboardActions(onDone = { if (token.isNotBlank() && onSave(token)) token = "" }),
                shape = RoundedCornerShape(14.dp),
                colors = TextFieldDefaults.colors(
                    focusedContainerColor = Color.White.copy(alpha = 0.07f),
                    unfocusedContainerColor = Color.White.copy(alpha = 0.07f),
                    focusedIndicatorColor = Color.Transparent,
                    unfocusedIndicatorColor = Color.Transparent,
                ),
                modifier = Modifier.fillMaxWidth().semantics { contentDescription = "Daemon bearer token" },
            )
            Button(
                onClick = { if (onSave(token)) token = "" },
                enabled = token.isNotBlank(),
                modifier = Modifier.fillMaxWidth(),
            ) { Text("Save & connect") }
        }
    }
}

// ---------------------------------------------------------------- helpers

private fun openNotificationAccess(context: Context) {
    runCatching {
        context.startActivity(
            Intent(Settings.ACTION_NOTIFICATION_LISTENER_SETTINGS).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK),
        )
    }
}

private fun openBatterySettings(context: Context) {
    val intent = Intent(Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS).apply {
        data = android.net.Uri.parse("package:${context.packageName}")
        addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
    }
    runCatching { context.startActivity(intent) }.recoverCatching {
        context.startActivity(
            Intent(Settings.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK),
        )
    }
}

private fun openDefaultApps(context: Context) {
    runCatching {
        context.startActivity(
            Intent(Settings.ACTION_MANAGE_DEFAULT_APPS_SETTINGS).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK),
        )
    }
}

private fun readableBytes(bytes: Long): String {
    val units = listOf("B", "KiB", "MiB", "GiB", "TiB")
    var v = bytes.toDouble()
    var i = 0
    while (v >= 1024 && i < units.lastIndex) { v /= 1024; i++ }
    return "%.1f %s".format(v, units[i])
}
