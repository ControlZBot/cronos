package com.cognos.ui.onboarding

import android.Manifest
import android.content.pm.PackageManager
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.activity.compose.BackHandler
import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.slideInHorizontally
import androidx.compose.animation.slideOutHorizontally
import androidx.compose.animation.togetherWith
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.ime
import androidx.compose.foundation.layout.systemBars
import androidx.compose.foundation.layout.union
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.Mic
import androidx.compose.material.icons.outlined.Terminal
import androidx.compose.material3.Button
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.RadioButton
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp
import androidx.core.content.ContextCompat
import androidx.lifecycle.viewmodel.compose.viewModel
import com.cognos.CognosApp
import com.cognos.data.api.CatalogItem
import com.cognos.ui.components.AmbientBackdrop
import com.cognos.ui.components.CognosOrb
import com.cognos.ui.components.ContentCard
import com.cognos.ui.components.GlassStrength
import com.cognos.ui.components.OrbThemePicker
import com.cognos.ui.components.ProvideGlass
import com.cognos.ui.components.Segmented
import com.cognos.ui.components.glass
import com.cognos.ui.components.glassSource
import com.cognos.ui.components.rememberGlassState
import com.cognos.ui.theme.CognosColors
import com.cognos.ui.components.ModelCard
import com.cognos.ui.components.OrbPhase
import com.cognos.ui.profile.tonePresets
import com.cognos.ui.theme.CognosSpacing
import com.cognos.ui.theme.OrbThemeStore
import com.cognos.ui.theme.rememberReducedMotion
import java.io.File

private enum class ObStep(val title: String) {
    Welcome("Welcome"), Identity("Your assistant"), Brain("Pick a brain"),
    Voice("Voice (optional)"), Linux("Linux (optional)"),
    Permissions("Permissions"), Backup("Backup"), Finish("Finish"),
}

/**
 * First-run flow (gated) and setup re-entry (non-gated). Full-screen ambient backdrop, one glass
 * card per step, capsule progress dots, big blue Continue, quiet Skip/Back.
 * Detect-first: everything on screen comes from /onboarding/status,
 * /store/catalog, /hardware and /voice/status — nothing assumed.
 * Every step scrolls inside its card, so it stays usable at 200% font scale.
 */
