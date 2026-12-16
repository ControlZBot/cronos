package com.cognos.ui.theme

import androidx.compose.animation.core.CubicBezierEasing
import androidx.compose.animation.core.Spring
import androidx.compose.animation.core.spring
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Box
import androidx.compose.material3.MaterialTheme
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Outline
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.Shape
import androidx.compose.ui.unit.Density
import androidx.compose.ui.unit.LayoutDirection
import androidx.compose.ui.unit.dp
import kotlin.math.PI
import kotlin.math.cos
import kotlin.math.sin

/**
 * Final Seamless Pass foundation (Stage 1).
 *
 * One material language for the whole app:
 *  - [SmoothShape]: continuous superellipse (squircle) corners whose radius
 *    *adapts with size* — a 28dp pill and a 340dp panel are the same material
 *    at different scales, exactly like Liquid Glass. No hard seams between
 *    a button and the surface it grows into.
 *  - [GlassSurface]: translucent near-black fill + 1dp top-light hairline
 *    (a gradient edge, never a box border) + one elevation language.
 *  - Measured springs ([CognosMotion.bubblePop] ζ≈0.65 — Apple's WWDC23
 *    numbers) and a proper voice amplitude envelope (attack ≈35ms,
 *    release ≈120ms) shared by the orb, waveform, and panel.
 *  - [Motes]: the single seeded particle system — orb atmosphere and the
 *    send-burst draw from the same pool, hard-capped, deterministic seeds
 *    so static/reduced-motion draws the identical calm field.
 *
 * Everything here is transform/opacity/canvas-path only — GPU-composited.
 */

// ---------------------------------------------------------------------------
// Continuous corners
// ---------------------------------------------------------------------------

/**
 * Superellipse corner exponent. n=2 is a circle/ellipse arc; higher n
 * approaches a squircle (flatter sides, tighter continuous curve).
 * 3.5 is the sweet spot used by continuous-corner systems: reads smooth
 * at small sizes without looking like a blob at panel sizes.
 */
const val SQUIRCLE_EXPONENT = 3.5f

/**
 * Size-adaptive corner radius (dp): the same *design* radius at every
 * surface size, clamped by the smaller dimension so tiny elements stay
 * round and large panels keep their proportion. Mirrors the iOS rule
 * "corner radius scales with the rect, capped by half the short side".
 */
fun adaptiveRadiusDp(requestDp: Float, widthDp: Float, heightDp: Float): Float {
    val halfShort = minOf(widthDp, heightDp) / 2f
    return minOf(requestDp, halfShort).coerceAtLeast(0f)
}

/**
 * Continuous-corner [Shape]. [radiusDp] is the requested corner radius;
 * [exponent] trades arc roundness for squircle flatness. The outline is a
 * superellipse-rounded rect built from cubic segments — one continuous
 * curve per corner, no arc joints, no visible seams.
 */
class SmoothShape(
    val radiusDp: Float = 28f,
    val exponent: Float = SQUIRCLE_EXPONENT,
) : Shape {
    override fun createOutline(size: Size, layoutDirection: LayoutDirection, density: Density): Outline {
        val rPx = with(density) { radiusDp.dp.toPx() }
        val r = minOf(rPx, minOf(size.width, size.height) / 2f).coerceAtLeast(0f)
        return Outline.Generic(squircleRectPath(size.width, size.height, r, exponent))
    }

    /** Equal-shape check for animation diffing (keeps morphs cheap). */
    override fun equals(other: Any?): Boolean =
        other is SmoothShape && radiusDp == other.radiusDp && exponent == other.exponent

    override fun hashCode(): Int = 31 * radiusDp.hashCode() + exponent.hashCode()
}

/** Convenience constructor mirroring typical call sites. */
fun smoothShape(radiusDp: Float, exponent: Float = SQUIRCLE_EXPONENT) = SmoothShape(radiusDp, exponent)

/**
 * Superellipse-rounded rectangle path. Each corner is a cubic Bézier whose
 * "roundness" is governed by [exponent]: the control points are pulled
 * toward the corner point as the exponent grows, flattening the sides
 * while keeping one unbroken curve — the continuous-corner look.
 */
