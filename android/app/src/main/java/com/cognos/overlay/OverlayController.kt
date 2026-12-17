package com.cognos.overlay

import com.cognos.ui.components.OrbPhase
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.SharedFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asSharedFlow
import kotlinx.coroutines.flow.asStateFlow

/**
 * Shared state between [com.cognos.CognosBubbleService] (the overlay window)
 * and the overlay Compose UI. The service owns the window; this object owns
 * the truth (phase, amplitude, panel, transcript). One instance per process.
 *
 * Amplitude path: mic/TTS drivers publish at ~30Hz; the orb smooths.
 * Nothing here polls faster than the daemon's existing 5s heartbeat.
 */
object OverlayController {

    data class State(
        val phase: OrbPhase = OrbPhase.Offline,
        val amplitude: Float = 0f,
        val expanded: Boolean = false,
        val talking: Boolean = false,
        val badgeCount: Int = 0,
        val lastUserText: String? = null,
        val lastAssistantText: String? = null,
        val streaming: Boolean = false,
        val statusLine: String? = null,
        /** Release pass: structured blocks for the last answer (choices/files…). */
        val blocks: List<com.cognos.data.api.AnswerBlock> = emptyList(),
    )

    private val _state = MutableStateFlow(State())
    val state: StateFlow<State> = _state.asStateFlow()

    private val _commands = MutableSharedFlow<Command>(extraBufferCapacity = 16)
    val commands: SharedFlow<Command> = _commands.asSharedFlow()

    sealed interface Command {
        /** Open the expanded panel. */
        data object Expand : Command
        /** Collapse back to the docked orb. */
        data object Collapse : Command
        /** Start sequential Talk mode (record → transcribe → chat → speak). */
        data object StartTalk : Command
        /** Stop current turn (TTS + stream). Honest stop, labelled. */
        data object StopTurn : Command
        /** End Talk mode entirely. */
        data object EndTalk : Command
        /** Ask a typed question in the panel. */
        data class Ask(val text: String) : Command
        /** Block choice tap: next turn with the option's attachment bound. */
        data class Choose(val option: com.cognos.data.api.BlockOption) : Command
        /** Questionnaire answer (Stage 11): answers map question→value. */
        data class QuestionnaireAnswer(
            val block: com.cognos.data.api.AnswerBlock,
            val answers: Map<String, String>,
        ) : Command
        /** Questionnaire skip (neutral): park the decision as skipped. */
        data class QuestionnaireSkip(val block: com.cognos.data.api.AnswerBlock) : Command
        /** Photo captured in the panel (attached to the next ask). */
        data class Photo(val file: java.io.File) : Command
        /** Open the full app (assist presentation). */
        data object OpenApp : Command
        /** Hide the orb for this session (drag-to-X or long-press). */
        data object Dismiss : Command
        /** Approve the oldest pending item (requires live approval id). */
        data class Approve(val id: String) : Command
        /** Reject the oldest pending item. */
        data class Reject(val id: String) : Command
    }

    fun setPhase(phase: OrbPhase, badgeCount: Int = _state.value.badgeCount) {
        _state.value = _state.value.copy(phase = phase, badgeCount = badgeCount)
    }

    fun setAmplitude(value: Float) {
        val v = value.coerceIn(0f, 1f)
        if (kotlin.math.abs(v - _state.value.amplitude) > 0.01f) {
            _state.value = _state.value.copy(amplitude = v)
        }
    }

    fun setExpanded(expanded: Boolean) {
        _state.value = _state.value.copy(expanded = expanded)
    }

    fun setTalking(talking: Boolean) {
        _state.value = _state.value.copy(talking = talking)
    }

    fun setStreaming(user: String?, assistant: String?, streaming: Boolean) {
        _state.value = _state.value.copy(
            lastUserText = user ?: _state.value.lastUserText,
            lastAssistantText = assistant ?: _state.value.lastAssistantText,
            streaming = streaming,
        )
    }

    fun setStatusLine(line: String?) {
        _state.value = _state.value.copy(statusLine = line)
    }

    fun setBlocks(blocks: List<com.cognos.data.api.AnswerBlock>) {
        _state.value = _state.value.copy(blocks = blocks)
    }

    fun send(command: Command) {
        _commands.tryEmit(command)
    }
}