@Composable
fun OnboardingScreen(
    gated: Boolean = true,
    onFinished: () -> Unit = {},
    modifier: Modifier = Modifier,
) {
    val vm: OnboardingViewModel = viewModel()
    val s by vm.state.collectAsState()
    var step by rememberSaveable { mutableStateOf(0) }
    val steps = ObStep.entries
    val reduced = rememberReducedMotion()
    val glass = rememberGlassState()
    val current = steps[step]

    LaunchedEffect(s.done) { if (s.done) onFinished() }
    // System back steps back through the flow (the gate itself cannot be dismissed).
    BackHandler(enabled = step > 0) { step-- }

    ProvideGlass(glass) {
        Box(modifier = modifier.fillMaxSize()) {
            Box(Modifier.fillMaxSize().glassSource(glass)) { AmbientBackdrop() }
            Column(
                modifier = Modifier
                    .fillMaxSize()
                    .windowInsetsPadding(WindowInsets.systemBars.union(WindowInsets.ime))
                    .padding(horizontal = 20.dp, vertical = 16.dp),
            ) {
                // Capsule progress dots (current step named for TalkBack).
                Row(
                    horizontalArrangement = Arrangement.spacedBy(6.dp, Alignment.CenterHorizontally),
                    verticalAlignment = Alignment.CenterVertically,
                    modifier = Modifier.fillMaxWidth().semantics {
                        contentDescription = "Step ${step + 1} of ${steps.size}: ${current.title}"
                    },
                ) {
                    steps.forEachIndexed { i, _ ->
                        Box(
                            Modifier
                                .height(8.dp)
                                .width(if (i == step) 24.dp else 8.dp)
                                .clip(CircleShape)
                                .background(
                                    when {
                                        i == step -> CognosColors.Accent
                                        i < step -> CognosColors.Accent.copy(alpha = 0.55f)
                                        else -> Color.White.copy(alpha = 0.18f)
                                    },
                                ),
                        )
                    }
                }
                Spacer(Modifier.height(20.dp))
                Text(
                    current.title,
                    style = MaterialTheme.typography.headlineSmall,
                    color = MaterialTheme.colorScheme.onSurface,
                    modifier = Modifier.padding(horizontal = 4.dp),
                )
                Spacer(Modifier.height(14.dp))
                // One glass card per step.
                Box(
                    modifier = Modifier
                        .weight(1f)
                        .fillMaxWidth()
                        .glass(RoundedCornerShape(28.dp), GlassStrength.Panel)
                        .padding(20.dp),
                ) {
                    AnimatedContent(
                        targetState = step,
                        transitionSpec = {
                            if (reduced) fadeIn(tween(0)) togetherWith fadeOut(tween(0))
                            else (slideInHorizontally { it / 4 } + fadeIn(tween(200))) togetherWith
                                (slideOutHorizontally { -it / 4 } + fadeOut(tween(120)))
                        },
                        label = "onboardingStep",
                    ) { i ->
                        when (steps[i]) {
                            ObStep.Welcome -> WelcomeStep(s, onRetry = { vm.detect() })
                            ObStep.Identity -> IdentityStep(s, vm)
                            ObStep.Brain -> BrainStep(s, vm)
                            ObStep.Voice -> VoiceStep(s, vm)
                            ObStep.Linux -> LinuxStep(s, vm)
                            ObStep.Permissions -> PermissionsStep(s)
                            ObStep.Backup -> BackupStep()
                            ObStep.Finish -> FinishStep(s, vm, onFinished)
                        }
                    }
                }
                Spacer(Modifier.height(12.dp))
                s.error?.let {
                    Text(
                        it,
                        style = MaterialTheme.typography.bodyMedium,
                        color = CognosColors.ErrorRed,
                        modifier = Modifier.padding(horizontal = 4.dp).semantics { liveRegion = LiveRegionMode.Polite },
                    )
                    Spacer(Modifier.height(8.dp))
                }
                if (current != ObStep.Finish) {
                    Button(
                        onClick = {
                            if (current == ObStep.Identity) vm.saveIdentity()
                            if (step < steps.lastIndex) step++
                        },
                        modifier = Modifier.fillMaxWidth().height(52.dp).semantics { contentDescription = "Continue" },
                        shape = RoundedCornerShape(26.dp),
                    ) { Text("Continue", style = MaterialTheme.typography.titleMedium) }
                }
                Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
                    if (step > 0) TextButton(onClick = { step-- }) { Text("Back") } else Spacer(Modifier.size(48.dp))
                    when (current) {
                        ObStep.Finish -> TextButton(
                            onClick = { vm.skipInstall() },
                            modifier = Modifier.semantics { contentDescription = "Skip installing for now" },
                        ) { Text("Skip for now", color = MaterialTheme.colorScheme.onSurfaceVariant) }
                        ObStep.Voice -> TextButton(onClick = { vm.setVoice("none"); step++ }) {
                            Text("Skip for now", color = MaterialTheme.colorScheme.onSurfaceVariant)
                        }
                        ObStep.Linux -> TextButton(onClick = { vm.setLinux(false); step++ }) {
                            Text("Skip for now", color = MaterialTheme.colorScheme.onSurfaceVariant)
                        }
                        else -> Spacer(Modifier.size(48.dp))
                    }
                }
            }
        }
    }
}