internal fun squircleRectPath(w: Float, h: Float, r: Float, exponent: Float): Path {
    val path = Path()
    if (r <= 0f || w <= 0f || h <= 0f) {
        path.addRect(androidx.compose.ui.geometry.Rect(0f, 0f, w, h))
        return path
    }
    // Control-point pull factor: n=2 (circle) → kappa≈0.5523; squircle → tighter.
    val k = (0.5523f * (2f / exponent)).coerceIn(0.28f, 0.56f)
    val c = r * k
    path.moveTo(r, 0f)
    path.lineTo(w - r, 0f)
    path.cubicTo(w - r + c, 0f, w, c, w, r)
    path.lineTo(w, h - r)
    path.cubicTo(w, h - r + c, w - c, h, w - r, h)
    path.lineTo(r, h)
    path.cubicTo(r - c, h, 0f, h - c, 0f, h - r)
    path.lineTo(0f, r)
    path.cubicTo(0f, r - c, c, 0f, r, 0f)
    path.close()
    return path
}

/**
 * Asymmetric smooth shape for grouped bubbles (tails preserved): each
 * corner gets its own radius; corners still use the continuous curve.
 */
class SmoothGroupShape(
    val topStartDp: Float,
    val topEndDp: Float,
    val bottomStartDp: Float,
    val bottomEndDp: Float,
    val exponent: Float = SQUIRCLE_EXPONENT,
) : Shape {
    override fun createOutline(size: Size, layoutDirection: LayoutDirection, density: Density): Outline {
        fun px(v: Float) = with(density) { v.dp.toPx() }
        val half = minOf(size.width, size.height) / 2f
        val ts = minOf(px(topStartDp), half)
        val te = minOf(px(topEndDp), half)
        val bs = minOf(px(bottomStartDp), half)
        val be = minOf(px(bottomEndDp), half)
        val path = Path()
        val k = (0.5523f * (2f / exponent)).coerceIn(0.28f, 0.56f)
        // top-left
        path.moveTo(ts, 0f)
        path.lineTo(size.width - te, 0f)
        path.cubicTo(size.width - te + te * k, 0f, size.width, te * k, size.width, te)
        // right side → bottom-right
        path.lineTo(size.width, size.height - be)
        path.cubicTo(size.width, size.height - be + be * k, size.width - be * k, size.height, size.width - be, size.height)
        // bottom → bottom-left
        path.lineTo(bs, size.height)
        path.cubicTo(bs - bs * k, size.height, 0f, size.height - bs * k, 0f, size.height - bs)
        // left side → top-left
        path.lineTo(0f, ts)
        path.cubicTo(0f, ts - ts * k, ts * k, 0f, ts, 0f)
        path.close()
        return Outline.Generic(path)
    }
}

fun smoothGroupShape(
    topStartDp: Float,
    topEndDp: Float,
    bottomStartDp: Float,
    bottomEndDp: Float,
) = SmoothGroupShape(topStartDp, topEndDp, bottomStartDp, bottomEndDp)

// ---------------------------------------------------------------------------
// The one glass material
// ---------------------------------------------------------------------------

/**
 * Liquid-glass-style surface: translucent fill over content, a 1dp
 * top-light hairline (gradient, not a border box), and the shared
 * continuous-corner shape. Every floating object — pill, composer,
 * panel, morph sheet — is this material at a different size, so nothing
 * reads as a separate body.
 *
 * @param alpha fill opacity over the app background (0.88–1.0 typical).
 * @param shape continuous shape; defaults to the adaptive 28dp squircle.
 */
@Composable
fun GlassSurface(
    modifier: Modifier = Modifier,
    shape: Shape = SmoothShape(28f),
    alpha: Float = 0.94f,
    content: @Composable () -> Unit,
) {
    val scheme = MaterialTheme.colorScheme
    val fill = scheme.surfaceContainerHigh.copy(alpha = alpha)
    Box(
        modifier = modifier
            .clip(shape)
            .background(fill, shape)
            .border(1.dp, topLightBrush(scheme), shape),
    ) { content() }
}

/** Top-light hairline: bright at the top edge, fading down the sides. */
@Composable
private fun topLightBrush(scheme: androidx.compose.material3.ColorScheme): Brush {
    val light = Color.White.copy(alpha = 0.14f)
    val faint = Color.White.copy(alpha = 0.05f)
    return Brush.verticalGradient(
        colors = listOf(light, faint, Color.Transparent),
        startY = 0f,
        endY = 28f,
    )
}

// ---------------------------------------------------------------------------
// Measured springs + voice envelope (Stage 1 motion upgrade)
// ---------------------------------------------------------------------------

