package com.cognos.ui.profile

import android.app.Application
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp
import androidx.lifecycle.AndroidViewModel
import androidx.lifecycle.viewModelScope
import androidx.lifecycle.viewmodel.compose.viewModel
import com.cognos.CognosApp
import com.cognos.data.api.Profile
import com.cognos.ui.components.CognosOrb
import com.cognos.ui.components.EmptyState
import com.cognos.ui.components.ErrorState
import com.cognos.ui.components.LoadingState
import com.cognos.ui.components.OrbPhase
import com.cognos.ui.theme.CognosSpacing
import com.cognos.ui.theme.GlassSurface
import com.cognos.ui.theme.OrbTheme
import com.cognos.ui.theme.OrbThemeStore
import com.cognos.ui.theme.OrbThemes
import com.cognos.ui.theme.SmoothShape
import com.cognos.ui.theme.rememberReducedMotion
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch

/** Tone preset ids — mirror the daemon's TonePresets snippets verbatim. */
val tonePresets = listOf(
    "precise" to "Be precise and concise. Prefer facts, numbers, and short sentences over prose.",
    "warm" to "Be warm and encouraging. Acknowledge effort, explain gently, keep answers human.",
    "terse" to "Be terse. Shortest correct answer wins; no preamble, no recap unless asked.",
    "playful" to "Be playful where it fits. Light humour is welcome; accuracy always wins over jokes.",
)

data class ProfileUiState(
    val loading: Boolean = true,
    val error: String? = null,
    val name: String = "",
    val tone: String = "",
    val instructions: String = "",
    val voiceDetail: String? = null,
    val saving: Boolean = false,
    val savedMsg: String? = null,
    val corePreview: List<Pair<String, String>> = emptyList(),
)

/**
 * Profile = who you are to cognos + how cognos talks (ChatGPT's
 * Personalization split, kept separate from technical Settings).
 * Name/tone/instructions persist server-side (profile_v1) and are
 * packed into every chat below the grounding persona. Orb themes are
 * identity too — picked here, restyling every orb instantly.
 */
class ProfileViewModel(application: Application) : AndroidViewModel(application) {
    private val graph = (application as? CognosApp)?.graph ?: com.cognos.AppGraph(application)
    private val _state = MutableStateFlow(ProfileUiState())
    val state: StateFlow<ProfileUiState> = _state.asStateFlow()

    init { refresh() }

    fun refresh() {
        viewModelScope.launch {
            _state.update { it.copy(loading = true, error = null) }
            val prof = runCatching { graph.api.profile() }.getOrNull()
            if (prof == null) {
                _state.update { it.copy(loading = false, error = "Profile unavailable — is the daemon running?") }
                return@launch
            }
            val voice = runCatching { graph.api.voiceStatus() }.getOrNull()
            val cores = runCatching { graph.api.coreBlocks() }.getOrNull()
            _state.update {
                it.copy(
                    loading = false,
                    name = prof.assistant_name,
                    tone = prof.tone,
                    instructions = prof.instructions,
                    voiceDetail = voice?.detail?.takeIf { d -> d.isNotBlank() }
                        ?: voice?.let { v ->
                            buildString {
                                if (v.whisper_available == true) append("Speech-to-text ready. ")
                                if (v.piper_available == true) append("Text-to-speech ready.")
                            }.trim().ifBlank { null }
                        },
                    corePreview = cores?.blocks?.map { b -> (b.title ?: b.name ?: "Block") to (b.text ?: "") } ?: emptyList(),
                )
            }
        }
    }

    fun setName(v: String) = _state.update { it.copy(name = v.take(40), savedMsg = null) }
    fun setTone(id: String) {
        val snippet = tonePresets.firstOrNull { it.first == id }?.second ?: ""
        _state.update { s ->
            s.copy(
                tone = if (s.tone == id) "" else id,
                instructions = if (s.tone == id) s.instructions else snippet,
                savedMsg = null,
            )
        }
    }

    fun setInstructions(v: String) = _state.update { it.copy(instructions = v.take(2000), savedMsg = null) }

