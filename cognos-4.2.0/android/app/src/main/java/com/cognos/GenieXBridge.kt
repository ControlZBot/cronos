package com.cognos

import android.content.Context
import android.util.Log
import com.geniex.sdk.GenieXSdk
import com.geniex.sdk.LlmWrapper
import com.geniex.sdk.ModelManagerWrapper
import com.geniex.sdk.bean.ChatMessage
import com.geniex.sdk.bean.ComputeUnitValue
import com.geniex.sdk.bean.GenerationConfig
import com.geniex.sdk.bean.HubSource
import com.geniex.sdk.bean.LlmCreateInput
import com.geniex.sdk.bean.LlmStreamResult
import com.geniex.sdk.bean.ModelConfig
import com.geniex.sdk.bean.ModelPullInput
import com.geniex.sdk.bean.RuntimeIdValue
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.collect
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeoutOrNull
import org.json.JSONArray
import org.json.JSONObject
import java.io.BufferedReader
import java.io.File
import java.io.InputStreamReader
import java.net.InetAddress
import java.net.ServerSocket
import java.net.Socket
import java.util.concurrent.Executors
import kotlin.coroutines.cancellation.CancellationException

/**
 * GenieX loopback bridge (v4.2).
 *
 * Qualcomm's GenieX SDK (com.qualcomm.qti:geniex-android) runs LLMs on
 * device — Hexagon NPU (llama.cpp GGUF backend, or QAIRT bundles),
 * Adreno GPU, or CPU. This object exposes it as a tiny OpenAI-compatible
 * HTTP server on 127.0.0.1:[GENIEX_PORT] so the cognos Go daemon talks
 * to it exactly like any other local provider (routing, TTFT traces,
 * measured tok/s all apply unchanged).
 *
 * Started from CognosService.onCreate; stopped from onDestroy. All
 * GenieX work happens on IO/dedicated threads — never the main thread.
 * A missing/unloadable model never crashes the shell: /health reports
 * model_loaded=false and chat returns an honest 503.
 *
 * Endpoints:
 *   GET  /health                    {ok, sdk_version, model_loaded, model, runtime, compute_unit, chipset}
 *   GET  /v1/models                 OpenAI list shape (loaded model or available GGUFs)
 *   POST /v1/load                   {path?, model_name?, runtime?, compute_unit?, chipset?} -> import+load
 *   POST /v1/chat/completions       OpenAI chat shape; stream=true -> SSE data: chunks + [DONE]
 */
object GenieXBridge {

    const val GENIEX_PORT = 18082
    const val SDK_PINNED = "0.13.0"