object SeamlessMotion {
    /** Apple WWDC23 bubble pop: ζ≈0.65 overall feel, bounce ≈0.2 (cap 0.4). */
    fun <T> bubblePop() = spring<T>(
        dampingRatio = 0.65f,
        stiffness = Spring.StiffnessMedium,
    )

    /** Container transform: surfaces growing from their trigger. */
    fun <T> morph() = spring<T>(
        dampingRatio = 0.78f,
        stiffness = Spring.StiffnessMediumLow,
    )

    /** Glass surfaces: slightly under-damped settle. */
    fun <T> glass() = spring<T>(
        dampingRatio = 0.82f,
        stiffness = Spring.StiffnessLow,
    )

    /** Icon/press micro-feedback. */
    fun <T> press() = spring<T>(
        dampingRatio = 0.9f,
        stiffness = Spring.StiffnessMediumHigh,
    )

    fun emphasized() = CubicBezierEasing(0.2f, 0.0f, 0.0f, 1.0f)
}

/** Voice envelope time constants (reference voice UIs: ~35ms attack / ~120ms release). */
const val ENVELOPE_ATTACK_MS = 35f
const val ENVELOPE_RELEASE_MS = 120f

/**
 * One envelope step: exponential approach with fast attack / slow release.
 * Pure + unit-tested. [dtMs] is elapsed time since the last sample;
 * [current] is the running envelope value; [target] the new raw amplitude.
 */
fun envelopeStep(current: Float, target: Float, dtMs: Float): Float {
    val t = target.coerceIn(0f, 1f).let { if (it < 0f) 0f else it }
    val tau = if (t > current) ENVELOPE_ATTACK_MS else ENVELOPE_RELEASE_MS
    val dt = dtMs.coerceAtLeast(0f)
    if (dt == 0f) return current
    val alpha = 1f - kotlin.math.exp(-dt / tau)
    return (current + (t - current) * alpha).coerceIn(0f, 1f)
}

// ---------------------------------------------------------------------------
// Seeded motes — the one particle system
// ---------------------------------------------------------------------------

/**
 * Deterministic particle seeds. Pure function of index so every render
 * (including static/reduced-motion first frames) shows the same field.
 */
data class MoteSeed(
    val angle0: Float,      // initial orbit angle (radians)
    val orbitSpeed: Float,  // relative angular speed
    val radiusFrac: Float,  // 0..1 of the orb radius
    val sizeFrac: Float,    // size as fraction of orb radius
    val twinklePhase: Float,// 0..1
)

fun moteSeed(index: Int): MoteSeed {
    // Golden-angle scatter — even coverage, zero randomness at runtime.
    val golden = PI.toFloat() * 2.399963f
    val a = (index * golden) % (2f * PI.toFloat())
    val r = ((index * 37 + 11) % 100) / 100f * 0.75f + 0.12f
    val s = 0.018f + ((index * 53 + 7) % 100) / 100f * 0.035f
    val speed = (0.6f + ((index * 29 + 3) % 100) / 100f * 0.9f) * if (index % 2 == 0) 1f else -1f
    val tw = ((index * 71 + 5) % 100) / 100f
    return MoteSeed(a, speed, r, s, tw)
}

/** Caps by surface size — particles are atmosphere, never confetti. */
fun moteBudget(sizeDp: Float): Int = when {
    sizeDp < 48f -> 6
    sizeDp < 120f -> 16
    sizeDp < 220f -> 28
    else -> 40
}

/**
 * Position of mote [seed] at time [t] (seconds) around [center] with orb
 * radius [orbR], lifted by voice [amplitude]. Pure — unit-testable.
 */
fun motePosition(seed: MoteSeed, t: Float, center: Offset, orbR: Float, amplitude: Float): Offset {
    val ang = seed.angle0 + t * seed.orbitSpeed * 0.35f
    val rr = orbR * seed.radiusFrac * (1f + amplitude * 0.22f)
    return Offset(center.x + cos(ang) * rr, center.y + sin(ang) * rr * 0.92f)
}

/** Twinkle alpha 0..1 for a mote at time [t]. Pure. */
fun moteAlpha(seed: MoteSeed, t: Float, base: Float): Float {
    val wave = sin(t * 1.7f + seed.twinklePhase * 2f * PI.toFloat()) * 0.5f + 0.5f
    return (base * (0.45f + wave * 0.55f)).coerceIn(0f, 1f)
}
