package com.cognos.ui.components

import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.LinearEasing
import androidx.compose.animation.core.infiniteRepeatable
import androidx.compose.animation.core.tween
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.clickable
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.size
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.runtime.withFrameNanos
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.drawscope.DrawScope
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.role
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import com.cognos.ui.theme.CognosColors
import com.cognos.ui.theme.envelopeStep
import com.cognos.ui.theme.moteAlpha
import com.cognos.ui.theme.moteBudget
import com.cognos.ui.theme.motePosition
import com.cognos.ui.theme.moteSeed
import kotlin.math.PI
import kotlin.math.cos
import kotlin.math.sin

/**
 * Orb phases (Sesame/ChatGPT-voice grammar). Colour encodes phase so state
 * is readable at a glance — but every surface using the orb also carries a
 * text label, because colour alone is never the only channel (plan rule).
 */
enum class OrbPhase {
    Idle, Listening, Thinking, Speaking, AwaitingApproval, Eco, Offline,
}

/** Honest TalkBack label per phase. */
fun OrbPhase.label(): String = when (this) {
    OrbPhase.Idle -> "Cognos is idle"
    OrbPhase.Listening -> "Cognos is listening"
    OrbPhase.Thinking -> "Cognos is thinking"
    OrbPhase.Speaking -> "Cognos is speaking"
    OrbPhase.AwaitingApproval -> "Cognos is waiting for your approval"
    OrbPhase.Eco -> "Cognos is in eco mode"
    OrbPhase.Offline -> "Cognos daemon is unreachable"
}

/** Phase → palette. Pure function so the mapping is unit-testable. */
data class OrbPalette(
    val core: Color,
    val blobA: Color,
    val blobB: Color,
    val ring: Color,
)

/** Theme-parameterised palette (final UI pass). */
fun orbPalette(phase: OrbPhase, theme: com.cognos.ui.theme.OrbTheme): OrbPalette =
    theme.palette(phase)

/** Default-theme palette — delegates to CognosRed (byte-identical). */
fun orbPalette(phase: OrbPhase): OrbPalette =
    com.cognos.ui.theme.OrbThemes.COGNOS_RED.palette(phase)

// (Legacy inline palettes removed — OrbThemes.COGNOS_RED is the single
// source; the default theme is byte-identical to the table that lived here.)

/**
 * The Cognos Orb v2 — one identity object for header button, empty state,
 * typing indicator, Talk mode and the floating assistant.
 *
 * Rendering (Final Seamless Pass): a soft fluid *field*, not rings.
 *  - The rim is a noise-displaced radial-gradient field (3-octave sine
 *    displacement, time + amplitude driven) with soft falloff — a lens,
 *    never a stroked circle. Listening/Speaking undulate with the voice
 *    envelope; Thinking runs its internal flow faster + more irregular;
 *    Idle breathes slowly; AwaitingApproval glows as two out-of-phase
 *    soft halos; Eco stills the rim and dims the motes; Offline collapses
 *    to a flat matte disc — zero undulation, zero motes (honest dead).
 *  - Seeded motes orbit inside the field (drift + amplitude lift),
 *    budgeted by size (see `moteBudget`) and paused in static mode.
 *  - Amplitude shaping is a proper attack/release envelope
 *    ([envelopeStep], ~35ms attack / ~120ms release), sampled by callers
 *    at mic/TTS rate; the orb integrates it per frame.
 *
 * Public API is unchanged from Calmwave (call sites compile as-is);
 * [motes] opts talk-size orbs into their particle atmosphere.
 *
 * @param amplitude 0..1 voice energy (mic/TTS), envelope-shaped internally.
 * @param badgeCount pending-approval count shown as a dot + count semantics.
 */
