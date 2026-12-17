package com.cognos.data.api

import kotlinx.serialization.Serializable
import kotlinx.serialization.json.JsonElement

/**
 * Frozen daemon wire contract for the native client (Stage 1 of the native
 * redesign). Mirrors the Go handlers in internal/api (.go files) and the shapes the
 * web decks consume. Decoding is tolerant (ignoreUnknownKeys at the Json
 * level) so additive daemon fields never break older APKs; absent fields
 * default instead of throwing.
 */

// ---------- common ----------

@Serializable
data class ApiErrorBody(
    val error: ErrorDetail? = null,
) {
    @Serializable
    data class ErrorDetail(
        val code: String? = null,
        val message: String? = null,
    )
}

// ---------- health / readiness / stats ----------

@Serializable
data class Health(
    val db: Boolean? = null,
    val version: String? = null,
    val uptime_sec: Long? = null,
)

@Serializable
data class Readiness(
    val worst: String? = null,
    val worst_item: String? = null,
    val items: List<ReadinessItem> = emptyList(),
) {
    @Serializable
    data class ReadinessItem(
        val id: String? = null,
        val label: String? = null,
        val status: String? = null,
        val detail: String? = null,
    )
}

@Serializable
data class Stats(
    val sessions: Int? = null,
    val active_facts: Int? = null,
    val providers: Int? = null,
    val chunks: Long? = null,
    val db_bytes: Long? = null,
    val embedding_model: String? = null,
)

// ---------- today ----------

@Serializable
data class Today(
    val now: TodayNow? = null,
    val calendar: SectionStatus? = null,
    val inbox: InboxSummary? = null,
    val device_notifications: CountSection? = null,
    val jobs: JobsSummary? = null,
    val memory: MemorySummary? = null,
    val readiness: Readiness? = null,
    val away: AwaySummary? = null,
    val signal: SignalSummary? = null,
    val nudges: NudgesSummary? = null,
    val suggestions: List<Suggestion> = emptyList(),
    val approvals: List<JsonElement> = emptyList(),
) {
    @Serializable
    data class TodayNow(
        val clock: String? = null,
        val eco_state: String? = null,
        val eco_reasons: List<String> = emptyList(),
    )

    @Serializable
    data class SectionStatus(
        val status: String? = null,
        val count: Int? = null,
        val reason: String? = null,
    )

    @Serializable
    data class InboxSummary(val unread: Int? = null)

    @Serializable
    data class CountSection(val count_shown: Int? = null, val count: Int? = null)

    @Serializable
    data class JobsSummary(val failed: List<String> = emptyList())

    @Serializable
    data class MemorySummary(
        val episodes_indexed: Int? = null,
        val episodes_total: Int? = null,
        val knowledge_updates: List<KnowledgeUpdate> = emptyList(),
    ) {
        @Serializable
        data class KnowledgeUpdate(
            val subject: String? = null,
            val predicate: String? = null,
            val old_object: String? = null,
            val new_object: String? = null,
        )
    }

    @Serializable
    data class AwaySummary(
        val status: String? = null,
        val away_text: String? = null,
        val reason: String? = null,
        val failed_jobs: Int? = null,
        val facts_learned: Int? = null,
        val device_notifications: CountSection? = null,
    )

    @Serializable
    data class SignalSummary(val top: List<SignalItem> = emptyList())

    @Serializable
    data class SignalItem(
        val id: Long? = null,
        val title: String? = null,
        val priority_band: String? = null,
        val priority_score: Int? = null,
        val priority_reasons: List<String> = emptyList(),
    )

    @Serializable
    data class NudgesSummary(
        val items: List<NudgeItem> = emptyList(),
        val quiet_held: Int? = null,
        val stats_28d: NudgeStats? = null,
    ) {
        @Serializable
        data class NudgeItem(
            val id: Long? = null,
            val title: String? = null,
            val reason: String? = null,
            val body: String? = null,
            val band: String? = null,
            val confidence: Double? = null,
        )

        @Serializable
        data class NudgeStats(
            val created: Int? = null,
            val opened: Int? = null,
            val acceptance_rate: Double? = null,
        )
    }

    @Serializable
    data class Suggestion(
        val text: String? = null,
        val action: String? = null,
        val deck: String? = null,
    )
}

