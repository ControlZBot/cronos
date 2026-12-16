package com.cognos.ui.linux

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.PlayArrow
import androidx.compose.material.icons.outlined.Refresh
import androidx.compose.material3.Button
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.unit.dp
import androidx.lifecycle.viewmodel.compose.viewModel
import com.cognos.ui.components.LoadingState
import com.cognos.ui.theme.CognosSpacing

/**
 * Linux destination (plan Stage 7): telemetry strip, local-Linux exec +
 * persistent sessions, supervised processes, and the PTY terminal
 * (ANSI stripped natively, text selectable).
 */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun LinuxScreen(modifier: Modifier = Modifier) {
    val vm: LinuxViewModel = viewModel()
    val state by vm.state.collectAsState()
    var execCmd by remember { mutableStateOf("") }
    var sessionName by remember { mutableStateOf("build") }
    var sessionCmd by remember { mutableStateOf("") }
    var termLine by remember { mutableStateOf("") }

    Column(
        modifier = modifier
            .fillMaxSize()
            .verticalScroll(rememberScrollState())
            .padding(CognosSpacing.lg),
        verticalArrangement = Arrangement.spacedBy(CognosSpacing.lg),
    ) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text(
                "Linux & device",
                style = MaterialTheme.typography.titleSmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
                modifier = Modifier.weight(1f),
            )
            TextButton(onClick = { vm.refreshAll() }) {
                Icon(Icons.Outlined.Refresh, contentDescription = null, modifier = Modifier.size(18.dp))
                Spacer(Modifier.size(CognosSpacing.xs))
                Text("Refresh")
            }
        }

        // Telemetry
        SectionCard("Device telemetry") {
            val s = state.telemetry
            if (s == null) {
                Text(state.error ?: "Reading telemetry…", style = MaterialTheme.typography.bodyMedium,
                    color = MaterialTheme.colorScheme.onSurfaceVariant)
            } else {
                Kv("thermal max", if (s.has_thermal == true) "%.1f °C".format(s.thermal_max_c ?: 0.0) else "unknown")
                Kv("memory", "${s.mem_avail_mb ?: "?"} / ${s.mem_total_mb ?: "?"} MB avail")
                Kv("storage free", s.storage_free_bytes?.let { readableBytes(it) } ?: "unknown")
                Kv("battery", if (s.battery_known == true) "${s.battery_pct ?: "?"}%${if (s.charging == true) " · charging" else ""}" else "unknown (no bridge)")
                Kv("uptime", if (s.uptime_known == true) "${s.uptime_sec ?: 0}s" else "unknown")
                Kv("cpus", s.cpus?.toString() ?: "—")
                Kv("load avg", if (s.load_known == true) "readable" else "hidden")
            }
        }

        // Local Linux
        SectionCard("Local Linux (Alpine rootfs)") {
            val ls = state.linuxStatus
            Text(
                when {
                    ls == null -> "checking…"
                    ls.installed == true -> "mode: ${ls.mode ?: "?"} · size: ${readableBytes(ls.size_bytes ?: 0)} · packs: ${ls.packs.joinToString(", ").ifBlank { "none" }}"
                    else -> "not installed — mode would be ${ls.mode ?: "unknown"}. Install from Vault → Store."
                },
                style = MaterialTheme.typography.bodyMedium, fontFamily = FontFamily.Monospace,
            )
            Spacer(Modifier.size(CognosSpacing.md))
            OutlinedTextField(
                value = execCmd,
                onValueChange = { execCmd = it },
                placeholder = { Text("apk add curl && curl -I https://example.com") },
                modifier = Modifier.fillMaxWidth().semantics { contentDescription = "Command to run in local Linux" },
                singleLine = true,
            )
            Spacer(Modifier.size(CognosSpacing.sm))
            Button(
                onClick = { vm.exec(execCmd) },
                enabled = execCmd.isNotBlank(),
                modifier = Modifier.fillMaxWidth(),
            ) {
                Icon(Icons.Outlined.PlayArrow, contentDescription = null)
                Spacer(Modifier.size(CognosSpacing.xs))
                Text("Run in Linux")
            }
            state.execOutput?.let { out ->
                Spacer(Modifier.size(CognosSpacing.sm))
                SelectionContainer {
                    Text(out, style = MaterialTheme.typography.bodySmall, fontFamily = FontFamily.Monospace)
                }
            }
        }

        // Persistent sessions
        SectionCard("Persistent sessions (vars + cwd survive)") {
            Text(
                "Named sessions inside Local Linux: exports and cwd persist across calls. Not an interactive PTY.",
                style = MaterialTheme.typography.bodyMedium,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
            Spacer(Modifier.size(CognosSpacing.sm))
            OutlinedTextField(
                value = sessionName,
                onValueChange = { sessionName = it },
                label = { Text("Session name") },
                modifier = Modifier.fillMaxWidth(), singleLine = true,
            )
            Spacer(Modifier.size(CognosSpacing.sm))
            OutlinedTextField(
                value = sessionCmd,
                onValueChange = { sessionCmd = it },
                placeholder = { Text("export TOKEN=abc && make -j4") },
                modifier = Modifier.fillMaxWidth(), singleLine = true,
            )
            Spacer(Modifier.size(CognosSpacing.sm))
            Row(horizontalArrangement = Arrangement.spacedBy(CognosSpacing.sm)) {
                Button(onClick = { vm.session("start", sessionName, sessionCmd) }) { Text("Start") }
                Button(onClick = { vm.session("exec", sessionName, sessionCmd) }) { Text("Exec") }
                OutlinedButton(onClick = { vm.session("read", sessionName, null) }) { Text("Read tail") }
                TextButton(onClick = { vm.session("kill", sessionName, null) }) { Text("Kill") }
            }
            state.sessionOutput?.let { out ->
                Spacer(Modifier.size(CognosSpacing.sm))
                SelectionContainer {
                    Text(out, style = MaterialTheme.typography.bodySmall, fontFamily = FontFamily.Monospace)
                }
            }
        }

        // PTY terminal
        SectionCard("Alpine PTY") {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Text(
                    if (state.ptyConnected) "● connected" else "○ disconnected",
                    style = MaterialTheme.typography.bodyMedium,
                    color = if (state.ptyConnected) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.onSurfaceVariant,
                    modifier = Modifier.weight(1f),
                )
                if (state.ptyConnected) {
                    OutlinedButton(onClick = { vm.disconnectPty() }) { Text("Disconnect") }
                } else {
                    Button(onClick = { vm.connectPty() }) { Text("Connect") }
                }
            }
            Spacer(Modifier.size(CognosSpacing.sm))
            SelectionContainer {
                Text(
                    state.ptyBuffer.ifBlank { "cognos terminal — tap Connect for a real Alpine /bin/sh." },
                    style = MaterialTheme.typography.bodySmall.copy(fontFamily = FontFamily.Monospace),
                    color = Color(0xFFB8F7C1),
                    modifier = Modifier
                        .fillMaxWidth()
                        .heightIn(min = 120.dp, max = 320.dp)
                        .background(MaterialTheme.colorScheme.surfaceContainerLowest, RoundedCornerShape(12.dp))
                        .padding(CognosSpacing.md),
                )
            }
            Spacer(Modifier.size(CognosSpacing.sm))
            Row(horizontalArrangement = Arrangement.spacedBy(CognosSpacing.sm)) {
                OutlinedTextField(
                    value = termLine,
                    onValueChange = { termLine = it },
                    placeholder = { Text("type command + Enter (e.g. uname -a)") },
                    singleLine = true,
                    modifier = Modifier.weight(1f),
                )
                Button(onClick = {
                    vm.sendPty(termLine + "\n")
                    termLine = ""
                }) { Text("Send") }
            }
        }

        // Processes
        SectionCard("Supervised processes") {
            if (state.loading && state.processes.isEmpty()) {
                LoadingState()
            } else if (state.processes.isEmpty()) {
                Text("No supervised processes.", style = MaterialTheme.typography.bodyMedium,
                    color = MaterialTheme.colorScheme.onSurfaceVariant)
            } else {
                state.processes.forEach { p ->
                    Row(modifier = Modifier.fillMaxWidth().padding(vertical = 4.dp), verticalAlignment = Alignment.CenterVertically) {
                        Column(modifier = Modifier.weight(1f)) {
                            Text("${p.name ?: ""} ", style = MaterialTheme.typography.bodyLarge)
                            Text("pid ${p.pid ?: "—"} · ${p.command ?: ""} · exit ${p.exit_code ?: "—"}",
                                style = MaterialTheme.typography.bodySmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant)
                        }
                        Text(p.status ?: "", style = MaterialTheme.typography.labelMedium,
                            color = if (p.status == "running") MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.onSurfaceVariant)
                    }
                }
            }
        }
    }
}

