package com.cognos

import android.app.Service
import android.content.Context
import android.content.Intent
import android.graphics.PixelFormat
import android.os.Build
import android.os.IBinder
import android.provider.Settings
import android.view.Gravity
import android.view.View
import android.view.WindowManager
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.AnimationVector1D
import androidx.compose.animation.core.Spring
import androidx.compose.animation.core.animateTo
import androidx.compose.animation.core.spring
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.ui.graphics.Color
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.detectDragGestures
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.ComposeView
import androidx.compose.ui.platform.ViewCompositionStrategy
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleOwner
import androidx.lifecycle.LifecycleRegistry
import androidx.lifecycle.ViewModelStore
import androidx.lifecycle.ViewModelStoreOwner
import androidx.lifecycle.setViewTreeLifecycleOwner
import androidx.lifecycle.setViewTreeViewModelStoreOwner
import androidx.savedstate.SavedStateRegistry
import androidx.savedstate.SavedStateRegistryController
import androidx.savedstate.SavedStateRegistryOwner
import androidx.savedstate.setViewTreeSavedStateRegistryOwner
import com.cognos.overlay.OverlayController
import com.cognos.overlay.OverlayPanel
import com.cognos.ui.components.CognosOrb
import com.cognos.ui.theme.CognosColors
import com.cognos.ui.theme.CognosTheme
import com.cognos.ui.theme.SmoothShape
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlin.math.abs

/**
 * Floating assistant v3 (Final Seamless Pass) — ONE window, true morph.
 *
 * The docked orb and the expanded panel are the same window and the same
 * ComposeView: expanding springs the layout params (x/y/width/height) from
 * the dock rect to the bottom-panel rect while the content's corner
 * radius morphs circle→squircle-panel and the panel content crossfades in
 * past 40% growth. Collapse reverses into the dock point. This is the
 * Liquid Glass `glassEffectID` behaviour done with WindowManager +
 * Compose — no window swap, no pop.
 *
 * Window model:
 *  - Docked: 56dp orb snapped to the nearer edge, vertically draggable,
 *    velocity-aware snap (fling crosses to the other edge when recent
 *    horizontal velocity is high), position+side persisted, dims to ~35%
 *    via a *spring* after 4s untouched. FLAG_NOT_FOCUSABLE.
 *  - Expanded: bottom panel (≤62% height, full width), NOT_FOCUSABLE
 *    unless the text field needs IME, then focusable + adjust-resize.
 *  - Outside-tap dismiss: a strip window above the panel area (present
 *    only while expanded — it does not participate in the morph).
 *
 * Perf guard (plan Stage 5 risk): layout params are updated once per
 * vsync frame from the spring — cheap ints, no relayout of app content.
 * If an OEM judders on this, the documented fallback is two windows
 * crossfade+scale in sync; the controller contract is identical either way.
 *
 * No other app content is read. The service stops itself when the overlay
 * grant is revoked. No mic is opened here — Talk goes through the panel's
 * explicit StartTalk command (record→transcribe→chat→speak, sequential).
 */
class CognosBubbleService : Service(), LifecycleOwner, ViewModelStoreOwner, SavedStateRegistryOwner {

    private val lifecycleRegistry = LifecycleRegistry(this)
    private val savedStateController = SavedStateRegistryController.create(this)
    override val viewModelStore = ViewModelStore()
    override val lifecycle: Lifecycle get() = lifecycleRegistry
    override val savedStateRegistry: SavedStateRegistry get() = savedStateController.savedStateRegistry

    private var windowManager: WindowManager? = null
    private var morphView: ComposeView? = null
    private var stripView: ComposeView? = null
    private var dismissView: ComposeView? = null
    private var scope: CoroutineScope? = null
    private var dimJob: Job? = null
    private var morphJob: Job? = null

