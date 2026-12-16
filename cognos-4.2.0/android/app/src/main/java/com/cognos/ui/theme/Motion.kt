package com.cognos.ui.theme

import androidx.compose.animation.core.CubicBezierEasing
import androidx.compose.animation.core.Spring
import androidx.compose.animation.core.spring
import androidx.compose.animation.core.tween
import androidx.compose.ui.unit.dp

/**
 * Motion tokens (Calmwave redesign). Springs are the identity — SESAME/
 * ChatGPT-voice calm, never jumpy. Three presets cover every gesture:
 * Snappy (pills, chips, toggles), Gentle (sheets, page moves), Bouncy
 * (badges, orb taps, list entrances). Durations stay short; reduced-motion
 * callers swap these for crossfades (see [usable]).
 *
 * GPU-composited only: transform/opacity/size-in-canvas. Nothing animates
 * layout width/height/top/left.
 */
object CognosMotion {
    /** Standard emphasized easing for fades/slides. */
    val Emphasized = CubicBezierEasing(0.2f, 0.0f, 0.0f, 1.0f)
    /** Accelerate into dismiss (sheets, pill fade-out). */
    val Decelerate = CubicBezierEasing(0.0f, 0.0f, 0.2f, 1.0f)

    val FadeInMs = 180
    val FadeOutMs = 120
    val SlideMs = 260
    /** Container-transform (orb → talk, section sheet) duration. */
    val ContainerMs = 420
    /** Transient pill auto-fade delay. */
    val PillFadeMs = 2200L
    /** Orb idle dim delay (overlay docked state). */
    val OrbDimMs = 4000L

    /** Quick, slightly under-damped: pills, chips, press feedback. */
    fun <T> snappy() = spring<T>(
        dampingRatio = 0.82f,
        stiffness = Spring.StiffnessMediumLow,
    )

    /** Default expressive settle: sheets, bubbles, composer, pages. */
    fun <T> gentle() = spring<T>(
        dampingRatio = Spring.DampingRatioMediumBouncy,
        stiffness = Spring.StiffnessLow,
    )

    /** Playful overshoot for small moments: badges, orb tap, entrances. */
    fun <T> bouncy() = spring<T>(
        dampingRatio = Spring.DampingRatioLowBouncy,
        stiffness = Spring.StiffnessMedium,
    )

    /** Back-compat name used by existing screens. */
    fun <T> spring() = gentle<T>()

    fun fadeIn() = tween<Float>(FadeInMs, easing = Emphasized)
    fun fadeOut() = tween<Float>(FadeOutMs, easing = Emphasized)
    fun slide() = tween<Float>(SlideMs, easing = Emphasized)
    fun container() = tween<Float>(ContainerMs, easing = Emphasized)
}

/**
 * Reduced-motion gate read at composition roots (Settings animator duration
 * scale == 0, or battery-saver). When true: springs → crossfades, orb →
 * static gradient + text label, stagger → none.
 */
fun usableMotion(reduced: Boolean): Boolean = !reduced

/** Minimum touch target (Material/accessibility requirement). */
val MinTouchTarget = 48.dp
