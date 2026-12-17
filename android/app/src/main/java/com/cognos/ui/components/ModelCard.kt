package com.cognos.ui.components

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import com.cognos.ui.theme.CognosColors
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import com.cognos.data.api.CatalogItem

/** Fit of a model on this phone (derived client-side from /hardware RAM). */
enum class ModelFit { Fits, Tight, TooLarge, Unknown }

fun fitFor(estRamMb: Long?, ramTotalMb: Long?): ModelFit {
    if (estRamMb == null || estRamMb <= 0 || ramTotalMb == null || ramTotalMb <= 0) return ModelFit.Unknown
    val pct = estRamMb.toDouble() / ramTotalMb.toDouble()
    return when {
        pct <= 0.50 -> ModelFit.Fits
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
 * Shared model card (content card, not glass): name + optional status pill, description,
 * tier / params / fit tags, download size, RAM estimate, tok/s (measured replaces estimate,
 * labelled), then the caller's footer (one primary action). No unmeasured claims.
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
fun ModelCard(
    item: CatalogItem,
    ramTotalMb: Long?,
    modifier: Modifier = Modifier,
    status: Pair<StatusTone, String>? = null,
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
        ModelFit.Fits -> CognosColors.Green
        ModelFit.Tight -> CognosColors.Amber
        ModelFit.TooLarge -> CognosColors.ErrorRed
        ModelFit.Unknown -> CognosColors.TextMuted
    }
    val sizeMb = (item.size_bytes ?: 0) / (1024 * 1024)
    val tokNote = item.measured_tok_s?.tok_s_median?.let { "measured %.0f tok/s".format(it) }
        ?: item.est_tok_s_cpu?.let { "$it (estimate)" }
    // Legacy callers (onboarding) pass no status: keep the old "Installed" hint for them.
    val pill = status ?: if (item.installed == true) StatusTone.Done to "Installed" else null
    ContentCard(modifier = modifier) {
        Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(8.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Text(
                    item.name ?: item.id,
                    style = MaterialTheme.typography.titleSmall,
                    color = MaterialTheme.colorScheme.onSurface,
                    modifier = Modifier.weight(1f),
                )
                pill?.let { (tone, label) -> StatusPill(tone, label) }
            }
            item.description?.takeIf { it.isNotBlank() }?.let {
                Text(it, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
            FlowRow(
                modifier = Modifier.fillMaxWidth().semantics {
                    contentDescription = "${item.name ?: item.id}. $fitLabel. ${tierLabel(item)}"
                },
                horizontalArrangement = Arrangement.spacedBy(6.dp),
                verticalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                TagChip(tierLabel(item))
                item.params?.let { TagChip(it) }
                TagChip(fitLabel, color = fitColor)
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
