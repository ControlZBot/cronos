package com.cognos.ui.chat

import android.app.Application
import androidx.lifecycle.AndroidViewModel
import androidx.lifecycle.viewModelScope
import com.cognos.CognosApp
import com.cognos.data.api.ChatRequest
import com.cognos.data.api.ChatSse
import com.cognos.data.api.Episode
import com.cognos.data.api.Today
import kotlinx.coroutines.Job
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import java.io.File
import java.util.UUID

data class ChatUiMessage(
    val id: String = UUID.randomUUID().toString(),
    val role: String, // user | assistant | system
    val text: String,
    val createdAt: String? = null,
    val streaming: Boolean = false,
    val traceSummary: String? = null,
    val episodeId: Long? = null,
    /** Tapback reaction id, null = none. Mirrors server episode_reactions. */
    val reaction: String? = null,
    /** Structured answer blocks (choices/files/images/actions/error). */
    val blocks: List<com.cognos.data.api.AnswerBlock> = emptyList(),
)

data class PendingAttachment(val id: Long, val name: String, val localPath: String? = null)

data class ChatUiState(
    val messages: List<ChatUiMessage> = emptyList(),
    val loading: Boolean = false,
    val error: String? = null,
    val sessionId: Long = 0,
    val sending: Boolean = false,
    val pendingAttachments: List<PendingAttachment> = emptyList(),
    val today: Today? = null,
    val ecoMode: String = "auto",
    val ecoState: String? = null,
)

/**
 * Chat + Today state (plan Stage 5).
 *
 * Streaming: deltas accumulate off the composition thread and are published
 * at most every ~50ms, so token bursts never recompose the whole list.
 * Plain text renders while streaming; Markdown renders on completion
 * (see ChatScreen). Stop cancels the SSE Job — the partial reply stays and
 * is honestly marked "stopped", never silently discarded.
 */
class ChatViewModel(application: Application) : AndroidViewModel(application) {
    // Safe cast: a hard cast here was a first-frame crash vector if the
    // Application instance ever differed (tests/previews/other hosts).
    private val graph: com.cognos.AppGraph =
        (application as? CognosApp)?.graph ?: com.cognos.AppGraph(application)
    private val _state = MutableStateFlow(ChatUiState(loading = true))
    val state: StateFlow<ChatUiState> = _state.asStateFlow()

    private var sendJob: Job? = null

    init {
        loadLatestSession()
        refreshToday()
        refreshEco()
    }

    fun loadLatestSession() {
        viewModelScope.launch {
            _state.update { it.copy(loading = true, error = null) }
            runCatching {
                val sessions = graph.api.sessions()
                val latest = sessions.firstOrNull()
                if (latest == null) {
                    _state.update { it.copy(loading = false, sessionId = 0, messages = emptyList()) }
                } else {
                    val eps: List<Episode> = graph.api.episodes(latest.id)
                    _state.update {
                        it.copy(
                            loading = false,
                            sessionId = latest.id,
                            messages = eps
                                .filter { e -> e.role == "user" || e.role == "assistant" }
                                .takeLast(50)
                                .map { e ->
                                    ChatUiMessage(
                                        role = e.role, text = e.content,
                                        createdAt = e.created_at, episodeId = e.id,
                                        reaction = e.reaction?.takeIf { it.isNotBlank() },
                                        blocks = parseBlocks(e.blocks_json),
                                    )
                                },
                        )
                    }
                }
            }.onFailure { e ->
                _state.update { it.copy(loading = false, error = "History unavailable: ${e.message}") }
            }
        }
    }

    /** Open an existing conversation (from the Chats list). No-op if already open. */
    fun openSession(id: Long) {
        if (id <= 0) return
        val cur = _state.value
        if (cur.sessionId == id && (cur.messages.isNotEmpty() || cur.sending)) return
        sendJob?.cancel()
        viewModelScope.launch {
            _state.update {
                it.copy(loading = true, error = null, sessionId = id, messages = emptyList(), sending = false)
            }
            runCatching { graph.api.episodes(id) }
                .onSuccess { eps ->
                    _state.update {
                        it.copy(
                            loading = false,
                            messages = eps
                                .filter { e -> e.role == "user" || e.role == "assistant" }
                                .takeLast(50)
                                .map { e ->
                                    ChatUiMessage(
                                        role = e.role, text = e.content,
                                        createdAt = e.created_at, episodeId = e.id,
                                        reaction = e.reaction?.takeIf { r -> r.isNotBlank() },
                                        blocks = parseBlocks(e.blocks_json),
                                    )
                                },
                        )
                    }
                }
                .onFailure { e ->
                    _state.update { it.copy(loading = false, error = "History unavailable: ${e.message}") }
                }
        }
    }