// ---------- sessions / chat ----------

@Serializable
data class Session(
    val id: Long = 0,
    val title: String? = null,
    val provider_mode: String? = null,
    val created_at: String? = null,
    val updated_at: String? = null,
)

@Serializable
data class Episode(
    val id: Long = 0,
    val session_id: Long = 0,
    val role: String = "",
    val content: String = "",
    val provider: String? = null,
    val model: String? = null,
    val latency_ms: Long? = null,
    val tokens_in: Int? = null,
    val tokens_out: Int? = null,
    val parent_id: Long? = null,
    val created_at: String? = null,
    /** Tapback reaction id (heart/thumb_up/...), null when none. Server-stored. */
    val reaction: String? = null,
    /** Structured answer blocks JSON (release pass); "[]" when none. */
    val blocks_json: String? = null,
)

@Serializable
data class CreateSessionRequest(
    val title: String = "",
    val mode: String = "auto_hybrid",
)

@Serializable
data class CreateSessionResponse(val id: Long = 0)

@Serializable
data class ChatRequest(
    val session_id: Long? = null,
    val message: String,
    val mode: String? = null,
    val budget_tokens: Int? = null,
    val provider_id: Long? = null,
    val model: String? = null,
    val agent_goal: Boolean? = null,
    val attachment_ids: List<Long>? = null,
    val parent_id: Long? = null,
)

/** One SSE event from POST /api/v1/chat. `done` carries a [ChatDone] payload. */
sealed interface ChatSse {
    data class Delta(val text: String) : ChatSse
    data class TracePartial(val sessionId: Long?) : ChatSse
    data class AgentStatus(val runId: String?, val status: String?) : ChatSse
    data class ToolStep(val step: ChatToolStep) : ChatSse
    data class Done(val payload: ChatDone) : ChatSse
    data class Blocks(val blocks: List<AnswerBlock>) : ChatSse
    data class Failed(val message: String) : ChatSse
}

@Serializable
data class ChatToolStep(
    val index: Int? = null,
    val tool: String? = null,
    val output: String? = null,
    val err: String? = null,
    val success: Boolean? = null,
)

@Serializable
data class ChatDone(
    val session_id: Long? = null,
    val episode_id: Long? = null,
    val provider: String? = null,
    val model: String? = null,
    val latency_ms: Long? = null,
    val heuristic: Boolean? = null,
    val stream_error: String? = null,
    val trace: ChatTrace? = null,
    val blocks: List<AnswerBlock> = emptyList(),
)

@Serializable
data class ChatTrace(
    val mode: String? = null,
    val provider: String? = null,
    val model: String? = null,
    val latency_ms: Long? = null,
    val ttft_ms: Long? = null,
    val tokens_per_sec: Double? = null,
    val budget_tokens: Int? = null,
    val heuristic_mode: Boolean? = null,
    val routing_notes: List<String> = emptyList(),
    val sections: List<TraceSection> = emptyList(),
    val tools: List<String> = emptyList(),
    val summary_mode: String? = null,
    val redaction_hits: Map<String, Int> = emptyMap(),
) {
    @Serializable
    data class TraceSection(
        val name: String? = null,
        val tokens: Int? = null,
        val items: Int? = null,
    )
}

// ---------- eco / tasks ----------

@Serializable
data class EcoState(
    val mode: String? = null,
    val state: String? = null,
    val reasons: List<String> = emptyList(),
)

@Serializable
data class EcoUpdateRequest(
    val mode: String? = null,
    val catch_up: Boolean? = null,
)

@Serializable
data class QuietHours(
    val enabled: Boolean? = null,
    val start: String? = null,
    val end: String? = null,
)

