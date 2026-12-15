package com.cognos

import android.app.Notification
import android.service.notification.NotificationListenerService
import android.service.notification.StatusBarNotification
import org.json.JSONObject

/**
 * NotificationListenerService (v3.3): forwards every posted notification to
 * the daemon (POST /api/v1/device/notifications, loopback). Only active
 * when the user grants Notification access in Settings — without the grant
 * this service never runs, and the UI says "not granted" honestly.
 *
 * A per-package mute list lives in SharedPreferences ("muted_packages",
 * comma-separated); muted packages are still sent with muted=true so the
 * daemon's verdict (and any future unmute) stays consistent.
 */
class CognosNotificationListener : NotificationListenerService() {

    override fun onNotificationPosted(sbn: StatusBarNotification?) {
        if (sbn == null) return
        val extras = sbn.notification.extras
        val title = extras.getCharSequence(Notification.EXTRA_TITLE)?.toString() ?: ""
        val text = extras.getCharSequence(Notification.EXTRA_TEXT)?.toString() ?: ""
        val muted = CognosService.mutedPackages(this).contains(sbn.packageName)
        val body = JSONObject().apply {
            put("package", sbn.packageName)
            put("title", title)
            put("text", text)
            put("post_time_ms", sbn.postTime)
            put("muted", muted)
        }
        Thread {
            try {
                val conn = (java.net.URL("${CognosService.DAEMON_URL}/api/v1/device/notifications")
                    .openConnection() as java.net.HttpURLConnection).apply {
                    requestMethod = "POST"
                    doOutput = true
                    connectTimeout = 3000
                    readTimeout = 3000
                    setRequestProperty("Content-Type", "application/json")
                }
                conn.outputStream.use { it.write(body.toString().toByteArray()) }
                conn.responseCode
                conn.disconnect()
            } catch (_: Exception) {
                // Daemon unreachable — drop (daemon is loopback-local; if
                // it's down there's nothing to record into anyway).
            }
        }.start()
    }

    override fun onNotificationRemoved(sbn: StatusBarNotification?) {
        // Intentionally ignored: history is append-only in the daemon.
    }
}
