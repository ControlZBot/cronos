package com.cognos.ui.vault

import android.content.Intent
import android.provider.Settings
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.BatteryChargingFull
import androidx.compose.material.icons.outlined.Download
import androidx.compose.material.icons.outlined.Lock
import androidx.compose.material.icons.outlined.Notifications
import androidx.compose.material.icons.outlined.Person
import androidx.compose.material3.Button
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.unit.dp
import androidx.lifecycle.viewmodel.compose.viewModel
import com.cognos.data.api.CatalogItem
import com.cognos.ui.components.ErrorState
import com.cognos.ui.components.LoadingState
import com.cognos.ui.shell.ConnectionViewModel
import com.cognos.ui.theme.CognosSpacing

/**
 * More destination (plan Stages 4+7): onboarding/setup cards, token,
 * providers, hardware (measured vs estimate), store downloads, diagnostics.
 */
@Composable
fun MoreScreen(modifier: Modifier = Modifier) {
    val connectionVm: ConnectionViewModel = viewModel()
    val vaultVm: VaultViewModel = viewModel()
    val vault by vaultVm.state.collectAsState()
    val context = LocalContext.current
    var tokenInput by remember { mutableStateOf("") }
    var tokenSaved by remember { mutableStateOf(false) }

    Column(
        modifier = modifier
            .fillMaxSize()
            .verticalScroll(rememberScrollState())
            .padding(CognosSpacing.lg),
        verticalArrangement = Arrangement.spacedBy(CognosSpacing.lg),
    ) {
        Text(
            "Vault & setup",
            style = MaterialTheme.typography.titleSmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )

        vault.actionMessage?.let { msg ->
            Text(msg, style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.primary)
        }
        vault.error?.let { err ->
            Text(err, style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.error)
        }

        // --- setup / onboarding ---
        SetupCard(
            icon = Icons.Outlined.Lock,
            title = "Daemon token",
            body = "For an external daemon: paste the token from its data/token file. The embedded daemon provisions its own.",
        ) {
            OutlinedTextField(
                value = tokenInput,
                onValueChange = {
                    tokenInput = it
                    tokenSaved = false
                },
                label = { Text("Bearer token") },
                singleLine = true,
                visualTransformation = PasswordVisualTransformation(),
                keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Password),
                modifier = Modifier.fillMaxWidth().semantics { contentDescription = "Daemon bearer token" },
            )
            Spacer(Modifier.height(CognosSpacing.sm))
            if (tokenSaved) {
                Text(
                    "Token saved — reconnecting…",
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.primary,
                )
                Spacer(Modifier.height(CognosSpacing.sm))
            }
            Row(horizontalArrangement = Arrangement.spacedBy(CognosSpacing.sm)) {
                Button(
                    onClick = {
                        if (connectionVm.saveToken(tokenInput)) {
                            tokenInput = ""
                            tokenSaved = true
                        }
                    },
                    enabled = tokenInput.isNotBlank(),
                ) { Text("Save & connect") }
            }
        }

        SetupCard(
            icon = Icons.Outlined.Notifications,
            title = "Notification access",
            body = "Lets cognos capture real phone notifications into memory. Optional; signals report as unknown without it.",
        ) {
            Button(onClick = { openNotificationAccess(context) }) { Text("Open settings") }
        }

        SetupCard(
            icon = Icons.Outlined.BatteryChargingFull,
            title = "Battery exemption",
            body = "Stops OEM battery managers from killing the background bridge. Without it the service may be reaped.",
        ) {
            Button(onClick = { openBatterySettings(context) }) { Text("Open battery settings") }
        }

        SetupCard(
            icon = Icons.Outlined.Person,
            title = "Default assistant",
            body = "Make cognos your assistant: Settings → Default apps → Digital assistant app → cognos. No wake-word, no always-on microphone.",
        ) {
            Button(onClick = { openDefaultApps(context) }) { Text("Open default apps") }
        }

        // --- onboarding / local AI ---
        val ob = vault.onboarding
        SetupCard(
            icon = Icons.Outlined.Download,
            title = "Set up local AI",
            body = when {
                ob == null -> "Checking environment…"
                else -> buildString {
                    val env = ob.env
                    append("Environment: ${env?.kind ?: "?"} (${env?.os ?: "?"}/${env?.arch ?: "?"})\n")
                    append("Runtime: ${if (env?.has_runtime == true) "ready" else "not installed"}\n")
                    append("Local models: ${ob.installed_models.size} · Providers: ${env?.providers_configured ?: "?"}\n")
                    ob.loaded_model_id?.let { append("Loaded: $it\n") }
                    if (ob.next_steps.isNotEmpty()) append(ob.next_steps.joinToString("\n"))
                }
            },
        ) {
            Button(
                onClick = { vaultVm.installEverything() },
                enabled = !vault.installing,
                modifier = Modifier.fillMaxWidth(),
            ) {
                Text(if (vault.installing) "Starting install…" else "Install everything")
            }
        }

        // --- downloads ---
        Text("Downloads", style = MaterialTheme.typography.titleMedium)
        if (vault.loading && vault.downloads.isEmpty()) {
            LoadingState()
        } else if (vault.downloads.isEmpty()) {
            Text("No downloads yet. Tap Download on any catalog item — or “Install everything” above.",
                style = MaterialTheme.typography.bodyMedium,
                color = MaterialTheme.colorScheme.onSurfaceVariant)
        } else {
            vault.downloads.take(6).forEach { job ->
                val pct = if ((job.total ?: 0) > 0) ((job.bytes_done ?: 0).toFloat() / (job.total ?: 1).toFloat()).coerceIn(0f, 1f) else 0f
                Card(
                    shape = RoundedCornerShape(16.dp),
                    colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surfaceContainerHigh),
                    modifier = Modifier.fillMaxWidth(),
                ) {
                    Column(modifier = Modifier.padding(CognosSpacing.lg)) {
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            Text(job.item_id ?: job.id, style = MaterialTheme.typography.bodyLarge, modifier = Modifier.weight(1f))
                            Text(job.status ?: "", style = MaterialTheme.typography.labelMedium,
                                color = MaterialTheme.colorScheme.primary)
                        }
                        Spacer(Modifier.height(CognosSpacing.sm))
                        LinearProgressIndicator(progress = { pct }, modifier = Modifier.fillMaxWidth())
                        Text(
                            "${readableBytes(job.bytes_done ?: 0)} / ${if ((job.total ?: 0) > 0) readableBytes(job.total!!) else "?"} · ${(pct * 100).toInt()}%",
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                        job.error?.let {
                            Text(it, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error)
                        }
                        Row(
                            modifier = Modifier.padding(top = CognosSpacing.sm),
                            horizontalArrangement = Arrangement.spacedBy(CognosSpacing.sm),
                        ) {
                            if (job.status in listOf("downloading", "queued", "verifying", "installing")) {
                                OutlinedButton(onClick = { vaultVm.cancelDownload(job.id) }) { Text("Cancel") }
                            } else if (job.status == "error" || job.status == "cancelled") {
                                Button(onClick = { vaultVm.resumeDownload(job.id) }) { Text("Resume") }
                            }
                        }
                    }
                }
                Spacer(Modifier.height(CognosSpacing.sm))
            }
        }

        // --- catalog ---
        Text("Catalog", style = MaterialTheme.typography.titleMedium)
        if (vault.catalog.isEmpty()) {
            Text("Catalog empty — daemon too old?", style = MaterialTheme.typography.bodyMedium,
                color = MaterialTheme.colorScheme.onSurfaceVariant)
        } else {
            listOf("runtime" to "Runtime", "model" to "Local models (GGUF)", "provider_preset" to "Cloud & local providers", "corpus" to "Knowledge packs")
                .forEach { (kind, label) ->
                    val items = vault.catalog.filter { it.kind == kind }
                    if (items.isNotEmpty()) {
                        Text(label, style = MaterialTheme.typography.titleSmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                            modifier = Modifier.padding(top = CognosSpacing.sm))
                        items.forEach { item ->
                            CatalogRow(
                                item = item,
                                ramTotalMb = vault.hardware?.ram_total_mb,
                                onDownload = { vaultVm.downloadItem(item) },
                                onLoad = { vaultVm.loadModel(item) },
                            )
                            Spacer(Modifier.height(CognosSpacing.sm))
                        }
                    }
                }
            OutlinedButton(onClick = { vaultVm.unloadModel() }, modifier = Modifier.fillMaxWidth()) {
                Text("Unload local model")
            }
        }

        // --- hardware ---
        Text("Hardware & workers", style = MaterialTheme.typography.titleMedium)
        vault.hardware?.let { hw ->
            Card(
                shape = RoundedCornerShape(16.dp),
                colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surfaceContainerHigh),
                modifier = Modifier.fillMaxWidth(),
            ) {
                Column(modifier = Modifier.padding(CognosSpacing.lg)) {
                    Text("${hw.device_class ?: "unknown"} · ${hw.ram_total_mb?.let { "${it / 1024} GB RAM" } ?: "RAM unknown"}",
                        style = MaterialTheme.typography.titleMedium)
                    hw.recommendation?.let {
                        Text(it, style = MaterialTheme.typography.bodyMedium,
                            color = MaterialTheme.colorScheme.onSurfaceVariant)
                    }
                    Text(
                        "thermal ${if (hw.has_thermal == true) "%.0f°C".format(hw.thermal_max_c ?: 0.0) else "unknown"} · " +
                            "storage free ${hw.storage_free?.let { readableBytes(it) } ?: "unknown"}",
                        style = MaterialTheme.typography.bodySmall, fontFamily = FontFamily.Monospace,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                    hw.estimate_disclaimer?.let {
                        Text(it, style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant)
                    }
                    Text(
                        "NPU: ${hw.npu?.status ?: "absent"}${hw.npu?.note?.let { " — $it" } ?: ""}",
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                    Text(
                        if (hw.geniex?.detected == true) "GenieX: detected · sdk ${hw.geniex.sdk_version ?: "?"} · " +
                            (if (hw.geniex.model_loaded == true) "model “${hw.geniex.model ?: ""}” loaded" else "no model loaded")
                        else "GenieX: not detected (open the app, place a .gguf, then Probe)",
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                    Row(
                        modifier = Modifier.padding(top = CognosSpacing.sm),
                        horizontalArrangement = Arrangement.spacedBy(CognosSpacing.sm),
                    ) {
                        OutlinedButton(onClick = { vaultVm.probeQnn() }) { Text("Probe QNN") }
                        OutlinedButton(onClick = { vaultVm.probeGenieX() }) { Text("Probe GenieX") }
                    }
                }
            }
            Spacer(Modifier.height(CognosSpacing.sm))
            if (hw.measured.isNotEmpty()) {
                Text("Measured on this device", style = MaterialTheme.typography.titleSmall)
                hw.measured.take(6).forEach { m ->
                    Text(
                        "${m.model ?: ""}${m.provider?.let { " · $it" } ?: ""} — %.1f tok/s median (n=%d, %.1f–%.1f)".format(
                            m.tok_s_median ?: 0.0, m.samples ?: 0, m.tok_s_min ?: 0.0, m.tok_s_max ?: 0.0),
                        style = MaterialTheme.typography.bodySmall, fontFamily = FontFamily.Monospace,
                        color = MaterialTheme.colorScheme.primary,
                    )
                }
            } else {
                Text("No local runs measured yet — estimates shown in the catalog. Chat with a local model and its decode rate appears here.",
                    style = MaterialTheme.typography.bodyMedium,
                    color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
            hw.profiles.forEach { p ->
                Card(
                    shape = RoundedCornerShape(16.dp),
                    colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surfaceContainerHigh),
                    modifier = Modifier.fillMaxWidth().padding(top = CognosSpacing.sm),
                ) {
                    Column(modifier = Modifier.padding(CognosSpacing.lg)) {
                        Text(p.name ?: "", style = MaterialTheme.typography.titleMedium)
                        Text("${p.slots ?: 0} slot(s) · ${p.model_tier ?: ""} · ctx/slot ${p.context_per_slot ?: 0} (shared KV: total ${p.total_context ?: 0}) · ${p.est_tok_s ?: ""}",
                            style = MaterialTheme.typography.bodySmall, fontFamily = FontFamily.Monospace,
                            color = MaterialTheme.colorScheme.onSurfaceVariant)
                        p.measured_tok_s?.let { m ->
                            Text("measured %.1f tok/s median (n=%d) — estimate: ${p.est_tok_s ?: ""}".format(m.tok_s_median ?: 0.0, m.samples ?: 0),
                                style = MaterialTheme.typography.bodySmall, fontFamily = FontFamily.Monospace,
                                color = MaterialTheme.colorScheme.primary)
                        }
                        p.recommendation?.let {
                            Text(it, style = MaterialTheme.typography.bodyMedium,
                                color = MaterialTheme.colorScheme.onSurfaceVariant)
                        }
                    }
                }
            }
        } ?: Text("Hardware profile unavailable.", style = MaterialTheme.typography.bodyMedium,
            color = MaterialTheme.colorScheme.onSurfaceVariant)

        // --- providers ---
        Text("Providers", style = MaterialTheme.typography.titleMedium)
        if (vault.providers.isEmpty()) {
            Text("No providers configured — add one via the daemon or the web Vault.", style = MaterialTheme.typography.bodyMedium,
                color = MaterialTheme.colorScheme.onSurfaceVariant)
        } else {
            vault.providers.forEach { p ->
                Card(
                    shape = RoundedCornerShape(16.dp),
                    colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surfaceContainerHigh),
                    modifier = Modifier.fillMaxWidth(),
                ) {
                    Column(modifier = Modifier.padding(CognosSpacing.lg)) {
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            Text(p.name ?: "", style = MaterialTheme.typography.bodyLarge, modifier = Modifier.weight(1f))
                            Text(if (p.enabled == true) "on" else "off", style = MaterialTheme.typography.labelMedium,
                                color = if (p.enabled == true) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.onSurfaceVariant)
                        }
                        Text("${p.kind ?: ""} · ${p.base_url ?: ""} · ctx ${p.context_tokens ?: 0}",
                            style = MaterialTheme.typography.bodySmall, fontFamily = FontFamily.Monospace,
                            color = MaterialTheme.colorScheme.onSurfaceVariant)
                        if (p.models.isNotEmpty()) {
                            Text(p.models.joinToString(", "), style = MaterialTheme.typography.bodySmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant)
                        }
                    }
                }
                Spacer(Modifier.height(CognosSpacing.sm))
            }
        }

        Spacer(Modifier.height(CognosSpacing.xxl))
    }
}