@OptIn(ExperimentalFoundationApi::class)
@Composable
fun CognosOrb(
    phase: OrbPhase,
    amplitude: Float = 0f,
    size: Dp = 56.dp,
    modifier: Modifier = Modifier,
    badgeCount: Int = 0,
    badgeLabel: String? = null,
    staticMode: Boolean = false,
    motes: Boolean = true,
    onClick: (() -> Unit)? = null,
    onLongClick: (() -> Unit)? = null,
    contentDescriptionOverride: String? = null,
) {
    val palette = orbPalette(phase, com.cognos.ui.theme.LocalOrbTheme.current)
    val alive = phase == OrbPhase.Idle || phase == OrbPhase.Listening ||
        phase == OrbPhase.Thinking || phase == OrbPhase.Speaking ||
        phase == OrbPhase.AwaitingApproval
    val animated = alive && !staticMode

    // Continuous clock (seconds) for breathing / rim noise / mote drift.
    val clock = remember { Animatable(0f) }
    LaunchedEffect(animated) {
        if (animated) {
            clock.animateTo(
                targetValue = 3600f, // one hour of phase — effectively never wraps mid-session
                animationSpec = infiniteRepeatable(tween(3_600_000, easing = LinearEasing)),
            )
        }
    }
    val t = clock.value

    // Voice envelope: integrate per-frame so attack/release time constants
    // hold at any caller sample rate. Static/offline relaxes to zero.
    var envelope by remember { mutableFloatStateOf(0f) }
    var lastTarget by remember { mutableFloatStateOf(0f) }
    LaunchedEffect(amplitude, animated) {
        lastTarget = if (animated) amplitude.coerceIn(0f, 1f) else 0f
    }
    LaunchedEffect(animated) {
        if (!animated) {
            envelope = 0f
            return@LaunchedEffect
        }
        var lastNanos = 0L
        while (true) {
            withFrameNanos { frame ->
                if (lastNanos != 0L) {
                    val dtMs = (frame - lastNanos) / 1_000_000f
                    envelope = envelopeStep(envelope, lastTarget, dtMs)
                }
                lastNanos = frame
            }
        }
    }

    val labelText = contentDescriptionOverride ?: phase.label() +
        if (badgeCount > 0) ", $badgeCount waiting for approval" else ""

    val clickableMod = if (onClick != null || onLongClick != null) {
        Modifier.then(
            if (onLongClick != null && onClick != null) {
                Modifier.combinedClickable(onClick = onClick, onLongClick = onLongClick)
            } else if (onClick != null) {
                Modifier.clickable { onClick() }
            } else {
                Modifier
            },
        )
    } else {
        Modifier
    }

    val showMotes = motes && alive && !staticMode
    val moteCount = if (showMotes) moteBudget(size.value) else 0

    Box(
        modifier = modifier
            .size(size)
            .then(clickableMod)
            .semantics(mergeDescendants = false) {
                contentDescription = labelText
                role = if (onClick != null) Role.Button else Role.Image
            },
    ) {
        Canvas(modifier = Modifier.size(size)) {
            drawOrbField(
                phase = phase,
                palette = palette,
                t = if (animated) t else 0.7f,
                amplitude = if (staticMode) 0f else envelope,
                animated = animated,
                moteCount = moteCount,
            )
        }
        if (badgeCount > 0) {
            androidx.compose.foundation.Canvas(
                modifier = Modifier
                    .size(size)
                    .semantics { contentDescription = badgeLabel ?: labelText },
            ) {
                // Badge dot top-right (drawn, label carries the meaning).
                val r = this.size.minDimension * 0.11f
                val cx = this.size.width - r * 1.4f
                val cy = r * 1.4f
                drawCircle(color = CognosColors.Black, radius = r * 1.25f, center = Offset(cx, cy))
                drawCircle(color = CognosColors.Amber, radius = r, center = Offset(cx, cy))
            }
        }
    }
}

/** Layered sine displacement for the rim (3 octaves). Pure math, canvas only. */
private fun rimNoise(theta: Float, t: Float, amp: Float, phase: OrbPhase): Float {
    val (freq, speed, mix) = when (phase) {
        OrbPhase.Thinking -> Triple(3.1f, 1.9f, 0.10f)
        OrbPhase.Listening, OrbPhase.Speaking -> Triple(2.2f, 1.3f, 0.05f + amp * 0.10f)
        OrbPhase.Idle -> Triple(1.8f, 0.8f, 0.045f)
        OrbPhase.AwaitingApproval -> Triple(2.0f, 1.1f, 0.06f)
        OrbPhase.Eco -> Triple(1.6f, 0.35f, 0.02f)
        OrbPhase.Offline -> Triple(0f, 0f, 0f)
    }
    if (mix == 0f) return 0f
    val w = theta * freq + t * speed
    val w2 = theta * freq * 2.7f - t * speed * 1.6f
    val w3 = theta * freq * 5.3f + t * speed * 2.9f
    return (sin(w) * 0.55f + sin(w2) * 0.3f + sin(w3) * 0.15f) * mix
}