@Serializable
data class TaskCreateRequest(val text: String)

@Serializable
data class TaskCreated(
    val task: TaskInfo? = null,
) {
    @Serializable
    data class TaskInfo(
        val kind: String? = null,
        val title: String? = null,
        val fire_at: String? = null,
    )
}

// ---------- attachments / voice ----------

@Serializable
data class Attachment(
    val id: Long = 0,
    val name: String? = null,
    val kind: String? = null,
    val size: Long? = null,
    val extracted_text: String? = null,
)

@Serializable
data class VoiceStatus(
    val whisper_available: Boolean? = null,
    val piper_available: Boolean? = null,
    val detail: String? = null,
)

@Serializable
data class TranscribeResponse(
    val ok: Boolean? = null,
    val text: String? = null,
    val error: String? = null,
    val capability_unavailable: Boolean? = null,
)

// ---------- memory / graph ----------

@Serializable
data class Relation(
    val id: Long = 0,
    val subject: String? = null,
    val subject_id: Long? = null,
    val predicate: String? = null,
    val `object`: String? = null,
    val object_entity_id: Long? = null,
    val confidence: Double? = null,
    val salience: Double? = null,
    val effective_salience: Double? = null,
    val pinned: Boolean? = null,
    val valid_from: String? = null,
    val invalidated_at: String? = null,
    val provenance_episode_id: Long? = null,
    val provenance: String? = null,
    val access_count: Int? = null,
    val created_at: String? = null,
)

@Serializable
data class Entity(
    val id: Long = 0,
    val kind: String? = null,
    val name: String? = null,
    val salience: Double? = null,
    val pinned: Boolean? = null,
    val access_count: Int? = null,
    val effective_salience: Double? = null,
)

@Serializable
data class RelationCreateRequest(
    val subject: String,
    val predicate: String,
    val `object`: String,
    val kind: String? = null,
    val confidence: Double? = null,
    val pinned: Boolean? = null,
)

@Serializable
data class SearchResponse(
    val hits: List<SearchHit> = emptyList(),
    val cartridge_hits: List<SearchHit> = emptyList(),
    val query: String? = null,
) {
    @Serializable
    data class SearchHit(
        val chunk_id: Long? = null,
        val text: String? = null,
        val preview: String? = null,
        val source: String? = null,
        val score: Double? = null,
        val rrf_score: Double? = null,
    )
}

@Serializable
data class TimelineResponse(
    val items: List<TimelineItem> = emptyList(),
) {
    @Serializable
    data class TimelineItem(
        val kind: String? = null,
        val id: Long? = null,
        val source: String? = null,
        val preview: String? = null,
        val at: String? = null,
    )
}

@Serializable
data class CoreBlocksResponse(
    val blocks: List<CoreBlock> = emptyList(),
    val cap_chars: Int? = null,
) {
    @Serializable
    data class CoreBlock(
        val name: String? = null,
        val title: String? = null,
        val text: String? = null,
    )
}

@Serializable
data class CoreBlockSaveRequest(
    val name: String,
    val text: String,
)

@Serializable
data class CaptureState(
    val paused: Boolean? = null,
    val paused_until: String? = null,
    val muted_packages: List<String> = emptyList(),
)

// ---------- agent / tools / skills ----------

@Serializable
data class AgentRun(
    val id: String? = null,
    val run_id: String? = null,
    val goal: String? = null,
    val status: String? = null,
    val parent_run_id: String? = null,
    val depth: Int? = null,
    val role: String? = null,
    val started_at: String? = null,
    val error: String? = null,
    val plan: String? = null,
    val awaiting_approval: Boolean? = null,
    val steps: List<RunStep> = emptyList(),
) {
    val keyId: String get() = id ?: run_id ?: ""

    @Serializable
    data class RunStep(
        val tool: String? = null,
        val success: Boolean? = null,
        val err: String? = null,
    )
}