    private const val TAG = "GenieXBridge"

    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)

    @Volatile private var serverSocket: ServerSocket? = null
    @Volatile private var running = false
    @Volatile private var sdkInited = false
    @Volatile private var llm: LlmWrapper? = null
    @Volatile private var loadedModel: String = ""
    @Volatile private var loadedRuntime: String = ""
    @Volatile private var loadedComputeUnit: String = ""

    /** Start the socket (idempotent). Called from CognosService. */
    fun start(context: Context) {
        val appCtx = context.applicationContext
        if (running) return
        running = true
        Executors.newSingleThreadExecutor().execute {
            try {
                initSdk(appCtx)
                serverSocket = ServerSocket(GENIEX_PORT, 50, InetAddress.getByName("127.0.0.1"))
                Log.i(TAG, "geniex bridge listening on 127.0.0.1:$GENIEX_PORT")
                while (running) {
                    val client = serverSocket!!.accept() ?: break
                    Executors.newCachedThreadPool().execute { handle(appCtx, client) }
                }
            } catch (e: Throwable) {
                Log.w(TAG, "geniex bridge stopped: ${e.message}")
            }
        }
        // Best-effort auto-load: first GGUF already on device (Store
        // downloads / LOCALFS) so the NPU path works with zero config.
        // Deferred ~8s: native SDK init faults surface seconds after start,
        // and loading a model at process birth made first-launch crashes
        // indistinguishable from UI crashes. Also opt-in via the
        // COGNOS_GENIEX_AUTOLOAD system property for bring-up debugging.
        scope.launch {
            kotlinx.coroutines.delay(8_000)
            if (System.getProperty("COGNOS_GENIEX_AUTOLOAD") == "0") return@launch
            autoLoadFirstGguf(appCtx)
        }
    }

    fun stop() {
        running = false
        try { serverSocket?.close() } catch (_: Exception) {}
        serverSocket = null
        unloading()
        scope.cancel()
    }

    // ---------- SDK lifecycle ----------

    private fun initSdk(context: Context) {
        if (sdkInited) return
        try {
            GenieXSdk.getInstance().init(context)
            sdkInited = true
        } catch (e: Throwable) {
            // Throwable, not just Exception: SDK class loading performs
            // System.loadLibrary("npu_jni"), whose failures are Errors.
            Log.w(TAG, "GenieXSdk.init failed: ${e.message}")
        }
    }

    private fun sdkVersion(): String = try {
        GenieXSdk.getInstance().getSdkVersion()
    } catch (_: Exception) { SDK_PINNED }

    private fun unloading() {
        try { llm?.destroy() } catch (_: Exception) {}
        llm = null
        loadedModel = ""
        loadedRuntime = ""
        loadedComputeUnit = ""
    }

    private suspend fun loadModel(
        context: Context,
        modelPath: String,
        runtime: String?,
        computeUnit: String?,
    ): Result<Unit> {
        initSdk(context)
        unloading()
        val rt = runtime?.takeIf { it.isNotBlank() } ?: inferRuntime(modelPath)
        val cu = computeUnit?.takeIf { it.isNotBlank() }
        val input = LlmCreateInput(
            model_path = modelPath,
            config = ModelConfig(nCtx = 4096),
            runtime_id = rt,
            compute_unit = cu,
        )
        return try {
            val wrapper = LlmWrapper.builder().llmCreateInput(input).build().getOrThrow()
            llm = wrapper
            loadedModel = File(modelPath).name
            loadedRuntime = rt ?: ""
            loadedComputeUnit = cu ?: ComputeUnitValue.HYBRID.value ?: ""
            Result.success(Unit)
        } catch (e: Exception) {
            Result.failure(e)
        }
    }

    private fun inferRuntime(path: String): String? {
        val lower = path.lowercase()
        return when {
            lower.endsWith(".gguf") -> RuntimeIdValue.LLAMA_CPP.value
            else -> RuntimeIdValue.QAIRT.value
        }
    }

    /** Import a local file/dir into the SDK cache via LOCALFS, then load. */
    private suspend fun importAndLoad(
        context: Context,
        path: String,
        runtime: String?,
        computeUnit: String?,
        chipset: String?,
    ): Result<Unit> {
        initSdk(context)
        val f = File(path)
        if (!f.exists()) return Result.failure(IllegalArgumentException("path not found: $path"))
        val name = f.name
        val input = ModelPullInput(
            model_name = name,
            hub = HubSource.LOCALFS,
            local_path = path,
            chipset = chipset,
        )
        var pullError: String? = null
        try {
            ModelManagerWrapper.pullFlow(input).collect { event ->
                when (event) {
                    is ModelManagerWrapper.PullEvent.Completed -> Unit
                    is ModelManagerWrapper.PullEvent.Error -> pullError = "pull failed (${event.code}): ${event.message}"
                    is ModelManagerWrapper.PullEvent.Progress -> Unit
                }
            }
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            // Some LOCALFS imports resolve synchronously; fall through to
            // getPaths and only fail loudly if nothing resolves.
            Log.w(TAG, "LOCALFS pullFlow threw (${e.message}); trying getPaths")
        }
        val paths = try { ModelManagerWrapper.getPaths(name) } catch (_: Exception) { null }
        val modelPath = paths?.model_path ?: path
        val rt = runtime ?: paths?.runtime_id ?: inferRuntime(modelPath)
        return loadModel(context, modelPath, rt, computeUnit).fold(
            onSuccess = { Result.success(Unit) },
            onFailure = { e ->
                Result.failure(IllegalStateException("load failed: ${e.message}${pullError?.let { " [$it]" } ?: ""}"))
            },
        )
    }

    private suspend fun autoLoadFirstGguf(context: Context) {
        try {
            if (llm != null) return
            val candidates = modelSearchDirs(context)
            for (dir in candidates) {
                val gguf = findFirstGguf(dir, depth = 0) ?: continue
                Log.i(TAG, "auto-loading first GGUF: ${gguf.absolutePath}")
                importAndLoad(context, gguf.absolutePath, RuntimeIdValue.LLAMA_CPP.value, null, null)
                    .onFailure { Log.w(TAG, "auto-load failed: ${it.message}") }
                return
            }
        } catch (e: Throwable) {
            Log.w(TAG, "auto-load skipped: ${e.message}")
        }
    }

    private fun modelSearchDirs(context: Context): List<File> {
        val dirs = mutableListOf<File>()
        try { context.getExternalFilesDir("models")?.let { dirs.add(it) } } catch (_: Exception) {}
        try { dirs.add(File(context.filesDir, "models")) } catch (_: Exception) {}
        try { File("/sdcard/cognos/models").let { dirs.add(it) } } catch (_: Exception) {}
        return dirs
    }

    private fun findFirstGguf(dir: File, depth: Int): File? {
        if (depth > 2 || !dir.isDirectory) return null
        val direct = dir.listFiles()?.filter { it.isFile && it.name.lowercase().endsWith(".gguf") }
            ?.minByOrNull { it.length() }
        if (direct != null) return direct
        for (sub in dir.listFiles()?.filter { it.isDirectory } ?: emptyList()) {
            findFirstGguf(sub, depth + 1)?.let { return it }
        }
        return null
    }

    private suspend fun availableGgufs(context: Context): List<File> {
        val out = mutableListOf<File>()
        for (dir in modelSearchDirs(context)) collectGgufs(dir, 0, out)
        return out
    }

    private fun collectGgufs(dir: File, depth: Int, out: MutableList<File>) {
        if (depth > 2 || !dir.isDirectory) return
        dir.listFiles()?.forEach { f ->
            when {
                f.isFile && f.name.lowercase().endsWith(".gguf") -> out.add(f)
                f.isDirectory -> collectGgufs(f, depth + 1, out)
            }
        }
    }

    // ---------- HTTP handling (raw sockets, like CognosService) ----------

    private data class Request(val method: String, val path: String, val body: String)

    private fun readRequest(client: Socket): Request? {
        val reader = BufferedReader(InputStreamReader(client.getInputStream()))
        val first = reader.readLine() ?: return null
        val parts = first.split(" ")
        var contentLength = 0
        var line: String? = reader.readLine()
        while (line != null && line.isNotEmpty()) {
            if (line.lowercase().startsWith("content-length:")) {
                contentLength = line.substringAfter(":").trim().toIntOrNull() ?: 0
            }
            line = reader.readLine()
        }
        val sb = StringBuilder()
        if (contentLength > 0) {
            val buf = CharArray(contentLength)
            var read = 0
            while (read < contentLength) {
                val n = reader.read(buf, read, contentLength - read)
                if (n < 0) break
                read += n
            }
            sb.append(buf, 0, read)
        }
        return Request(parts.getOrElse(0) { "GET" }, parts.getOrElse(1) { "/" }, sb.toString())
    }

    private fun handle(context: Context, client: Socket) {
        client.use { sock ->
            try {
                val req = readRequest(sock) ?: return
                val out = sock.getOutputStream()
                when {
                    req.method == "GET" && req.path.startsWith("/health") ->
                        writeJson(out, 200, healthJson())
                    req.method == "GET" && req.path.startsWith("/v1/models") ->
                        runBlocking { writeJson(out, 200, modelsJson(context)) }
                    req.method == "POST" && req.path.startsWith("/v1/load") ->
                        runBlocking { writeJson(out, 200, loadJson(context, req.body)) }
                    req.method == "POST" && req.path.startsWith("/v1/chat/completions") ->
                        runBlocking { chat(context, req.body, out) }
                    else -> writeError(out, 404, "not_found", "no such route: ${req.method} ${req.path}")
                }
                out.flush()
            } catch (e: Exception) {
                Log.w(TAG, "bridge request failed: ${e.message}")
            }
        }
    }

    private fun healthJson(): JSONObject {
        val chipset = try {
            runBlocking { withTimeoutOrNull(1500) { ModelManagerWrapper.detectChipset() } } ?: ""
        } catch (_: Exception) { "" }
        return JSONObject().apply {
            put("ok", true)
            put("bridge", "cognos-geniex")
            put("sdk_version", sdkVersion())
            put("sdk_pinned", SDK_PINNED)
            put("sdk_inited", sdkInited)
            put("model_loaded", llm != null)
            put("model", loadedModel)
            put("runtime", loadedRuntime)
            put("compute_unit", loadedComputeUnit)
            if (chipset.isNotBlank()) put("chipset", chipset)
            put("port", GENIEX_PORT)
        }
    }

    private suspend fun modelsJson(context: Context): JSONObject {
        val data = JSONArray()
        if (llm != null && loadedModel.isNotBlank()) {
            data.put(JSONObject().apply {
                put("id", loadedModel)
                put("object", "model")
                put("owned_by", "geniex")
            })
        } else {
            for (f in availableGgufs(context)) {
                data.put(JSONObject().apply {
                    put("id", f.name)
                    put("object", "model")
                    put("owned_by", "geniex-localfs")
                })
            }
        }
        return JSONObject().apply {
            put("object", "list")
            put("data", data)
        }
    }

    private suspend fun loadJson(context: Context, body: String): JSONObject {
        val req = try { JSONObject(body) } catch (_: Exception) { JSONObject() }
        val path = req.optString("path")
        val modelName = req.optString("model_name")
        val runtime = req.optString("runtime").ifBlank { null }
        val computeUnit = req.optString("compute_unit").ifBlank { null }
        val chipset = req.optString("chipset").ifBlank { null }

        val result: Result<Unit> = when {
            path.isNotBlank() -> importAndLoad(context, path, runtime, computeUnit, chipset)
            modelName.isNotBlank() -> {
                val paths = try { ModelManagerWrapper.getPaths(modelName) } catch (_: Exception) { null }
                if (paths == null) {
                    Result.failure(IllegalArgumentException("model not in SDK cache: $modelName (pull it first or pass path)"))
                } else {
                    loadModel(context, paths.model_path, runtime ?: paths.runtime_id, computeUnit ?: paths.compute_unit)
                }
            }
            else -> Result.failure(IllegalArgumentException("pass {path} or {model_name}"))
        }
        return result.fold(
            onSuccess = { healthJson().apply { put("loaded", true) } },
            onFailure = { e -> JSONObject().apply { put("ok", false); put("error", e.message ?: "load failed") } },
        )
    }

    /**
     * OpenAI chat completions. stream=true writes SSE `data:` chunks as
     * tokens arrive; otherwise collects and returns one JSON reply.
     * Errors are honest OpenAI-shaped error objects (no-model → 503).
     */
    private suspend fun chat(context: Context, body: String, out: java.io.OutputStream) {
        val wrapper = llm
        if (wrapper == null) {
            writeError(out, 503, "model_not_loaded",
                "no GenieX model loaded — place a .gguf in the app models dir or POST /v1/load")
            return
        }
        val req = try { JSONObject(body) } catch (_: Exception) {
            writeError(out, 400, "bad_request", "invalid JSON body"); return
        }
        val stream = req.optBoolean("stream", false)
        val maxTokens = req.optInt("max_tokens", 2048).coerceIn(16, 8192)
        val model = req.optString("model").ifBlank { loadedModel }
        val messages = parseMessages(req.optJSONArray("messages"))
        if (messages.isEmpty()) {
            writeError(out, 400, "bad_request", "messages[] required")
            return
        }
        val chatArr = messages.map { ChatMessage(it.first, it.second) }.toTypedArray()
        val templated = try {
            wrapper.applyChatTemplate(chatArr, null, false).getOrThrow()
        } catch (e: Exception) {
            writeError(out, 500, "template_failed", e.message ?: "chat template failed"); return
        }
        val created = (System.currentTimeMillis() / 1000).toInt()
        val id = "chatcmpl-geniex-" + System.currentTimeMillis().toString(36)

        if (!stream) {
            val sb = StringBuilder()
            var genErr: String? = null
            wrapper.generateStreamFlow(templated.formattedText, config = GenerationConfig(maxTokens = maxTokens))
                .collect { r ->
                    when (r) {
                        is LlmStreamResult.Token -> sb.append(r.text)
                        is LlmStreamResult.Completed -> { /* profiled server-side */ }
                        is LlmStreamResult.Error -> genErr = r.throwable.message ?: "generation error"
                    }
                }
            if (genErr != null) {
                writeError(out, 502, "generation_failed", genErr!!); return
            }
            val resp = JSONObject().apply {
                put("id", id); put("object", "chat.completion"); put("created", created); put("model", model)
                put("choices", JSONArray().put(JSONObject().apply {
                    put("index", 0)
                    put("message", JSONObject().apply { put("role", "assistant"); put("content", sb.toString()) })
                    put("finish_reason", "stop")
                }))
            }
            writeJson(out, 200, resp)
            return
        }

        // Streaming: SSE. Headers first, then one chunk per token.
        val header = "HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\n" +
            "Cache-Control: no-cache\r\nConnection: close\r\n\r\n"
        out.write(header.toByteArray(Charsets.UTF_8))
        var genErr: String? = null
        wrapper.generateStreamFlow(templated.formattedText, config = GenerationConfig(maxTokens = maxTokens))
            .collect { r ->
                when (r) {
                    is LlmStreamResult.Token -> {
                        val chunk = JSONObject().apply {
                            put("id", id); put("object", "chat.completion.chunk"); put("created", created); put("model", model)
                            put("choices", JSONArray().put(JSONObject().apply {
                                put("index", 0)
                                put("delta", JSONObject().apply { put("content", r.text) })
                                put("finish_reason", JSONObject.NULL)
                            }))
                        }
                        out.write("data: ${chunk}\n\n".toByteArray(Charsets.UTF_8))
                        out.flush()
                    }
                    is LlmStreamResult.Completed -> {
                        val done = JSONObject().apply {
                            put("id", id); put("object", "chat.completion.chunk"); put("created", created); put("model", model)
                            put("choices", JSONArray().put(JSONObject().apply {
                                put("index", 0)
                                put("delta", JSONObject())
                                put("finish_reason", "stop")
                            }))
                        }
                        out.write("data: ${done}\n\n".toByteArray(Charsets.UTF_8))
                        out.write("data: [DONE]\n\n".toByteArray(Charsets.UTF_8))
                        out.flush()
                    }
                    is LlmStreamResult.Error -> genErr = r.throwable.message ?: "generation error"
                }
            }
        if (genErr != null) {
            val err = JSONObject().apply {
                put("error", JSONObject().apply { put("message", genErr); put("type", "geniex_error"); put("code", "generation_failed") })
            }
            try { out.write("data: ${err}\n\n".toByteArray(Charsets.UTF_8)); out.flush() } catch (_: Exception) {}
        }
    }

    private fun parseMessages(arr: JSONArray?): List<Pair<String, String>> {
        if (arr == null) return emptyList()
        val out = mutableListOf<Pair<String, String>>()
        for (i in 0 until arr.length()) {
            val m = arr.optJSONObject(i) ?: continue
            val role = m.optString("role", "user")
            val content = when (val c = m.opt("content")) {
                is String -> c
                is JSONArray -> {
                    // OpenAI multimodal parts: keep text parts only.
                    val parts = mutableListOf<String>()
                    for (j in 0 until c.length()) {
                        val p = c.optJSONObject(j) ?: continue
                        if (p.optString("type") == "text") parts.add(p.optString("text"))
                    }
                    parts.joinToString("\n")
                }
                else -> ""
            }
            out.add(role to content)
        }
        return out
    }

    private fun writeJson(out: java.io.OutputStream, code: Int, json: JSONObject) {
        val payload = json.toString().toByteArray(Charsets.UTF_8)
        val reason = if (code == 200) "OK" else "Error"
        val header = "HTTP/1.1 $code $reason\r\nContent-Type: application/json\r\n" +
            "Content-Length: ${payload.size}\r\nConnection: close\r\n\r\n"
        out.write(header.toByteArray(Charsets.UTF_8))
        out.write(payload)
    }

    private fun writeError(out: java.io.OutputStream, code: Int, errCode: String, message: String) {
        val json = JSONObject().apply {
            put("error", JSONObject().apply {
                put("message", message)
                put("type", "geniex_error")
                put("code", errCode)
            })
        }
        writeJson(out, code, json)
    }
}
