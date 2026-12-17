package com.cognos.data.api

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.flow
import kotlinx.coroutines.flow.flowOn
import kotlinx.coroutines.withContext
import kotlinx.serialization.KSerializer
import kotlinx.serialization.builtins.ListSerializer
import kotlinx.serialization.builtins.MapSerializer
import kotlinx.serialization.builtins.serializer
import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonPrimitive
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.MultipartBody
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.asRequestBody
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import java.io.File
import java.io.IOException
import java.net.SocketTimeoutException
import java.net.URLEncoder
import java.util.concurrent.TimeUnit

/** Outcome of a health probe: distinguishes bad token from unreachable. */
sealed interface HealthProbe {
    data object Connected : HealthProbe
    data object Unauthorized : HealthProbe
    data class Unreachable(val reason: String) : HealthProbe
}

/**
 * Native client for the cognos daemon REST + SSE + WS surface.
 *
 * - Bearer token comes from [tokenProvider] (Keystore-backed store) and is
 *   taken fresh per request, so token changes apply without rebuilding.
 * - Errors surface as [ApiException] with the HTTP status; the token is
 *   never included in messages or logs.
 * - Chat uses the Go SSE wire format: `event: <name>\ndata: <json>\n\n`.
 */
class CognosApi(
    private val tokenProvider: () -> String,
    @Volatile var baseUrl: String = DEFAULT_BASE_URL,
    private val client: OkHttpClient = defaultClient(),
) {
    val json: Json = Json {
        ignoreUnknownKeys = true
        coerceInputValues = true
    }

    private fun token(): String = tokenProvider().trim()

    private fun url(path: String): String =
        baseUrl.trimEnd('/') + "/" + path.trimStart('/')

    private fun authed(request: Request.Builder): Request.Builder {
        val t = token()
        if (t.isNotEmpty()) request.header("Authorization", "Bearer $t")
        return request
    }

    private fun errorMessage(text: String, code: Int): String =
        runCatching {
            json.decodeFromString(ApiErrorBody.serializer(), text).error?.message
        }.getOrNull() ?: text.take(200).ifBlank { "HTTP $code" }

    // ---------- connection probe ----------

    suspend fun probeHealthDetailed(): HealthProbe = withContext(Dispatchers.IO) {
        val req = authed(Request.Builder().url(url("/api/v1/health")).get()).build()
        try {
            client.newCall(req).execute().use { resp ->
                when {
                    resp.isSuccessful -> HealthProbe.Connected
                    resp.code == 401 || resp.code == 403 -> HealthProbe.Unauthorized
                    else -> HealthProbe.Unreachable("HTTP ${resp.code}")
                }
            }
        } catch (e: CancellationException) {
            throw e
        } catch (e: SocketTimeoutException) {
            HealthProbe.Unreachable("timed out")
        } catch (e: IOException) {
            HealthProbe.Unreachable(e.message ?: "network error")
        }
    }

    /**
     * Blocking reachability check for non-coroutine callers (service
     * heartbeat). Short timeouts; never logs the token. True only on 2xx.
     */
    fun probeHealthBlocking(): Boolean {
        val req = authed(Request.Builder().url(url("/api/v1/health")).get()).build()
        return try {
            val short = client.newBuilder()
                .connectTimeout(1500, TimeUnit.MILLISECONDS)
                .readTimeout(1500, TimeUnit.MILLISECONDS)
                .build()
            short.newCall(req).execute().use { resp -> resp.isSuccessful }
        } catch (_: Exception) {
            false
        }
    }

    // ---------- chat SSE ----------

    fun streamChat(request: ChatRequest): Flow<ChatSse> = flow {
        val jsonBody = json.encodeToString(ChatRequest.serializer(), request)
        val rb = Request.Builder()
            .url(url("/api/v1/chat"))
            .header("Content-Type", "application/json")
            .header("Accept", "text/event-stream")
            .post(jsonBody.toRequestBody("application/json".toMediaType()))
        val call = client.newCall(authed(rb).build())
        try {
            call.execute().use { resp ->
                if (!resp.isSuccessful) {
                    val text = resp.body?.string().orEmpty()
                    emit(ChatSse.Failed(errorMessage(text, resp.code)))
                    return@use
                }
                val buffered = resp.body?.source()?.buffer() ?: run {
                    emit(ChatSse.Failed("empty response"))
                    return@use
                }
                var eventName = "message"
                while (true) {
                    val line = buffered.readUtf8Line() ?: break
                    when {
                        line.startsWith("event:") -> eventName = line.removePrefix("event:").trim()
                        line.startsWith("data:") -> emit(parseChatEvent(eventName, line.removePrefix("data:").trim(), json))
                        line.isBlank() -> eventName = "message"
                    }
                }
            }
        } catch (e: CancellationException) {
            throw e
        } catch (e: IOException) {
            emit(ChatSse.Failed(e.message ?: "connection lost"))
        } finally {
            call.cancel()
        }
    }.flowOn(Dispatchers.IO)

    // ---------- typed endpoints ----------

    suspend fun health(): Health = getJson("/api/v1/health", Health.serializer())
    suspend fun readiness(): Readiness = getJson("/api/v1/readiness", Readiness.serializer())
    suspend fun stats(): Stats = getJson("/api/v1/stats", Stats.serializer())
    suspend fun today(): Today = getJson("/api/v1/today", Today.serializer())

    suspend fun sessions(): List<Session> = getList("/api/v1/sessions", Session.serializer())
    suspend fun createSession(title: String = "", mode: String = "auto_hybrid"): Long =
        postJson("/api/v1/sessions", CreateSessionRequest(title, mode), CreateSessionResponse.serializer()).id
    suspend fun episodes(sessionId: Long): List<Episode> =
        getList("/api/v1/sessions/$sessionId/episodes", Episode.serializer())

    suspend fun ecoState(): EcoState = getJson("/api/v1/eco", EcoState.serializer())
    suspend fun setEco(body: EcoUpdateRequest) = postEmpty("/api/v1/eco", body)

    // Cronos Stage 11: trust / decisions / mode / snapshots / connectors / skills.
    suspend fun trustOverview(): TrustOverview = getJson("/api/v1/trust", TrustOverview.serializer())
    suspend fun grantScope(scope: String) = postEmpty("/api/v1/trust/grant", ScopeRequest(scope))
    suspend fun revokeScope(scope: String) = postEmpty("/api/v1/trust/revoke", ScopeRequest(scope))
    suspend fun setHighAccess(enabled: Boolean) = postEmpty("/api/v1/trust/high-access", HighAccessRequest(enabled))
    suspend fun pendingDecisions(limit: Int = 50): List<PendingDecision> =
        getJson("/api/v1/decisions?status=pending&limit=$limit", DecisionsResponse.serializer()).decisions
    suspend fun answerDecision(id: Long, status: String, answerJson: String) {
        // answerJson is raw JSON object text (kept opaque, server-validated).
        val answerEl = runCatching { json.parseToJsonElement(answerJson) }.getOrNull()
        postEmpty("/api/v1/decisions/$id/answer", DecisionAnswerRequest(status, answerEl))
    }
    suspend fun cronosMode(): ModeResponse = getJson("/api/v1/mode", ModeResponse.serializer())
    suspend fun setCronosMode(mode: String) = postEmpty("/api/v1/mode", ModeRequest(mode))
    suspend fun snapshots(): SnapshotsResponse = getJson("/api/v1/snapshots", SnapshotsResponse.serializer())
    suspend fun restoreSnapshot(id: String) = postEmpty("/api/v1/snapshots/$id/restore", EmptyBody)
    suspend fun connectors(): List<ConnectorInfo> =
        getJson("/api/v1/connectors", ConnectorsResponse.serializer()).connectors
    suspend fun skillsLifecycle(): List<SkillLifecycle> =
        getJson("/api/v1/skills/lifecycle", SkillsLifecycleResponse.serializer()).skills
    suspend fun promoteSkill(id: Long) = postEmpty("/api/v1/skills/$id/promote", ApproveSkillRequest(true))
    suspend fun setSkillState(id: Long, state: String) = postEmpty("/api/v1/skills/$id/state", SkillStateRequest(state))
    suspend fun quietHours(): QuietHours = getJson("/api/v1/eco/quiet-hours", QuietHours.serializer())
    suspend fun createTask(text: String): TaskCreated =
        postJson("/api/v1/tasks", TaskCreateRequest(text), TaskCreated.serializer())

    suspend fun relations(active: Boolean = true, subject: String? = null, limit: Int = 200): List<Relation> {
        val q = buildString {
            append("/api/v1/graph/relations?limit=").append(limit)
            append("&active=").append(active)
            if (!subject.isNullOrBlank()) append("&subject=").append(URLEncoder.encode(subject, "UTF-8"))
        }
        return getList(q, Relation.serializer())
    }
    suspend fun createRelation(req: RelationCreateRequest) = postEmpty("/api/v1/graph/relations", req)
    suspend fun entities(kind: String? = null): List<Entity> {
        val path = if (kind.isNullOrBlank()) "/api/v1/graph/entities"
        else "/api/v1/graph/entities?kind=" + URLEncoder.encode(kind, "UTF-8")
        return getList(path, Entity.serializer())
    }
    suspend fun search(query: String, limit: Int = 20): SearchResponse {
        val q = "/api/v1/search?q=" + URLEncoder.encode(query, "UTF-8") + "&limit=$limit"
        return getJson(q, SearchResponse.serializer())
    }
    suspend fun timeline(day: String? = null, before: String? = null, limit: Int = 40): TimelineResponse {
        val params = mutableListOf("limit=$limit")
        if (!day.isNullOrBlank()) params += "day=$day"
        if (!before.isNullOrBlank()) params += "before=" + URLEncoder.encode(before, "UTF-8")
        return getJson("/api/v1/memory/timeline?" + params.joinToString("&"), TimelineResponse.serializer())
    }
    suspend fun coreBlocks(): CoreBlocksResponse = getJson("/api/v1/memory/core-blocks", CoreBlocksResponse.serializer())
    suspend fun saveCoreBlock(name: String, text: String) =
        postEmpty("/api/v1/memory/core-blocks", CoreBlockSaveRequest(name, text))
    suspend fun captureState(): CaptureState = getJson("/api/v1/memory/capture", CaptureState.serializer())

    suspend fun agentRuns(limit: Int = 30): List<AgentRun> =
        getJson("/api/v1/agent/runs?limit=$limit", AgentRunsResponse.serializer()).runs
    suspend fun agentRun(id: String): AgentRun = getJson("/api/v1/agent/runs/$id", AgentRun.serializer())
    suspend fun startRun(goal: String, requireApprove: Boolean): StartRunResponse =
        postJson("/api/v1/agent/runs", StartRunRequest(goal, requireApprove), StartRunResponse.serializer())
    suspend fun approveRun(id: String, ok: Boolean) =
        postEmpty("/api/v1/agent/runs/$id/approve", ApproveRequest(ok = ok, approved = ok))
    suspend fun councilSettings(): CouncilSettings =
        getJson("/api/v1/agent/council-settings", CouncilSettings.serializer())
    suspend fun setCouncilMode(mode: String) = postEmpty("/api/v1/agent/council-settings", CouncilModeRequest(mode))
    suspend fun toolsRegistry(): List<CustomTool> =
        getJson("/api/v1/tools/registry", ToolsRegistryResponse.serializer()).custom_tools
    suspend fun skillProposals(): List<SkillProposal> =
        getJson("/api/v1/skills/proposals", SkillProposalsResponse.serializer()).proposals

    suspend fun automations(): List<Automation> = getList("/api/v1/automations", Automation.serializer())
    suspend fun automationFires(id: Long): List<AutomationFire> =
        getList("/api/v1/automations/$id/fires", AutomationFire.serializer())
    suspend fun signalInbox(band: String? = null): SignalInboxResponse {
        val path = if (band.isNullOrBlank()) "/api/v1/notifications/signal"
        else "/api/v1/notifications/signal?band=$band"
        return getJson(path, SignalInboxResponse.serializer())
    }
    suspend fun proactive(): ProactiveState = getJson("/api/v1/proactive", ProactiveState.serializer())

    suspend fun notificationAction(req: NotificationActionRequest) =
        postEmpty("/api/v1/notifications/action", req)

    suspend fun toolAction(name: String, action: String): ToolTestResponse? {
        val path = "/api/v1/tools/" + URLEncoder.encode(name, "UTF-8") + "/" + action
        return if (action == "test") {
            postJson(path, EmptyBody, ToolTestResponse.serializer())
        } else {
            postEmpty(path, EmptyBody)
            null
        }
    }

    suspend fun deleteTool(name: String) {
        val path = "/api/v1/tools/" + URLEncoder.encode(name, "UTF-8")
        withContext(Dispatchers.IO) {
            val req = authed(Request.Builder().url(url(path)).delete()).build()
            client.newCall(req).execute().use { resp ->
                val text = resp.body?.string().orEmpty()
                if (!resp.isSuccessful) throw ApiException(resp.code, errorMessage(text, resp.code))
            }
        }
    }

    suspend fun proposalAction(name: String, action: String) {
        val path = "/api/v1/skills/proposals/" + URLEncoder.encode(name, "UTF-8") + "/" + action
        postEmpty(path, EmptyBody)
    }

    suspend fun setProactiveLevel(level: String) = postEmpty("/api/v1/proactive", ProactiveLevelRequest(level))
    suspend fun evaluateProactive() = postEmpty("/api/v1/proactive/evaluate", EmptyBody)

    suspend fun startDownload(itemId: String) =
        postJson("/api/v1/store/downloads", DownloadStartRequest(itemId), DownloadJob.serializer())
    suspend fun cancelDownload(jobId: String) = postEmpty("/api/v1/store/downloads/$jobId/cancel", EmptyBody)
    suspend fun resumeDownload(jobId: String) = postEmpty("/api/v1/store/downloads/$jobId/resume", EmptyBody)
    suspend fun loadModel(itemId: String) =
        postEmpty("/api/v1/store/models/" + URLEncoder.encode(itemId, "UTF-8") + "/load", EmptyBody)
    suspend fun unloadModel() = postEmpty("/api/v1/store/models/unload", EmptyBody)
    suspend fun deleteStoreItem(itemId: String) {
        val path = "/api/v1/store/items/" + URLEncoder.encode(itemId, "UTF-8")
        withContext(Dispatchers.IO) {
            val req = authed(Request.Builder().url(url(path)).delete()).build()
            client.newCall(req).execute().use { resp ->
                val text = resp.body?.string().orEmpty()
                if (!resp.isSuccessful) throw ApiException(resp.code, errorMessage(text, resp.code))
            }
        }
    }
    suspend fun probeQnn() = postEmpty("/api/v1/hardware/qnn-probe", EmptyBody)
    suspend fun probeGenieX() = postEmpty("/api/v1/geniex/probe", EmptyBody)
    suspend fun consolidateNow() = postEmpty("/api/v1/consolidate", EmptyBody)

    suspend fun linuxStatus(): LinuxStatus = getJson("/api/v1/linux/status", LinuxStatus.serializer())
    suspend fun linuxExec(cmd: String): LinuxExecResponse =
        postJson("/api/v1/linux/exec", LinuxExecRequest(cmd), LinuxExecResponse.serializer())
    suspend fun linuxSession(action: String, name: String, cmd: String?): LinuxSessionResponse =
        postJson("/api/v1/linux/sessions", LinuxSessionRequest(action, name, cmd), LinuxSessionResponse.serializer())
    suspend fun processes(): List<ProcInfo> = getList("/api/v1/processes", ProcInfo.serializer())
    /** POST /api/v1/processes/{id}/stop (daemon-supervised processes only). */
    suspend fun stopProcess(id: Long) = postEmpty("/api/v1/processes/$id/stop", EmptyBody)
    suspend fun telemetry(): Telemetry = getJson("/api/v1/device/telemetry", Telemetry.serializer())

    suspend fun providers(): List<Provider> = getList("/api/v1/providers", Provider.serializer())
    suspend fun jobs(): List<JobInfo> = getList("/api/v1/jobs", JobInfo.serializer())

    suspend fun catalog(): List<CatalogItem> =
        getJson("/api/v1/store/catalog", CatalogResponse.serializer()).items
    suspend fun downloads(): List<DownloadJob> =
        getJson("/api/v1/store/downloads", DownloadsResponse.serializer()).jobs
    suspend fun hardware(): HardwareProfile = getJson("/api/v1/hardware", HardwareProfile.serializer())
    suspend fun onboardingStatus(): OnboardingStatus =
        getJson("/api/v1/onboarding/status", OnboardingStatus.serializer())
    suspend fun onboardingInstall(): OnboardingInstallResponse =
        postJson("/api/v1/onboarding/install", EmptyBody, OnboardingInstallResponse.serializer())

    /** Release pass: chosen-model/voice/linux install (empty = legacy defaults). */
    suspend fun onboardingInstall(req: OnboardingInstallRequest): OnboardingInstallResponse =
        postJson("/api/v1/onboarding/install", req, OnboardingInstallResponse.serializer())

    /** Persist onboarding completion (allow-listed onboarding_v1). */
    suspend fun saveOnboardingDone(choicesJson: String) {
        putSettings(mapOf("onboarding_v1" to choicesJson))
    }

    /** Import the user's own .gguf model file (SAF copy → daemon models dir). */
    suspend fun importModel(file: File, name: String = file.name): ImportModelResponse = withContext(Dispatchers.IO) {
        val part = MultipartBody.Builder()
            .setType(MultipartBody.FORM)
            .addFormDataPart("file", name, file.asRequestBody())
            .build()
        val req = authed(Request.Builder().url(url("/api/v1/store/models/import")).post(part)).build()
        client.newCall(req).execute().use { resp ->
            val text = resp.body?.string().orEmpty()
            if (!resp.isSuccessful) throw ApiException(resp.code, errorMessage(text, resp.code))
            json.decodeFromString(ImportModelResponse.serializer(), text)
        }
    }

    /** Encrypted backup download (?encrypted=1&passphrase=…) to [dest]. */
    suspend fun backupEncryptedTo(dest: File, passphrase: String): Long = withContext(Dispatchers.IO) {
        val q = "/api/v1/backup?encrypted=1&passphrase=" + URLEncoder.encode(passphrase, "UTF-8")
        val req = authed(Request.Builder().url(url(q)).get()).build()
        var written = 0L
        client.newCall(req).execute().use { resp ->
            val text = if (resp.isSuccessful) "" else resp.body?.string().orEmpty()
            if (!resp.isSuccessful) throw ApiException(resp.code, errorMessage(text, resp.code))
            resp.body?.byteStream()?.use { input ->
                dest.outputStream().use { out ->
                    val buf = ByteArray(64 * 1024)
                    while (true) {
                        val n = input.read(buf)
                        if (n < 0) break
                        out.write(buf, 0, n)
                        written += n
                    }
                }
            }
        }
        written
    }

    /** File/conversation recall preview (same endpoint the agent tool uses). */
    suspend fun recallFiles(query: String, limit: Int = 9, cloud: Boolean = false): RecallResponse {
        val q = "/api/v1/recall?q=" + URLEncoder.encode(query, "UTF-8") + "&limit=$limit" +
            (if (cloud) "&cloud=1" else "")
        return getJson(q, RecallResponse.serializer())
    }
    suspend fun audit(limit: Int = 50): List<AuditEntry> =
        getJson("/api/v1/audit?limit=$limit", AuditResponse.serializer()).entries

    // ---------- final UI pass: profile / settings / reactions / knowledge ----------

    suspend fun settings(): Map<String, String> =
        getJson("/api/v1/settings", MapSerializer(String.serializer(), String.serializer()))

    /** Writes allow-listed keys only (daemon rejects others by name). */
    suspend fun putSettings(values: Map<String, String>) {
        val body = values.entries.joinToString(",", "{", "}") { (k, v) ->
            "\"$k\":${json.encodeToString(String.serializer(), v)}"
        }
        withContext(Dispatchers.IO) {
            val req = authed(
                Request.Builder().url(url("/api/v1/settings"))
                    .post(body.toRequestBody("application/json".toMediaType())),
            ).build()
            client.newCall(req).execute().use { resp ->
                val text = resp.body?.string().orEmpty()
                if (!resp.isSuccessful) throw ApiException(resp.code, errorMessage(text, resp.code))
            }
        }
    }

    suspend fun profile(): Profile = getJson("/api/v1/profile", Profile.serializer())

    suspend fun saveProfile(p: Profile): Profile =
        postJson("/api/v1/profile", p, Profile.serializer())

    suspend fun setReaction(episodeId: Long, reaction: String) =
        postEmpty("/api/v1/episodes/$episodeId/reaction", ReactionRequest(reaction))

    suspend fun documents(): List<DocumentInfo> =
        getList("/api/v1/documents", DocumentInfo.serializer())

    suspend fun deleteDocument(id: Long): DeleteDocumentResponse =
        withContext(Dispatchers.IO) {
            val req = authed(Request.Builder().url(url("/api/v1/documents/$id")).delete()).build()
            client.newCall(req).execute().use { resp ->
                val text = resp.body?.string().orEmpty()
                if (!resp.isSuccessful) throw ApiException(resp.code, errorMessage(text, resp.code))
                json.decodeFromString(DeleteDocumentResponse.serializer(), text)
            }
        }

    suspend fun ingestText(title: String, text: String, kind: String = "paste"): IngestResponse =
        postJson("/api/v1/ingest", IngestTextRequest(title, text, kind), IngestResponse.serializer())

    suspend fun ingestUrl(url: String): IngestResponse =
        postJson("/api/v1/ingest/url", IngestUrlRequest(url), IngestResponse.serializer())

    /** Multipart file ingest (25MB server cap). Chunks+embeds server-side. */
    suspend fun ingestFile(file: File, name: String = file.name): IngestResponse = withContext(Dispatchers.IO) {
        val part = MultipartBody.Builder()
            .setType(MultipartBody.FORM)
            .addFormDataPart("file", name, file.asRequestBody())
            .build()
        val req = authed(Request.Builder().url(url("/api/v1/ingest")).post(part)).build()
        client.newCall(req).execute().use { resp ->
            val text = resp.body?.string().orEmpty()
            if (!resp.isSuccessful) throw ApiException(resp.code, errorMessage(text, resp.code))
            json.decodeFromString(IngestResponse.serializer(), text)
        }
    }

    suspend fun embeddingsStatus(): EmbeddingsStatus =
        getJson("/api/v1/embeddings/status", EmbeddingsStatus.serializer())

    suspend fun searchDebug(): SearchDebugResponse =
        getJson("/api/v1/search/debug", SearchDebugResponse.serializer())

    suspend fun reembed() = postEmpty("/api/v1/embeddings/reembed", EmptyBody)
    suspend fun annRebuild() = postEmpty("/api/v1/embeddings/ann/rebuild", EmptyBody)

    suspend fun cartridges(): List<Cartridge> =
        getList("/api/v1/cartridges", Cartridge.serializer())

    suspend fun toggleCartridge(id: Long, enabled: Boolean?) {
        // Server toggles when enabled is null/absent; pass explicit when known.
        if (enabled == null) postEmpty("/api/v1/cartridges/$id/toggle", EmptyBody)
        else postJson("/api/v1/cartridges/$id/toggle", ToggleCartridgeRequest(enabled), EmptyBody.serializer())
    }

    suspend fun voiceStatus(): VoiceStatus = getJson("/api/v1/voice/status", VoiceStatus.serializer())

    suspend fun updateStatus(): UpdateStatus = getJson("/api/v1/update/status", UpdateStatus.serializer())
    suspend fun updateCheck() = postEmpty("/api/v1/update/check", EmptyBody)
    suspend fun updateStage() = postEmpty("/api/v1/update/stage", EmptyBody)

    /** Same-date memories from earlier years (items: kind/id/at/year/text). */
    suspend fun onThisDay(): TimelineResponse =
        getJson("/api/v1/memory/onthisday", TimelineResponse.serializer())

    /** Facts valid at instant [rfc3339] (items with text/at). */
    suspend fun asOf(rfc3339: String): TimelineResponse {
        val q = "/api/v1/memory/asof?t=" + URLEncoder.encode(rfc3339, "UTF-8")
        return getJson(q, TimelineResponse.serializer())
    }

    suspend fun capturePause(paused: Boolean): CaptureState {
        // Existing endpoint toggles/sets capture state; send explicit flag.
        return postJson("/api/v1/memory/capture", CaptureSetRequest(paused), CaptureState.serializer())
    }

    // ---------- settings panel support ----------

    /** Paired-device labels only (never tokens/hashes). */
    suspend fun pairingDevices(): List<PairedDevice> =
        getList("/api/v1/pairing/devices", PairedDevice.serializer())

    suspend fun revokePairedDevice(index: Int) {
        withContext(Dispatchers.IO) {
            val req = authed(
                Request.Builder().url(url("/api/v1/pairing/revoke?index=$index")).delete(),
            ).build()
            client.newCall(req).execute().use { resp ->
                val text = resp.body?.string().orEmpty()
                if (!resp.isSuccessful) throw ApiException(resp.code, errorMessage(text, resp.code))
            }
        }
    }

    /** Downloads the vault backup ZIP to [dest]; returns bytes written. */
    suspend fun backupTo(dest: File): Long = withContext(Dispatchers.IO) {
        val req = authed(Request.Builder().url(url("/api/v1/backup")).get()).build()
        var written = 0L
        client.newCall(req).execute().use { resp ->
            val text = if (resp.isSuccessful) "" else resp.body?.string().orEmpty()
            if (!resp.isSuccessful) throw ApiException(resp.code, errorMessage(text, resp.code))
            resp.body?.byteStream()?.use { input ->
                dest.outputStream().use { out ->
                    val buf = ByteArray(64 * 1024)
                    while (true) {
                        val n = input.read(buf)
                        if (n < 0) break
                        out.write(buf, 0, n)
                        written += n
                    }
                }
            }
        }
        written
    }

    /** Imports a backup ZIP (multipart file + optional passphrase field). */
    suspend fun backupImport(file: File, passphrase: String? = null): BackupImportResponse = withContext(Dispatchers.IO) {
        val b = MultipartBody.Builder().setType(MultipartBody.FORM)
            .addFormDataPart("file", file.name, file.asRequestBody())
        if (!passphrase.isNullOrBlank()) {
            b.addFormDataPart("passphrase", passphrase)
        }
        val req = authed(Request.Builder().url(url("/api/v1/backup/import")).post(b.build())).build()
        client.newCall(req).execute().use { resp ->
            val text = resp.body?.string().orEmpty()
            if (!resp.isSuccessful) throw ApiException(resp.code, errorMessage(text, resp.code))
            runCatching { json.decodeFromString(BackupImportResponse.serializer(), text) }
                .getOrDefault(BackupImportResponse(restored = true))
        }
    }

    suspend fun deleteRelation(id: Long) {
        withContext(Dispatchers.IO) {
            val req = authed(Request.Builder().url(url("/api/v1/graph/relations/$id")).delete()).build()
            client.newCall(req).execute().use { resp ->
                val text = resp.body?.string().orEmpty()
                if (!resp.isSuccessful) throw ApiException(resp.code, errorMessage(text, resp.code))
            }
        }
    }

    // ---------- uploads ----------

    suspend fun uploadAttachment(file: File, name: String = file.name): Attachment = withContext(Dispatchers.IO) {
        val part = MultipartBody.Builder()
            .setType(MultipartBody.FORM)
            .addFormDataPart("file", name, file.asRequestBody())
            .build()
        val req = authed(Request.Builder().url(url("/api/v1/attachments")).post(part)).build()
        client.newCall(req).execute().use { resp ->
            val text = resp.body?.string().orEmpty()
            if (!resp.isSuccessful) throw ApiException(resp.code, errorMessage(text, resp.code))
            json.decodeFromString(Attachment.serializer(), text)
        }
    }

    suspend fun transcribeVoice(file: File): TranscribeResponse = withContext(Dispatchers.IO) {
        val part = MultipartBody.Builder()
            .setType(MultipartBody.FORM)
            .addFormDataPart("audio", file.name, file.asRequestBody())
            .build()
        val req = authed(Request.Builder().url(url("/api/v1/voice/transcribe")).post(part)).build()
        client.newCall(req).execute().use { resp ->
            val text = resp.body?.string().orEmpty()
            if (!resp.isSuccessful) throw ApiException(resp.code, errorMessage(text, resp.code))
            json.decodeFromString(TranscribeResponse.serializer(), text)
        }
    }

    // ---------- websockets ----------

    fun ptyFlow(): Flow<String> = socketFlow("/api/v1/ws/pty")
    fun eventsFlow(): Flow<String> = socketFlow("/api/v1/ws/events")

    private fun socketFlow(path: String): Flow<String> = flow {
        val wsUrl = url(path).replace("http://", "ws://").replace("https://", "wss://") +
            "?token=" + URLEncoder.encode(token(), "UTF-8")
        val request = Request.Builder().url(wsUrl).build()
        val channel = Channel<String>(64)
        val socket = client.newWebSocket(request, object : WebSocketListener() {
            override fun onMessage(webSocket: WebSocket, text: String) {
                channel.trySend(text)
            }

            override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) {
                channel.close(t)
            }

            override fun onClosed(webSocket: WebSocket, code: Int, reason: String) {
                channel.close()
            }
        })
        try {
            for (msg in channel) emit(msg)
        } finally {
            runCatching { socket.cancel() }
            channel.close()
        }
    }.flowOn(Dispatchers.IO)

    // ---------- plumbing ----------

    @kotlinx.serialization.Serializable
    object EmptyBody

    private suspend fun <T> getJson(path: String, serializer: KSerializer<T>): T = withContext(Dispatchers.IO) {
        val req = authed(Request.Builder().url(url(path)).get()).build()
        client.newCall(req).execute().use { resp ->
            val text = resp.body?.string().orEmpty()
            if (!resp.isSuccessful) throw ApiException(resp.code, errorMessage(text, resp.code))
            json.decodeFromString(serializer, text)
        }
    }

    private suspend fun <T> getList(path: String, serializer: KSerializer<T>): List<T> = withContext(Dispatchers.IO) {
        val req = authed(Request.Builder().url(url(path)).get()).build()
        client.newCall(req).execute().use { resp ->
            val text = resp.body?.string().orEmpty()
            if (!resp.isSuccessful) throw ApiException(resp.code, errorMessage(text, resp.code))
            json.decodeFromJsonElement(ListSerializer(serializer), json.parseToJsonElement(text))
        }
    }

    private suspend fun <T> postJson(path: String, body: Any, serializer: KSerializer<T>): T =
        withContext(Dispatchers.IO) {
            val encoded = encodeBody(body)
            val req = authed(
                Request.Builder().url(url(path))
                    .post(encoded.toRequestBody("application/json".toMediaType()))
            ).build()
            client.newCall(req).execute().use { resp ->
                val text = resp.body?.string().orEmpty()
                if (!resp.isSuccessful) throw ApiException(resp.code, errorMessage(text, resp.code))
                if (text.isBlank()) throw ApiException(resp.code, "empty response")
                json.decodeFromString(serializer, text)
            }
        }

    private suspend fun postEmpty(path: String, body: Any?) {
        withContext(Dispatchers.IO) {
            val encoded = if (body == null) "{}" else encodeBody(body)
            val req = authed(
                Request.Builder().url(url(path))
                    .post(encoded.toRequestBody("application/json".toMediaType()))
            ).build()
            client.newCall(req).execute().use { resp ->
                val text = resp.body?.string().orEmpty()
                if (!resp.isSuccessful) throw ApiException(resp.code, errorMessage(text, resp.code))
            }
        }
    }

    private fun encodeBody(body: Any): String = when (body) {
        is EcoUpdateRequest -> json.encodeToString(EcoUpdateRequest.serializer(), body)
        is TaskCreateRequest -> json.encodeToString(TaskCreateRequest.serializer(), body)
        is RelationCreateRequest -> json.encodeToString(RelationCreateRequest.serializer(), body)
        is CoreBlockSaveRequest -> json.encodeToString(CoreBlockSaveRequest.serializer(), body)
        is StartRunRequest -> json.encodeToString(StartRunRequest.serializer(), body)
        is ApproveRequest -> json.encodeToString(ApproveRequest.serializer(), body)
        is CouncilModeRequest -> json.encodeToString(CouncilModeRequest.serializer(), body)
        is LinuxExecRequest -> json.encodeToString(LinuxExecRequest.serializer(), body)
        is LinuxSessionRequest -> json.encodeToString(LinuxSessionRequest.serializer(), body)
        is CreateSessionRequest -> json.encodeToString(CreateSessionRequest.serializer(), body)
        is NotificationActionRequest -> json.encodeToString(NotificationActionRequest.serializer(), body)
        is ProactiveLevelRequest -> json.encodeToString(ProactiveLevelRequest.serializer(), body)
        is DownloadStartRequest -> json.encodeToString(DownloadStartRequest.serializer(), body)
        is Profile -> json.encodeToString(Profile.serializer(), body)
        is ReactionRequest -> json.encodeToString(ReactionRequest.serializer(), body)
        is IngestTextRequest -> json.encodeToString(IngestTextRequest.serializer(), body)
        is IngestUrlRequest -> json.encodeToString(IngestUrlRequest.serializer(), body)
        is CaptureSetRequest -> json.encodeToString(CaptureSetRequest.serializer(), body)
        is ToggleCartridgeRequest -> json.encodeToString(ToggleCartridgeRequest.serializer(), body)
        is ScopeRequest -> json.encodeToString(ScopeRequest.serializer(), body)
        is HighAccessRequest -> json.encodeToString(HighAccessRequest.serializer(), body)
        is DecisionAnswerRequest -> json.encodeToString(DecisionAnswerRequest.serializer(), body)
        is ModeRequest -> json.encodeToString(ModeRequest.serializer(), body)
        is ApproveSkillRequest -> json.encodeToString(ApproveSkillRequest.serializer(), body)
        is SkillStateRequest -> json.encodeToString(SkillStateRequest.serializer(), body)
        is EmptyBody -> "{}"
        else -> throw IllegalArgumentException("unsupported body type ${body::class}")
    }

    companion object {
        const val DEFAULT_BASE_URL = "http://127.0.0.1:8080"

        fun defaultClient(): OkHttpClient = OkHttpClient.Builder()
            .connectTimeout(5, TimeUnit.SECONDS)
            .readTimeout(0, TimeUnit.SECONDS) // SSE/WS are long-lived; cancel via Job
            .writeTimeout(30, TimeUnit.SECONDS)
            .callTimeout(0, TimeUnit.SECONDS)
            .build()

        /** Parse one SSE block payload. Exposed for unit tests. */
        fun parseChatEvent(eventName: String, data: String, json: Json): ChatSse = when (eventName) {
            "delta" -> runCatching {
                val text = (json.parseToJsonElement(data) as? kotlinx.serialization.json.JsonObject)
                    ?.get("text")?.let { (it as? JsonPrimitive)?.contentOrNull() } ?: ""
                ChatSse.Delta(text)
            }.getOrElse { ChatSse.Delta("") }
            "trace_partial" -> runCatching {
                val sid = (json.parseToJsonElement(data) as? kotlinx.serialization.json.JsonObject)
                    ?.get("session_id")?.let { (it as? JsonPrimitive)?.contentOrNull()?.toLongOrNull() }
                ChatSse.TracePartial(sid)
            }.getOrElse { ChatSse.TracePartial(null) }
            "agent_status" -> runCatching {
                val obj = json.parseToJsonElement(data) as? kotlinx.serialization.json.JsonObject
                val runId = obj?.get("run_id")?.let { (it as? JsonPrimitive)?.contentOrNull() }
                val status = obj?.get("status")?.let { (it as? JsonPrimitive)?.contentOrNull() }
                ChatSse.AgentStatus(runId, status)
            }.getOrElse { ChatSse.AgentStatus(null, null) }
            "tool_step" -> runCatching {
                ChatSse.ToolStep(json.decodeFromString(ChatToolStep.serializer(), data))
            }.getOrElse { ChatSse.ToolStep(ChatToolStep()) }
            "blocks" -> runCatching {
                ChatSse.Blocks(json.decodeFromString(BlocksEvent.serializer(), data).blocks)
            }.getOrElse { ChatSse.Blocks(emptyList()) }
            "done" -> runCatching { ChatSse.Done(json.decodeFromString(ChatDone.serializer(), data)) }
                .getOrElse { ChatSse.Failed("bad done event") }
            "error" -> runCatching {
                val msg = (json.parseToJsonElement(data) as? kotlinx.serialization.json.JsonObject)
                    ?.get("message")?.let { (it as? JsonPrimitive)?.contentOrNull() } ?: "stream error"
                ChatSse.Failed(msg)
            }.getOrElse { ChatSse.Failed("stream error") }
            else -> ChatSse.Failed("unexpected event: $eventName")
        }
    }
}

private fun JsonPrimitive.contentOrNull(): String? =
    if (isString) content else content
