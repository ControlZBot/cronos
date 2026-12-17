package com.cognos.data.daemon

import android.content.Context

/**
 * Bridge to the embedded Go daemon (libcognos.so, built in CI — plan Stage 8).
 *
 * The library is optional: older/test APKs without it run in external-daemon
 * mode and report [isAvailable] == false honestly. When present, its JNI
 * exports mirror the Go bootstrap:
 * - CognosStartDaemon(dataDir, addr, token): 0 ok, negative = error code
 * - CognosStopDaemon(): void
 * - CognosDaemonRunning(): 1 running, 0 stopped
 *
 * Loading happens lazily and failure is never fatal to the shell.
 */
object NativeDaemon {
    private const val LIB = "cognos"

    // Load-once state. These MUST be declared: ensureLoaded() below
    // references them, and a missing declaration is a hard Kotlin compile
    // error ("unresolved reference") that blocks the whole APK build.
    @Volatile private var loaded = false
    @Volatile private var loadTried = false

    // JNI names derive from the @JvmStatic methods on the INSTANCE class:
    // Java_com_cognos_data_daemon_NativeDaemon_nativeStart__Ljava_lang_String_2...
    @JvmStatic
    private external fun nativeStart(dataDir: String, addr: String, token: String): Int

    @JvmStatic
    private external fun nativeStop()

    @JvmStatic
    private external fun nativeRunning(): Int

    private fun ensureLoaded(): Boolean {
        if (loaded) return true
        if (loadTried) return false
        loadTried = true
        loaded = try {
            System.loadLibrary(LIB)
            true
        } catch (_: Throwable) {
            false
        }
        return loaded
    }

    /** True when libcognos.so is packaged (CI embedded builds). */
    fun isAvailable(): Boolean = ensureLoaded()

    fun isRunning(): Boolean = try {
        ensureLoaded() && nativeRunning() == 1
    } catch (_: Throwable) {
        false
    }

    /**
     * Start the embedded daemon in-process. [dataDir] should be an app-private
     * directory (e.g. context.noBackupFilesDir/cognos). Returns true when the
     * native side reports success; the caller still probes /health before
     * claiming Connected.
     */
    fun startEmbedded(context: Context, addr: String = "127.0.0.1:8080", token: String = ""): Boolean {
        if (!ensureLoaded()) return false
        return try {
            val dir = java.io.File(context.noBackupFilesDir, "cognos").apply { mkdirs() }
            val effectiveToken = token.ifBlank {
                runCatching {
                    val f = java.io.File(dir, "token")
                    if (f.exists()) f.readText().trim() else ""
                }.getOrDefault("")
            }
            nativeStart(dir.absolutePath, addr, effectiveToken) >= 0
        } catch (_: Throwable) {
            false
        }
    }

    /**
     * The Go daemon generates and persists its own bearer (dataDir/token).
     * Nothing ever copied it into TokenStore, so every probe went out with no
     * Authorization header -> 401 -> "Unauthorized"/"unreachable". Call after a
     * successful start. Returns true when the stored token now matches.
     */
    fun adoptToken(context: Context): Boolean = try {
        val f = java.io.File(java.io.File(context.noBackupFilesDir, "cognos"), "token")
        val t = if (f.exists()) f.readText().trim() else ""
        if (t.isEmpty()) false else {
            val store = com.cognos.data.secure.TokenStore(context)
            if (store.get() != t) store.set(t)
            true
        }
    } catch (_: Throwable) { false }

    fun stopEmbedded() {
        try {
            if (ensureLoaded()) nativeStop()
        } catch (_: Throwable) {
            // best-effort shutdown; process death cleans up regardless
        }
    }
}
