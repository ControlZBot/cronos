package com.cognos.ui.theme

import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.graphics.Color
import com.cognos.ui.components.OrbPalette
import com.cognos.ui.components.OrbPhase

/**
 * Orb colour themes (final UI pass). One palette source restyles every orb
 * (header, empty state, Talk, overlay) at once. The default theme
 * (CognosRed) is byte-identical to the pre-theme mapping — existing tests
 * against `orbPalette(phase)` keep passing because the no-theme overload
 * delegates to it. Offline stays neutral grey in EVERY theme (honest dead);
 * Eco stays muted green-grey (calm, not themed away).
 *
 * Stored server-side under settings key `orb_theme_v1` (allow-listed) and
 * mirrored locally for the overlay service.
 */
data class OrbTheme(
    val id: String,
    val name: String,
    val palettes: Map<OrbPhase, OrbPalette>,
) {
    fun palette(phase: OrbPhase): OrbPalette =
        palettes[phase] ?: palettes[OrbPhase.Idle] ?: error("theme $id missing Idle palette")
}

val LocalOrbTheme = staticCompositionLocalOf { OrbThemes.COGNOS_RED }

private fun p(core: Long, a: Long, b: Long, ringAlpha: Float) = OrbPalette(
    core = Color(core.toInt()),
    blobA = Color(a.toInt()),
    blobB = Color(b.toInt()),
    ring = Color(core.toInt()).copy(alpha = ringAlpha),
)

private val greyOffline = OrbPalette(
    core = Color(0xFF6E6E6E), blobA = Color(0xFF8A8A8A),
    blobB = Color(0xFF555555), ring = Color(0xFF6E6E6E).copy(alpha = 0.35f),
)
private val greyEco = OrbPalette(
    core = Color(0xFF5F7A68), blobA = Color(0xFF7A9A82),
    blobB = Color(0xFF4E6656), ring = Color(0xFF5F7A68).copy(alpha = 0.45f),
)

object OrbThemes {
    /** Default theme — palettes identical to the pre-theme `orbPalette`. */
    val COGNOS_RED = OrbTheme(
        id = "cognos_red", name = "Cognos Red",
        palettes = mapOf(
            OrbPhase.Idle to p(0xFFFF3B30, 0xFFFF6B4A, 0xFFFFB340, 0.55f),
            OrbPhase.Listening to p(0xFFFFB03A, 0xFFFF8A3D, 0xFFFFD166, 0.7f),
            OrbPhase.Thinking to p(0xFFFF7A59, 0xFF5AC8FA, 0xFFFFB340, 0.6f),
            OrbPhase.Speaking to p(0xFFFF3B30, 0xFFFF5A4A, 0xFFFF9F4A, 0.75f),
            OrbPhase.AwaitingApproval to p(0xFFFFB340, 0xFFFFB340, 0xFFFF8A3D, 0.8f),
            OrbPhase.Eco to greyEco,
            OrbPhase.Offline to greyOffline,
        ),
    )

    /** Cronos Blue: default for fresh installs of the blue/glass UI. Same honesty rules as every theme. */
    val CRONOS_BLUE = OrbTheme(
        id = "cronos_blue", name = "Cronos Blue",
        palettes = mapOf(
            OrbPhase.Idle to p(0xFF0A84FF, 0xFF64A8FF, 0xFFB4D4FF, 0.55f),
            OrbPhase.Listening to p(0xFF4DA3FF, 0xFF0A84FF, 0xFFCFE4FF, 0.7f),
            OrbPhase.Thinking to p(0xFF3D8EFF, 0xFF8E8CFF, 0xFF64A8FF, 0.6f),
            OrbPhase.Speaking to p(0xFF0066D6, 0xFF0A84FF, 0xFF9CC8FF, 0.75f),
            OrbPhase.AwaitingApproval to p(0xFFFFB340, 0xFFFFB340, 0xFFFF8A3D, 0.8f),
            OrbPhase.Eco to greyEco,
            OrbPhase.Offline to greyOffline,
        ),
    )