@Composable
private fun SectionCard(title: String, content: @Composable () -> Unit) {
    Card(
        shape = RoundedCornerShape(20.dp),
        colors = CardDefaults.cardColors(containerColor = MaterialTheme.colorScheme.surfaceContainerHigh),
        modifier = Modifier.fillMaxWidth(),
    ) {
        Column(modifier = Modifier.padding(CognosSpacing.xl)) {
            Text(title, style = MaterialTheme.typography.titleMedium)
            Spacer(Modifier.size(CognosSpacing.md))
            content()
        }
    }
}

@Composable
private fun Kv(k: String, v: String) {
    Row(modifier = Modifier.fillMaxWidth().padding(vertical = 2.dp)) {
        Text(k, style = MaterialTheme.typography.bodyMedium,
            color = MaterialTheme.colorScheme.onSurfaceVariant, modifier = Modifier.weight(0.4f))
        Text(v, style = MaterialTheme.typography.bodyMedium, modifier = Modifier.weight(0.6f))
    }
}

private fun readableBytes(bytes: Long): String {
    val units = listOf("B", "KiB", "MiB", "GiB", "TiB")
    var v = bytes.toDouble()
    var i = 0
    while (v >= 1024 && i < units.lastIndex) { v /= 1024; i++ }
    return "%.1f %s".format(v, units[i])
}
