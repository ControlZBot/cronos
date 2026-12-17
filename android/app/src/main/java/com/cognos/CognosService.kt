package com.cognos

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.Service
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.content.pm.ServiceInfo
import android.os.BatteryManager
import android.os.Build
import android.os.IBinder
import android.os.PowerManager
import androidx.core.app.NotificationCompat
import com.cognos.data.daemon.NativeDaemon
import org.json.JSONObject
import java.io.File
import java.net.InetAddress
import java.net.ServerSocket
import java.net.Socket
import java.util.concurrent.Executors

/**
 * Foreground owner of the daemon connection. Fixes vs. the broken stub:
 * - accept() loop runs on a worker thread (was blocking the main thread in
 *   onCreate -> ANR -> crash), and keeps serving instead of exiting after
 *   one request;
 * - real startForeground() so the process is not reaped;
 * - fallback server only starts when the embedded Go daemon is NOT running,
 *   and binds loopback only;
 * - restores helpers other files call (isScreenOnShared, readBatteryShared
 *   as Pair, etc.).
 */
class CognosService : Service() {

    @Volatile internal var running = false
    @Volatile private var serverSocket: ServerSocket? = null
    private val acceptor = Executors.newSingleThreadExecutor()
    private val workers = Executors.newCachedThreadPool()

    companion object {
        const val DAEMON_URL = "http://127.0.0.1:8080"
        private const val CHANNEL_ID = "cognos_service"
        private const val NOTIF_ID = 4201
        private const val PREFS = "cognos"

        @Volatile private var alive = false

        fun start(context: Context): Boolean = try {
            val intent = Intent(context, CognosService::class.java)
            if (Build.VERSION.SDK_INT >= 26) context.startForegroundService(intent)
            else context.startService(intent)
            true
        } catch (_: Throwable) { false }

        fun stop(context: Context): Boolean = try {
            context.stopService(Intent(context, CognosService::class.java)); true
        } catch (_: Throwable) { false }

        // packageManager.getInstalledPackages(...).contains("...") was always false.
        fun isRunning(@Suppress("UNUSED_PARAMETER") context: Context): Boolean = alive

        fun isScreenOnShared(context: Context): Boolean = try {
            (context.getSystemService(Context.POWER_SERVICE) as PowerManager).isInteractive
        } catch (_: Throwable) { true }

        /** (percent or null, charging) — matches `val (pct, charging) = ...` callers. */
        fun readBatteryShared(context: Context): Pair<Int?, Boolean> = try {
            val i = context.registerReceiver(null, IntentFilter(Intent.ACTION_BATTERY_CHANGED))
            val level = i?.getIntExtra(BatteryManager.EXTRA_LEVEL, -1) ?: -1
            val scale = i?.getIntExtra(BatteryManager.EXTRA_SCALE, -1) ?: -1
            val status = i?.getIntExtra(BatteryManager.EXTRA_STATUS, -1) ?: -1
            val pct = if (level >= 0 && scale > 0) level * 100 / scale else null
            val charging = status == BatteryManager.BATTERY_STATUS_CHARGING ||
                status == BatteryManager.BATTERY_STATUS_FULL
            pct to charging
        } catch (_: Throwable) { null to false }

        fun recordAssistTest(context: Context, result: String) {
            context.getSharedPreferences(PREFS, Context.MODE_PRIVATE).edit()
                .putString("assist_test_last_result", result).apply()
        }

        fun lastAssistTest(context: Context): String? = try {
            context.getSharedPreferences(PREFS, Context.MODE_PRIVATE)
                .getString("assist_test_last_result", null)
        } catch (_: Throwable) { null }

        fun mutedPackages(context: Context): Set<String> {
            val raw = context.getSharedPreferences(PREFS, Context.MODE_PRIVATE)
                .getString("muted_packages", "") ?: ""
            if (raw.isBlank()) return emptySet()
            return raw.split(",").map { it.trim() }.filter { it.isNotEmpty() }.toSet()
        }
    }

