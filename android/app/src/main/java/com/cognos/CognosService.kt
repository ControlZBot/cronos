package com.cognos

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.BroadcastReceiver
import android.content.ContentValues
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.content.pm.ServiceInfo
import android.os.BatteryManager
import android.os.Build
import android.os.Handler
import android.os.IBinder
import android.os.Looper
import android.os.PowerManager
import android.provider.CalendarContract
import android.provider.ContactsContract
import androidx.core.app.NotificationCompat
import org.json.JSONArray
import org.json.JSONObject
import java.io.BufferedReader
import java.io.InputStreamReader
import java.net.InetAddress
import java.net.ServerSocket
import java.net.Socket
import java.util.concurrent.Executors

/**
 * Cognos foreground service (v3.3).
 *
 * Owns the loopback bridge (calendar/contacts/ping) so it survives the
 * Activity being backgrounded, registers screen/charging/battery receivers
 * and pushes them to the daemon (POST /api/v1/device/events), and sends a
 * heartbeat so the daemon knows readings are fresh. The persistent
 * notification is the honest "cognos is awake" indicator (Stop action).
 *
 * Started from CognosApp.onCreate via startForegroundService; restarted on
 * boot by BootReceiver. OEM battery managers may still reap it — that's
 * why the wrapper shows the exemption status.
 */
class CognosService : Service() {

    private var serverSocket: ServerSocket? = null
    @Volatile private var running = false
    private val handler = Handler(Looper.getMainLooper())

    private val signalReceiver = object : BroadcastReceiver() {
        override fun onReceive(context: Context?, intent: Intent?) {
            pushSignals()
        }
    }

    private val heartbeat = object : Runnable {
        override fun run() {
            if (!running) return
            pushSignals()
            handler.postDelayed(this, HEARTBEAT_MS)
        }
    }

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onCreate() {
        super.onCreate()
        ensureChannel()
        startForegroundCompat(foregroundNotification())
        registerSignalReceivers()
        running = true
        startBridgeServer()
        // v4.2: GenieX NPU bridge (loopback OpenAI-compatible, port 18082).
        // Lazy + failure-tolerant: a missing model never kills the shell.
        try { GenieXBridge.start(this) } catch (_: Exception) {}
        pushSignals()
        handler.postDelayed(heartbeat, HEARTBEAT_MS)
    }

    override fun onDestroy() {
        running = false
        try { GenieXBridge.stop() } catch (_: Exception) {}
        handler.removeCallbacks(heartbeat)
        try { unregisterReceiver(signalReceiver) } catch (_: Exception) {}
        try { serverSocket?.close() } catch (_: Exception) {}
        super.onDestroy()
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        if (intent?.action == ACTION_STOP) {
            stopSelf()
            return START_NOT_STICKY
        }
        return START_STICKY
    }

    // ---------- foreground notification ----------

    private fun ensureChannel() {
        val nm = getSystemService(NotificationManager::class.java)
        if (nm.getNotificationChannel(CHANNEL_ID) == null) {
            val ch = NotificationChannel(
                CHANNEL_ID, "Cognos running", NotificationManager.IMPORTANCE_LOW
            ).apply { description = "Shows while the cognos bridge is awake in the background" }
            nm.createNotificationChannel(ch)
        }
    }

    private fun foregroundNotification(): Notification {
        val openIntent = PendingIntent.getActivity(
            this, 0,
            Intent(this, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP),
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT
        )
        val stopIntent = PendingIntent.getService(
            this, 1,
            Intent(this, CognosService::class.java).setAction(ACTION_STOP),
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT
        )
        return NotificationCompat.Builder(this, CHANNEL_ID)
            .setSmallIcon(android.R.drawable.ic_dialog_info)
            .setContentTitle("cognos is awake")
            .setContentText("Bridge + device signals running in the background")
            .setOngoing(true)
            .setContentIntent(openIntent)
            .addAction(0, "Stop", stopIntent)
            .build()
    }

    private fun startForegroundCompat(n: Notification) {
        if (Build.VERSION.SDK_INT >= 34) {
            startForeground(NOTIF_ID, n, ServiceInfo.FOREGROUND_SERVICE_TYPE_DATA_SYNC)
        } else {
            startForeground(NOTIF_ID, n)
        }
    }

    // ---------- signal receivers + push ----------

