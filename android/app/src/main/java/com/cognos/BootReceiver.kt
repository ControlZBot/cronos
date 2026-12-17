package com.cognos

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent

/** Declared in the manifest but the class was missing: crash on BOOT_COMPLETED, lint MissingClass. */
class BootReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent?) {
        if (intent?.action == Intent.ACTION_BOOT_COMPLETED) {
            try { CognosService.start(context) } catch (_: Throwable) {}
        }
    }
}
