package com.cognos

import android.app.Application

/**
 * Application entry (v3.3): starts the foreground service immediately so
 * the bridge + signal pushes are alive before the WebView even loads.
 */
class CognosApp : Application() {
    override fun onCreate() {
        super.onCreate()
        CognosService.start(this)
        // v4: periodic sync via WorkManager (Android 15/16 compliant home;
        // the FGS stays for the user-visible bridge only).
        CognosSyncWorker.enqueuePeriodic(this)
    }
}