private fun DrawScope.drawOrbField(
    phase: OrbPhase,
    palette: OrbPalette,
    t: Float,
    amplitude: Float,
    animated: Boolean,
    moteCount: Int,
) {
    val w = size.width
    val h = size.height
    val minDim = minOf(w, h)
    val center = Offset(w / 2f, h / 2f)
    val wave = if (animated) t else 0.7f

    // Breathing base scale (Idle 4s sine at t-rate 1s/s; Eco slower/shallower).
    val breathePhase = wave * (2f * PI.toFloat() / if (phase == OrbPhase.Eco) 8f else 4f)
    val breathe = sin(breathePhase) * 0.5f + 0.5f
    val baseScale = when (phase) {
        OrbPhase.Idle -> 0.92f + breathe * 0.08f
        OrbPhase.Eco -> 0.94f + breathe * 0.03f
        OrbPhase.Listening, OrbPhase.Speaking -> 0.94f + amplitude * 0.18f
        OrbPhase.Thinking -> 0.96f + sin(breathePhase * 2f) * 0.03f
        OrbPhase.AwaitingApproval -> 0.95f + (sin(breathePhase * 2f) * 0.5f + 0.5f) * 0.07f
        OrbPhase.Offline -> 0.9f
    }
    val coreR = minDim * 0.34f * baseScale

    // AwaitingApproval: two soft halos pulsing out-of-phase (warm double-glow,
    // replaces the old stroked ring). Drawn as radial-gradient fields.
    if (phase == OrbPhase.AwaitingApproval && animated) {
        val p1 = sin(wave * 2f) * 0.5f + 0.5f
        val p2 = sin(wave * 2f + PI.toFloat()) * 0.5f + 0.5f
        listOf(p1 to 0.5f, p2 to 0.32f).forEach { (p, a) ->
            val rr = coreR * (1.25f + p * 0.35f)
            drawCircle(
                brush = Brush.radialGradient(
                    listOf(palette.ring.copy(alpha = a * (0.35f + p * 0.45f)), Color.Transparent),
                    center = center, radius = rr,
                ),
                radius = rr, center = center,
            )
        }
    }

    // Fluid field body: noise-displaced rim filled with the core gradient.
    // This replaces every hard stroke — the silhouette undulates, the fill
    // falls off softly, and the orb reads as a lens of light, not a logo.
    val fieldPath = Path()
    val steps = 72
    val amp = if (phase == OrbPhase.Offline || !animated) 0f else amplitude
    for (i in 0..steps) {
        val theta = (i.toFloat() / steps) * 2f * PI.toFloat()
        val n = rimNoise(theta, wave, amp, phase)
        val rr = coreR * 1.35f * (1f + n)
        val x = center.x + cos(theta) * rr
        val y = center.y + sin(theta) * rr
        if (i == 0) fieldPath.moveTo(x, y) else fieldPath.lineTo(x, y)
    }
    fieldPath.close()
    val offline = phase == OrbPhase.Offline
    drawPath(
        path = fieldPath,
        brush = Brush.radialGradient(
            colors = listOf(
                palette.core.copy(alpha = if (offline) 0.5f else 0.9f),
                palette.core.copy(alpha = 0.5f),
                palette.core.copy(alpha = 0.06f),
            ),
            center = center,
            radius = coreR * 1.9f,
        ),
    )

    // Internal flow: two orbiting colour blobs (Thinking chases faster).
    if (!offline) {
        val speed = when (phase) {
            OrbPhase.Thinking -> 2.4f
            OrbPhase.Eco -> 0.6f
            else -> 1f
        }
        val angleA = wave * 2f * PI.toFloat() * speed / 4f
        val angleB = angleA + PI.toFloat() * 0.9f
        val orbitR = coreR * 0.85f
        val blobR = coreR * (0.52f + amp * 0.18f)
        val posA = center + Offset(cos(angleA) * orbitR, sin(angleA) * orbitR * 0.82f)
        val posB = center + Offset(cos(angleB) * orbitR, sin(angleB) * orbitR * 0.82f)
        drawCircle(
            brush = Brush.radialGradient(
                listOf(palette.blobA.copy(alpha = 0.7f), palette.blobA.copy(alpha = 0f)),
                center = posA, radius = blobR * 1.8f,
            ),
            radius = blobR * 1.8f, center = posA,
        )
        drawCircle(
            brush = Brush.radialGradient(
                listOf(palette.blobB.copy(alpha = 0.7f), palette.blobB.copy(alpha = 0f)),
                center = posB, radius = blobR * 1.8f,
            ),
            radius = blobR * 1.8f, center = posB,
        )
    }

    // Mote atmosphere: seeded drift inside the field, amplitude-lifted.
    // Zero motes when offline/static/Eco-dormant — atmosphere, never noise.
    if (moteCount > 0 && !offline) {
        val dim = if (phase == OrbPhase.Eco) 0.35f else 1f
        for (i in 0 until moteCount) {
            val seed = moteSeed(i)
            val pos = motePosition(seed, wave, center, coreR * 1.15f, amp)
            val r = coreR * seed.sizeFrac * (1f + amp * 0.6f)
            drawCircle(
                color = Color.White.copy(alpha = moteAlpha(seed, wave, 0.55f) * dim),
                radius = r.coerceAtLeast(0.6f),
                center = pos,
            )
        }
    }

    // Bright heart (skip when offline/static so "dead" reads honestly).
    if (!offline) {
        drawCircle(
            brush = Brush.radialGradient(
                listOf(Color.White.copy(alpha = 0.45f), Color.White.copy(alpha = 0f)),
                center = center + Offset(0f, -coreR * 0.25f),
                radius = coreR * 0.8f,
            ),
            radius = coreR * 0.8f,
            center = center + Offset(0f, -coreR * 0.25f),
        )
    }

    // Silhouette rim light: a soft stroke following the SAME displaced path
    // (gradient alpha, thin) so the field edge stays legible on pure black
    // without reading as a hard circle outline.
    if (!offline) {
        drawPath(
            path = fieldPath,
            color = palette.ring.copy(alpha = 0.3f),
            style = Stroke(width = minDim * 0.014f),
        )
    }
}

