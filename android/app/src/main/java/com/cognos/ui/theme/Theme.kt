package com.cognos.ui.theme

import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.material3.MaterialTheme
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.material3.Shapes
import androidx.compose.material3.Typography
import androidx.compose.material3.darkColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.foundation.shape.RoundedCornerShape

/**
 * Cognos design system (plan Stage 3): forced true-black OLED scheme.
 *
 * Why pure black: on OLED the background pixels switch off (battery), and
 * elevated surfaces step up in near-black tones so text keeps ≥4.5:1
 * contrast on the highest surface. No wallpaper dynamic color — the black
 * identity is the brand; only the red accent is ours.
 */
object CognosColors {
    // Graphite-black base: near-OLED black with a faint cool cast so glass has
    // something to refract. True #000 is kept only for Black (status/nav bars).
    val Black = Color(0xFF000000)
    val Backdrop = Color(0xFF07080A)
    val SurfaceLowest = Color(0xFF0A0B0E)
    val SurfaceLow = Color(0xFF0F1115)
    val Surface = Color(0xFF14171C)
    val SurfaceHigh = Color(0xFF1A1E24)
    val SurfaceHighest = Color(0xFF22272F)
    val Outline = Color(0xFF2E343E)
    val OutlineVariant = Color(0xFF1E232A)

    /** Cronos blue (iOS-dark system blue family). */
    val Accent = Color(0xFF0A84FF)
    val AccentSoft = Color(0xFF64A8FF)
    val AccentContainer = Color(0xFF0B2A52)
    val OnAccent = Color(0xFFFFFFFF)
    val OnAccentContainer = Color(0xFFD2E5FF)

    /** Glass fill (alpha applied per strength in Glass.kt). */
    val GlassTint = Color(0xFF0D1015)

    /** Legacy red: kept for the orb default, destructive states, mention dots. */
    val Red = Color(0xFFFF3B30)
    val RedContainer = Color(0xFF3D0E0B)
    val OnRed = Color(0xFFFFFFFF)
    val OnRedContainer = Color(0xFFFFDAD6)

    val Green = Color(0xFF30D158)
    val Amber = Color(0xFFFFB340)
    val Blue = Color(0xFF5AC8FA)
    val ErrorRed = Color(0xFFFF6B61)

    val TextPrimary = Color(0xFFF5F7FA)
    val TextSecondary = Color(0xFFB4BBC6)
    val TextMuted = Color(0xFF8791A0)
}

private val CognosDarkScheme = darkColorScheme(
    primary = CognosColors.Accent,
    onPrimary = CognosColors.OnAccent,
    primaryContainer = CognosColors.AccentContainer,
    onPrimaryContainer = CognosColors.OnAccentContainer,
    secondary = Color(0xFF9DB4D3),
    onSecondary = Color(0xFF1A1A1A),
    secondaryContainer = Color(0xFF1F2A3A),
    onSecondaryContainer = Color(0xFFD7E3F6),
    tertiary = CognosColors.Blue,
    onTertiary = Color(0xFF001018),
    tertiaryContainer = Color(0xFF0E2E3D),
    onTertiaryContainer = Color(0xFFBDEBFF),
    background = CognosColors.Backdrop,
    onBackground = CognosColors.TextPrimary,
    surface = CognosColors.Surface,
    onSurface = CognosColors.TextPrimary,
    surfaceVariant = CognosColors.SurfaceHigh,
    onSurfaceVariant = CognosColors.TextSecondary,
    surfaceContainerLowest = CognosColors.SurfaceLowest,
    surfaceContainerLow = CognosColors.SurfaceLow,
    surfaceContainer = CognosColors.Surface,
    surfaceContainerHigh = CognosColors.SurfaceHigh,
    surfaceContainerHighest = CognosColors.SurfaceHighest,
    outline = CognosColors.Outline,
    outlineVariant = CognosColors.OutlineVariant,
    error = CognosColors.ErrorRed,
    onError = Color(0xFF1A0000),
    errorContainer = Color(0xFF3D1410),
    onErrorContainer = Color(0xFFFFDAD6),
    scrim = Color(0xFF000000),
)