    // Dock state (persisted): fraction of screen height 0..1 + side.
    private var dockYFrac = 0.42f
    private var dockLeft = true
    private var expanded = false
    private var dragging = false
    // Spring-driven dim (0 = bright, 1 = dimmed); read by the orb content.
    private var dimAnim: Animatable<Float, AnimationVector1D>? = null
    private val dimState = androidx.compose.runtime.mutableFloatStateOf(0f)
    // Release pass: panel ask driver state.
    private var pendingPhotoId: Long? = null
    private var askJob: Job? = null
    private var askSessionId: Long? = null

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onCreate() {
        super.onCreate()
        if (!bubbleEnabled(this) || !Settings.canDrawOverlays(this)) {
            stopSelf()
            return
        }
        savedStateController.performAttach()
        savedStateController.performRestore(null)
        lifecycleRegistry.currentState = Lifecycle.State.CREATED
        lifecycleRegistry.currentState = Lifecycle.State.STARTED
        lifecycleRegistry.currentState = Lifecycle.State.RESUMED

        loadDock()
        windowManager = getSystemService(Context.WINDOW_SERVICE) as WindowManager
        scope = CoroutineScope(SupervisorJob() + Dispatchers.Main)

        scope?.launch {
            OverlayController.commands.collect { cmd ->
                when (cmd) {
                    OverlayController.Command.Expand -> expandPanel()
                    OverlayController.Command.Collapse -> collapsePanel()
                    OverlayController.Command.Dismiss -> {
                        saveDock()
                        stopSelf()
                    }
                    OverlayController.Command.OpenApp -> openApp()
                    is OverlayController.Command.Ask -> runPanelAsk(cmd.text, pendingPhotoId)
                    is OverlayController.Command.QuestionnaireAnswer -> {
                        // Cronos Stage 11: persist decision, then continue.
                        val summary = cmd.answers.entries
                            .filter { it.value.isNotBlank() }
                            .joinToString("; ") { "${it.key}: ${it.value}" }
                        val decisionId = cmd.block.decision_id
                        if (decisionId != null && decisionId > 0 && summary.isNotBlank()) {
                            scope?.launch {
                                runCatching {
                                    val answersJson = buildString {
                                        append("""{"answers":{""")
                                        append(cmd.answers.entries.joinToString(",") { (k, v) ->
                                            val ek = k.replace("\\", "\\\\").replace("\"", "\\\"")
                                            val ev = v.replace("\\", "\\\\").replace("\"", "\\\"")
                                            "\"$ek\":\"$ev\""
                                        })
                                        append("}}")
                                    }
                                    ((application as? CognosApp)?.graph ?: com.cognos.AppGraph(application)).api.answerDecision(decisionId, "answered", answersJson)
                                }
                            }
                        }
                        if (summary.isNotBlank()) runPanelAsk("Answer: $summary", null)
                    }
                    is OverlayController.Command.QuestionnaireSkip -> {
                        val decisionId = cmd.block.decision_id
                        if (decisionId != null && decisionId > 0) {
                            scope?.launch {
                                runCatching {
                                    ((application as? CognosApp)?.graph ?: com.cognos.AppGraph(application)).api.answerDecision(decisionId, "skipped", """{"skipped":true}""")
                                }
                            }
                        }
                        OverlayController.setStatusLine("Skipped — Cronos proceeds without that step.")
                    }
                    is OverlayController.Command.Choose -> {
                        val attId = cmd.option.action?.attachment_id ?: cmd.option.attachment_id
                        val text = cmd.option.text?.takeIf { it.isNotBlank() }
                            ?: cmd.option.preview?.takeIf { it.isNotBlank() }
                            ?: cmd.option.label
                        runPanelAsk("Here it is: $text", attId)
                    }
                    is OverlayController.Command.Photo -> {
                        // Upload now; the id rides the next ask (or asks
                        // "what's in this photo?" when nothing is typed).
                        scope?.launch {
                            runCatching {
                                ((application as? CognosApp)?.graph ?: com.cognos.AppGraph(application)).api.uploadAttachment(cmd.file)
                            }.onSuccess { att ->
                                pendingPhotoId = att.id
                                OverlayController.setStatusLine("Photo attached — ask a question, or tap Ask.")
                            }.onFailure {
                                OverlayController.setStatusLine("Photo upload failed: ${it.message}")
                            }
                        }
                    }
                    else -> Unit // StartTalk/StopTurn/Approve live in the panel driver
                }
            }
        }

        showMorphWindow()
        armDimTimer()
    }

    // ---------- the one window ----------