    private fun registerSignalReceivers() {
        val filter = IntentFilter().apply {
            addAction(Intent.ACTION_SCREEN_ON)
            addAction(Intent.ACTION_SCREEN_OFF)
            addAction(Intent.ACTION_USER_PRESENT)
            addAction(Intent.ACTION_POWER_CONNECTED)
            addAction(Intent.ACTION_POWER_DISCONNECTED)
            addAction(Intent.ACTION_BATTERY_CHANGED)
        }
        if (Build.VERSION.SDK_INT >= 33) {
            registerReceiver(signalReceiver, filter, RECEIVER_NOT_EXPORTED)
        } else {
            @Suppress("UnspecifiedRegisterReceiverFlag")
            registerReceiver(signalReceiver, filter)
        }
    }

    private fun readBattery(): Pair<Int, Boolean> {
        val intent = registerReceiver(null, IntentFilter(Intent.ACTION_BATTERY_CHANGED))
        val level = intent?.getIntExtra(BatteryManager.EXTRA_LEVEL, -1) ?: -1
        val scale = intent?.getIntExtra(BatteryManager.EXTRA_SCALE, 100) ?: 100
        val status = intent?.getIntExtra(BatteryManager.EXTRA_STATUS, -1) ?: -1
        val pct = if (level >= 0 && scale > 0) (level * 100 / scale) else -1
        val charging = status == BatteryManager.BATTERY_STATUS_CHARGING ||
            status == BatteryManager.BATTERY_STATUS_FULL
        return pct to charging
    }

    private fun isScreenOn(): Boolean {
        val pm = getSystemService(PowerManager::class.java)
        return pm.isInteractive
    }