    /** Blank conversation; the server creates the session on the first send (session_id <= 0). */
    fun startBlank() {
        sendJob?.cancel()
        _state.update {
            it.copy(
                sessionId = 0, messages = emptyList(), loading = false, error = null,
                sending = false, pendingAttachments = emptyList(),
            )
        }
    }

    /**
     * Set/replace/clear a tapback reaction. Optimistic with rollback:
     * the badge moves instantly, and only the server round-trip decides
     * whether it stays — a failed write rolls the badge back silently
     * (no fake persistence, no toast spam).
     */
    /**
     * Block choice tap (release pass): sends the choice as the next user
     * turn, binding its attachment id when present so the model gets the
     * real file bytes via the existing attachment parts path.
     */
    /**
     * Cronos Stage 11 questionnaire answer: persist the decision (when it
     * has an id), then continue the conversation with the answers as the
     * next user turn — identical semantics to web.
     */
    fun sendQuestionnaireAnswer(block: com.cognos.data.api.AnswerBlock, answers: Map<String, String>) {
        val summary = answers.entries
            .filter { it.value.isNotBlank() }
            .joinToString("; ") { "${it.key}: ${it.value}" }
        val decisionId = block.decision_id
        if (decisionId != null && decisionId > 0 && summary.isNotBlank()) {
            viewModelScope.launch {
                runCatching {
                    val answersJson = buildString {
                        append("""{"answers":{""")
                        append(answers.entries.joinToString(",") { (k, v) ->
                            val ek = k.replace("\\", "\\\\").replace("\"", "\\\"")
                            val ev = v.replace("\\", "\\\\").replace("\"", "\\\"")
                            "\"$ek\":\"$ev\""
                        })
                        append("}}")
                    }
                    graph.api.answerDecision(decisionId, "answered", answersJson)
                }
            }
        }
        if (summary.isNotBlank()) send("Answer: $summary")
    }

    /** Skip is neutral: the decision parks as skipped, no turn is sent. */
    fun skipQuestionnaire(block: com.cognos.data.api.AnswerBlock) {
        val decisionId = block.decision_id ?: return
        if (decisionId <= 0) return
        viewModelScope.launch {
            runCatching { graph.api.answerDecision(decisionId, "skipped", """{"skipped":true}""") }
        }
    }

    fun sendChoice(option: com.cognos.data.api.BlockOption) {
        val attId = option.action?.attachment_id ?: option.attachment_id
        val text = option.text?.takeIf { it.isNotBlank() }
            ?: option.preview?.takeIf { it.isNotBlank() }
            ?: option.label
        if (attId != null && attId > 0) {
            _state.update { s ->
                s.copy(pendingAttachments = s.pendingAttachments + PendingAttachment(attId, option.label.take(60)))
            }
        }
        send("Here it is: $text")
    }

    /** Parse blocks_json defensively ("[]"/empty/garbage → no blocks). */
    private fun parseBlocks(raw: String?): List<com.cognos.data.api.AnswerBlock> {
        if (raw.isNullOrBlank() || raw == "[]") return emptyList()
        return runCatching {
            kotlinx.serialization.json.Json { ignoreUnknownKeys = true }
                .decodeFromString(
                    kotlinx.serialization.builtins.ListSerializer(com.cognos.data.api.AnswerBlock.serializer()),
                    raw,
                )
        }.getOrDefault(emptyList())
    }

    fun setReaction(message: ChatUiMessage, reaction: String?) {
        val epId = message.episodeId ?: return
        val next = reaction?.takeIf { it.isNotBlank() }
        val prev = _state.value.messages.firstOrNull { it.id == message.id }?.reaction
        if (prev == next) return
        _state.update { st ->
            st.copy(messages = st.messages.map { m ->
                if (m.id == message.id) m.copy(reaction = next) else m
            })
        }
        viewModelScope.launch {
            runCatching { graph.api.setReaction(epId, next ?: "") }
                .onFailure {
                    _state.update { st ->
                        st.copy(messages = st.messages.map { m ->
                            if (m.id == message.id) m.copy(reaction = prev) else m
                        })
                    }
                }
        }
    }

    fun refreshToday() {
        viewModelScope.launch {
            runCatching { graph.api.today() }
                .onSuccess { t -> _state.update { it.copy(today = t, error = null) } }
                .onFailure { e ->
                    _state.update { it.copy(error = "Today unavailable: ${e.message}") }
                }
        }
    }