    override fun onCreate() {
        super.onCreate()
        alive = true
        running = true
        promoteToForeground()
        try { GenieXBridge.start(this) } catch (_: Throwable) {}
        // Service owns the daemon. Start the Go daemon BEFORE anything else can
        // bind :8080 (the old stub grabbed the port, so Go's listen failed and
        // the app saw "unreachable"). Fallback only when the lib is absent or
        // the start genuinely failed.
        acceptor.execute {
            var started = false
            if (NativeDaemon.isAvailable()) {
                started = NativeDaemon.startEmbedded(applicationContext) || NativeDaemon.isRunning()
                if (started) NativeDaemon.adoptToken(applicationContext)
            }
            if (!started && running) runFallbackServer()
        }
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        promoteToForeground() // required again after startForegroundService()
        return START_STICKY
    }

    private fun promoteToForeground() {
        try {
            val nm = getSystemService(NOTIFICATION_SERVICE) as NotificationManager
            if (Build.VERSION.SDK_INT >= 26) {
                nm.createNotificationChannel(
                    NotificationChannel(CHANNEL_ID, "Cronos", NotificationManager.IMPORTANCE_LOW)
                )
            }
            val n: Notification = NotificationCompat.Builder(this, CHANNEL_ID)
                .setSmallIcon(R.drawable.ic_stat_cronos)
                .setColor(0xFF0A84FF.toInt())
                .setContentTitle("Cronos is running")
                .setOngoing(true)
                .setOnlyAlertOnce(true)
                .setCategory(NotificationCompat.CATEGORY_SERVICE)
                .setVisibility(NotificationCompat.VISIBILITY_SECRET)
                .build()
            if (Build.VERSION.SDK_INT >= 34) {
                startForeground(NOTIF_ID, n, ServiceInfo.FOREGROUND_SERVICE_TYPE_DATA_SYNC)
            } else {
                startForeground(NOTIF_ID, n)
            }
        } catch (e: Throwable) {
            logDebug("startForeground failed: ${e.message}")
        }
    }

    private fun runFallbackServer() {
        try {
            val ss = ServerSocket(8080, 50, InetAddress.getByName("127.0.0.1"))
            ss.reuseAddress = true
            serverSocket = ss
            while (running) {
                val sock = try { ss.accept() } catch (_: Throwable) { break }
                workers.execute { handle(sock) }
            }
        } catch (e: Throwable) {
            logDebug("Embedded server error: ${e.message}")
        }
    }

    private fun handle(sock: Socket) {
        sock.use { s ->
            try {
                s.soTimeout = 5000
                val reader = s.getInputStream().bufferedReader()
                val requestLine = reader.readLine() ?: return
                val path = requestLine.split(" ").getOrNull(1) ?: "/"
                // drain headers
                while (true) { val l = reader.readLine() ?: break; if (l.isEmpty()) break }
                val body = JSONObject().apply {
                    put("status", "ok")
                    when (path.substringBefore('?')) {
                        "/api/v1/health" -> put("message", "Cognos fallback healthy")
                        "/api/v1/readiness" -> put("message", "Cognos fallback ready")
                    }
                }.toString().toByteArray()
                val out = s.getOutputStream()
                out.write(
                    ("HTTP/1.1 200 OK\r\nContent-Type: application/json\r\n" +
                        "Content-Length: ${body.size}\r\nConnection: close\r\n\r\n").toByteArray()
                )
                out.write(body)
                out.flush()
            } catch (e: Throwable) {
                logDebug("handler error: ${e.message}")
            }
        }
    }

    private fun logDebug(msg: String) {
        try { File(filesDir, "debug.log").appendText("${System.currentTimeMillis()} $msg\n") }
        catch (_: Throwable) {}
    }

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onDestroy() {
        running = false
        alive = false
        try { serverSocket?.close() } catch (_: Throwable) {}
        // Do not stop the Go daemon here: Android may recreate the service and
        // the ViewModel treats the daemon as process-scoped.
        try { GenieXBridge.stop() } catch (_: Throwable) {}
        acceptor.shutdownNow()
        workers.shutdownNow()
        super.onDestroy()
    }
}