@Serializable
data class AgentRunsResponse(val runs: List<AgentRun> = emptyList())

@Serializable
data class StartRunRequest(
    val goal: String,
    val require_approve: Boolean? = null,
)

@Serializable
data class StartRunResponse(
    val run_id: String? = null,
    val status: String? = null,
)

@Serializable
data class ApproveRequest(val ok: Boolean? = null, val approved: Boolean? = null)

@Serializable
data class CouncilSettings(
    val settings: CouncilMode? = null,
) {
    @Serializable
    data class CouncilMode(val mode: String? = null)
}

@Serializable
data class CouncilModeRequest(val mode: String)

@Serializable
data class CustomTool(
    val name: String? = null,
    val description: String? = null,
    val runtime: String? = null,
    val permissions: List<String> = emptyList(),
    val hash: String? = null,
    val tests: Int? = null,
    val approved: Boolean? = null,
)

@Serializable
data class ToolsRegistryResponse(val custom_tools: List<CustomTool> = emptyList())

@Serializable
data class ToolTestResponse(val output: String? = null)

@Serializable
data class SkillProposal(
    val name: String? = null,
    val goal: String? = null,
    val run_id: String? = null,
    val status: String? = null,
    val created_at: String? = null,
)

@Serializable
data class SkillProposalsResponse(val proposals: List<SkillProposal> = emptyList())

// ---------- automations / inbox ----------

@Serializable
data class Automation(
    val id: Long = 0,
    val name: String? = null,
    val trigger_kind: String? = null,
    val trigger_expr: String? = null,
    val action: String? = null,
    val action_payload: String? = null,
    val enabled: Boolean? = null,
    val last_status: String? = null,
    val last_error: String? = null,
    val last_fire_at: String? = null,
    val next_fire_at: String? = null,
    val created_at: String? = null,
)

@Serializable
data class AutomationCreateRequest(
    val name: String,
    val trigger_kind: String,
    val trigger_expr: String? = null,
    val action: String,
    val action_payload: JsonElement? = null,
    val enabled: Boolean? = null,
)

@Serializable
data class AutomationFire(
    val id: Long? = null,
    val automation_id: Long? = null,
    val fired_at: String? = null,
    val status: String? = null,
    val detail: String? = null,
)

@Serializable
data class InboxNotification(
    val id: Long = 0,
    val title: String? = null,
    val body: String? = null,
    val kind: String? = null,
    val read: Boolean? = null,
    val created_at: String? = null,
    val priority_band: String? = null,
    val priority_score: Int? = null,
    val priority_reasons: List<String> = emptyList(),
)

@Serializable
data class SignalInboxResponse(
    val notifications: List<InboxNotification> = emptyList(),
    val band_counts: BandCounts? = null,
) {
    @Serializable
    data class BandCounts(
        val now: Int? = null,
        val soon: Int? = null,
        val later: Int? = null,
        val quiet: Int? = null,
    )
}

@Serializable
data class NotificationActionRequest(
    val kind: String = "notification",
    val id: Long,
    val action: String? = null, // done|snooze|dismiss|important|unimportant|task|note|mute_app
    val minutes: Int? = null,
    val days: Int? = null,
)

@Serializable
data class ActionResponse(val message: String? = null)

@Serializable
data class ProactiveLevelRequest(val level: String)

// ---------- proactive ----------

@Serializable
data class ProactiveState(
    val settings: ProactiveSettings? = null,
    val interrupts_today: Int? = null,
    val journal: List<ProactiveDecision> = emptyList(),
) {
    @Serializable
    data class ProactiveSettings(
        val level: String? = null,
        val max_interrupt_per_day: Int? = null,
    )

    @Serializable
    data class ProactiveDecision(
        val outcome: String? = null,
        val title: String? = null,
        val reason: String? = null,
        val evidence: String? = null,
        val detail: String? = null,
    )
}

// ---------- linux ----------

