package com.cognos.ui.components

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.slideInVertically
import androidx.compose.animation.slideOutVertically
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxScope
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.ArrowBack
import androidx.compose.material3.Badge
import androidx.compose.material3.BadgedBox
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.remember
import androidx.compose.runtime.getValue
import androidx.compose.runtime.setValue
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.RectangleShape
import androidx.compose.ui.graphics.Shape
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import com.cognos.ui.theme.CognosColors
import dev.chrisbanes.haze.HazeState
import dev.chrisbanes.haze.HazeTint
import dev.chrisbanes.haze.hazeEffect
import dev.chrisbanes.haze.hazeSource
import dev.chrisbanes.haze.rememberHazeState

/**
 * Cronos glass system.
 *
 * Real backdrop blur: everything drawn inside a [glassSource] region is
 * captured by Haze and re-drawn blurred (RenderEffect, API 31+) behind every
 * [glass] surface placed over it. Below API 31 Haze falls back to the tint
 * alone, which is why the tint is opaque enough to stay legible by itself.
 *
 * Rule: a glass surface must be a SIBLING drawn after the source, never a
 * child of it.
 */
val LocalGlassState = staticCompositionLocalOf<HazeState?> { null }

/** Height of the shell's glass top bar incl. status bar, for screens that scroll under it. */
val LocalContentTopInset = androidx.compose.runtime.compositionLocalOf { 0.dp }

enum class GlassStrength(val tintAlpha: Float, val blur: Dp) {
    /** Top/tab bars: lightest, content should read through. */
    Bar(0.55f, 28.dp),
    /** Sheets and cards that carry text: heavier blur and tint. */
    Panel(0.72f, 40.dp),
    /** Small buttons/chips. */
    Chip(0.50f, 22.dp),
}

@Composable
fun rememberGlassState(): HazeState = rememberHazeState()

@Composable
fun ProvideGlass(state: HazeState, content: @Composable () -> Unit) {
    CompositionLocalProvider(LocalGlassState provides state, content = content)
}

/** Mark the region that glass surfaces should blur. */
fun Modifier.glassSource(state: HazeState): Modifier = this.hazeSource(state = state)

/** Top-light hairline: bright at the upper edge, fading to almost nothing. */
@Composable
private fun glassEdge(): Brush = Brush.verticalGradient(
    listOf(Color.White.copy(alpha = 0.22f), Color.White.copy(alpha = 0.07f), Color.White.copy(alpha = 0.03f)),
)

/**
 * Turns this element into a glass surface. Needs [ProvideGlass] above it;
 * without one it degrades to a solid dark surface (previews, overlays).
 */
@Composable
fun Modifier.glass(
    shape: Shape,
    strength: GlassStrength = GlassStrength.Bar,
    tint: Color = CognosColors.GlassTint,
    edge: Boolean = true,
): Modifier {
    val state = LocalGlassState.current
    val clipped = this.clip(shape)
    val filled = if (state != null) {
        clipped.hazeEffect(state = state) {
            blurRadius = strength.blur
            backgroundColor = CognosColors.SurfaceLow
            tints = listOf(HazeTint(tint.copy(alpha = strength.tintAlpha)))
            noiseFactor = 0.02f
        }
    } else {
        clipped.background(CognosColors.SurfaceHigh.copy(alpha = 0.96f))
    }
    return if (edge) filled.border(BorderStroke(1.dp, glassEdge()), shape) else filled
}

/** General glass container. */
@Composable
fun GlassPanel(
    modifier: Modifier = Modifier,
    shape: Shape = RoundedCornerShape(28.dp),
    strength: GlassStrength = GlassStrength.Panel,
    content: @Composable BoxScope.() -> Unit,
) {
    Box(modifier = modifier.glass(shape, strength), content = content)
}