    fun refreshEco() {
        viewModelScope.launch {
            runCatching { graph.api.ecoState() }
                .onSuccess { eco ->
                    _state.update { it.copy(ecoMode = eco.mode ?: "auto", ecoState = eco.state) }
                }
        }
    }

    fun cycleEco() {
        val next = when (_state.value.ecoMode) {
            "auto" -> "quiet"
            "quiet" -> "always_on"
            else -> "auto"
        }
        viewModelScope.launch {
            runCatching {
                graph.api.setEco(com.cognos.data.api.EcoUpdateRequest(mode = next))
            }.fold(
                onSuccess = {
                    _state.update { it.copy(ecoMode = next) }
                    refreshEco()
                },
                onFailure = { e ->
                    _state.update { it.copy(error = "Eco update failed: ${e.message}") }
                },
            )
        }
    }

    fun newChat() {
        sendJob?.cancel()
        viewModelScope.launch {
            runCatching { graph.api.createSession("", "auto_hybrid") }
                .onSuccess { id ->
                    _state.update { it.copy(sessionId = id, messages = emptyList(), error = null) }
                }
                .onFailure { e -> _state.update { it.copy(error = "Could not start a new chat: ${e.message}") } }
        }
    }

    fun createTask(text: String) {
        viewModelScope.launch {
            val trimmed = text.trim()
            if (trimmed.isBlank()) return@launch
            runCatching { graph.api.createTask(trimmed) }
                .onSuccess { r ->
                    val t = r.task
                    val msg = when (t?.kind) {
                        "reminder" -> "⏰ Reminder set for ${t.fire_at ?: "?"} — “${t.title ?: ""}”"
                        "charging" -> "🔌 Will run when you plug in: ${t.title ?: ""}"
                        else -> "👀 Watching for: ${t?.title ?: trimmed}"
                    }
                    appendSystem(msg)
                }
                .onFailure { e ->
                    appendSystem("That didn't parse: ${e.message}\nTry: “remind me tomorrow at 9 to call Ali”")
                }
        }
    }

    fun attachFile(file: File) {
        viewModelScope.launch {
            runCatching { graph.api.uploadAttachment(file) }
                .onSuccess { att ->
                    _state.update { it.copy(pendingAttachments = it.pendingAttachments + PendingAttachment(att.id, att.name ?: file.name, file.absolutePath)) }
                }
                .onFailure { e -> _state.update { it.copy(error = "Upload failed: ${e.message}") } }
        }
    }

    fun removeAttachment(id: Long) {
        _state.update { s -> s.copy(pendingAttachments = s.pendingAttachments.filter { it.id != id }) }
    }

    /** Transcribe a voice note; on success [onText] receives the transcript. */
    fun transcribeAndFill(file: File, onText: (String) -> Unit) {
        viewModelScope.launch {
            runCatching { graph.api.transcribeVoice(file) }
                .onSuccess { r ->
                    when {
                        r.capability_unavailable == true ->
                            appendSystem("🎙 voice not installed: ${r.error ?: ""} — install whisper.cpp + a model from Store.")
                        r.ok == false ->
                            appendSystem("🎙 transcription failed: ${r.error ?: "unknown"}")
                        r.text.isNullOrBlank() ->
                            appendSystem("🎙 (no speech detected)")
                        else -> onText(r.text!!.trim())
                    }
                }
                .onFailure { e -> appendSystem("🎙 transcription error: ${e.message}") }
        }
    }

    /** Show transcribed text as a system note (composer fill happens in UI state). */
    fun appendComposerHint(text: String) {
        _state.update {
            it.copy(messages = it.messages + ChatUiMessage(role = "system", text = "🎙 $text"))
        }
    }