/** Expressive shape scale: small controls → large sheets/cards. */
val CognosShapes = Shapes(
    extraSmall = RoundedCornerShape(8.dp),
    small = RoundedCornerShape(12.dp),
    medium = RoundedCornerShape(16.dp),
    large = RoundedCornerShape(20.dp),
    extraLarge = RoundedCornerShape(28.dp),
)

val CognosTypography = Typography(
    displaySmall = TextStyle(
        fontFamily = FontFamily.Default, fontWeight = FontWeight.SemiBold,
        fontSize = 36.spCompat(), lineHeight = 44.spCompat(),
    ),
    headlineMedium = TextStyle(
        fontFamily = FontFamily.Default, fontWeight = FontWeight.SemiBold,
        fontSize = 28.spCompat(), lineHeight = 36.spCompat(),
    ),
    headlineSmall = TextStyle(
        fontFamily = FontFamily.Default, fontWeight = FontWeight.SemiBold,
        fontSize = 24.spCompat(), lineHeight = 32.spCompat(),
    ),
    titleLarge = TextStyle(
        fontFamily = FontFamily.Default, fontWeight = FontWeight.SemiBold,
        fontSize = 22.spCompat(), lineHeight = 28.spCompat(),
    ),
    titleMedium = TextStyle(
        fontFamily = FontFamily.Default, fontWeight = FontWeight.SemiBold,
        fontSize = 16.spCompat(), lineHeight = 24.spCompat(),
    ),
    titleSmall = TextStyle(
        fontFamily = FontFamily.Default, fontWeight = FontWeight.SemiBold,
        fontSize = 14.spCompat(), lineHeight = 20.spCompat(),
    ),
    bodyLarge = TextStyle(
        fontFamily = FontFamily.Default, fontWeight = FontWeight.Normal,
        fontSize = 16.spCompat(), lineHeight = 24.spCompat(),
    ),
    bodyMedium = TextStyle(
        fontFamily = FontFamily.Default, fontWeight = FontWeight.Normal,
        fontSize = 14.spCompat(), lineHeight = 20.spCompat(),
    ),
    bodySmall = TextStyle(
        fontFamily = FontFamily.Default, fontWeight = FontWeight.Normal,
        fontSize = 12.spCompat(), lineHeight = 16.spCompat(),
    ),
    labelLarge = TextStyle(
        fontFamily = FontFamily.Default, fontWeight = FontWeight.SemiBold,
        fontSize = 14.spCompat(), lineHeight = 20.spCompat(),
    ),
    labelMedium = TextStyle(
        fontFamily = FontFamily.Default, fontWeight = FontWeight.Medium,
        fontSize = 12.spCompat(), lineHeight = 16.spCompat(),
    ),
    labelSmall = TextStyle(
        fontFamily = FontFamily.Default, fontWeight = FontWeight.Medium,
        fontSize = 11.spCompat(), lineHeight = 16.spCompat(),
    ),
)

private fun Int.spCompat() = androidx.compose.ui.unit.TextUnit(this.toFloat(), androidx.compose.ui.unit.TextUnitType.Sp)

/** Spacing rhythm (4/8/12/16/20/28) shared by every screen. */
object CognosSpacing {
    val xs = 4.dp
    val sm = 8.dp
    val md = 12.dp
    val lg = 16.dp
    val xl = 20.dp
    val xxl = 28.dp
}

/**
 * Forced dark theme. [systemDark] is accepted for API symmetry but the
 * cognos identity is always true black — light mode would break the OLED
 * contract and the recognisable look.
 */
@Composable
fun CognosTheme(
    @Suppress("UNUSED_PARAMETER") systemDark: Boolean = isSystemInDarkTheme(),
    orbTheme: OrbTheme = OrbThemes.COGNOS_RED,
    content: @Composable () -> Unit,
) {
    CompositionLocalProvider(LocalOrbTheme provides orbTheme) {
        MaterialTheme(
            colorScheme = CognosDarkScheme,
            typography = CognosTypography,
            shapes = CognosShapes,
            content = content,
        )
    }
}