@Serializable
data class LinuxStatus(
    val installed: Boolean? = null,
    val mode: String? = null,
    val size_bytes: Long? = null,
    val packs: List<String> = emptyList(),
    val proot: String? = null,
)

@Serializable
data class LinuxExecRequest(val cmd: String)

@Serializable
data class LinuxExecResponse(
    val ok: Boolean? = null,
    val output: String? = null,
    val error: String? = null,
)

@Serializable
data class LinuxSessionRequest(
    val action: String,
    val name: String? = null,
    val cmd: String? = null,
)

@Serializable
data class LinuxSessionResponse(
    val output: String? = null,
    val error: String? = null,
    val session: LinuxSessionInfo? = null,
    val sessions: List<LinuxSessionInfo> = emptyList(), // action=list
) {
    @Serializable
    data class LinuxSessionInfo(
        val name: String? = null,
        val mode: String? = null,
        val last_used: String? = null,
    )
}

@Serializable
data class ProcInfo(
    val id: Long = 0,
    val name: String? = null,
    val command: String? = null,
    val status: String? = null,
    val pid: Int? = null,
    val exit_code: Int? = null,
)

@Serializable
data class Telemetry(
    val has_thermal: Boolean? = null,
    val thermal_max_c: Double? = null,
    val mem_avail_mb: Long? = null,
    val mem_total_mb: Long? = null,
    val storage_free_bytes: Long? = null,
    val battery_known: Boolean? = null,
    val battery_pct: Int? = null,
    val charging: Boolean? = null,
    val uptime_known: Boolean? = null,
    val uptime_sec: Long? = null,
    val cpus: Int? = null,
    val load_known: Boolean? = null,
)

// ---------- providers / jobs / settings ----------

@Serializable
data class Provider(
    val id: Long = 0,
    val name: String? = null,
    val kind: String? = null,
    val base_url: String? = null,
    val models: List<String> = emptyList(),
    val roles: List<String> = emptyList(),
    val enabled: Boolean? = null,
    val priority: Int? = null,
    val context_tokens: Int? = null,
    val masked_key: String? = null,
)

@Serializable
data class ProviderCreateRequest(
    val name: String,
    val kind: String,
    val base_url: String,
    val api_key: String? = null,
    val models: List<String> = emptyList(),
    val roles: List<String> = emptyList(),
    val enabled: Boolean? = null,
    val context_tokens: Int? = null,
)

@Serializable
data class ProviderPatchRequest(
    val enabled: Boolean? = null,
    val priority: Int? = null,
    val context_tokens: Int? = null,
)

@Serializable
data class JobInfo(
    val id: Long = 0,
    val name: String? = null,
    val schedule_kind: String? = null,
    val schedule_expr: String? = null,
    val action: String? = null,
    val enabled: Boolean? = null,
    val last_status: String? = null,
    val last_error: String? = null,
    val last_run_at: String? = null,
    val next_run_at: String? = null,
)

@Serializable
data class SettingsResponse(val settings: Map<String, JsonElement> = emptyMap())

// ---------- store / hardware ----------

@Serializable
data class CatalogItem(
    val id: String = "",
    val kind: String? = null,
    val name: String? = null,
    val description: String? = null,
    val size_bytes: Long? = null,
    val tier: String? = null,
    val installed: Boolean? = null,
    val installed_size: Long? = null,
    val active_job_id: String? = null,
    val needs_api_key: Boolean? = null,
    val base_url: String? = null,
    val license: String? = null,
    val params: String? = null,
    val model_tier: String? = null,
    val est_tok_s_cpu: String? = null,
    val measured_tok_s: MeasuredTokS? = null,
    /** RAM-need estimate MB (~0.6 GB/1B Q4 + headroom). Server-derived. */
    val est_ram_mb: Long? = null,
) {
    @Serializable
    data class MeasuredTokS(
        val model: String? = null,
        val provider: String? = null,
        val samples: Int? = null,
        val tok_s_median: Double? = null,
        val tok_s_min: Double? = null,
        val tok_s_max: Double? = null,
        val last_measured_at: String? = null,
        val kind: String? = null,
    )
}

