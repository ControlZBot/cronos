package com.cognos.ui.vault

import android.app.Application
import androidx.lifecycle.AndroidViewModel
import androidx.lifecycle.viewModelScope
import com.cognos.CognosApp
import com.cognos.data.api.CatalogItem
import com.cognos.data.api.DownloadJob
import com.cognos.data.api.HardwareProfile
import com.cognos.data.api.OnboardingStatus
import com.cognos.data.api.Provider
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch

data class VaultUiState(
    val providers: List<Provider> = emptyList(),
    val catalog: List<CatalogItem> = emptyList(),
    val downloads: List<DownloadJob> = emptyList(),
    val hardware: HardwareProfile? = null,
    val onboarding: OnboardingStatus? = null,
    val loading: Boolean = false,
    val installing: Boolean = false,
    val error: String? = null,
    val actionMessage: String? = null,
    /** True when providers, catalog and hardware all failed to load (daemon unreachable). */
    val loadFailed: Boolean = false,
)

/** Vault/Console/Store state (plan Stage 7). Measured tok/s stays measured. */
class VaultViewModel(application: Application) : AndroidViewModel(application) {
    private val graph = (application as? CognosApp)?.graph ?: com.cognos.AppGraph(application)
    private val _state = MutableStateFlow(VaultUiState(loading = true))
    val state: StateFlow<VaultUiState> = _state.asStateFlow()

    private var poll: Job? = null

    init {
        refresh()
        poll = viewModelScope.launch {
            while (true) {
                delay(4000)
                refreshDownloads()
            }
        }
    }

    fun refresh() {
        viewModelScope.launch {
            _state.update { it.copy(loading = true, error = null) }
            val providers = runCatching { graph.api.providers() }.getOrDefault(emptyList())
            val catalog = runCatching { graph.api.catalog() }.getOrDefault(emptyList())
            val downloads = runCatching { graph.api.downloads() }.getOrDefault(emptyList())
            val hardware = runCatching { graph.api.hardware() }.getOrNull()
            val onboarding = runCatching { graph.api.onboardingStatus() }.getOrNull()
            _state.update {
                it.copy(
                    loading = false, providers = providers, catalog = catalog,
                    downloads = downloads, hardware = hardware, onboarding = onboarding,
                    loadFailed = providers.isEmpty() && catalog.isEmpty() && hardware == null,
                )
            }
        }
    }

    /** Clears the transient toast message (action result or error). */
    fun clearMsg() = _state.update { it.copy(actionMessage = null, error = null) }

    private fun refreshDownloads() {
        viewModelScope.launch {
            runCatching { graph.api.downloads() }
                .onSuccess { rows -> _state.update { it.copy(downloads = rows) } }
        }
    }

    fun installEverything() {
        if (_state.value.installing) return
        _state.update { it.copy(installing = true, error = null, actionMessage = null) }
        viewModelScope.launch {
            runCatching { graph.api.onboardingInstall() }
                .onSuccess { r ->
                    val parts = listOfNotNull(
                        r.runtime_job_id?.let { "runtime $it" },
                        r.model_job_id?.let { "model $it" },
                    )
                    _state.update {
                        it.copy(
                            installing = false,
                            actionMessage = if (parts.isEmpty()) "Everything is already installed."
                            else "Installing in the background: ${parts.joinToString(" · ")}. Progress below."
                        )
                    }
                    refresh()
                }
                .onFailure { e ->
                    _state.update {
                        it.copy(installing = false, error = "Install failed: ${e.message}")
                    }
                }
        }
    }

    fun downloadItem(item: CatalogItem) {
        viewModelScope.launch {
            runCatching { graph.api.startDownload(item.id) }
                .onSuccess { refreshDownloads() }
                .onFailure { e -> _state.update { it.copy(error = e.message) } }
        }
    }

    fun cancelDownload(jobId: String) {
        viewModelScope.launch {
            runCatching { graph.api.cancelDownload(jobId) }.onSuccess { refreshDownloads() }
        }
    }

    fun resumeDownload(jobId: String) {
        viewModelScope.launch {
            runCatching { graph.api.resumeDownload(jobId) }.onSuccess { refreshDownloads() }
        }
    }

    fun loadModel(item: CatalogItem) {
        viewModelScope.launch {
            runCatching { graph.api.loadModel(item.id) }
                .onSuccess { _state.update { it.copy(actionMessage = "Local model loading: ${item.id}") } }
                .onFailure { e -> _state.update { it.copy(error = e.message) } }
        }
    }

    fun unloadModel() {
        viewModelScope.launch {
            runCatching { graph.api.unloadModel() }
                .onSuccess { _state.update { it.copy(actionMessage = "Local model unloaded.") } }
                .onFailure { e -> _state.update { it.copy(error = e.message) } }
        }
    }

    fun probeQnn() {
        viewModelScope.launch {
            runCatching { graph.api.probeQnn() }
                .onSuccess { _state.update { it.copy(actionMessage = "QNN probe done — see hardware status.") }; refresh() }
                .onFailure { e -> _state.update { it.copy(error = e.message) } }
        }
    }

    fun probeGenieX() {
        viewModelScope.launch {
            runCatching { graph.api.probeGenieX() }
                .onSuccess { _state.update { it.copy(actionMessage = "GenieX probe done — see hardware status.") }; refresh() }
                .onFailure { e -> _state.update { it.copy(error = e.message) } }
        }
    }

    override fun onCleared() {
        poll?.cancel()
        super.onCleared()
    }
}