    /**
     * Release pass: typed ask driver for the pill (previously the Ask
     * command had no consumer). Streams deltas into controller state,
     * publishes structured blocks, and auto-expands when the answer
     * carries blocks/images so choices stay tappable in place.
     */
    private fun runPanelAsk(text: String, attachmentId: Long?) {
        val q = text.trim()
        if (q.isBlank() && attachmentId == null) return
        val question = q.ifBlank { "What's in this photo?" }
        askJob?.cancel()
        askJob = scope?.launch {
            OverlayController.setBlocks(emptyList())
            OverlayController.setStreaming(question, "", true)
            OverlayController.setStatusLine(null)
            val acc = StringBuilder()
            var blocks: List<com.cognos.data.api.AnswerBlock> = emptyList()
            try {
                val api = ((application as? CognosApp)?.graph ?: com.cognos.AppGraph(application)).api
                val req = com.cognos.data.api.ChatRequest(
                    session_id = askSessionId,
                    message = question,
                    attachment_ids = attachmentId?.let { listOf(it) },
                )
                api.streamChat(req).collect { ev ->
                    when (ev) {
                        is com.cognos.data.api.ChatSse.Delta -> {
                            acc.append(ev.text)
                            OverlayController.setStreaming(question, acc.toString(), true)
                        }
                        is com.cognos.data.api.ChatSse.Blocks -> {
                            blocks = ev.blocks
                            OverlayController.setBlocks(blocks)
                        }
                        is com.cognos.data.api.ChatSse.TracePartial -> {
                            ev.sessionId?.let { askSessionId = it }
                        }
                        // Lifecycle/tool events are informational; the overlay
                        // keeps rendering the streamed answer and final trace.
                        is com.cognos.data.api.ChatSse.AgentStatus -> Unit
                        is com.cognos.data.api.ChatSse.ToolStep -> Unit
                        is com.cognos.data.api.ChatSse.Done -> {
                            ev.payload.session_id?.let { askSessionId = it }
                            if (ev.payload.blocks.isNotEmpty()) {
                                blocks = ev.payload.blocks
                                OverlayController.setBlocks(blocks)
                            }
                            val finalText = if (acc.isBlank()) "(empty reply)" else acc.toString()
                            OverlayController.setStreaming(question, finalText, false)
                            if (blocks.isNotEmpty()) {
                                // Interactive answer: grow the pill so the
                                // choices/images are usable without opening app.
                                if (!expanded) expandPanel()
                            }
                        }
                        is com.cognos.data.api.ChatSse.Failed -> {
                            val finalText = if (acc.isBlank()) "⚠ ${ev.message}" else acc.toString()
                            OverlayController.setStreaming(question, finalText, false)
                            OverlayController.setBlocks(
                                listOf(com.cognos.data.api.AnswerBlock(type = "error", message = ev.message)),
                            )
                        }
                    }
                }
            } catch (e: kotlinx.coroutines.CancellationException) {
                OverlayController.setStreaming(question, acc.toString() + " ■ stopped", false)
                throw e
            } catch (e: Throwable) {
                OverlayController.setStreaming(question, "⚠ ${e.message}", false)
            } finally {
                pendingPhotoId = null
            }
        }
    }

    private fun overlayParams(w: Int, h: Int, focusable: Boolean): WindowManager.LayoutParams {
        val type = if (Build.VERSION.SDK_INT >= 26) {
            WindowManager.LayoutParams.TYPE_APPLICATION_OVERLAY
        } else {
            @Suppress("DEPRECATION") WindowManager.LayoutParams.TYPE_PHONE
        }
        var flags = WindowManager.LayoutParams.FLAG_NOT_TOUCH_MODAL or
            WindowManager.LayoutParams.FLAG_LAYOUT_NO_LIMITS
        if (!focusable) flags = flags or WindowManager.LayoutParams.FLAG_NOT_FOCUSABLE
        return WindowManager.LayoutParams(w, h, type, flags, PixelFormat.TRANSLUCENT).apply {
            gravity = Gravity.TOP or Gravity.START
        }
    }

    private fun attachOwners(view: ComposeView) {
        view.setViewTreeLifecycleOwner(this)
        view.setViewTreeViewModelStoreOwner(this)
        view.setViewTreeSavedStateRegistryOwner(this)
        view.setViewCompositionStrategy(ViewCompositionStrategy.DisposeOnDetachedFromWindow)
    }

    private fun dockRectPx(): RectPx {
        val m = resources.displayMetrics
        val orb = dp(56)
        val x = if (dockLeft) 0 else m.widthPixels - orb
        val y = (m.heightPixels * dockYFrac).toInt().coerceIn(0, (m.heightPixels - orb).coerceAtLeast(0))
        return RectPx(x, y, orb, orb)
    }

