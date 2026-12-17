package com.cognos.data.connection

/**
 * Visible daemon-connection state machine (plan Stage 1/4). The native UI
 * renders each state honestly — never a blank page, never a faked "connected".
 */
enum class ConnectionKind {
    /** No token stored yet — user must configure (embedded or external). */
    NotConfigured,
    /** A probe/request is in flight. */
    Connecting,
    /** Embedded daemon is starting (JNI not yet listening). */
    EmbeddedStarting,
    /** Embedded daemon process is up but not yet answering health. */
    EmbeddedRunning,
    /** Health answered with the configured token. */
    Connected,
    /** Nothing is listening (connection refused / timeout). */
    Unreachable,
    /** Server answered but rejected the token (HTTP 401). */
    Unauthorized,
    /** Embedded daemon failed to start; [detail] carries the reason. */
    EmbeddedFailed,
}

/**
 * @param kind current state
 * @param baseUrl effective loopback base URL (no trailing slash)
 * @param embedded true when talking to the in-APK daemon, false for external
 * @param detail optional human-readable reason (never contains secrets)
 */
data class ConnectionState(
    val kind: ConnectionKind = ConnectionKind.NotConfigured,
    val baseUrl: String = DEFAULT_BASE_URL,
    val embedded: Boolean = false,
    val detail: String? = null,
) {
    val isReachable: Boolean get() = kind == ConnectionKind.Connected

    companion object {
        const val DEFAULT_BASE_URL = "http://127.0.0.1:8080"
    }
}
