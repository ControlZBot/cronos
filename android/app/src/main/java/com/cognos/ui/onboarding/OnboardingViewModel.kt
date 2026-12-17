package com.cognos.ui.onboarding

import android.app.Application
import androidx.lifecycle.AndroidViewModel
import androidx.lifecycle.viewModelScope
import com.cognos.CognosApp
import com.cognos.data.api.CatalogItem
import com.cognos.data.api.DownloadJob
import com.cognos.data.api.HardwareProfile
import com.cognos.data.api.OnboardingInstallRequest
import com.cognos.data.api.OnboardingStatus
import com.cognos.data.api.Profile
import com.cognos.data.api.VoiceStatus
import com.cognos.ui.theme.OrbThemes
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import java.io.File

data class OnboardingUiState(
    val detecting: Boolean = true,
    val status: OnboardingStatus? = null,
    val catalog: List<CatalogItem> = emptyList(),
    val hardware: HardwareProfile? = null,
    val voice: VoiceStatus? = null,
    val linuxInstalled: Boolean? = null,
    val error: String? = null,
    val offline: Boolean = false,
    // choices
    val name: String = "",
    val tone: String = "",
    val instructions: String = "",
    val orbThemeId: String = OrbThemes.CRONOS_BLUE.id, // first-run default; never write the legacy red by accident
    val modelId: String? = null,
    val customModelNote: String? = null,
    val voiceChoice: String = "none", // none|stt|tts|both
    val whisperSize: String = "tiny",
    val linux: Boolean = false,
    // install
    val installing: Boolean = false,
    val jobs: List<DownloadJob> = emptyList(),
    val installedModelId: String? = null,
    val installErrors: List<String> = emptyList(),
    val done: Boolean = false,
)

class OnboardingViewModel(application: Application) : AndroidViewModel(application) {
    private val graph: com.cognos.AppGraph =
        (application as? CognosApp)?.graph ?: com.cognos.AppGraph(application)
    private val _state = MutableStateFlow(OnboardingUiState())
    val state: StateFlow<OnboardingUiState> = _state.asStateFlow()
    private var poll: Job? = null

    init { detect() }

    fun detect() {
        viewModelScope.launch {
            _state.update { it.copy(detecting = true, error = null) }
            val status = runCatching { graph.api.onboardingStatus() }.getOrNull()
            if (status == null) {
                _state.update { it.copy(detecting = false, offline = true, error = "Daemon unreachable — check the connection and retry.") }
                return@launch
            }
            val catalog = runCatching { graph.api.catalog() }.getOrDefault(emptyList())
            val hardware = runCatching { graph.api.hardware() }.getOrNull()
            val voice = runCatching { graph.api.voiceStatus() }.getOrNull()
            val prof = runCatching { graph.api.profile() }.getOrNull()
            _state.update {
                it.copy(
                    detecting = false, status = status, catalog = catalog,
                    hardware = hardware, voice = voice,
                    linuxInstalled = status.linux_installed,
                    offline = false,
                    name = prof?.assistant_name?.takeIf { s -> s.isNotBlank() } ?: it.name,
                    tone = prof?.tone?.takeIf { s -> s.isNotBlank() } ?: it.tone,
                    instructions = prof?.instructions ?: it.instructions,
                    modelId = it.modelId ?: status.default_model_id,
                )
            }
        }
    }

    fun setName(v: String) = _state.update { it.copy(name = v.take(40)) }
    fun setTone(v: String) = _state.update { it.copy(tone = v) }
    fun setInstructions(v: String) = _state.update { it.copy(instructions = v.take(2000)) }
    fun setTheme(id: String) = _state.update { it.copy(orbThemeId = id) }
    fun setModel(id: String?) = _state.update { it.copy(modelId = id, customModelNote = null) }
    fun setVoice(v: String) = _state.update { it.copy(voiceChoice = v) }
    fun setWhisperSize(v: String) = _state.update { it.copy(whisperSize = v) }
    fun setLinux(v: Boolean) = _state.update { it.copy(linux = v) }

