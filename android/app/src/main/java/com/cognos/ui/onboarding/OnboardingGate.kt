package com.cognos.ui.onboarding

import android.content.Context

/**
 * First-run gate mirror (release pass). Local flag so the gate works
 * before the daemon answers; the server `onboarding_v1` setting is the
 * durable record (status.onboarding_done wins on conflict — a restored
 * vault whose flag is set never re-prompts).
 */
object OnboardingGate {
    private const val PREFS = "cognos_onboarding"
    private const val KEY_SEEN = "onboarding_seen"

    fun seenLocally(ctx: Context): Boolean =
        runCatching {
            ctx.getSharedPreferences(PREFS, Context.MODE_PRIVATE).getBoolean(KEY_SEEN, false)
        }.getOrDefault(false)

    fun markSeen(ctx: Context) {
        runCatching {
            ctx.getSharedPreferences(PREFS, Context.MODE_PRIVATE).edit().putBoolean(KEY_SEEN, true).apply()
        }
    }

    /** Server says done (or a ready setup exists) → gate open. */
    fun shouldSkip(serverDone: Boolean?, ready: Boolean?, ctx: Context): Boolean =
        serverDone == true || (ready == true && seenLocally(ctx))
}
