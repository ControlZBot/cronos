package com.cognos

import com.cognos.ui.components.OrbPhase
import com.cognos.ui.components.label
import com.cognos.ui.components.orbPalette
import com.cognos.ui.theme.CognosColors
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * Calmwave orb contract: phase → palette/label mapping is pure and pinned.
 * Offline must read grey (honest dead state); Eco muted green; Awaiting
 * amber (never the red primary reserved for errors/speaking).
 */
class OrbTest {

    @Test
    fun offlineIsGreyAndHonest() {
        val p = orbPalette(OrbPhase.Offline)
        // Neutral grey (r==g==b) — the honest "dead" read, never red/green.
        assertTrue(p.core.red == p.core.green && p.core.green == p.core.blue)
        assertEquals("Cognos daemon is unreachable", OrbPhase.Offline.label())
    }

    @Test
    fun ecoIsMutedGreenNotRed() {
        val p = orbPalette(OrbPhase.Eco)
        assertNotEquals(CognosColors.Red, p.core)
        assertTrue(p.core.green > p.core.red)
        assertEquals("Cognos is in eco mode", OrbPhase.Eco.label())
    }

    @Test
    fun awaitingApprovalIsAmber() {
        val p = orbPalette(OrbPhase.AwaitingApproval)
        assertTrue(p.core.red > p.core.blue)
        assertTrue(p.core.green > p.core.blue)
        assertEquals("Cognos is waiting for your approval", OrbPhase.AwaitingApproval.label())
    }

    @Test
    fun speakingUsesPrimaryRedListeningIsWarm() {
        assertEquals(CognosColors.Red, orbPalette(OrbPhase.Speaking).core)
        val listen = orbPalette(OrbPhase.Listening).core
        assertNotEquals(CognosColors.Red, listen)
        assertTrue(listen.green > listen.blue)
    }

    @Test
    fun everyPhaseHasDistinctLabel() {
        val labels = OrbPhase.entries.map { it.label() }
        assertEquals(labels.size, labels.toSet().size)
        assertTrue(labels.all { it.isNotBlank() })
    }

    @Test
    fun thinkingDiffersFromIdle() {
        assertNotEquals(orbPalette(OrbPhase.Idle).core, orbPalette(OrbPhase.Thinking).core)
        assertNotEquals(orbPalette(OrbPhase.Idle).blobA, orbPalette(OrbPhase.Thinking).blobB)
    }

}