    val EMBER = OrbTheme(
        id = "ember", name = "Ember",
        palettes = mapOf(
            OrbPhase.Idle to p(0xFFFF7A1A, 0xFFFF9A3D, 0xFFFFC24A, 0.55f),
            OrbPhase.Listening to p(0xFFFFA62B, 0xFFFF8A1A, 0xFFFFD166, 0.7f),
            OrbPhase.Thinking to p(0xFFFF9A5C, 0xFF7A5CFF, 0xFFFFB340, 0.6f),
            OrbPhase.Speaking to p(0xFFFF6A00, 0xFFFF8A3D, 0xFFFFB03A, 0.75f),
            OrbPhase.AwaitingApproval to p(0xFFFFB340, 0xFFFFB340, 0xFFFF8A3D, 0.8f),
            OrbPhase.Eco to greyEco,
            OrbPhase.Offline to greyOffline,
        ),
    )

    val DEEP_SEA = OrbTheme(
        id = "deep_sea", name = "Deep Sea",
        palettes = mapOf(
            OrbPhase.Idle to p(0xFF2BB3A3, 0xFF3DD6C4, 0xFF5AC8FA, 0.55f),
            OrbPhase.Listening to p(0xFF3DD6C4, 0xFF2BB3A3, 0xFF8AF0E2, 0.7f),
            OrbPhase.Thinking to p(0xFF4AC8C4, 0xFF5A8FFA, 0xFF3DD6C4, 0.6f),
            OrbPhase.Speaking to p(0xFF1FA396, 0xFF2BB3A3, 0xFF7AE8D8, 0.75f),
            OrbPhase.AwaitingApproval to p(0xFFFFB340, 0xFFFFB340, 0xFFFF8A3D, 0.8f),
            OrbPhase.Eco to greyEco,
            OrbPhase.Offline to greyOffline,
        ),
    )

    val ARCTIC = OrbTheme(
        id = "arctic", name = "Arctic",
        palettes = mapOf(
            OrbPhase.Idle to p(0xFF7AB8FF, 0xFF9FD0FF, 0xFFC4E2FF, 0.55f),
            OrbPhase.Listening to p(0xFF9FD0FF, 0xFF7AB8FF, 0xFFD6ECFF, 0.7f),
            OrbPhase.Thinking to p(0xFF8AB8FA, 0xFFC4B8FF, 0xFF9FD0FF, 0.6f),
            OrbPhase.Speaking to p(0xFF5A9FFA, 0xFF7AB8FF, 0xFFB8D8FF, 0.75f),
            OrbPhase.AwaitingApproval to p(0xFFFFB340, 0xFFFFB340, 0xFFFF8A3D, 0.8f),
            OrbPhase.Eco to greyEco,
            OrbPhase.Offline to greyOffline,
        ),
    )

    val VIOLET_HAZE = OrbTheme(
        id = "violet_haze", name = "Violet Haze",
        palettes = mapOf(
            OrbPhase.Idle to p(0xFF9A5CFF, 0xFFB47AFF, 0xFFFF7AC8, 0.55f),
            OrbPhase.Listening to p(0xFFB47AFF, 0xFF9A5CFF, 0xFFE2B8FF, 0.7f),
            OrbPhase.Thinking to p(0xFFA67AFA, 0xFF5AC8FA, 0xFFB47AFF, 0.6f),
            OrbPhase.Speaking to p(0xFF8A4AFF, 0xFF9A5CFF, 0xFFFF9AD8, 0.75f),
            OrbPhase.AwaitingApproval to p(0xFFFFB340, 0xFFFFB340, 0xFFFF8A3D, 0.8f),
            OrbPhase.Eco to greyEco,
            OrbPhase.Offline to greyOffline,
        ),
    )

    val ALL: List<OrbTheme> = listOf(CRONOS_BLUE, COGNOS_RED, EMBER, DEEP_SEA, ARCTIC, VIOLET_HAZE)

    fun byId(id: String?): OrbTheme =
        ALL.firstOrNull { it.id == id } ?: COGNOS_RED
}