@Serializable
data class CatalogResponse(val items: List<CatalogItem> = emptyList())

@Serializable
data class DownloadJob(
    val id: String = "",
    val item_id: String? = null,
    val kind: String? = null,
    val status: String? = null,
    val bytes_done: Long? = null,
    val total: Long? = null,
    val error: String? = null,
    val path: String? = null,
    val checksum: String? = null,
)

@Serializable
data class DownloadsResponse(val jobs: List<DownloadJob> = emptyList())

@Serializable
data class DownloadStartRequest(
    val item_id: String,
    val source_url: String? = null,
    val sha256: String? = null,
)

@Serializable
data class HardwareProfile(
    val device_class: String? = null,
    val ram_total_mb: Long? = null,
    val has_thermal: Boolean? = null,
    val thermal_max_c: Double? = null,
    val storage_free: Long? = null,
    val recommendation: String? = null,
    val estimate_disclaimer: String? = null,
    val npu: NpuStatus? = null,
    val geniex: GenieXStatus? = null,
    val measured: List<CatalogItem.MeasuredTokS> = emptyList(),
    val profiles: List<WorkerProfile> = emptyList(),
    val vault_scale: VaultScale? = null,
) {
    @Serializable
    data class NpuStatus(
        val status: String? = null,
        val genie_bin: String? = null,
        val lib_qnn_htp: Boolean? = null,
        val note: String? = null,
    )

    @Serializable
    data class GenieXStatus(
        val detected: Boolean? = null,
        val sdk_version: String? = null,
        val model_loaded: Boolean? = null,
        val model: String? = null,
        val runtime: String? = null,
        val compute_unit: String? = null,
    )

    @Serializable
    data class WorkerProfile(
        val name: String? = null,
        val slots: Int? = null,
        val model_tier: String? = null,
        val context_per_slot: Int? = null,
        val total_context: Int? = null,
        val est_tok_s: String? = null,
        val recommendation: String? = null,
        val measured_tok_s: CatalogItem.MeasuredTokS? = null,
    )

    @Serializable
    data class VaultScale(
        val vectors: Long? = null,
        val note: String? = null,
        val stats: Stats? = null,
    )
}

@Serializable
data class OnboardingStatus(
    val env: OnboardingEnv? = null,
    val installed_models: List<JsonElement> = emptyList(),
    val loaded_model_id: String? = null,
    val next_steps: List<String> = emptyList(),
    val ready: Boolean? = null,
    val onboarding_done: Boolean? = null,
    val voice_stt_ready: Boolean? = null,
    val voice_tts_ready: Boolean? = null,
    val linux_installed: Boolean? = null,
    val has_default_model: Boolean? = null,
    val default_model_id: String? = null,
) {
    @Serializable
    data class OnboardingEnv(
        val kind: String? = null,
        val os: String? = null,
        val arch: String? = null,
        val has_runtime: Boolean? = null,
        val runtime_path: String? = null,
        val providers_configured: Int? = null,
        val free_disk_bytes: Long? = null,
    )
}

@Serializable
data class OnboardingInstallResponse(
    val runtime_job_id: String? = null,
    val model_job_id: String? = null,
    val voice_job_ids: List<String> = emptyList(),
    val linux_job_id: String? = null,
    val packs: List<String> = emptyList(),
    val errors: List<String> = emptyList(),
)

@Serializable
data class OnboardingInstallRequest(
    val model_id: String? = null,
    val voice: String? = null, // none|stt|tts|both
    val linux: Boolean? = null,
)

@Serializable
data class ImportModelResponse(
    val id: String = "",
    val filename: String = "",
    val size: Long? = null,
    val sha256: String? = null,
    val note: String? = null,
)

// ---------- release pass: structured answer blocks + recall ----------

