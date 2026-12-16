package com.cognos.ui.settings

import android.app.Application
import android.content.Intent
import android.net.Uri
import android.provider.Settings as AndroidSettings
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.unit.dp
import androidx.lifecycle.AndroidViewModel
import androidx.lifecycle.viewModelScope
import androidx.lifecycle.viewmodel.compose.viewModel
import com.cognos.CognosApp
import com.cognos.data.api.PairedDevice
import com.cognos.ui.components.EmptyState
import com.cognos.ui.components.ErrorState
import com.cognos.ui.components.LoadingState
import com.cognos.ui.theme.CognosSpacing
import com.cognos.ui.theme.GlassSurface
import com.cognos.ui.theme.SmoothShape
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
    var tokenInput by remember { mutableStateOf("") }
    var confirmRevoke by remember { mutableStateOf<Int?>(null) }

    val backupPicker = rememberLauncherForActivityResult(ActivityResultContracts.OpenDocument()) { uri: Uri? ->
        if (uri == null) return@rememberLauncherForActivityResult
        val tmp = File(context.cacheDir, "backup-import.zip")
        runCatching {
            context.contentResolver.openInputStream(uri)?.use { input ->
                tmp.outputStream().use { out -> input.copyTo(out) }
            }
        }.onSuccess { vm.importBackup(tmp) }
    }

    Column(
        modifier = modifier.fillMaxSize().verticalScroll(rememberScrollState())
            .padding(horizontal = CognosSpacing.lg, vertical = CognosSpacing.md),
        verticalArrangement = Arrangement.spacedBy(CognosSpacing.md),
    ) {
        Text("Settings", style = MaterialTheme.typography.titleMedium, color = MaterialTheme.colorScheme.onSurface)
        Text(
            "How the system runs. Identity lives in Profile; providers and the store live in Vault. Every value here is a real daemon key.",
            style = MaterialTheme.typography.bodySmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )

        state.msg?.let { msg ->
            Text(msg, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }

        when {
            state.loading && state.values.isEmpty() -> LoadingState(modifier = Modifier.fillMaxWidth())
            state.error != null -> ErrorState(
                title = "Settings unavailable",
                message = state.error ?: "Daemon unreachable.",
                onRetry = { vm.refresh() },
                modifier = Modifier.fillMaxWidth(),
            )
            else -> {
                // ---- Model & routing ----
                GroupTitle("Model & routing")
                GlassSurface(shape = SmoothShape(20f), alpha = 0.97f, modifier = Modifier.fillMaxWidth()) {
                    Column(modifier = Modifier.padding(CognosSpacing.lg), verticalArrangement = Arrangement.spacedBy(CognosSpacing.md)) {
                        Text("Routing mode", style = MaterialTheme.typography.labelLarge, color = MaterialTheme.colorScheme.onSurface)
                        Row(horizontalArrangement = Arrangement.spacedBy(CognosSpacing.sm)) {
                            routingModes.forEach { mode ->
                                val selected = (state.values["routing_mode"] ?: "auto_hybrid") == mode
                                Box(
                                    modifier = Modifier
                                        .clip(SmoothShape(20f))
                                        .background(
                                            if (selected) MaterialTheme.colorScheme.primaryContainer else Color.Transparent,
                                            SmoothShape(20f),
                                        )
                                        .border(
                                            1.dp,
                                            if (selected) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.outlineVariant,
                                            SmoothShape(20f),
                                        )
                                        .clickable(enabled = !state.busy) {
                                            vm.setDraft("routing_mode", mode)
                                            vm.saveKey("routing_mode")
                                        }
                                        .padding(horizontal = CognosSpacing.md, vertical = CognosSpacing.sm)
                                        .semantics { contentDescription = "Routing $mode" + if (selected) ", selected" else "" },
                                ) {
                                    Text(
                                        mode.replace("_", " "),
                                        style = MaterialTheme.typography.labelLarge,
                                        color = if (selected) MaterialTheme.colorScheme.onPrimaryContainer else MaterialTheme.colorScheme.onSurface,
                                    )
                                }
                            }
                        }
                        KeyField(state, vm, "context_budget_tokens", "Context budget (tokens, min 512)", KeyboardType.Number)
                        KeyField(state, vm, "local_server_port", "Local llama-server port", KeyboardType.Number)
                        Text(
                            "Local model: ${state.values["local_model_id"] ?: "not set"}",
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                        TextButton(onClick = onOpenVault) { Text("Providers & models → Vault") }
                    }
                }

                // ---- Cronos: explicit mode, Trust, decisions, snapshots, connectors, skills ----
                CronosSettingsSection()

                // ---- Connections ----
                GroupTitle("Connections")
                GlassSurface(shape = SmoothShape(20f), alpha = 0.97f, modifier = Modifier.fillMaxWidth()) {
                    Column(modifier = Modifier.padding(CognosSpacing.lg), verticalArrangement = Arrangement.spacedBy(CognosSpacing.md)) {
                        KeyField(state, vm, "search_url", "Web search endpoint")
                        KeyField(state, vm, "bridge_url", "Device bridge URL")
                        KeyField(state, vm, "ntfy_topic", "ntfy topic (push)")
                        KeyField(state, vm, "webhook_url", "Webhook URL")
                        Text(
                            "Empty values disable that integration. The daemon rejects any key outside its allow-list.",
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                    }
                }

                // ---- Assistant ----
                GroupTitle("Assistant")
                GlassSurface(shape = SmoothShape(20f), alpha = 0.97f, modifier = Modifier.fillMaxWidth()) {
                    Column(modifier = Modifier.padding(CognosSpacing.lg)) {
                        LinkRow("Profile", "Name · tone · instructions · orb theme", onOpenProfile)
                        LinkRow("Knowledge base", "Indexed documents cognos searches", onOpenKnowledge)
                    }
                }

                // ---- Data (release pass v2) ----
                GroupTitle("Data")
                GlassSurface(shape = SmoothShape(20f), alpha = 0.97f, modifier = Modifier.fillMaxWidth()) {
                    Column(modifier = Modifier.padding(CognosSpacing.lg), verticalArrangement = Arrangement.spacedBy(CognosSpacing.sm)) {
                        Text(
                            "1) Create backup here · 2) Move the file to the new phone · 3) Restore there · 4) Restart. No account, no cloud.",
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                        Text(
                            "Includes: memories & facts ✓ · chats ✓ · RAG documents ✓ · attachments ✓ · Linux workspace ✓ · settings & provider keys (inside the DB — secret) ⚠ · model weights ✗ (re-download after restore)",
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                        var encrypted by remember { mutableStateOf(false) }
                        var pass by remember { mutableStateOf("") }
                        var pass2 by remember { mutableStateOf("") }
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            androidx.compose.material3.Switch(checked = encrypted, onCheckedChange = { encrypted = it })
                            Text("Encrypt backup", modifier = Modifier.padding(start = CognosSpacing.sm))
                        }
                        if (encrypted) {
                            OutlinedTextField(
                                value = pass, onValueChange = { pass = it },
                                label = { Text("Passphrase (8+ chars)") },
                                visualTransformation = PasswordVisualTransformation(),
                                singleLine = true, shape = SmoothShape(16f),
                                modifier = Modifier.fillMaxWidth().semantics { contentDescription = "Backup passphrase" },
                            )
                            OutlinedTextField(
                                value = pass2, onValueChange = { pass2 = it },
                                label = { Text("Repeat passphrase") },
                                visualTransformation = PasswordVisualTransformation(),
                                singleLine = true, shape = SmoothShape(16f),
                                modifier = Modifier.fillMaxWidth().semantics { contentDescription = "Repeat backup passphrase" },
                            )
                            if (pass.isNotEmpty() && pass != pass2) {
                                Text("Passphrases don't match.", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error)
                            }
                        }
                        Row(horizontalArrangement = Arrangement.spacedBy(CognosSpacing.sm)) {
                            Button(
                                onClick = {
                                    val dest = File(
                                        context.getExternalFilesDir(null) ?: context.filesDir,
                                        if (encrypted) "cognos-backup.enc" else "cognos-backup.zip",
                                    )
                                    if (encrypted) vm.backupEncrypted(dest, pass) else vm.backup(dest)
                                },
                                enabled = !state.busy && (!encrypted || (pass.length >= 8 && pass == pass2)),
                            ) { Text(if (encrypted) "Create encrypted backup" else "Create backup") }
                            androidx.compose.material3.OutlinedButton(
                                onClick = { backupPicker.launch(arrayOf("application/zip", "application/octet-stream", "*/*")) },
                                enabled = !state.busy,
                            ) { Text("Restore backup") }
                        }
                        Text(
                            "Restoring replaces the vault (previous kept as cognos.db.pre-restore-*) and needs a restart. Wrong passphrase or bad file leaves your current vault untouched.",
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                        Row(horizontalArrangement = Arrangement.spacedBy(CognosSpacing.sm)) {
                            TextButton(onClick = { vm.consolidate() }, enabled = !state.busy) { Text("Consolidate now") }
                            TextButton(onClick = { vm.reembed() }, enabled = !state.busy) { Text("Re-embed") }
                            TextButton(onClick = { vm.annRebuild() }, enabled = !state.busy) { Text("Rebuild ANN") }
                        }
                    }
                }

                // ---- App ----
                GroupTitle("App")
                GlassSurface(shape = SmoothShape(20f), alpha = 0.97f, modifier = Modifier.fillMaxWidth()) {
                    Column(modifier = Modifier.padding(CognosSpacing.lg), verticalArrangement = Arrangement.spacedBy(CognosSpacing.md)) {
                        OutlinedTextField(
                            value = tokenInput,
                            onValueChange = { tokenInput = it },
                            label = { Text("Daemon token") },
                            visualTransformation = PasswordVisualTransformation(),
                            singleLine = true,
                            shape = SmoothShape(16f),
                            modifier = Modifier.fillMaxWidth().semantics { contentDescription = "Daemon token" },
                        )
                        Text(
                            "Stored in the Android Keystore, never logged. Saving reconnects immediately.",
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                        Button(
                            onClick = {
                                if (tokenInput.isNotBlank()) {
                                    graph.tokenStore.put(tokenInput.trim())
                                    tokenInput = ""
                                    vm.refresh()
                                }
                            },
                            enabled = tokenInput.isNotBlank(),
                        ) { Text("Save & reconnect") }
                        Row(horizontalArrangement = Arrangement.spacedBy(CognosSpacing.sm)) {
                            TextButton(onClick = {
                                runCatching {
                                    context.startActivity(
                                        Intent(AndroidSettings.ACTION_NOTIFICATION_LISTENER_SETTINGS)
                                            .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK),
                                    )
                                }
                            }) { Text("Notification access") }
                            TextButton(onClick = {
                                runCatching {
                                    context.startActivity(
                                        Intent(AndroidSettings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS)
                                            .setData(Uri.parse("package:${context.packageName}"))
                                            .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK),
                                    )
                                }
                            }) { Text("Battery exemption") }
                        }
                        Text(
                            "Version ${state.version ?: "unknown"}",
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                        Row(horizontalArrangement = Arrangement.spacedBy(CognosSpacing.sm)) {
                            TextButton(onClick = { vm.checkUpdate() }, enabled = !state.busy) { Text("Check for updates") }
                            TextButton(onClick = { vm.stageUpdate() }, enabled = !state.busy) { Text("Stage update") }
                        }
                        state.updateStatus?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant) }
                    }
                }

                // ---- Danger zone (real actions only) ----
                GroupTitle("Danger zone")
                Box(
                    modifier = Modifier.fillMaxWidth()
                        .border(1.dp, MaterialTheme.colorScheme.error.copy(alpha = 0.5f), SmoothShape(20f))
                        .padding(CognosSpacing.lg),
                ) {
                    Column(verticalArrangement = Arrangement.spacedBy(CognosSpacing.sm)) {
                        Text("Paired devices", style = MaterialTheme.typography.titleSmall, color = MaterialTheme.colorScheme.error)
                        if (state.devices.isEmpty()) {
                            EmptyState(
                                title = "No paired devices",
                                message = "LAN pairing tokens appear here once issued (owner-only screen).",
                                modifier = Modifier.fillMaxWidth(),
                            )
                        } else {
                            state.devices.forEach { dev ->
                                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(CognosSpacing.md)) {
                                    Column(modifier = Modifier.weight(1f)) {
                                        Text(dev.label.ifBlank { "Device ${dev.index}" }, style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurface)
                                        Text("last seen ${dev.last_seen.take(10)}", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                                    }
                                    if (confirmRevoke == dev.index) {
                                        TextButton(onClick = { vm.revokeDevice(dev.index); confirmRevoke = null }) {
                                            Text("Revoke now", color = MaterialTheme.colorScheme.error)
                                        }
                                        TextButton(onClick = { confirmRevoke = null }) { Text("Keep") }
                                    } else {
                                        TextButton(onClick = { confirmRevoke = dev.index }) {
                                            Text("Revoke", color = MaterialTheme.colorScheme.error)
                                        }
                                    }
                                }
                            }
                        }
                        Text(
                            "There is deliberately no “wipe all memory” here — cognos has no safe bulk-delete endpoint, and this panel won't fake one. Forget individual facts in Memories.",
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                    }
                }
            }
        }
        Spacer(Modifier.height(CognosSpacing.xl))
    }
}

@Composable
private fun GroupTitle(title: String) {
    Text(
        title,
        style = MaterialTheme.typography.labelMedium,
        color = MaterialTheme.colorScheme.onSurfaceVariant,
        modifier = Modifier.padding(top = CognosSpacing.sm),
    )
}

@Composable
private fun KeyField(state: SettingsState, vm: SettingsViewModel, key: String, label: String, keyboard: KeyboardType = KeyboardType.Text) {
    val value = state.drafts[key] ?: state.values[key] ?: ""
    Column(verticalArrangement = Arrangement.spacedBy(CognosSpacing.xs)) {
        OutlinedTextField(
            value = value,
            onValueChange = { vm.setDraft(key, it) },
            label = { Text(label) },
            singleLine = true,
            keyboardOptions = KeyboardOptions(keyboardType = keyboard),
            shape = SmoothShape(16f),
            modifier = Modifier.fillMaxWidth().semantics { contentDescription = label },
        )
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text(
                state.values[key]?.takeIf { it.isNotBlank() } ?: "not set",
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
                modifier = Modifier.weight(1f),
            )
            TextButton(onClick = { vm.saveKey(key) }, enabled = !state.busy) { Text("Save") }
        }
    }
}

/**
 * Cronos Stage 11 settings section: explicit Local/API mode, Trust
 * grants + high-access, pending decisions, snapshots, connectors,
 * skill lifecycle. Loaded best-effort; failures say so honestly.
 */
@Composable
private fun CronosSettingsSection() {
    val context = LocalContext.current
    val graph = (context.applicationContext as? CognosApp)?.graph ?: com.cognos.AppGraph(context.applicationContext)
    val scope = rememberCoroutineScope()
    var reload by remember { mutableStateOf(0) }
    var mode by remember { mutableStateOf<com.cognos.data.api.ModeResponse?>(null) }
    var trust by remember { mutableStateOf<com.cognos.data.api.TrustOverview?>(null) }
    var decisions by remember { mutableStateOf<List<com.cognos.data.api.PendingDecision>>(emptyList()) }
    var snapshots by remember { mutableStateOf<com.cognos.data.api.SnapshotsResponse?>(null) }
    var connectors by remember { mutableStateOf<List<com.cognos.data.api.ConnectorInfo>>(emptyList()) }
    var skills by remember { mutableStateOf<List<com.cognos.data.api.SkillLifecycle>>(emptyList()) }
    var loadError by remember { mutableStateOf<String?>(null) }

    LaunchedEffect(reload) {
        runCatching {
            mode = graph.api.cronosMode()
            trust = graph.api.trustOverview()
            decisions = runCatching { graph.api.pendingDecisions(10) }.getOrDefault(emptyList())
            snapshots = runCatching { graph.api.snapshots() }.getOrNull()
            connectors = runCatching { graph.api.connectors() }.getOrDefault(emptyList())
            skills = runCatching { graph.api.skillsLifecycle() }.getOrDefault(emptyList())
            loadError = null
        }.onFailure { loadError = "Cronos panel unavailable: ${it.message}" }
    }

    GroupTitle("Cronos — Trust, mode & operator")
    GlassSurface(shape = SmoothShape(20f), alpha = 0.97f, modifier = Modifier.fillMaxWidth()) {
        Column(modifier = Modifier.padding(CognosSpacing.lg), verticalArrangement = Arrangement.spacedBy(CognosSpacing.md)) {
            loadError?.let {
                Text(it, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
            // Explicit mode
            Text("Local / API mode", style = MaterialTheme.typography.labelLarge, color = MaterialTheme.colorScheme.onSurface)
            Text(
                mode?.let { "Selected: ${it.mode} · effective: ${it.effective}" } ?: "Mode unknown (daemon unreachable).",
                style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
            Row(horizontalArrangement = Arrangement.spacedBy(CognosSpacing.sm)) {
                listOf("local" to "🏠 Local", "api" to "☁ API", "auto" to "🔀 Auto").forEach { (value, label) ->
                    val selected = mode?.mode == value
                    Box(
                        modifier = Modifier
                            .clip(SmoothShape(20f))
                            .background(if (selected) MaterialTheme.colorScheme.primaryContainer else Color.Transparent, SmoothShape(20f))
                            .border(1.dp, if (selected) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.outlineVariant, SmoothShape(20f))
                            .clickable {
                                scope.launch {
                                    runCatching { graph.api.setCronosMode(value) }
                                        .onSuccess { reload++ }
                                }
                            }
                            .padding(horizontal = CognosSpacing.md, vertical = CognosSpacing.sm)
                            .semantics { contentDescription = "Cronos mode $label" + if (selected) ", selected" else "" },
                    ) {
                        Text(label, style = MaterialTheme.typography.labelLarge,
                            color = if (selected) MaterialTheme.colorScheme.onPrimaryContainer else MaterialTheme.colorScheme.onSurface)
                    }
                }
            }

            // Trust
            Text("Trust — remembered grants", style = MaterialTheme.typography.labelLarge, color = MaterialTheme.colorScheme.onSurface)
            val grants = trust?.grants?.filterValues { it }?.keys?.sorted() ?: emptyList()
            if (grants.isEmpty()) {
                Text("No remembered grants. Reads/drafts run freely; sends and writes ask first.",
                    style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
            grants.forEach { scope ->
                Row(verticalAlignment = Alignment.CenterVertically, modifier = Modifier.fillMaxWidth()) {
                    Text(scope, style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurface, modifier = Modifier.weight(1f))
                    TextButton(onClick = {
                        scope.launch { runCatching { graph.api.revokeScope(scope) }.onSuccess { reload++ } }
                    }) { Text("Revoke") }
                }
            }
            Row(verticalAlignment = Alignment.CenterVertically) {
                Text("High-access mode", style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurface, modifier = Modifier.weight(1f))
                TextButton(onClick = {
                    val next = !(trust?.high_access ?: false)
                    scope.launch { runCatching { graph.api.setHighAccess(next) }.onSuccess { reload++ } }
                }) { Text(if (trust?.high_access == true) "ON — tap to turn off" else "OFF — tap to turn on") }
            }

            // Pending decisions
            Text("Pending decisions (${decisions.size})", style = MaterialTheme.typography.labelLarge, color = MaterialTheme.colorScheme.onSurface)
            if (decisions.isEmpty()) {
                Text("Nothing waiting for you.", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
            decisions.take(5).forEach { d ->
                Row(verticalAlignment = Alignment.CenterVertically, modifier = Modifier.fillMaxWidth()) {
                    Text("#${d.id} ${d.kind}${d.scope?.let { " · $it" } ?: ""}",
                        style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurface, modifier = Modifier.weight(1f))
                    TextButton(onClick = {
                        scope.launch { runCatching { graph.api.answerDecision(d.id, "skipped", """{"skipped":true}""") }.onSuccess { reload++ } }
                    }) { Text("Skip") }
                }
            }

            // Snapshots
            Text("Snapshots (undo destructive work)", style = MaterialTheme.typography.labelLarge, color = MaterialTheme.colorScheme.onSurface)
            val snaps = snapshots?.snapshots ?: emptyList()
            if (snaps.isEmpty()) {
                Text("No snapshots yet. Cronos creates them automatically before destructive local changes.",
                    style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
            snaps.take(5).forEach { sn ->
                Row(verticalAlignment = Alignment.CenterVertically, modifier = Modifier.fillMaxWidth()) {
                    Text(sn.id, style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurface, modifier = Modifier.weight(1f))
                    TextButton(onClick = {
                        scope.launch { runCatching { graph.api.restoreSnapshot(sn.id) }.onSuccess { reload++ } }
                    }) { Text("Restore") }
                }
            }

            // Connectors
            Text("Connectors", style = MaterialTheme.typography.labelLarge, color = MaterialTheme.colorScheme.onSurface)
            if (connectors.isEmpty()) {
                Text("GitHub/Google appear here once the daemon reports them.", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
            connectors.forEach { c ->
                Text("${c.display.ifBlank { c.provider }} — default scopes: ${c.default_scopes.joinToString(" ")}",
                    style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            }

            // Skills lifecycle
            Text("Skills & tool forging", style = MaterialTheme.typography.labelLarge, color = MaterialTheme.colorScheme.onSurface)
            if (skills.isEmpty()) {
                Text("No skills yet — successful repeatable runs distill into sandboxed skills.",
                    style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
            skills.forEach { sk ->
                Row(verticalAlignment = Alignment.CenterVertically, modifier = Modifier.fillMaxWidth()) {
                    Text("${sk.name} [${sk.state}] · ${sk.success_count}/${sk.run_count} ok",
                        style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurface, modifier = Modifier.weight(1f))
                    if (sk.state == "sandbox" && sk.success_count >= 1 && !sk.approved) {
                        TextButton(onClick = {
                            scope.launch { runCatching { graph.api.promoteSkill(sk.id) }.onSuccess { reload++ } }
                        }) { Text("Promote") }
                    }
                    if (sk.state == "sandbox") {
                        TextButton(onClick = {
                            scope.launch { runCatching { graph.api.setSkillState(sk.id, "retired") }.onSuccess { reload++ } }
                        }) { Text("Retire") }
                    }
                }
            }
        }
    }
}

@Composable
private fun LinkRow(title: String, subtitle: String, onClick: () -> Unit) {
    Row(
        modifier = Modifier.fillMaxWidth().clickable { onClick() }.padding(vertical = CognosSpacing.sm)
            .semantics { contentDescription = "$title. $subtitle" },
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Column(modifier = Modifier.weight(1f)) {
            Text(title, style = MaterialTheme.typography.titleSmall, color = MaterialTheme.colorScheme.onSurface)
            Text(subtitle, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
        Text("→", style = MaterialTheme.typography.titleMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
    }
}