    fun send(text: String, parentEpisodeId: Long? = null) {
        val clean = text.trim()
        if (clean.isBlank() || _state.value.sending) return
        val atts = _state.value.pendingAttachments.map { it.id }
        val sessionId = _state.value.sessionId
        _state.update {
            it.copy(
                sending = true, error = null, pendingAttachments = emptyList(),
                messages = it.messages + ChatUiMessage(role = "user", text = clean),
            )
        }
        val assistantId = UUID.randomUUID().toString()
        _state.update {
            it.copy(messages = it.messages + ChatUiMessage(id = assistantId, role = "assistant", text = "", streaming = true))
        }

        sendJob = viewModelScope.launch {
            val acc = StringBuilder()
            var lastPublish = 0L
            var sessionToUse = sessionId
            val req = ChatRequest(
                session_id = sessionId.takeIf { it > 0 },
                message = clean,
                attachment_ids = atts.takeIf { it.isNotEmpty() },
                parent_id = parentEpisodeId,
            )
            try {
                graph.api.streamChat(req).collect { event ->
                    when (event) {
                        is ChatSse.Delta -> {
                            acc.append(event.text)
                            val now = System.currentTimeMillis()
                            if (now - lastPublish >= 50 || acc.length < 80) {
                                lastPublish = now
                                publishStream(assistantId, acc.toString())
                            }
                        }
                        is ChatSse.TracePartial -> {
                            event.sessionId?.let { sid ->
                                sessionToUse = sid
                                _state.update { it.copy(sessionId = sid) }
                            }
                        }
                        // Tool activity is included in the final trace; these
                        // lifecycle events are non-terminal and must not be
                        // interpreted as stream failures by the chat composer.
                        is ChatSse.AgentStatus -> Unit
                        is ChatSse.ToolStep -> Unit
                        is ChatSse.Blocks -> {
                            _state.update { s ->
                                s.copy(messages = s.messages.map { m ->
                                    if (m.id == assistantId) m.copy(blocks = event.blocks) else m
                                })
                            }
                        }
                        is ChatSse.Done -> {
                            event.payload.session_id?.let { sid ->
                                sessionToUse = sid
                                _state.update { it.copy(sessionId = sid) }
                            }
                            val finalText = if (acc.isBlank()) "(empty reply)" else acc.toString()
                            _state.update { s ->
                                s.copy(
                                    sending = false,
                                    messages = s.messages.map { m ->
                                        if (m.id == assistantId) m.copy(
                                            text = finalText, streaming = false,
                                            episodeId = event.payload.episode_id,
                                            traceSummary = traceSummary(event.payload),
                                            blocks = if (event.payload.blocks.isNotEmpty()) event.payload.blocks else m.blocks,
                                        ) else m
                                    },
                                )
                            }
                            refreshEco()
                        }
                        is ChatSse.Failed -> {
                            _state.update { s ->
                                s.copy(
                                    sending = false,
                                    messages = s.messages.map { m ->
                                        if (m.id == assistantId) m.copy(
                                            text = if (acc.isBlank()) "⚠ ${event.message}" else acc.toString(),
                                            streaming = false,
                                        ) else m
                                    },
                                )
                            }
                        }
                    }
                    if (!currentCoroutineContext().isActive) return@collect
                }
                // Stream ended without Done/Failed (server closed the pipe).
                if (_state.value.sending) {
                    delay(60)
                    _state.update { s ->
                        s.copy(
                            sending = false,
                            messages = s.messages.map { m ->
                                if (m.id == assistantId && m.streaming) {
                                    m.copy(text = if (acc.isBlank()) "⚠ stream ended without a reply" else acc.toString(), streaming = false)
                                } else m
                            },
                        )
                    }
                }
            } catch (e: kotlinx.coroutines.CancellationException) {
                _state.update { s ->
                    s.copy(
                        sending = false,
                        messages = s.messages.map { m ->
                            if (m.id == assistantId) m.copy(
                                text = (if (acc.isBlank()) "" else acc.toString() + "\n\n") + "■ stopped",
                                streaming = false,
                            ) else m
                        },
                    )
                }
                throw e
            }
            Unit
        }
    }

    fun stop() {
        sendJob?.cancel()
        sendJob = null
    }

    fun regenerate(assistant: ChatUiMessage) {
        // Find the preceding user message and resend with parent linkage.
        val msgs = _state.value.messages
        val idx = msgs.indexOfFirst { it.id == assistant.id }
        if (idx <= 0) return
        val userText = msgs.getOrNull(idx - 1)?.text ?: return
        send(userText, parentEpisodeId = assistant.episodeId)
    }

    private fun publishStream(id: String, text: String) {
        _state.update { s ->
            s.copy(messages = s.messages.map { m -> if (m.id == id) m.copy(text = text) else m })
        }
    }

    private fun appendSystem(text: String) {
        _state.update { it.copy(messages = it.messages + ChatUiMessage(role = "system", text = text)) }
    }

    private fun traceSummary(done: com.cognos.data.api.ChatDone): String? {
        val t = done.trace ?: return null
        val parts = mutableListOf<String>()
        t.mode?.let { parts += it }
        (done.provider ?: t.provider)?.let { parts += it }
        (done.model ?: t.model)?.let { parts += it }
        if (done.heuristic == true || t.heuristic_mode == true) parts += "heuristic (no provider)"
        t.tokens_per_sec?.let { parts += "%.1f tok/s measured".format(it) }
        done.latency_ms?.let { parts += "$it ms" }
        return parts.joinToString(" · ").ifBlank { null }
    }

    override fun onCleared() {
        sendJob?.cancel()
        super.onCleared()
    }
}