    fun save() {
        val s = _state.value
        viewModelScope.launch {
            _state.update { it.copy(saving = true, savedMsg = null) }
            runCatching {
                graph.api.saveProfile(
                    Profile(
                        assistant_name = s.name.trim(),
                        tone = s.tone,
                        instructions = s.instructions.trim(),
                    ),
                )
            }.onSuccess { saved ->
                _state.update {
                    it.copy(
                        saving = false,
                        name = saved.assistant_name,
                        tone = saved.tone,
                        instructions = saved.instructions,
                        savedMsg = "Saved. Cognos will use ${saved.assistant_name.ifBlank { "its default name" }} from your next message.",
                    )
                }
            }.onFailure { e ->
                _state.update { it.copy(saving = false, savedMsg = "Save failed: ${e.message}") }
            }
        }
    }
}

@Composable
fun ProfileScreen(
    onOpenMemories: () -> Unit = {},
    onOpenSettings: () -> Unit = {},
    modifier: Modifier = Modifier,
) {
    val vm: ProfileViewModel = viewModel()
    val state by vm.state.collectAsState()
    val context = LocalContext.current
    val reduced = rememberReducedMotion()
    val currentTheme = OrbThemeStore.theme

    Column(
        modifier = modifier.fillMaxSize().verticalScroll(rememberScrollState())
            .padding(horizontal = CognosSpacing.lg, vertical = CognosSpacing.md),
        verticalArrangement = Arrangement.spacedBy(CognosSpacing.md),
    ) {
        Text("Profile", style = MaterialTheme.typography.titleMedium, color = MaterialTheme.colorScheme.onSurface)
        Text(
            "How cognos talks, and what it calls itself. Everything here is stored on your daemon and packed into chats below its grounding rules.",
            style = MaterialTheme.typography.bodySmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )

        when {
            state.loading -> LoadingState(modifier = Modifier.fillMaxWidth())
            state.error != null -> ErrorState(
                title = "Profile unavailable",
                message = state.error ?: "",
                onRetry = { vm.refresh() },
                modifier = Modifier.fillMaxWidth(),
            )
            else -> {
                // Assistant card: live orb preview under the chosen theme.
                GlassSurface(shape = SmoothShape(24f), alpha = 0.97f, modifier = Modifier.fillMaxWidth()) {
                    Column(
                        modifier = Modifier.padding(CognosSpacing.lg),
                        horizontalAlignment = Alignment.CenterHorizontally,
                        verticalArrangement = Arrangement.spacedBy(CognosSpacing.sm),
                    ) {
                        Box(contentAlignment = Alignment.Center) {
                            androidx.compose.runtime.CompositionLocalProvider(
                                com.cognos.ui.theme.LocalOrbTheme provides currentTheme,
                            ) {
                                CognosOrb(
                                    phase = OrbPhase.Thinking,
                                    size = 88.dp,
                                    staticMode = reduced,
                                    contentDescriptionOverride = "Cognos orb preview",
                                )
                            }
                        }
                        Text(
                            state.name.trim().ifBlank { "cognos" },
                            style = MaterialTheme.typography.titleMedium,
                            color = MaterialTheme.colorScheme.onSurface,
                        )
                        Text(
                            "Live preview — ${currentTheme.name} theme",
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                    }
                }

                OutlinedTextField(
                    value = state.name,
                    onValueChange = { vm.setName(it) },
                    label = { Text("Assistant name") },
                    placeholder = { Text("cognos") },
                    singleLine = true,
                    shape = SmoothShape(20f),
                    modifier = Modifier.fillMaxWidth().semantics { contentDescription = "Assistant name" },
                )
                Text(
                    "Empty uses “cognos”. ${state.name.length}/40",
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )

                Text("Tone", style = MaterialTheme.typography.titleSmall, color = MaterialTheme.colorScheme.onSurface)
                Row(
                    modifier = Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()),
                    horizontalArrangement = Arrangement.spacedBy(CognosSpacing.sm),
                ) {
                    tonePresets.forEach { (id, _) ->
                        val selected = state.tone == id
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
                                .clickable { vm.setTone(id) }
                                .padding(horizontal = CognosSpacing.md, vertical = CognosSpacing.sm)
                                .semantics { contentDescription = "Tone $id" + if (selected) ", selected" else "" },
                        ) {
                            Text(
                                id.replaceFirstChar { it.titlecase() },
                                style = MaterialTheme.typography.labelLarge,
                                color = if (selected) MaterialTheme.colorScheme.onPrimaryContainer else MaterialTheme.colorScheme.onSurface,
                            )
                        }
                    }
                }
                Text(
                    "Presets fill the instructions field below verbatim — edit freely, nothing is hidden.",
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )

                OutlinedTextField(
                    value = state.instructions,
                    onValueChange = { vm.setInstructions(it) },
                    label = { Text("Custom instructions") },
                    placeholder = { Text("e.g. Always answer in under 3 sentences unless I ask for detail.") },
                    shape = SmoothShape(20f),
                    modifier = Modifier.fillMaxWidth().heightInMin(96.dp)
                        .semantics { contentDescription = "Custom instructions" },
                )
                Text(
                    "${state.instructions.length}/2000 characters. Followed unless they conflict with accuracy or grounding.",
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )

                Row(horizontalArrangement = Arrangement.spacedBy(CognosSpacing.sm)) {
                    Button(onClick = { vm.save() }, enabled = !state.saving) {
                        Text(if (state.saving) "Saving…" else "Save profile")
                    }
                    TextButton(onClick = { vm.refresh() }) { Text("Reload") }
                }
                state.savedMsg?.let { msg ->
                    Text(
                        msg,
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                        modifier = Modifier.semantics { contentDescription = msg },
                    )
                }

                // Orb themes: identity, picked here and applied everywhere.
                Text("Orb theme", style = MaterialTheme.typography.titleSmall, color = MaterialTheme.colorScheme.onSurface)
                Text(
                    "Restyles every orb — header, chat, talk and the floating assistant. Offline stays grey in all of them.",
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
                Row(
                    modifier = Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()),
                    horizontalArrangement = Arrangement.spacedBy(CognosSpacing.md),
                ) {
                    OrbThemes.ALL.forEach { theme ->
                        ThemeSwatch(
                            theme = theme,
                            selected = theme.id == currentTheme.id,
                            reducedMotion = reduced,
                            onPick = {
                                OrbThemeStore.select(context, theme.id) { id ->
                                    ((context.applicationContext as? CognosApp)?.graph ?: com.cognos.AppGraph(context.applicationContext)).api.putSettings(
                                        mapOf("orb_theme_v1" to id),
                                    )
                                }
                            },
                        )
                    }
                }

                // About you: preview of pinned blocks (edited in Memories).
                Text("About you", style = MaterialTheme.typography.titleSmall, color = MaterialTheme.colorScheme.onSurface)
                if (state.corePreview.isEmpty()) {
                    EmptyState(
                        title = "Nothing pinned yet",
                        message = "Memories → Pinned holds who you are, your project and current intent.",
                        modifier = Modifier.fillMaxWidth(),
                    )
                } else {
                    state.corePreview.forEach { (title, text) ->
                        GlassSurface(shape = SmoothShape(20f), alpha = 0.97f, modifier = Modifier.fillMaxWidth()) {
                            Column(modifier = Modifier.padding(CognosSpacing.md)) {
                                Text(title, style = MaterialTheme.typography.labelLarge, color = MaterialTheme.colorScheme.onSurface)
                                Text(
                                    text.ifBlank { "—" },
                                    style = MaterialTheme.typography.bodySmall,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                                    maxLines = 3,
                                )
                            }
                        }
                    }
                }
                TextButton(onClick = onOpenMemories) { Text("Edit pinned memory →") }

                state.voiceDetail?.let { detail ->
                    Text("Voice: $detail", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
                TextButton(onClick = onOpenSettings) { Text("System settings →") }
            }
        }
    }
}

@Composable
private fun ThemeSwatch(theme: OrbTheme, selected: Boolean, reducedMotion: Boolean, onPick: () -> Unit) {
    Column(horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(CognosSpacing.xs)) {
        Box(
            modifier = Modifier
                .size(56.dp)
                .clip(CircleShape)
                .border(
                    if (selected) 2.dp else 1.dp,
                    if (selected) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.outlineVariant,
                    CircleShape,
                )
                .clickable { onPick() }
                .semantics { contentDescription = "${theme.name} theme" + if (selected) ", selected" else "" },
            contentAlignment = Alignment.Center,
        ) {
            androidx.compose.runtime.CompositionLocalProvider(com.cognos.ui.theme.LocalOrbTheme provides theme) {
                CognosOrb(
                    phase = OrbPhase.Idle,
                    size = 44.dp,
                    staticMode = true, // swatches are stills; the big preview animates
                    contentDescriptionOverride = "${theme.name} orb preview",
                )
            }
        }
        Text(
            theme.name,
            style = MaterialTheme.typography.labelSmall,
            color = if (selected) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.onSurfaceVariant,
        )
    }
}

private fun Modifier.heightInMin(min: androidx.compose.ui.unit.Dp): Modifier =
    this.then(androidx.compose.foundation.layout.heightIn(min = min))