    /** Save name/tone/instructions + theme (server profile + local theme store). */
    fun saveIdentity() {
        viewModelScope.launch {
            runCatching {
                graph.api.saveProfile(
                    Profile(
                        assistant_name = _state.value.name.trim(),
                        tone = _state.value.tone,
                        instructions = _state.value.instructions,
                    ),
                )
                graph.api.putSettings(mapOf("orb_theme_v1" to _state.value.orbThemeId))
            }
        }
    }

    fun importOwnModel(file: File, displayName: String) {
        viewModelScope.launch {
            _state.update { it.copy(error = null) }
            runCatching { graph.api.importModel(file, displayName) }
                .onSuccess { r ->
                    _state.update {
                        it.copy(modelId = r.id, customModelNote = "Your file ready: ${r.filename} · ${r.size ?: 0} bytes · sha256 ${r.sha256?.take(8)}… (your checksum, not upstream-verified)")
                    }
                    detect()
                }
                .onFailure { e -> _state.update { it.copy(error = "Import failed: ${e.message}") } }
        }
    }

    fun startInstall() {
        val s = _state.value
        _state.update { it.copy(installing = true, error = null, installErrors = emptyList()) }
        viewModelScope.launch {
            val req = OnboardingInstallRequest(
                model_id = s.modelId,
                voice = s.voiceChoice,
                linux = s.linux,
            )
            runCatching { graph.api.onboardingInstall(req) }
                .onSuccess { r ->
                    val errs = r.errors
                    _state.update { it.copy(installErrors = errs) }
                    startPolling()
                }
                .onFailure { e ->
                    _state.update {
                        it.copy(installing = false, error = "Install failed: ${e.message}")
                    }
                }
        }
    }

    private fun startPolling() {
        poll?.cancel()
        poll = viewModelScope.launch {
            while (true) {
                delay(2000)
                val jobs = runCatching { graph.api.downloads() }.getOrDefault(emptyList())
                _state.update { it.copy(jobs = jobs) }
                val s = _state.value
                val modelDone = jobs.any { it.item_id == s.modelId && it.status == "done" } ||
                    s.status?.installed_models?.any { it.toString().contains(s.modelId ?: "") } == true
                val anyActive = jobs.any { it.status in setOf("queued", "downloading", "verifying", "installing") }
                if (modelDone && !anyActive) {
                    finishInstall()
                    break
                }
                if (!anyActive && jobs.isNotEmpty()) {
                    // Jobs settled (done or error) — finish honestly.
                    finishInstall()
                    break
                }
            }
        }
    }

    private fun finishInstall() {
        poll?.cancel()
        val s = _state.value
        viewModelScope.launch {
            // Auto-load the chosen local model when present.
            s.modelId?.takeIf { it.isNotBlank() }?.let { mid ->
                runCatching { graph.api.loadModel(mid) }
                    .onSuccess { _state.update { it.copy(installedModelId = mid) } }
            }
            val choices = """{"done":true,"choices":{"model_id":"${s.modelId ?: ""}","voice":"${s.voiceChoice}","linux":${s.linux}}}"""
            runCatching { graph.api.saveOnboardingDone(choices) }
            OnboardingGate.markSeen(getApplication())
            _state.update { it.copy(installing = false, done = true) }
        }
    }

    /** Skip everything installable; still record completion honestly. */
    fun skipInstall() {
        viewModelScope.launch {
            val s = _state.value
            val choices = """{"done":true,"choices":{"model_id":"","voice":"none","linux":false,"skipped":true}}"""
            runCatching { graph.api.saveOnboardingDone(choices) }
            OnboardingGate.markSeen(getApplication())
            _state.update { it.copy(done = true) }
        }
    }

    override fun onCleared() {
        poll?.cancel()
        super.onCleared()
    }
}
