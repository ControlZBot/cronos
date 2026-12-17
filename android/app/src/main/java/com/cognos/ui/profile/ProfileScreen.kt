package com.cognos.ui.profile

import android.app.Application
import androidx.activity.compose.BackHandler
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.asPaddingValues
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.ime
import androidx.compose.foundation.layout.navigationBars
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.union
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.PushPin
import androidx.compose.material.icons.outlined.Settings
import androidx.compose.material3.Button
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TextField
import androidx.compose.material3.TextFieldDefaults
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.AndroidViewModel
import androidx.lifecycle.viewModelScope
import androidx.lifecycle.viewmodel.compose.viewModel
import com.cognos.CognosApp
import com.cognos.data.api.Profile
import com.cognos.ui.components.AmbientBackdrop
import com.cognos.ui.components.CognosOrb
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
import com.cognos.ui.components.NavRow
import com.cognos.ui.components.OrbPhase
import com.cognos.ui.components.OrbThemePicker
import com.cognos.ui.components.ProvideGlass
import com.cognos.ui.components.RowDivider
import com.cognos.ui.components.SectionLabel
import com.cognos.ui.components.Segmented
import com.cognos.ui.components.GlassStrength
import com.cognos.ui.components.glass
import com.cognos.ui.components.glassSource
import com.cognos.ui.components.rememberGlassState
import com.cognos.ui.theme.CognosColors
import com.cognos.ui.theme.LocalOrbTheme
import com.cognos.ui.theme.OrbThemeStore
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
    /** Last loaded/saved server values — the baseline for the dirty state. */
    val savedName: String = "",
    val savedTone: String = "",
    val savedInstructions: String = "",
) {
    val dirty: Boolean
        get() = name.trim() != savedName.trim() || tone != savedTone || instructions.trim() != savedInstructions.trim()
}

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
                    savedName = prof.assistant_name,
                    savedTone = prof.tone,
                    savedInstructions = prof.instructions,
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
    /**
     * Picking a preset fills the instructions with its snippet — but only when the field is empty or
     * still holds a preset snippet. Custom text is never overwritten silently (it is kept and a toast says so).
     */
    fun setTone(id: String) {
        val snippet = tonePresets.firstOrNull { it.first == id }?.second ?: ""
        _state.update { s ->
            val replaceable = s.instructions.isBlank() || tonePresets.any { it.second == s.instructions.trim() }
            val clearing = s.tone == id
            s.copy(
                tone = if (clearing) "" else id,
                instructions = when {
                    clearing -> if (replaceable) "" else s.instructions
                    replaceable -> snippet
                    else -> s.instructions
                },
                savedMsg = if (!clearing && !replaceable) "Tone set. Your custom instructions were kept." else null,
            )
        }
    }

    fun revert() = _state.update {
        it.copy(name = it.savedName, tone = it.savedTone, instructions = it.savedInstructions, savedMsg = null)
    }

    fun clearMsg() = _state.update { it.copy(savedMsg = null) }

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
                        savedName = saved.assistant_name,
                        savedTone = saved.tone,
                        savedInstructions = saved.instructions,
                        savedMsg = "Saved. Cognos will use ${saved.assistant_name.ifBlank { "its default name" }} from your next message.",
                    )
                }
            }.onFailure { e ->
                _state.update { it.copy(saving = false, savedMsg = "Save failed: ${e.message}") }
            }
        }
    }
}