@Composable
private fun WelcomeStep(s: OnboardingUiState, onRetry: () -> Unit) {
    Column(
        modifier = Modifier.verticalScroll(rememberScrollState()),
        verticalArrangement = Arrangement.spacedBy(CognosSpacing.md),
    ) {
        CognosOrb(phase = OrbPhase.Idle, size = 72.dp, modifier = Modifier.align(Alignment.CenterHorizontally))
        if (s.detecting) {
            Text("Checking this phone…", style = MaterialTheme.typography.bodyLarge)
            CircularProgressIndicator()
        } else if (s.offline) {
            Text(
                "The daemon didn't answer yet. Onboarding works offline for choices — installs will queue when it reconnects.",
                style = MaterialTheme.typography.bodyMedium,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
            OutlinedButton(onClick = onRetry) { Text("Retry check") }
        } else {
            val st = s.status
            val readyLine = when {
                st?.loaded_model_id != null -> "We found a model already set up (${st.loaded_model_id}) — you're nearly done."
                (st?.installed_models?.size ?: 0) > 0 -> "We found ${st?.installed_models?.size} model(s) on this phone."
                (st?.env?.providers_configured ?: 0) > 0 -> "We found a cloud provider already configured."
                else -> "Let's pick your first model — small installs in a couple of minutes."
            }
            Text(readyLine, style = MaterialTheme.typography.bodyLarge)
            ContentCard {
                Column(
                    modifier = Modifier.fillMaxWidth(),
                    verticalArrangement = Arrangement.spacedBy(CognosSpacing.xs),
                ) {
                    val rows = listOf(
                        "Environment" to (st?.env?.kind ?: "?"),
                        "Runtime (llama.cpp)" to if (st?.env?.has_runtime == true) "ready" else "not installed yet",
                        "Models on device" to "${st?.installed_models?.size ?: 0}",
                        "Providers" to "${st?.env?.providers_configured ?: 0}",
                        "Voice (talk / speak)" to "${if (st?.voice_stt_ready == true) "talk ✓" else "talk —"} · ${if (st?.voice_tts_ready == true) "speak ✓" else "speak —"}",
                        "Local Linux" to if (st?.linux_installed == true) "installed" else "not installed",
                        "RAM (est. class)" to (s.hardware?.device_class ?: "unknown"),
                    )
                    rows.forEach { (k, v) ->
                        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
                            Text(k, style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
                            Text(v, style = MaterialTheme.typography.bodyMedium)
                        }
                    }
                }
            }
            Text(
                "Everything stays on this phone unless you add a cloud provider yourself. You can change all of this later in Settings.",
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
        }
    }
}
@Composable
private fun IdentityStep(s: OnboardingUiState, vm: OnboardingViewModel) {
    val ctx = LocalContext.current
    var instructions by remember(s.tone) { mutableStateOf(s.instructions) }
    Column(
        modifier = Modifier.verticalScroll(rememberScrollState()),
        verticalArrangement = Arrangement.spacedBy(CognosSpacing.md),
    ) {
        OutlinedTextField(
            value = s.name,
            onValueChange = { vm.setName(it) },
            label = { Text("Assistant name (blank = cognos)") },
            singleLine = true,
            shape = RoundedCornerShape(14.dp),
            modifier = Modifier.fillMaxWidth().semantics { contentDescription = "Assistant name" },
        )
        Text("Tone", style = MaterialTheme.typography.titleSmall)
        Segmented(
            options = tonePresets.map { it.first to it.first.replaceFirstChar { c -> c.titlecase() } },
            selected = s.tone.ifBlank { null },
            enabled = true,
            onSelect = { id ->
                val snippet = tonePresets.first { it.first == id }.second
                vm.setTone(id); instructions = snippet; vm.setInstructions(snippet)
            },
        )
        if (s.tone.isNotBlank()) {
            TextButton(onClick = { vm.setTone(""); instructions = ""; vm.setInstructions("") }) { Text("Clear preset") }
        }
        OutlinedTextField(
            value = instructions,
            onValueChange = { instructions = it; vm.setInstructions(it) },
            label = { Text("Custom instructions (optional)") },
            minLines = 3,
            shape = RoundedCornerShape(14.dp),
            modifier = Modifier.fillMaxWidth(),
        )
        Text("Orb theme", style = MaterialTheme.typography.titleSmall)
        OrbThemePicker(
            selectedId = s.orbThemeId,
            onPick = { theme ->
                vm.setTheme(theme.id)
                OrbThemeStore.select(ctx, theme.id) { id ->
                    ((ctx.applicationContext as? CognosApp)?.graph ?: com.cognos.AppGraph(ctx.applicationContext)).api.putSettings(
                        mapOf("orb_theme_v1" to id),
                    )
                }
            },
        )
        Text(
            "Name, tone and instructions are packed into every chat below the grounding rules — the honesty contract always wins.",
            style = MaterialTheme.typography.bodySmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
    }
}

@Composable
private fun BrainStep(s: OnboardingUiState, vm: OnboardingViewModel) {
    val ctx = LocalContext.current
    val ramMb = s.hardware?.ram_total_mb
    var showAll by remember { mutableStateOf(false) }
    val models = s.catalog.filter { it.kind == "model" }
    fun byParams(vararg want: String) = models.firstOrNull { m ->
        want.any { (m.params ?: "").equals(it, ignoreCase = true) }
    }
    val small = remember(models) { byParams("1B", "1.5B", "0.5B") }
    val medium = remember(models) { byParams("3B", "4B") }
    val big = remember(models) { byParams("7B", "8B") }
    val ggufLauncher = rememberLauncherForActivityResult(ActivityResultContracts.OpenDocument()) { uri ->
        if (uri != null) {
            val name = uri.lastPathSegment?.substringAfterLast('/') ?: "model.gguf"
            val dest = File(ctx.cacheDir, name)
            runCatching {
                ctx.contentResolver.openInputStream(uri)?.use { input ->
                    dest.outputStream().use { input.copyTo(it) }
                }
                vm.importOwnModel(dest, name)
            }.onFailure { e -> vm.setModel(null) }
        }
    }
    Column(
        modifier = Modifier.verticalScroll(rememberScrollState()),
        verticalArrangement = Arrangement.spacedBy(CognosSpacing.md),
    ) {
        Text(
            "Run on this phone, or connect a cloud provider in the next screen of Vault. Small is fastest; Big is sharpest and slowest.",
            style = MaterialTheme.typography.bodyMedium,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        listOf(
            "Small · ~1B" to small,
            "Medium · ~3–4B" to medium,
            "Big · ~7–8B" to big,
        ).forEach { (label, item) ->
            if (item != null) {
                Column(verticalArrangement = Arrangement.spacedBy(CognosSpacing.xs)) {
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        RadioButton(selected = s.modelId == item.id, onClick = { vm.setModel(item.id) })
                        Text(label, style = MaterialTheme.typography.titleSmall,
                            modifier = Modifier.semantics { contentDescription = "Choose $label" })
                    }
                    ModelCard(item = item, ramTotalMb = ramMb)
                }
            }
        }
        s.customModelNote?.let {
            Text(it, style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.primary)
        }
        OutlinedButton(
            onClick = { ggufChecker(ctx) { ggufLauncher.launch(arrayOf("*/*")) } },
            modifier = Modifier.fillMaxWidth().semantics { contentDescription = "Use your own model file" },
        ) { Text("Use your own model file (.gguf)") }
        Text(
            "Your file — abliterated, fine-tuned, anything GGUF — is copied into cognos storage and loaded like any other model. Its checksum is yours; we don't claim upstream verification.",
            style = MaterialTheme.typography.bodySmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        TextButton(onClick = { showAll = !showAll }) {
            Text(if (showAll) "Fewer models" else "All catalog models + installed")
        }
        if (showAll) {
            models.forEach { item ->
                Column(verticalArrangement = Arrangement.spacedBy(CognosSpacing.xs)) {
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        RadioButton(selected = s.modelId == item.id, onClick = { vm.setModel(item.id) })
                        Text(item.name ?: item.id, style = MaterialTheme.typography.bodyMedium)
                    }
                    ModelCard(item = item, ramTotalMb = ramMb)
                }
            }
        }
        if (s.offline) {
            Text(
                "You're offline — choices are saved; downloads start when you reconnect (Vault → Downloads → Resume).",
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.error,
            )
        }
    }
}

private fun ggufChecker(ctx: android.content.Context, then: () -> Unit) {
    // No permission needed: SAF grants per-file access. Hook kept so the
    // picker launch stays in one place.
    then()
}
@Composable
private fun VoiceStep(s: OnboardingUiState, vm: OnboardingViewModel) {
    Column(
        modifier = Modifier.verticalScroll(rememberScrollState()),
        verticalArrangement = Arrangement.spacedBy(CognosSpacing.md),
    ) {
        Text(
            "Optional. “None” is a perfectly good answer — you can add voice anytime in Vault.",
            style = MaterialTheme.typography.bodyMedium,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        VoiceRow(
            title = "Talk to cognos (speech → text)",
            body = "whisper.cpp · tiny is fast (39 MB), base is better (142 MB). Runs locally.",
            selected = s.voiceChoice == "stt" || s.voiceChoice == "both",
            ready = s.status?.voice_stt_ready == true,
            onToggle = { on ->
                vm.setVoice(when { on && s.voiceChoice == "tts" -> "both"; on -> "stt"; s.voiceChoice == "both" -> "tts"; else -> "none" })
            },
        )
        if (s.voiceChoice == "stt" || s.voiceChoice == "both") {
            Row(horizontalArrangement = Arrangement.spacedBy(CognosSpacing.sm)) {
                listOf("tiny" to "Tiny · fast", "base" to "Base · better").forEach { (id, label) ->
                    OutlinedButton(onClick = { vm.setWhisperSize(id) }) {
                        Text(if (s.whisperSize == id) "✓ $label" else label)
                    }
                }
            }
        }
        VoiceRow(
            title = "cognos speaks back (text → speech)",
            body = "piper · en_US-lessac-medium (~60 MB). Turn-by-turn, never always-on.",
            selected = s.voiceChoice == "tts" || s.voiceChoice == "both",
            ready = s.status?.voice_tts_ready == true,
            onToggle = { on ->
                vm.setVoice(when { on && s.voiceChoice == "stt" -> "both"; on -> "tts"; s.voiceChoice == "both" -> "stt"; else -> "none" })
            },
        )
        Row(verticalAlignment = Alignment.CenterVertically) {
            RadioButton(selected = s.voiceChoice == "none", onClick = { vm.setVoice("none") })
            Text("None — type only", modifier = Modifier.padding(start = CognosSpacing.sm))
        }
        s.voice?.detail?.let {
            Text(it, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
    }
}

@Composable
private fun VoiceRow(title: String, body: String, selected: Boolean, ready: Boolean, onToggle: (Boolean) -> Unit) {
    ContentCard {
        Row(
            modifier = Modifier.fillMaxWidth().clickable { onToggle(!selected) }
                .semantics { contentDescription = "$title. ${if (selected) "On" else "Off"}${if (ready) ". Already installed." else ""}" },
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Icon(Icons.Outlined.Mic, contentDescription = null, tint = MaterialTheme.colorScheme.primary)
            Column(modifier = Modifier.weight(1f).padding(horizontal = CognosSpacing.md)) {
                Text(title, style = MaterialTheme.typography.titleSmall)
                Text(body, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                if (ready) Text("Already installed ✓", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.primary)
            }
            androidx.compose.material3.Switch(checked = selected, onCheckedChange = onToggle)
        }
    }
}

@Composable
private fun LinuxStep(s: OnboardingUiState, vm: OnboardingViewModel) {
    Column(
        modifier = Modifier.verticalScroll(rememberScrollState()),
        verticalArrangement = Arrangement.spacedBy(CognosSpacing.md),
    ) {
        ContentCard {
            Row(
                modifier = Modifier.fillMaxWidth().clickable { vm.setLinux(!s.linux) }
                    .semantics { contentDescription = "Install local Linux" },
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Icon(Icons.Outlined.Terminal, contentDescription = null, tint = MaterialTheme.colorScheme.primary)
                Column(modifier = Modifier.weight(1f).padding(horizontal = CognosSpacing.md)) {
                    Text("Local Linux (Alpine)", style = MaterialTheme.typography.titleSmall)
                    Text(
                        "A real shell + tools inside cognos (proot). The assistant can run builds and scripts there; its files become part of backups.",
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                    if (s.linuxInstalled == true) {
                        Text("Already installed ✓", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.primary)
                    }
                }
                androidx.compose.material3.Switch(checked = s.linux, onCheckedChange = { vm.setLinux(it) })
            }
        }
        Text(
            "Skip — add it later in the Linux deck. proot notes: /proc is partial (don't trust ps inside), sessions persist vars+cwd but aren't interactive PTYs — all labelled honestly in the deck.",
            style = MaterialTheme.typography.bodySmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
    }
}

@Composable
private fun PermissionsStep(s: OnboardingUiState) {
    val ctx = LocalContext.current
    val needsMic = (s.voiceChoice == "stt" || s.voiceChoice == "both") &&
        ContextCompat.checkSelfPermission(ctx, Manifest.permission.RECORD_AUDIO) != PackageManager.PERMISSION_GRANTED
    val micLauncher = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { }
    var denied by remember { mutableStateOf(false) }
    Column(
        modifier = Modifier.verticalScroll(rememberScrollState()),
        verticalArrangement = Arrangement.spacedBy(CognosSpacing.md),
    ) {
        Text(
            "Only what you chose needs anything. No storage permission is ever requested — files come through the system picker, one by one.",
            style = MaterialTheme.typography.bodyMedium,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        if (needsMic) {
            ContentCard {
                Column(modifier = Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(CognosSpacing.sm)) {
                    Text("Microphone — for talking to cognos", style = MaterialTheme.typography.titleSmall)
                    Text("Used only while you record a voice note or talk turn. Never always-on.", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                    Button(onClick = { micLauncher.launch(Manifest.permission.RECORD_AUDIO) }) { Text("Allow microphone") }
                    if (denied) Text("Denied — typed chat still works fully.", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error)
                }
            }
        } else {
            Text("✓ Nothing needed for your choices.", style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.primary)
        }
        Text(
            "Calendar, contacts and notifications are optional bridge grants later in Vault — signals report as unknown without them, never faked.",
            style = MaterialTheme.typography.bodySmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
    }
}

@Composable
private fun BackupStep() {
    Column(
        modifier = Modifier.verticalScroll(rememberScrollState()),
        verticalArrangement = Arrangement.spacedBy(CognosSpacing.md),
    ) {
        Text(
            "Your memories live only on this phone — no account, no cloud. A backup zip (chats, facts, files, Linux workspace) moves everything to a new phone.",
            style = MaterialTheme.typography.bodyLarge,
        )
        Text(
            "Make the first one anytime in Settings → Data → Create backup. Model weights aren't included (they re-download).",
            style = MaterialTheme.typography.bodyMedium,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
    }
}

@Composable
private fun FinishStep(s: OnboardingUiState, vm: OnboardingViewModel, onFinished: () -> Unit) {
    Column(
        modifier = Modifier.verticalScroll(rememberScrollState()),
        verticalArrangement = Arrangement.spacedBy(CognosSpacing.md),
    ) {
        val modelLine = s.customModelNote ?: s.modelId ?: "default model"
        val summary = listOf(
            "Assistant" to (s.name.ifBlank { "cognos" }),
            "Model" to modelLine,
            "Voice" to when (s.voiceChoice) {
                "stt" -> "talk to cognos"; "tts" -> "cognos speaks"; "both" -> "talk + speak"; else -> "type only"
            },
            "Linux" to if (s.linux) "install Alpine" else "later",
        )
        ContentCard {
            Column(modifier = Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(CognosSpacing.xs)) {
                summary.forEach { (k, v) ->
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
                        Text(k, color = MaterialTheme.colorScheme.onSurfaceVariant, style = MaterialTheme.typography.bodyMedium)
                        Text(v, style = MaterialTheme.typography.bodyMedium)
                    }
                }
            }
        }
        if (s.installErrors.isNotEmpty()) {
            s.installErrors.forEach {
                Text(it, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error)
            }
        }
        if (s.installing) {
            Text("Installing…", style = MaterialTheme.typography.titleSmall)
            if (s.jobs.isEmpty()) {
                CircularProgressIndicator()
                Text("Starting downloads…", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            } else {
                s.jobs.take(6).forEach { job ->
                    val total = (job.total ?: 0).toFloat().coerceAtLeast(1f)
                    val pct = ((job.bytes_done ?: 0).toFloat() / total).coerceIn(0f, 1f)
                    Column(verticalArrangement = Arrangement.spacedBy(CognosSpacing.xs)) {
                        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
                            Text(job.item_id ?: job.id, style = MaterialTheme.typography.bodyMedium)
                            Text(job.status ?: "", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.primary)
                        }
                        LinearProgressIndicator(progress = { pct }, modifier = Modifier.fillMaxWidth())
                        job.error?.let {
                            Text(it, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error)
                        }
                    }
                }
            }
        } else if (s.done) {
            Text(
                "You're all set — ${s.name.ifBlank { "cognos" }} is ready. Try: “bring up that file I sent you”, or just ask anything.",
                style = MaterialTheme.typography.bodyLarge,
            )
            Button(onClick = onFinished, modifier = Modifier.fillMaxWidth()) { Text("Open chat") }
        } else {
            Button(
                onClick = { vm.startInstall() },
                modifier = Modifier.fillMaxWidth().semantics { contentDescription = "Install and finish setup" },
            ) { Text("Install & finish") }
            Text(
                "Downloads run in the background with progress here; you can also skip and finish from Vault.",
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
        }
    }
}

/** First-run gate overlay: renders the flow until completion is recorded. */
@Composable
fun OnboardingGateOverlay(onFinished: () -> Unit = {}) {
    val ctx = LocalContext.current
    var show by remember { mutableStateOf<Boolean?>(null) }
    LaunchedEffect(Unit) {
        show = !OnboardingGate.seenLocally(ctx)
    }
    if (show == true) {
        OnboardingScreen(gated = true, onFinished = {
            OnboardingGate.markSeen(ctx)
            show = false
            onFinished()
        })
    }
}