@Serializable
data class BlockAction(
    val kind: String = "",
    val document_id: Long? = null,
    val episode_id: Long? = null,
    val attachment_id: Long? = null,
    val url: String? = null,
    val route: String? = null,
)

@Serializable
data class BlockOption(
    val id: String? = null,
    val label: String = "",
    val text: String? = null,
    val description: String? = null,
    val source: String? = null,
    val preview: String? = null,
    val document_id: Long? = null,
    val episode_id: Long? = null,
    val attachment_id: Long? = null,
    val action: BlockAction? = null,
)

// Cronos Stage 11: adaptive questionnaire DTOs (mirror Go questionnaire.go).
@Serializable
data class QuestionnaireOption(
    val id: String = "",
    val label: String = "",
    val description: String? = null,
)

@Serializable
data class QuestionnaireQuestion(
    val id: String = "",
    val prompt: String = "",
    val options: List<QuestionnaireOption> = emptyList(),
    val allow_custom: Boolean? = null,
    val allow_none: Boolean? = null,
    val required: Boolean? = null,
)

@Serializable
data class AnswerBlock(
    val type: String = "",
    val prompt: String? = null,
    val options: List<BlockOption> = emptyList(),
    val items: List<BlockOption> = emptyList(),
    val allow_custom: Boolean? = null,
    val message: String? = null,
    // Questionnaire (Stage 11)
    val title: String? = null,
    val questions: List<QuestionnaireQuestion> = emptyList(),
    val decision_id: Long? = null,
)

@Serializable
data class BlocksEvent(val blocks: List<AnswerBlock> = emptyList())

// ---------- Cronos Stages 5/6/8/9/10: trust, decisions, mode, snapshots, connectors, skills ----------

@Serializable
data class TrustOverview(
    val grants: Map<String, Boolean> = emptyMap(),
    val high_access: Boolean = false,
    val pending_count: Int = 0,
    val note: String? = null,
)

@Serializable
data class ScopeRequest(val scope: String = "")

@Serializable
data class HighAccessRequest(val enabled: Boolean = false)

@Serializable
data class PendingDecision(
    val id: Long = 0,
    val kind: String = "",
    val scope: String? = null,
    val title: String? = null,
    val payload_json: String? = null,
    val status: String = "",
    val session_id: Long? = null,
    val episode_id: Long? = null,
    val created_at: String? = null,
)

@Serializable
data class DecisionsResponse(val decisions: List<PendingDecision> = emptyList())

@Serializable
data class DecisionAnswerRequest(
    val status: String = "answered",
    val answer: JsonElement? = null,
)

@Serializable
data class ModeResponse(
    val mode: String = "auto",
    val effective: String = "auto",
    val note: String? = null,
)

@Serializable
data class ModeRequest(val mode: String = "auto")

@Serializable
data class SnapshotManifest(
    val id: String = "",
    val created_at: String? = null,
    val reason: String = "",
    val tool: String? = null,
    val total_bytes: Long = 0,
)

@Serializable
data class SnapshotsResponse(
    val snapshots: List<SnapshotManifest> = emptyList(),
    val total_bytes: Long = 0,
    val storage_warn: Boolean = false,
    val note: String? = null,
)

@Serializable
data class ConnectorInfo(
    val provider: String = "",
    val display: String = "",
    val default_scopes: List<String> = emptyList(),
    val oauth_configured: Boolean = false,
)

@Serializable
data class ConnectorsResponse(val connectors: List<ConnectorInfo> = emptyList())

@Serializable
data class SkillLifecycle(
    val id: Long = 0,
    val name: String = "",
    val goal: String = "",
    val state: String = "permanent",
    val source_run_id: String? = null,
    val capabilities: List<String> = emptyList(),
    val run_count: Int = 0,
    val success_count: Int = 0,
    val approved: Boolean = false,
    val hash: String? = null,
    val step_count: Int = 0,
)

@Serializable
data class SkillsLifecycleResponse(val skills: List<SkillLifecycle> = emptyList())

