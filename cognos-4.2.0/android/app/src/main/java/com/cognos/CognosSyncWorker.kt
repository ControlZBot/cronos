package com.cognos

import android.content.Context
import androidx.work.BackoffPolicy
import androidx.work.Constraints
import androidx.work.CoroutineWorker
import androidx.work.ExistingPeriodicWorkPolicy
import androidx.work.ExistingWorkPolicy
import androidx.work.NetworkType
import androidx.work.OneTimeWorkRequestBuilder
import androidx.work.PeriodicWorkRequestBuilder
import androidx.work.WorkManager
import androidx.work.WorkerParameters
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import org.json.JSONObject
import java.net.HttpURLConnection
import java.net.URL
import java.util.concurrent.TimeUnit

/**
 * WorkManager sync (v4 Stage G3) — the Android 15/16-compliant home for
 * periodic device-state pushes: 15-minute minimum cadence, constraints,
 * exponential backoff. The dataSync foreground service remains ONLY for
 * the user-visible bridge (active work), respecting its timeout budget;
 * this worker carries the periodic signal heartbeat that used to ride the
 * service's 60s Handler loop.
 */
class CognosSyncWorker(appContext: Context, params: WorkerParameters) :
    CoroutineWorker(appContext, params) {

    override suspend fun doWork(): Result = withContext(Dispatchers.IO) {
        val ok = pushSignalsOnce(applicationContext)
        if (ok) Result.success() else Result.retry()
    }

    companion object {
        private const val PERIODIC_NAME = "cognos-periodic-sync"
        private const val ONE_TIME_NAME = "cognos-urgent-sync"

        /** Single signals push (shared by worker + service catch-up). */
        fun pushSignalsOnce(context: Context): Boolean {
            return try {
                val body = JSONObject().apply {
                    put("screen_on", CognosService.isScreenOnShared(context))
                    val (pct, charging) = CognosService.readBatteryShared(context)
                    put("charging", charging)
                    put("battery_pct", pct)
                }
                val conn = (URL("${CognosService.DAEMON_URL}/api/v1/device/events")
                    .openConnection() as HttpURLConnection).apply {
                    requestMethod = "POST"
                    doOutput = true
                    connectTimeout = 4000
                    readTimeout = 4000
                    setRequestProperty("Content-Type", "application/json")
                }
                conn.outputStream.use { it.write(body.toString().toByteArray()) }
                val code = conn.responseCode
                conn.disconnect()
                code in 200..299
            } catch (_: Exception) {
                false
            }
        }

        /** Enqueue periodic sync (15-min floor; idempotent). */
        fun enqueuePeriodic(context: Context) {
            val request = PeriodicWorkRequestBuilder<CognosSyncWorker>(15, TimeUnit.MINUTES)
                .setConstraints(
                    Constraints.Builder()
                        .setRequiredNetworkType(NetworkType.CONNECTED)
                        .build()
                )
                .setBackoffCriteria(BackoffPolicy.EXPONENTIAL, 30, TimeUnit.SECONDS)
                .addTag("cognos-sync")
                .build()
            WorkManager.getInstance(context).enqueueUniquePeriodicWork(
                PERIODIC_NAME, ExistingPeriodicWorkPolicy.KEEP, request
            )
        }

        /** Expedited one-shot for urgent pushes (e.g. screen-on edges). */
        fun enqueueUrgent(context: Context) {
            val request = OneTimeWorkRequestBuilder<CognosSyncWorker>()
                .setBackoffCriteria(BackoffPolicy.EXPONENTIAL, 15, TimeUnit.SECONDS)
                .addTag("cognos-sync")
                .build()
            WorkManager.getInstance(context).enqueueUniqueWork(
                ONE_TIME_NAME, ExistingWorkPolicy.REPLACE, request
            )
        }
    }
}