    private fun panelRectPx(): RectPx {
        val m = resources.displayMetrics
        val panelH = (m.heightPixels * 0.62f).toInt().coerceAtLeast(dp(280))
        return RectPx(0, m.heightPixels - panelH, m.widthPixels, panelH)
    }

    private data class RectPx(val x: Int, val y: Int, val w: Int, val h: Int)

    private fun lerpRect(a: RectPx, b: RectPx, t: Float): RectPx = RectPx(
        x = (a.x + (b.x - a.x) * t).toInt(),
        y = (a.y + (b.y - a.y) * t).toInt(),
        w = (a.w + (b.w - a.w) * t).toInt().coerceAtLeast(1),
        h = (a.h + (b.h - a.h) * t).toInt().coerceAtLeast(1),
    )

    private fun applyRect(view: View, r: RectPx) {
        val wm = windowManager ?: return
        val lp = view.layoutParams as? WindowManager.LayoutParams ?: return
        lp.x = r.x; lp.y = r.y; lp.width = r.w; lp.height = r.h
        runCatching { wm.updateViewLayout(view, lp) }
    }

    private fun showMorphWindow() {
        if (morphView != null) return
        val wm = windowManager ?: return
        val dock = dockRectPx()
        val params = overlayParams(dock.w, dock.h, focusable = false).apply {
            x = dock.x; y = dock.y
        }
        // Morph progress publisher: 0 = docked orb, 1 = full panel.
        // The content reads it to morph corners + crossfade panel body.
        val progressState = androidx.compose.runtime.mutableFloatStateOf(0f)
        morphProgressState = progressState
        dimAnim = Animatable(0f)

        val view = ComposeView(this).apply {
            attachOwners(this)
            setContent {
                val p by progressState
                val state by OverlayController.state.collectAsState()
                val dimVal by dimState
                CognosTheme {
                    Box(
                        modifier = Modifier
                            .fillMaxSize()
                            .clip(SmoothShape(cornerPxToDp(p)))
                            .background(CognosColors.GlassTint.copy(alpha = 0.60f + p * 0.34f))
                            .border(
                                1.dp,
                                Color.White.copy(alpha = 0.10f + p * 0.04f),
                                SmoothShape(cornerPxToDp(p)),
                            )
                            .then(
                                if (p < 0.05f) {
                                    Modifier.pointerInput(Unit) {
                                        var startX = 0; var startY = 0
                                        var totalX = 0f; var totalY = 0f
                                        var moved = false
                                        var downAt = 0L
                                        var lastX = 0f; var lastT = 0L
                                        var velX = 0f
                                        detectDragGestures(
                                            onDragStart = { _ ->
                                                val lp = this@apply.layoutParams as WindowManager.LayoutParams
                                                startX = lp.x; startY = lp.y
                                                totalX = 0f; totalY = 0f
                                                moved = false
                                                downAt = System.currentTimeMillis()
                                                lastX = lp.x.toFloat(); lastT = downAt
                                                velX = 0f
                                                onDockDragStart(this@apply)
                                            },
                                            onDrag = { change, dragAmount ->
                                                change.consume()
                                                totalX += dragAmount.x
                                                totalY += dragAmount.y
                                                if (!moved && (abs(totalX) > 10f || abs(totalY) > 10f)) moved = true
                                                if (moved) {
                                                    val now = System.currentTimeMillis()
                                                    val dt = (now - lastT).coerceAtLeast(1)
                                                    velX = (dragAmount.x / dt) * 1000f / 3f + velX * 2f / 3f
                                                    lastX = totalX; lastT = now
                                                    onDockDragMove(this@apply, totalX, totalY, startX, startY)
                                                }
                                            },
                                            onDragEnd = {
                                                onDockDragEnd(
                                                    this@apply, moved,
                                                    System.currentTimeMillis() - downAt, velX,
                                                )
                                            },
                                            onDragCancel = {
                                                dragging = false
                                                armDimTimer()
                                            },
                                        )
                                    }
                                } else Modifier,
                            ),
                        contentAlignment = Alignment.Center,
                    ) {
                        if (p < 0.55f) {
                            // Docked lens: orb + spring dim. Fades as panel grows.
                            val orbAlpha = (1f - (p / 0.55f).coerceIn(0f, 1f)) * (1f - dimVal * 0.65f)
                            Box(modifier = Modifier.alpha(orbAlpha.coerceIn(0f, 1f))) {
                                CognosOrb(
                                    phase = state.phase,
                                    amplitude = state.amplitude,
                                    size = 48.dp,
                                    badgeCount = state.badgeCount,
                                )
                            }
                        }
                        if (p > 0.4f) {
                            val panelAlpha = ((p - 0.4f) / 0.6f).coerceIn(0f, 1f)
                            Box(modifier = Modifier.fillMaxSize().alpha(panelAlpha)) {
                                OverlayPanel(
                                    onUserInteraction = { wake(); armDimTimer() },
                                    onNeedsFocus = { needs -> setFocusable(this@apply, needs) },
                                )
                            }
                        }
                    }
                }
            }
        }
        morphView = view
        try {
            wm.addView(view, params)
        } catch (_: Exception) {
            stopSelf()
        }
    }

