package com.cognos

import android.app.Application

/**
 * Application entry (native redesign): owns the hand-built [AppGraph] and
 * starts background helpers explicitly. Helpers must never prevent the
 * activity from opening — failures are caught and retried from the UI.
 */
class CognosApp : Application() {

    lateinit var graph: AppGraph
        private set

    override fun onCreate() {
        super.onCreate()
        // Breadcrumb first: distinguishes Application-init death from
        // Activity/composition death in the crash log (filesDir/crash.log).
        try {
            java.io.File(filesDir, "crash.log")
                .appendText("${System.currentTimeMillis()} app_onCreate_begin\n")
        } catch (_: Throwable) {}
        graph = AppGraph(this)
        try { CognosService.start(this) } catch (_: Throwable) {}
        try { CognosSyncWorker.enqueuePeriodic(this) } catch (_: Throwable) {}
    }
}