/**
 * Three-dot typing indicator (ChatGPT grammar), Final Seamless Pass form:
 * fixed-size slots — dots pulse by *scale + alpha only* (graphicsLayer),
 * never by layout size, so the bubble they live in never reflows.
 * Labels are supplied by callers from real trace phases only.
 */
@Composable
fun TypingDots(
    modifier: Modifier = Modifier,
    label: String? = null,
    dotColor: Color = com.cognos.ui.theme.OrbThemeStore.theme.palette(OrbPhase.Thinking).core,
) {
    val clock = remember { Animatable(0f) }
    LaunchedEffect(Unit) {
        clock.animateTo(1f, infiniteRepeatable(tween(1200, easing = LinearEasing)))
    }
    androidx.compose.foundation.layout.Row(
        modifier = modifier.semantics {
            contentDescription = label?.let { "Cognos is working: $it" } ?: "Cognos is working"
        },
        horizontalArrangement = androidx.compose.foundation.layout.Arrangement.spacedBy(5.dp),
        verticalAlignment = androidx.compose.ui.Alignment.CenterVertically,
    ) {
        repeat(3) { i ->
            val phase = ((clock.value * 3f + i * 0.33f) % 1f)
            val lift = if (phase < 0.5f) phase * 2f else (1f - phase) * 2f
            val s = 0.72f + lift * 0.55f
            Box(
                modifier = Modifier.size(9.dp),
                contentAlignment = androidx.compose.ui.Alignment.Center,
            ) {
                Canvas(
                    modifier = Modifier
                        .size(9.dp)
                        .graphicsLayer {
                            scaleX = s
                            scaleY = s
                        },
                ) {
                    drawCircle(color = dotColor.copy(alpha = 0.4f + lift * 0.6f))
                }
            }
        }
    }
}