    // Non-Compose state bridged into the window content.
    private var morphProgressState: androidx.compose.runtime.MutableState<Float>? = null

    private fun cornerPxToDp(p: Float): Float {
        // Circle (huge radius ⇒ clamped by size) → panel squircle 28dp.
        val dockR = 1000f
        val panelR = 28f
        return dockR + (panelR - dockR) * p
    }

    private fun setFocusable(view: View, focusable: Boolean) {
        val wm = windowManager ?: return
        runCatching {
            val lp = view.layoutParams as WindowManager.LayoutParams
            lp.softInputMode = WindowManager.LayoutParams.SOFT_INPUT_ADJUST_RESIZE
            lp.flags = if (focusable) {
                lp.flags and WindowManager.LayoutParams.FLAG_NOT_FOCUSABLE.inv()
            } else {
                lp.flags or WindowManager.LayoutParams.FLAG_NOT_FOCUSABLE
            }
            wm.updateViewLayout(view, lp)
        }
    }

    // ---------- expand / collapse (one window spring) ----------

    private fun expandPanel() {
        if (expanded) return
        expanded = true
        OverlayController.setExpanded(true)
        wake()
        cancelDim()
        val view = morphView ?: return
        showOutsideStrip()
        animateMorph(view, toExpanded = true)
    }

    private fun collapsePanel() {
        if (!expanded) return
        expanded = false
        OverlayController.setExpanded(false)
        hideOutsideStrip()
        val view = morphView ?: return
        animateMorph(view, toExpanded = false)
    }

    private fun animateMorph(view: ComposeView, toExpanded: Boolean) {
        morphJob?.cancel()
        val from = if (toExpanded) dockRectPx() else panelRectPx()
        val to = if (toExpanded) panelRectPx() else dockRectPx()
        val progress = Animatable(if (toExpanded) 0f else 1f)
        morphJob = scope?.launch {
            progress.animateTo(
                if (toExpanded) 1f else 0f,
                spring(dampingRatio = 0.65f, stiffness = Spring.StiffnessMediumLow),
            ) {
                val r = lerpRect(from, to, value)
                applyRect(view, r)
                morphProgressState?.value = value
            }
            if (!toExpanded) {
                expanded = false
                saveDock()
                armDimTimer()
            }
        }
    }

    private fun showOutsideStrip() {
        if (stripView != null) return
        val wm = windowManager ?: return
        val m = resources.displayMetrics
        val panelH = panelRectPx().h
        val stripH = (m.heightPixels - panelH).coerceAtLeast(0)
        if (stripH <= 0) return
        val strip = ComposeView(this).apply {
            attachOwners(this)
            setContent {
                Box(
                    Modifier.fillMaxSize().clickableTransparent { collapsePanel() },
                )
            }
        }
        val params = overlayParams(m.widthPixels, stripH, focusable = false).apply {
            x = 0; y = 0
        }
        stripView = strip
        runCatching { wm.addView(strip, params) }
    }

    private fun hideOutsideStrip() {
        val wm = windowManager ?: return
        stripView?.let { runCatching { wm.removeView(it) } }
        stripView = null
    }

    private fun Modifier.clickableTransparent(onClick: () -> Unit): Modifier =
        clickable(
            interactionSource = MutableInteractionSource(),
            indication = null,
            onClick = onClick,
        )

    private fun openApp() {
        val intent = Intent(this, AssistActivity::class.java).apply {
            action = Intent.ACTION_ASSIST
            addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        }
        try {
            startActivity(intent)
            CognosService.recordAssistTest(this, "bubble_opened")
        } catch (_: Exception) {
            CognosService.recordAssistTest(this, "bubble_failed")
        }
    }

    // ---------- dock drag (implemented in content pointerInput) ----------

