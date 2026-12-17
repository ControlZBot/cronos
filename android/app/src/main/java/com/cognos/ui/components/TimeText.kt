package com.cognos.ui.components

import java.time.Instant
import java.time.LocalDate
import java.time.LocalDateTime
import java.time.OffsetDateTime
import java.time.ZoneId
import java.time.ZoneOffset
import java.time.format.DateTimeFormatter
import java.time.format.TextStyle
import java.util.Locale

/** Parses the server's timestamp variants (Z, offset, or zone-less = UTC). */
fun parseServerInstant(iso: String?): Instant? {
    if (iso.isNullOrBlank()) return null
    return runCatching { Instant.parse(iso) }.getOrNull()
        ?: runCatching { OffsetDateTime.parse(iso).toInstant() }.getOrNull()
        ?: runCatching { LocalDateTime.parse(iso.replace(' ', 'T')).toInstant(ZoneOffset.UTC) }.getOrNull()
}

/** "just now", "5m ago", "3h ago", "Yesterday", "Tue", "4 Dec". */
fun relativeTime(iso: String?, now: Instant = Instant.now()): String {
    val t = parseServerInstant(iso) ?: return ""
    val secs = (now.epochSecond - t.epochSecond).coerceAtLeast(0)
    val zone = ZoneId.systemDefault()
    val day = t.atZone(zone).toLocalDate()
    val today = LocalDate.now(zone)
    return when {
        secs < 45 -> "just now"
        secs < 3600 -> "${(secs / 60).coerceAtLeast(1)}m ago"
        day == today -> "${secs / 3600}h ago"
        day == today.minusDays(1) -> "Yesterday"
        day.isAfter(today.minusDays(7)) -> t.atZone(zone).dayOfWeek.getDisplayName(TextStyle.SHORT, Locale.getDefault())
        else -> DateTimeFormatter.ofPattern("d MMM").format(t.atZone(zone))
    }
}

/** Future counterpart of [relativeTime]: "due now", "in 5m", "in 3h", "Tue 9 Dec, 08:00". */
fun untilTime(iso: String?, now: Instant = Instant.now()): String {
    val t = parseServerInstant(iso) ?: return ""
    val secs = t.epochSecond - now.epochSecond
    return when {
        secs <= 0 -> "due now"
        secs < 3600 -> "in ${(secs / 60).coerceAtLeast(1)}m"
        secs < 86_400 -> "in ${secs / 3600}h"
        else -> DateTimeFormatter.ofPattern("EEE d MMM, HH:mm").format(t.atZone(ZoneId.systemDefault()))
    }
}
