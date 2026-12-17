package com.cognos

import com.cognos.data.api.ReactionIds
import androidx.compose.ui.graphics.Color
import com.cognos.ui.components.OrbPhase
import com.cognos.ui.components.label
import com.cognos.ui.components.orbPalette
import com.cognos.ui.theme.OrbThemes
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * Final UI pass contracts:
 * 1. The default (Cognos Red) theme is byte-identical to the pre-theme
 *    `orbPalette(phase)` mapping — delegates to the same palettes.
 * 2. Offline stays neutral grey and Eco stays muted in EVERY theme
 *    (honest dead / calm are not themed away).
 * 3. Every theme covers all phases; unknown ids fall back to Cognos Red.
 * 4. Reaction ids mirror the server's validated set exactly.
 */
class OrbThemesTest {

    @Test
    fun defaultThemeMatchesLegacyMapping() {
        for (phase in OrbPhase.values()) {
            assertEquals(
                "phase $phase",
                orbPalette(phase),
                OrbThemes.COGNOS_RED.palette(phase),
            )
        }
    }

    @Test
    fun everyThemeIsCompleteAndHonest() {
        for (theme in OrbThemes.ALL) {
            for (phase in OrbPhase.values()) {
                val pal = theme.palette(phase)
                // Core colours are fully opaque in all themes.
                assertEquals(1f, pal.core.alpha, 0.001f)
            }
            // Offline: neutral (r==g==b) in every theme.
            val off = theme.palette(OrbPhase.Offline)
            assertEquals(off.core.red, off.core.green, 0.01f)
            assertEquals(off.core.green, off.core.blue, 0.01f)
            // Eco: muted — never the saturated theme primary.
            assertNotEquals(theme.palette(OrbPhase.Idle).core, theme.palette(OrbPhase.Eco).core)
            // AwaitingApproval stays amber across themes (attention honesty).
            assertEquals(
                Color(0xFFFFB340.toInt()),
                theme.palette(OrbPhase.AwaitingApproval).core,
            )
        }
    }

    @Test
    fun themeLabelsAreStableAndDistinct() {
        val labels = OrbPhase.values().map { it.label() }
        assertEquals(labels.size, labels.distinct().size)
        assertTrue(labels.all { it.isNotBlank() })
    }

    @Test
    fun unknownThemeIdFallsBackToRed() {
        assertEquals(OrbThemes.COGNOS_RED, OrbThemes.byId(null))
        assertEquals(OrbThemes.COGNOS_RED, OrbThemes.byId(""))
        assertEquals(OrbThemes.COGNOS_RED, OrbThemes.byId("does-not-exist"))
        assertEquals(OrbThemes.EMBER, OrbThemes.byId("ember"))
    }

    @Test
    fun reactionIdsMirrorServerSet() {
        assertEquals(
            setOf("heart", "thumb_up", "thumb_down", "ha", "emphasis", "question"),
            ReactionIds.ALL.toSet(),
        )
    }
}
