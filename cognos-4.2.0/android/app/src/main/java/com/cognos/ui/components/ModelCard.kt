package com.cognos.ui.components

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.AssistChip
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import com.cognos.data.api.CatalogItem
import com.cognos.ui.theme.CognosSpacing
import com.cognos.ui.theme.GlassSurface
import com.cognos.ui.theme.SmoothShape

/** Fit of a model on this phone (derived client-side from /hardware RAM). */
enum class ModelFit { Fits, Tight, TooLarge, Unknown }

fun fitFor(estRamMb: Long?, ramTotalMb: Long?): ModelFit {
    if (estRamMb == null || estRamMb <= 0 || ramTotalMb == null || ramTotalMb <= 0) return ModelFit.Unknown
    val pct = estRamMb.toDouble() / ramTotalMb.toDouble()
    return when {
        pct <= 0.60 -> ModelFit.Fits
        pct <= 0.85 -> ModelFit.Tight
        else -> ModelFit.TooLarge
    }
}

fun tierLabel(item: CatalogItem): String = when (item.model_tier) {
    "scout" -> "Scout · fast"
    "heavy" -> "Heavy · careful"
    else -> "Main · balanced"
}

fun readableSize(mb: Long): String = when {
    mb >= 1024 -> "%.1f GB".format(mb / 1024.0)
    else -> "$mb MB"
}

/**
 * Shared model card (release pass): name, tier chip, params, download
 * size, RAM estimate, tok/s (measured replaces estimate, labelled),
 * fit badge vs this phone. No unmeasured claims.
 */
@Composable
fun ModelCard(
    item: CatalogItem,
    ramTotalMb: Long?,
    modifier: Modifier = Modifier,
    footer: @Composable () -> Unit = {},
) {
    val fit = fitFor(item.est_ram_mb, ramTotalMb)
    val fitLabel = when (fit) {
        ModelFit.Fits -> "Fits this phone"
        ModelFit.Tight -> "Tight on this phone"
        ModelFit.TooLarge -> "Too large for this phone"
        ModelFit.Unknown -> "Fit unknown"
    }
    val fitColor = when (fit) {
        ModelFit.Fits -> Color(0xFF30D158)
        ModelFit.Tight -> Color(0xFFFFB340)
        ModelFit.TooLarge -> MaterialTheme.colorScheme.error
        ModelFit.Unknown -> MaterialTheme.colorScheme.onSurfaceVariant
    }
    val sizeMb = (item.size_bytes ?: 0) / (1024 * 1024)
    val tokNote = item.measured_tok_s?.tok_s_median?.let { "measured %.0f tok/s".format(it) }
        ?: item.est_tok_s_cpu?.let { "$it (estimate)" }
    GlassSurface(modifier = modifier.fillMaxWidth(), shape = SmoothShape(20f)) {
        Column(
            modifier = Modifier.padding(CognosSpacing.md),
            verticalArrangement = Arrangement.spacedBy(CognosSpacing.xs),
        ) {
            Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
                Text(
                    item.name ?: item.id,
                    style = MaterialTheme.typography.titleSmall,
                    color = MaterialTheme.colorScheme.onSurface,
                    modifier = Modifier.weight(1f),
                )
                if (item.installed == true) {
                    AssistChip(onClick = {}, label = { Text("Installed") })
                }
            }
            item.description?.takeIf { it.isNotBlank() }?.let {
                Text(it, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
            Row(
                modifier = Modifier.fillMaxWidth().semantics {
                    contentDescription = "${item.name ?: item.id}. $fitLabel. ${tierLabel(item)}"
                },
                horizontalArrangement = Arrangement.spacedBy(CognosSpacing.sm),
            ) {
                AssistChip(onClick = {}, label = { Text(tierLabel(item)) })
                item.params?.let { AssistChip(onClick = {}, label = { Text(it) }) }
                AssistChip(onClick = {}, label = { Text(fitLabel, color = fitColor) })
            }
            val facts = buildList {
                if (sizeMb > 0) add("Download ${readableSize(sizeMb)}")
                item.est_ram_mb?.takeIf { it > 0 }?.let { add("RAM ~${readableSize(it)} (est.)") }
                tokNote?.let { add(it) }
            }
            if (facts.isNotEmpty()) {
                Text(
                    facts.joinToString(" · "),
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
            }
            footer()
        }
    }
}