    internal fun onDockDragStart(view: View) {
        dragging = true
        wake()
        cancelDim()
    }

    internal fun onDockDragMove(view: View, dx: Float, dy: Float, startX: Int, startY: Int) {
        val wm = windowManager ?: return
        val m = resources.displayMetrics
        val orb = dp(56)
        val lp = view.layoutParams as? WindowManager.LayoutParams ?: return
        lp.x = (startX + dx.toInt()).coerceIn(-orb / 2, m.widthPixels - orb / 2)
        lp.y = (startY + dy.toInt()).coerceIn(0, (m.heightPixels - orb).coerceAtLeast(0))
        runCatching { wm.updateViewLayout(view, lp) }
    }

    internal fun onDockDragEnd(view: View, moved: Boolean, heldMs: Long, velocityX: Float) {
        dragging = false
        if (!moved && heldMs < 400) {
            OverlayController.send(OverlayController.Command.Expand)
            armDimTimer()
            return
        }
        if (moved) {
            val m = resources.displayMetrics
            val orb = dp(56)
            val lp = view.layoutParams as WindowManager.LayoutParams
            val centerX = lp.x + orb / 2
            // Velocity-aware: a hard fling crosses to the other edge.
            dockLeft = if (abs(velocityX) > 1400f) velocityX < 0 else centerX < m.widthPixels / 2
            lp.x = if (dockLeft) 0 else m.widthPixels - orb
            lp.y = lp.y.coerceIn(0, (m.heightPixels - orb).coerceAtLeast(0))
            dockYFrac = if (m.heightPixels > 0) lp.y.toFloat() / m.heightPixels.toFloat() else dockYFrac
            saveDock()
            runCatching { windowManager?.updateViewLayout(view, lp) }
        }
        armDimTimer()
    }

    // ---------- dim (spring) ----------

    private fun wake() {
        scope?.launch {
            dimAnim?.animateTo(0f, spring(dampingRatio = 0.8f, stiffness = Spring.StiffnessMediumLow)) {
                dimState.value = value
            }
        }
    }

    private fun cancelDim() {
        dimJob?.cancel()
        dimJob = null
    }

    private fun armDimTimer() {
        cancelDim()
        if (expanded || dragging) return
        dimJob = scope?.launch {
            delay(4000)
            if (!expanded && !dragging) {
                dimAnim?.animateTo(1f, spring(dampingRatio = 0.8f, stiffness = Spring.StiffnessLow)) {
                    dimState.value = value
                }
            }
        }
    }

    private fun loadDock() {
        runCatching {
            val p = getSharedPreferences("cognos_overlay", Context.MODE_PRIVATE)
            dockYFrac = p.getFloat("dock_y", 0.42f)
            dockLeft = p.getBoolean("dock_left", true)
        }
    }

    private fun saveDock() {
        runCatching {
            getSharedPreferences("cognos_overlay", Context.MODE_PRIVATE).edit()
                .putFloat("dock_y", dockYFrac)
                .putBoolean("dock_left", dockLeft)
                .apply()
        }
    }

    override fun onDestroy() {
        cancelDim()
        morphJob?.cancel()
        val wm = windowManager
        morphView?.let { runCatching { wm?.removeView(it) } }
        stripView?.let { runCatching { wm?.removeView(it) } }
        dismissView?.let { runCatching { wm?.removeView(it) } }
        morphView = null; stripView = null; dismissView = null
        lifecycleRegistry.currentState = Lifecycle.State.DESTROYED
        viewModelStore.clear()
        scope?.cancel()
        scope = null
        super.onDestroy()
    }

    private fun dp(v: Int): Int = (v * resources.displayMetrics.density).toInt()

    companion object {
        fun bubbleEnabled(context: Context): Boolean {
            return try {
                context.getSharedPreferences("cognos", Context.MODE_PRIVATE)
                    .getBoolean("assist_bubble", false)
            } catch (_: Exception) { false }
        }

        fun setBubbleEnabled(context: Context, enabled: Boolean) {
            context.getSharedPreferences("cognos", Context.MODE_PRIVATE)
                .edit().putBoolean("assist_bubble", enabled).apply()
            if (enabled && Settings.canDrawOverlays(context)) {
                context.startService(Intent(context, CognosBubbleService::class.java))
            } else {
                context.stopService(Intent(context, CognosBubbleService::class.java))
            }
        }
    }
}
