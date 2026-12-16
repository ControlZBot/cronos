package com.cognos

import com.cognos.ui.theme.ENVELOPE_ATTACK_MS
import com.cognos.ui.theme.ENVELOPE_RELEASE_MS
import com.cognos.ui.theme.adaptiveRadiusDp
import com.cognos.ui.theme.envelopeStep
import com.cognos.ui.theme.moteAlpha
import com.cognos.ui.theme.moteBudget
import com.cognos.ui.theme.motePosition
import com.cognos.ui.theme.moteSeed
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * Final Seamless Pass foundation contracts (pure functions only):
 *  - envelope: attack strictly faster than release (voice references
 *    use ~35ms attack / ~120ms release), values stay in 0..1, dt=0 is a no-op.
 *  - motes: deterministic seeds, budgets capped by size (battery), alpha bounded.
 *  - adaptive radius: never exceeds half the short side (pill vs panel rule).
 */
class SeamlessMotionTest {

    @Test
    fun envelopeAttacksFasterThanItReleases() {
        assertTrue(ENVELOPE_ATTACK_MS < ENVELOPE_RELEASE_MS)
        val attack = envelopeStep(0f, 1f, ENVELOPE_ATTACK_MS)
        val release = envelopeStep(1f, 0f, ENVELOPE_RELEASE_MS)
        // One time-constant step covers ~63% of the distance either way;
        // the ordering guarantee is attack tau < release tau.
        assertTrue(attack in 0.4f..0.9f)
        assertTrue(release in 0.1f..0.6f)
    }

    @Test
    fun envelopeStaysInRangeAndZeroDtIsNoOp() {
        val v = envelopeStep(0.5f, 1f, 0f)
        assertEquals(0.5f, v, 0.0001f)
        var cur = 0f
        repeat(200) { cur = envelopeStep(cur, 1f, 16f) }
        assertTrue(cur <= 1f && cur > 0.99f)
        repeat(400) { cur = envelopeStep(cur, 0f, 16f) }
        assertTrue(cur >= 0f && cur < 0.01f)
    }

    @Test
    fun envelopeConvergesAndClampsTarget() {
        val over = envelopeStep(0f, 5f, 16f)
        assertTrue(over in 0f..1f)
        val under = envelopeStep(1f, -2f, 16f)
        assertTrue(under in 0f..1f)
    }

    @Test
    fun moteSeedsAreDeterministicAndBounded() {
        val a = moteSeed(7)
        val b = moteSeed(7)
        assertEquals(a, b)
        assertTrue(a.radiusFrac in 0f..1f)
        assertTrue(a.sizeFrac > 0f)
        val c = moteSeed(8)
        assertTrue(a.angle0 != c.angle0 || a.radiusFrac != c.radiusFrac)
    }

    @Test
    fun moteBudgetsAreCappedBySize() {
        assertEquals(6, moteBudget(40f))
        assertEquals(16, moteBudget(88f))
        assertEquals(28, moteBudget(180f))
        assertTrue(moteBudget(999f) <= 40)
    }

    @Test
    fun moteAlphaIsBounded() {
        val s = moteSeed(3)
        for (t in listOf(0f, 0.7f, 2.3f, 9.1f)) {
            val a = moteAlpha(s, t, 0.8f)
            assertTrue(a in 0f..1f)
        }
    }

    @Test
    fun motePositionLiftsWithAmplitude() {
        val s = moteSeed(5)
        val center = androidx.compose.ui.geometry.Offset(100f, 100f)
        val quiet = motePosition(s, 1f, center, 50f, 0f)
        val loud = motePosition(s, 1f, center, 50f, 1f)
        val dq = kotlin.math.hypot((quiet.x - 100f).toDouble(), (quiet.y - 100f).toDouble())
        val dl = kotlin.math.hypot((loud.x - 100f).toDouble(), (loud.y - 100f).toDouble())
        assertTrue(dl >= dq)
    }

    @Test
    fun adaptiveRadiusNeverExceedsHalfShortSide() {
        assertEquals(20f, adaptiveRadiusDp(28f, 40f, 40f), 0.001f) // pill capped
        assertEquals(28f, adaptiveRadiusDp(28f, 340f, 200f), 0.001f) // panel keeps design radius
        assertEquals(0f, adaptiveRadiusDp(0f, 100f, 100f), 0.001f)
    }
}