@Serializable
data class ApproveSkillRequest(val approved: Boolean = true)

@Serializable
data class SkillStateRequest(val state: String = "")

@Serializable
data class RecallCandidate(
    val text: String? = null,
    val source: String? = null,
    val document_id: Long? = null,
    val episode_id: Long? = null,
    val attachment_id: Long? = null,
    val rrf_score: Double? = null,
)

@Serializable
data class BackupImportResponse(
    val restored: Boolean? = null,
    val manifest_present: Boolean? = null,
    val attachments_restored: Long? = null,
    val workspace_files_restored: Long? = null,
    val entries_skipped: Long? = null,
    val restart_required: Boolean? = null,
    val note: String? = null,
)

@Serializable
data class RecallResponse(
    val candidates: List<RecallCandidate> = emptyList(),
    val blocks: List<AnswerBlock> = emptyList(),
    val query: String? = null,
)

// ---------- audit ----------

@Serializable
data class AuditEntry(
    val id: Long? = null,
    val action: String? = null,
    val created_at: String? = null,
    val detail: JsonElement? = null,
)

@Serializable
data class AuditResponse(val entries: List<AuditEntry> = emptyList())

// ---------- final UI pass: profile / documents / reactions ----------

@Serializable
data class Profile(
    val assistant_name: String = "",
    val tone: String = "",
    val instructions: String = "",
)

/** Ids accepted by POST /episodes/{id}/reaction ("" removes). */
object ReactionIds {
    const val HEART = "heart"
    const val THUMB_UP = "thumb_up"
    const val THUMB_DOWN = "thumb_down"
    const val HA = "ha"
    const val EMPHASIS = "emphasis"
    const val QUESTION = "question"
    val ALL = listOf(HEART, THUMB_UP, THUMB_DOWN, HA, EMPHASIS, QUESTION)
}

@Serializable
data class ReactionRequest(val reaction: String = "")

@Serializable
data class DocumentInfo(
    val id: Long = 0,
    val title: String = "",
    val source_type: String = "",
    val source_uri: String = "",
    val chunk_count: Int = 0,
    val created_at: String = "",
)

@Serializable
data class DeleteDocumentResponse(
    val id: Long = 0,
    val deleted_chunks: Int = 0,
    val ok: Boolean? = null,
    val ann_rebuild_hint: String? = null,
)

@Serializable
data class IngestTextRequest(
    val title: String,
    val text: String,
    val kind: String = "paste",
)

@Serializable
data class IngestUrlRequest(val url: String)

@Serializable
data class IngestResponse(
    val chunks: Int = 0,
    val title: String? = null,
)

@Serializable
data class EmbeddingsStatus(
    val active_tag: String? = null,
    val fallback_tag: String? = null,
    val embedded_chunks: Int? = null,
    val total_chunks: Int? = null,
    val stale_ratio: Double? = null,
    val mode: String? = null,
    val warning: String? = null,
)

@Serializable
data class SearchDebugResponse(
    val warning: String? = null,
    val active_tag: String? = null,
)

@Serializable
data class Cartridge(
    val id: Long = 0,
    val path: String = "",
    val title: String = "",
    val enabled: Boolean = false,
    val chunk_count: Int = 0,
    val status: String = "",
)

@Serializable
data class PairedDevice(
    val index: Int = 0,
    val label: String = "",
    val created_at: String = "",
    val last_seen: String = "",
)

@Serializable
data class CaptureSetRequest(val paused: Boolean)

@Serializable
data class ToggleCartridgeRequest(val enabled: Boolean)

@Serializable
data class UpdateStatus(
    val available: Boolean? = null,
    val version: String? = null,
    val staged: Boolean? = null,
    val status: String? = null,
)

/** Daemon error used when a non-2xx response carries no parseable body. */
class ApiException(
    val statusCode: Int,
    message: String,
    cause: Throwable? = null,
) : Exception(message, cause)