    /** Push current signals to the daemon (best-effort, loopback). */
    fun pushSignals() {
        val (pct, charging) = readBattery()
        val body = JSONObject().apply {
            put("screen_on", isScreenOn())
            put("charging", charging)
            put("battery_pct", pct)
        }
        Thread {
            try {
                val conn = (java.net.URL("$DAEMON_URL/api/v1/device/events")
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
                // Daemon not up — heartbeat will retry.
            }
        }.start()
    }

    // ---------- loopback bridge (moved verbatim from MainActivity) ----------

    private fun startBridgeServer() {
        Executors.newSingleThreadExecutor().execute {
            try {
                serverSocket = ServerSocket(BRIDGE_PORT, 50, InetAddress.getByName("127.0.0.1"))
                while (running) {
                    val client = serverSocket!!.accept() ?: break
                    Executors.newCachedThreadPool().execute { handleBridge(client) }
                }
            } catch (e: Exception) {
                // Port busy (already running) or closed on stop — fine.
            }
        }
    }

    private fun handleBridge(client: Socket) {
        client.use { sock ->
            val reader = BufferedReader(InputStreamReader(sock.getInputStream()))
            var contentLength = 0
            var line: String? = reader.readLine()
            while (line != null && line.isNotEmpty()) {
                if (line.lowercase().startsWith("content-length:")) {
                    contentLength = line.substringAfter(":").trim().toIntOrNull() ?: 0
                }
                line = reader.readLine()
            }
            val body = CharArray(contentLength)
            if (contentLength > 0) reader.read(body, 0, contentLength)
            val result = runBridgeOp(String(body))
            val out = sock.getOutputStream()
            val payload = result.toString().toByteArray(Charsets.UTF_8)
            val header = "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\n" +
                "Content-Length: ${payload.size}\r\nConnection: close\r\n\r\n"
            out.write(header.toByteArray())
            out.write(payload)
            out.flush()
        }
    }

    private fun runBridgeOp(body: String): JSONObject {
        return try {
            val req = JSONObject(body)
            val op = req.optString("op")
            val args = req.optJSONObject("args") ?: JSONObject()
            when (op) {
                "ping" -> {
                    val (pct, charging) = readBattery()
                    JSONObject().apply {
                        put("ok", true)
                        put("bridge", "cognos-android")
                        put("foreground", true)
                        put("screen_on", isScreenOn())
                        put("charging", charging)
                        put("battery_pct", pct)
                        put("notif_access", hasNotificationAccess(this@CognosService))
                        put("battery_opt_exempt", isBatteryOptExempt(this@CognosService))
                        // v3.6: clock honesty + assistant state. time_ms
                        // lets the daemon measure phone/daemon skew;
                        // default_assistant is present only when the
                        // system positively reports it (else omitted =>
                        // daemon shows "unknown", never guessed).
                        put("time_ms", System.currentTimeMillis())
                        defaultAssistant(this@CognosService)?.let { put("default_assistant", it) }
                        // v3.7 assistant diagnostics: positively reported
                        // fields only; unknown stays omitted.
                        assistantRoleHeld(this@CognosService)?.let { put("assistant_role_held", it) }
                        defaultAssistantPackage(this@CognosService)?.let { put("default_assistant_pkg", it) }
                        voiceComponentEnabled(this@CognosService)?.let { put("voice_component_enabled", it) }
                        lastAssistTest(this@CognosService)?.let { put("assist_test_last_result", it) }
                    }
                }
                "device.signals" -> {
                    val (pct, charging) = readBattery()
                    JSONObject().apply {
                        put("screen_on", isScreenOn())
                        put("charging", charging)
                        put("battery_pct", pct)
                    }
                }
                "calendar.list" -> calendarList(args.optInt("days", 7))
                "calendar.create" -> calendarCreate(args)
                "contacts.search" -> contactsSearch(args.optString("query"))
                else -> JSONObject().put("error", "unknown op: $op")
            }
        } catch (e: Exception) {
            JSONObject().put("error", e.message ?: "bridge error")
        }
    }

    private fun calendarList(days: Int): JSONObject {
        val now = System.currentTimeMillis()
        val until = now + days.toLong() * 24 * 3600 * 1000
        val projection = arrayOf(
            CalendarContract.Instances.EVENT_ID,
            CalendarContract.Instances.TITLE,
            CalendarContract.Instances.BEGIN,
            CalendarContract.Instances.END
        )
        val uri = CalendarContract.Instances.CONTENT_URI.buildUpon()
            .appendPath(now.toString()).appendPath(until.toString()).build()
        val events = JSONArray()
        contentResolver.query(uri, projection, null, null, "begin ASC")?.use { c ->
            while (c.moveToNext()) {
                events.put(JSONObject().apply {
                    put("id", c.getLong(0))
                    put("title", c.getString(1))
                    put("start_ms", c.getLong(2))
                    put("end_ms", c.getLong(3))
                })
            }
        }
        return JSONObject().put("events", events)
    }

    private fun calendarCreate(args: JSONObject): JSONObject {
        val title = args.optString("title")
        val start = args.optLong("start_ms")
        var end = args.optLong("end_ms")
        if (end <= start) end = start + 3600_000
        var calId = -1L
        contentResolver.query(
            CalendarContract.Calendars.CONTENT_URI,
            arrayOf(CalendarContract.Calendars._ID),
            CalendarContract.Calendars.CALENDAR_ACCESS_LEVEL + ">=?",
            arrayOf(CalendarContract.Calendars.CAL_ACCESS_CONTRIBUTOR.toString()),
            null
        )?.use { c -> if (c.moveToFirst()) calId = c.getLong(0) }
        if (calId < 0) return JSONObject().put("error", "no writable calendar found")
        val values = ContentValues().apply {
            put(CalendarContract.Events.CALENDAR_ID, calId)
            put(CalendarContract.Events.TITLE, title)
            put(CalendarContract.Events.DTSTART, start)
            put(CalendarContract.Events.DTEND, end)
            put(CalendarContract.Events.EVENT_TIMEZONE, java.util.TimeZone.getDefault().id)
        }
        val uri = contentResolver.insert(CalendarContract.Events.CONTENT_URI, values)
        return JSONObject().put("ok", uri != null).put("uri", uri?.toString() ?: "")
    }

    private fun contactsSearch(query: String): JSONObject {
        val projection = arrayOf(
            ContactsContract.Contacts._ID,
            ContactsContract.Contacts.DISPLAY_NAME
        )
        val selection = if (query.isBlank()) null
            else "${ContactsContract.Contacts.DISPLAY_NAME} LIKE ?"
        val selArgs = if (query.isBlank()) null else arrayOf("%$query%")
        val contacts = JSONArray()
        contentResolver.query(
            ContactsContract.Contacts.CONTENT_URI, projection, selection, selArgs, "display_name ASC"
        )?.use { c ->
            var n = 0
            while (c.moveToNext() && n < 50) {
                contacts.put(JSONObject().apply {
                    put("id", c.getLong(0))
                    put("name", c.getString(1))
                })
                n++
            }
        }
        return JSONObject().put("contacts", contacts)
    }

    companion object {
        const val DAEMON_URL = "http://127.0.0.1:8080"
        const val BRIDGE_PORT = 18081
        const val CHANNEL_ID = "cognos_running"
        const val NOTIF_ID = 1001
        const val ACTION_STOP = "com.cognos.STOP_SERVICE"
        const val HEARTBEAT_MS = 60_000L

        /** Shared battery read for CognosSyncWorker (v4). */
        fun readBatteryShared(context: Context): Pair<Int, Boolean> {
            val intent = context.registerReceiver(null, IntentFilter(Intent.ACTION_BATTERY_CHANGED))
            val level = intent?.getIntExtra(BatteryManager.EXTRA_LEVEL, -1) ?: -1
            val scale = intent?.getIntExtra(BatteryManager.EXTRA_SCALE, 100) ?: 100
            val status = intent?.getIntExtra(BatteryManager.EXTRA_STATUS, -1) ?: -1
            val pct = if (level >= 0 && scale > 0) (level * 100 / scale) else -1
            val charging = status == BatteryManager.BATTERY_STATUS_CHARGING ||
                status == BatteryManager.BATTERY_STATUS_FULL
            return pct to charging
        }

        /** Shared screen-state read for CognosSyncWorker (v4). */
        fun isScreenOnShared(context: Context): Boolean {
            val pm = context.getSystemService(PowerManager::class.java)
            return pm.isInteractive
        }

        fun start(context: Context) {
            val intent = Intent(context, CognosService::class.java)
            if (Build.VERSION.SDK_INT >= 26) {
                context.startForegroundService(intent)
            } else {
                context.startService(intent)
            }
        }

        /** True when the user granted notification-listener access to us. */
        fun hasNotificationAccess(context: Context): Boolean {
            val enabled = android.provider.Settings.Secure.getString(
                context.contentResolver, "enabled_notification_listeners"
            ) ?: return false
            return enabled.contains(context.packageName)
        }

        /** True when the app is exempt from battery optimization. */
        fun isBatteryOptExempt(context: Context): Boolean {
            val pm = context.getSystemService(PowerManager::class.java)
            return pm.isIgnoringBatteryOptimizations(context.packageName)
        }

        /**
         * Whether cognos is the currently selected default voice
         * interactor, when the system positively reports one.
         * Returns null (field omitted => daemon shows "unknown")
         * when no default can be read — never guessed.
         */
        fun defaultAssistant(context: Context): Boolean? {
            return try {
                val intent = Intent("android.service.voice.VoiceInteractionService")
                val resolved = context.packageManager.resolveService(intent, 0) ?: return null
                val pkg = resolved.serviceInfo?.packageName ?: return null
                pkg == context.packageName
            } catch (_: Exception) {
                null
            }
        }

        /** Resolved default voice-interactor package, when positively readable. */
        fun defaultAssistantPackage(context: Context): String? {
            return try {
                val intent = Intent("android.service.voice.VoiceInteractionService")
                context.packageManager.resolveService(intent, 0)?.serviceInfo?.packageName
            } catch (_: Exception) {
                null
            }
        }

        /**
         * Whether cognos holds the assistant role, when the platform
         * positively reports it (API 29+ RoleManager). Null when the
         * API is unavailable or the answer is not readable — omitted
         * from ping so the daemon shows "unknown", never a guess.
         */
        fun assistantRoleHeld(context: Context): Boolean? {
            return try {
                if (Build.VERSION.SDK_INT < 29) return null
                val rm = context.getSystemService(android.app.role.RoleManager::class.java) ?: return null
                if (!rm.isRoleAvailable(android.app.role.RoleManager.ROLE_ASSISTANT)) return null
                rm.isRoleHeld(android.app.role.RoleManager.ROLE_ASSISTANT)
            } catch (_: Exception) {
                null
            }
        }

        /** Whether our voice-interaction service component is enabled. */
        fun voiceComponentEnabled(context: Context): Boolean? {
            return try {
                val info = context.packageManager.getServiceInfo(
                    android.content.ComponentName(context, CognosVoiceInteractionService::class.java),
                    0
                )
                info.enabled
            } catch (_: Exception) {
                null
            }
        }

        /** Records a local assist-launch test outcome (SharedPreferences). */
        fun recordAssistTest(context: Context, result: String) {
            try {
                context.getSharedPreferences("cognos", Context.MODE_PRIVATE)
                    .edit()
                    .putString("assist_test_last_result", result)
                    .apply()
            } catch (_: Exception) { /* best-effort diagnostic */ }
        }

        /** Last locally recorded assist test result, if any. */
        fun lastAssistTest(context: Context): String? {
            return try {
                context.getSharedPreferences("cognos", Context.MODE_PRIVATE)
                    .getString("assist_test_last_result", null)
            } catch (_: Exception) {
                null
            }
        }

        /** Packages the user muted in wrapper settings (comma-separated). */
        fun mutedPackages(context: Context): Set<String> {
            val prefs = context.getSharedPreferences("cognos", Context.MODE_PRIVATE)
            val raw = prefs.getString("muted_packages", "") ?: ""
            if (raw.isBlank()) return emptySet()
            return raw.split(",").map { it.trim() }.filter { it.isNotEmpty() }.toSet()
        }
    }
}

/** Restarts the service after reboot (bridge re-arms itself). */
class BootReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent?) {
        if (intent?.action == Intent.ACTION_BOOT_COMPLETED) {
            CognosService.start(context)
        }
    }
}