@Composable
private fun CatalogRow(item: CatalogItem, ramTotalMb: Long? = null, onDownload: () -> Unit, onLoad: () -> Unit) {
    // Release pass: shared ModelCard (tier chip, params, size, RAM est.,
    // measured-vs-estimate tok/s, fit badge) with download/load actions.
    com.cognos.ui.components.ModelCard(item = item, ramTotalMb = ramTotalMb) {
        item.license?.let {
            Text(it, style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
        Row(
            modifier = Modifier.padding(top = CognosSpacing.sm),
            horizontalArrangement = Arrangement.spacedBy(CognosSpacing.sm),
        ) {
            if (item.active_job_id.isNullOrBlank()) {
                if (item.installed != true) {
                    Button(onClick = onDownload) { Text("Download") }
                } else if (item.kind == "model") {
                    OutlinedButton(onClick = onLoad) { Text("Load") }
                }
            } else {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    CircularProgressIndicator(modifier = Modifier.size(16.dp), strokeWidth = 2.dp)
                    Spacer(Modifier.size(CognosSpacing.xs))
                    Text("downloading…", style = MaterialTheme.typography.bodySmall)
                }
            }
        }
    }
}

@Composable
private fun SetupCard(
    icon: ImageVector,
    title: String,
    body: String,
    modifier: Modifier = Modifier,
    content: @Composable () -> Unit,
) {
    Card(
        modifier = modifier.fillMaxWidth(),
        shape = RoundedCornerShape(16.dp),
        colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surfaceContainerHigh),
    ) {
        Column(modifier = Modifier.padding(CognosSpacing.xl)) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Icon(icon, contentDescription = null, tint = MaterialTheme.colorScheme.primary)
                Spacer(Modifier.size(CognosSpacing.sm))
                Text(title, style = MaterialTheme.typography.titleMedium)
            }
            Spacer(Modifier.height(CognosSpacing.sm))
            Text(body, style = MaterialTheme.typography.bodyMedium,
                color = MaterialTheme.colorScheme.onSurfaceVariant)
            Spacer(Modifier.height(CognosSpacing.md))
            content()
        }
    }
}

private fun openNotificationAccess(context: android.content.Context) {
    runCatching {
        context.startActivity(
            Intent(Settings.ACTION_NOTIFICATION_LISTENER_SETTINGS)
                .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK),
        )
    }
}

private fun openBatterySettings(context: android.content.Context) {
    val intent = Intent(Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS).apply {
        data = android.net.Uri.parse("package:${context.packageName}")
        addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
    }
    runCatching { context.startActivity(intent) }.recoverCatching {
        context.startActivity(
            Intent(Settings.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS)
                .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK),
        )
    }
}

private fun openDefaultApps(context: android.content.Context) {
    runCatching {
        context.startActivity(
            Intent(Settings.ACTION_MANAGE_DEFAULT_APPS_SETTINGS)
                .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK),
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