/**
 * Profile (route `profile`): edge-to-edge. Header = big live orb + editable assistant name; Tone as a
 * segmented control; custom instructions as a counted card; orb theme picker; pinned "About you"
 * preview. Explicit dirty state: a floating glass Revert / Save pill appears only when something
 * changed, IME Done saves the name, and leaving with unsaved edits asks first.
 */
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
    val glass = rememberGlassState()
    val topInset = LocalContentTopInset.current
    val shellBack = LocalShellBack.current
    val navBottom = WindowInsets.navigationBars.asPaddingValues().calculateBottomPadding()

    var confirmDiscard by remember { mutableStateOf(false) }
    val dirty = state.dirty && !state.loading && state.error == null

    // Back arrow + system back ask before dropping unsaved edits.
    SideEffect { shellBack.handler = if (dirty) ({ confirmDiscard = true; true }) else null }
    DisposableEffect(Unit) { onDispose { shellBack.handler = null } }
    BackHandler(enabled = dirty) { confirmDiscard = true }

    ProvideGlass(glass) {
        Box(modifier = modifier.fillMaxSize()) {
            Box(modifier = Modifier.fillMaxSize().glassSource(glass)) {
                AmbientBackdrop()
                when {
                    state.loading -> LoadingState(modifier = Modifier.padding(top = topInset))
                    state.error != null -> ErrorState(
                        title = "Profile unavailable",
                        message = state.error ?: "",
                        onRetry = { vm.refresh() },
                        modifier = Modifier.padding(top = topInset),
                    )
                    else -> Column(
                        modifier = Modifier
                            .fillMaxSize()
                            .verticalScroll(rememberScrollState())
                            .windowInsetsPadding(WindowInsets.ime)
                            .padding(
                                start = 16.dp, end = 16.dp, top = topInset + 8.dp,
                                bottom = navBottom + (if (dirty) 88.dp else 28.dp),
                            ),
                        verticalArrangement = Arrangement.spacedBy(14.dp),
                    ) {
                        // Header: live orb + name.
                        ContentCard {
                            Column(
                                modifier = Modifier.fillMaxWidth(),
                                horizontalAlignment = Alignment.CenterHorizontally,
                                verticalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                CompositionLocalProvider(LocalOrbTheme provides currentTheme) {
                                    CognosOrb(
                                        phase = OrbPhase.Thinking,
                                        size = 96.dp,
                                        staticMode = reduced,
                                        contentDescriptionOverride = "${currentTheme.name} orb preview",
                                    )
                                }
                                TextField(
                                    value = state.name,
                                    onValueChange = { vm.setName(it) },
                                    singleLine = true,
                                    placeholder = { Text("Cronos", modifier = Modifier.fillMaxWidth(), textAlign = TextAlign.Center) },
                                    textStyle = MaterialTheme.typography.titleLarge.merge(TextStyle(textAlign = TextAlign.Center)),
                                    keyboardOptions = KeyboardOptions(imeAction = ImeAction.Done),
                                    colors = fieldColors(),
                                    shape = RoundedCornerShape(14.dp),
                                    modifier = Modifier.fillMaxWidth().semantics { contentDescription = "Assistant name" },
                                )
                                Text(
                                    "Assistant name · empty uses “cognos” · ${state.name.length}/40",
                                    style = MaterialTheme.typography.bodySmall,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                                )
                            }
                        }

                        SectionLabel("Tone")
                        Segmented(
                            options = tonePresets.map { it.first to it.first.replaceFirstChar { c -> c.titlecase() } },
                            selected = state.tone.ifBlank { null },
                            enabled = true,
                            onSelect = { vm.setTone(it) },
                        )
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            Text(
                                if (state.tone.isBlank()) "No preset — your own instructions only."
                                else "Preset fills the instructions below; edit freely.",
                                style = MaterialTheme.typography.bodySmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                                modifier = Modifier.weight(1f),
                            )
                            if (state.tone.isNotBlank()) TextButton(onClick = { vm.setTone(state.tone) }) { Text("Clear") }
                        }

                        SectionLabel("Custom instructions")
                        ContentCard {
                            Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                                TextField(
                                    value = state.instructions,
                                    onValueChange = { vm.setInstructions(it) },
                                    placeholder = { Text("e.g. Always answer in under 3 sentences unless I ask for detail.") },
                                    minLines = 5,
                                    colors = fieldColors(),
                                    shape = RoundedCornerShape(14.dp),
                                    modifier = Modifier.fillMaxWidth().semantics { contentDescription = "Custom instructions" },
                                )
                                val n = state.instructions.length
                                Text(
                                    "$n/2000 · followed unless they conflict with accuracy or grounding",
                                    style = MaterialTheme.typography.bodySmall,
                                    color = if (n > 1800) CognosColors.Amber else MaterialTheme.colorScheme.onSurfaceVariant,
                                )
                            }
                        }

                        SectionLabel("Orb theme")
                        ContentCard {
                            Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                                OrbThemePicker(
                                    selectedId = currentTheme.id,
                                    onPick = { theme ->
                                        OrbThemeStore.select(context, theme.id) { id ->
                                            ((context.applicationContext as? CognosApp)?.graph ?: com.cognos.AppGraph(context.applicationContext))
                                                .api.putSettings(mapOf("orb_theme_v1" to id))
                                        }
                                    },
                                )
                                Text(
                                    "Applies instantly to every orb — header, chat, talk and the floating assistant. Offline stays grey in all of them.",
                                    style = MaterialTheme.typography.bodySmall,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                                )
                            }
                        }

                        SectionLabel("About you")
                        if (state.corePreview.isEmpty()) {
                            InlineNote("Nothing pinned yet. Memories → Pinned holds who you are, your project and current intent.", isError = false)
                        } else {
                            state.corePreview.forEach { (title, text) ->
                                ContentCard(onClick = onOpenMemories) {
                                    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                                        Text(title, style = MaterialTheme.typography.labelLarge)
                                        Text(
                                            text.ifBlank { "—" },
                                            style = MaterialTheme.typography.bodySmall,
                                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                                            maxLines = 3,
                                            overflow = TextOverflow.Ellipsis,
                                        )
                                    }
                                }
                            }
                        }
                        GroupCard {
                            NavRow(Icons.Outlined.PushPin, Color(0xFF5E7CE2), "Edit pinned memory", "Who you are, your project, current intent", onClick = onOpenMemories)
                            RowDivider()
                            NavRow(Icons.Outlined.Settings, Color(0xFF5B6B80), "System settings", "Routing, trust, backup, devices", onClick = onOpenSettings)
                            state.voiceDetail?.let {
                                RowDivider()
                                InfoRow("Voice", it)
                            }
                        }
                    }
                }
            }

            // Floating dirty bar.
            if (dirty) {
                Row(
                    modifier = Modifier
                        .align(Alignment.BottomCenter)
                        .windowInsetsPadding(WindowInsets.ime.union(WindowInsets.navigationBars))
                        .padding(horizontal = 16.dp, vertical = 12.dp)
                        .glass(RoundedCornerShape(28.dp), GlassStrength.Panel)
                        .padding(start = 20.dp, end = 8.dp, top = 4.dp, bottom = 4.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(4.dp),
                ) {
                    Text("Unsaved changes", style = MaterialTheme.typography.labelLarge, color = CognosColors.Amber, modifier = Modifier.padding(end = 8.dp))
                    TextButton(onClick = { vm.revert() }, enabled = !state.saving) { Text("Revert") }
                    Button(onClick = { vm.save() }, enabled = !state.saving) { Text(if (state.saving) "Saving…" else "Save") }
                }
            }

            Box(Modifier.fillMaxSize().padding(bottom = if (dirty) 72.dp else 0.dp)) {
                GlassToast(state.savedMsg, onDismiss = { vm.clearMsg() })
            }
        }
    }

    if (confirmDiscard) {
        ConfirmDialog(
            title = "Discard changes?",
            text = "Your edits to the name, tone or instructions haven't been saved.",
            confirm = "Discard",
            destructive = true,
            onConfirm = { confirmDiscard = false; vm.revert() },
            onDismiss = { confirmDiscard = false },
        )
    }
}

@Composable
private fun fieldColors() = TextFieldDefaults.colors(
    focusedContainerColor = Color.White.copy(alpha = 0.07f),
    unfocusedContainerColor = Color.White.copy(alpha = 0.07f),
    focusedIndicatorColor = Color.Transparent,
    unfocusedIndicatorColor = Color.Transparent,
    disabledIndicatorColor = Color.Transparent,
)