/** 40dp round glass button (top-bar actions). */
@Composable
fun GlassIconButton(
    icon: ImageVector,
    contentDescription: String,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    badge: Int = 0,
) {
    val haptics = LocalHapticFeedback.current
    Box(
        modifier = modifier
            .size(40.dp)
            .glass(CircleShape, GlassStrength.Chip)
            .clickable(role = Role.Button) {
                haptics.performHapticFeedback(HapticFeedbackType.TextHandleMove)
                onClick()
            }
            .semantics { this.contentDescription = contentDescription },
        contentAlignment = Alignment.Center,
    ) {
        BadgedBox(badge = { if (badge > 0) Badge { Text(if (badge > 9) "9+" else "$badge") } }) {
            Icon(icon, contentDescription = null, tint = MaterialTheme.colorScheme.onSurface, modifier = Modifier.size(20.dp))
        }
    }
}

/** Full-width translucent top bar with a centred title (Messages-style). */
@Composable
fun GlassTopBar(
    title: String,
    modifier: Modifier = Modifier,
    subtitle: String? = null,
    leading: @Composable (() -> Unit)? = null,
    trailing: @Composable (() -> Unit)? = null,
) {
    Box(modifier = modifier.fillMaxWidth().glass(RectangleShape, GlassStrength.Bar, edge = false)) {
        Box(
            modifier = Modifier
                .fillMaxWidth()
                .statusBarsPadding()
                .heightIn(min = 56.dp)
                .padding(horizontal = 12.dp, vertical = 8.dp),
        ) {
            Box(Modifier.align(Alignment.CenterStart)) { leading?.invoke() }
            Column(
                modifier = Modifier.align(Alignment.Center).widthIn(max = 220.dp),
                horizontalAlignment = Alignment.CenterHorizontally,
            ) {
                Text(
                    title,
                    style = MaterialTheme.typography.titleMedium,
                    color = MaterialTheme.colorScheme.onSurface,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                if (subtitle != null) {
                    Text(
                        subtitle,
                        style = MaterialTheme.typography.labelSmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }
            Box(Modifier.align(Alignment.CenterEnd)) { trailing?.invoke() }
        }
        // Hairline under the bar; the glass itself has no border so it can bleed.
        Box(
            modifier = Modifier
                .align(Alignment.BottomCenter)
                .fillMaxWidth()
                .height(0.5.dp)
                .background(Color.White.copy(alpha = 0.08f)),
        )
    }
}

data class GlassTab(
    val route: String,
    val label: String,
    val icon: ImageVector,
    val badge: Int = 0,
)

/** Floating pill tab bar. [selectedRoute] may be outside [tabs] (nothing highlights). */
@Composable
fun GlassTabBar(
    tabs: List<GlassTab>,
    selectedRoute: String?,
    onSelect: (String) -> Unit,
    modifier: Modifier = Modifier,
) {
    val haptics = LocalHapticFeedback.current
    val pill = RoundedCornerShape(32.dp)
    Row(
        modifier = modifier
            .widthIn(max = 520.dp)
            .fillMaxWidth()
            .glass(pill, GlassStrength.Bar)
            .padding(horizontal = 6.dp, vertical = 6.dp),
        horizontalArrangement = Arrangement.SpaceEvenly,
        verticalAlignment = Alignment.CenterVertically,
    ) {
        tabs.forEach { tab ->
            val selected = tab.route == selectedRoute
            val interaction = remember { MutableInteractionSource() }
            Column(
                modifier = Modifier
                    .weight(1f, fill = true)
                    .clip(RoundedCornerShape(26.dp))
                    .background(if (selected) CognosColors.Accent.copy(alpha = 0.18f) else Color.Transparent)
                    .clickable(interactionSource = interaction, indication = null, role = Role.Tab) {
                        if (!selected) haptics.performHapticFeedback(HapticFeedbackType.TextHandleMove)
                        onSelect(tab.route)
                    }
                    .padding(vertical = 8.dp)
                    .semantics { contentDescription = tab.label },
                horizontalAlignment = Alignment.CenterHorizontally,
                verticalArrangement = Arrangement.spacedBy(2.dp),
            ) {
                BadgedBox(badge = { if (tab.badge > 0) Badge { Text(if (tab.badge > 9) "9+" else "${tab.badge}") } }) {
                    Icon(
                        tab.icon,
                        contentDescription = null,
                        modifier = Modifier.size(24.dp),
                        tint = if (selected) CognosColors.Accent else MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
                Text(
                    tab.label,
                    style = MaterialTheme.typography.labelSmall,
                    color = if (selected) CognosColors.Accent else MaterialTheme.colorScheme.onSurfaceVariant,
                    maxLines = 1,
                )
            }
        }
    }
}

/** Bottom glass sheet with scrim + drag-handle affordance. Tap scrim to dismiss. */
@Composable
fun GlassSheet(
    visible: Boolean,
    onDismiss: () -> Unit,
    modifier: Modifier = Modifier,
    maxHeight: Dp = 560.dp,
    content: @Composable () -> Unit,
) {
    AnimatedVisibility(visible = visible, enter = fadeIn(tween(160)), exit = fadeOut(tween(140))) {
        Box(
            modifier = Modifier
                .fillMaxSize()
                .background(Color.Black.copy(alpha = 0.45f))
                .clickable(
                    interactionSource = remember { MutableInteractionSource() },
                    indication = null,
                    onClick = onDismiss,
                ),
        )
    }
    AnimatedVisibility(
        visible = visible,
        enter = slideInVertically(tween(260)) { it } + fadeIn(tween(200)),
        exit = slideOutVertically(tween(200)) { it } + fadeOut(tween(160)),
        modifier = Modifier.fillMaxSize(),
    ) {
        Box(Modifier.fillMaxSize(), contentAlignment = Alignment.BottomCenter) {
            GlassPanel(
                modifier = modifier
                    .widthIn(max = 640.dp)
                    .fillMaxWidth()
                    .heightIn(max = maxHeight)
                    // swallow taps so they don't reach the scrim
                    .clickable(
                        interactionSource = remember { MutableInteractionSource() },
                        indication = null,
                        onClick = {},
                    ),
                shape = RoundedCornerShape(topStart = 32.dp, topEnd = 32.dp),
            ) {
                Column(
                    modifier = Modifier.fillMaxWidth().padding(horizontal = 20.dp).padding(top = 10.dp, bottom = 20.dp),
                    horizontalAlignment = Alignment.CenterHorizontally,
                ) {
                    Box(
                        Modifier
                            .size(width = 36.dp, height = 5.dp)
                            .clip(CircleShape)
                            .background(Color.White.copy(alpha = 0.25f)),
                    )
                    Box(Modifier.padding(top = 14.dp).fillMaxWidth()) { content() }
                }
            }
        }
    }
}

@Composable
fun GlassBackButton(onClick: () -> Unit) =
    GlassIconButton(Icons.AutoMirrored.Outlined.ArrowBack, "Back", onClick)

/** Soft cool glows behind everything so glass has colour to refract. Two gradients: cheap. */
@Composable
fun AmbientBackdrop(modifier: Modifier = Modifier) {
    Box(
        modifier = modifier
            .fillMaxSize()
            .background(CognosColors.Backdrop)
            .drawBehind {
                drawRect(
                    Brush.radialGradient(
                        colors = listOf(CognosColors.Accent.copy(alpha = 0.20f), Color.Transparent),
                        center = Offset(size.width * 0.12f, size.height * 0.06f),
                        radius = size.maxDimension * 0.65f,
                    ),
                )
                drawRect(
                    Brush.radialGradient(
                        colors = listOf(Color(0xFF6B84A8).copy(alpha = 0.14f), Color.Transparent),
                        center = Offset(size.width * 0.95f, size.height * 0.88f),
                        radius = size.maxDimension * 0.6f,
                    ),
                )
            },
    )
}

/**
 * Lets a screen with its own sub-pages (Settings) own the shell's back arrow and title,
 * so the arrow steps back one page instead of leaving the whole section.
 */
class ShellBack {
    var title by androidx.compose.runtime.mutableStateOf<String?>(null)
    var handler: (() -> Boolean)? = null
}

val LocalShellBack = staticCompositionLocalOf { ShellBack() }
