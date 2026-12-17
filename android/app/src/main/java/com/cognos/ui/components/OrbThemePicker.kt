package com.cognos.ui.components

import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import com.cognos.ui.theme.CognosColors
import com.cognos.ui.theme.LocalOrbTheme
import com.cognos.ui.theme.OrbTheme
import com.cognos.ui.theme.OrbThemes

/**
 * Orb theme picker shared by Profile and Onboarding: a wrapping grid of still orbs with the theme
 * name under each (fixed 80dp cell, centred, up to 2 lines — long names like "Violet Haze" fit at
 * large font scales). Cronos Blue is first in [OrbThemes.ALL]. Selection ring = Accent.
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
fun OrbThemePicker(selectedId: String, onPick: (OrbTheme) -> Unit, modifier: Modifier = Modifier) {
    FlowRow(
        modifier = modifier,
        horizontalArrangement = Arrangement.spacedBy(8.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        OrbThemes.ALL.forEach { theme ->
            val selected = theme.id == selectedId
            Column(
                modifier = Modifier
                    .width(80.dp)
                    .clickable(role = Role.RadioButton) { onPick(theme) }
                    .semantics { contentDescription = "${theme.name} orb theme" + if (selected) ", selected" else "" },
                horizontalAlignment = Alignment.CenterHorizontally,
                verticalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                Box(
                    modifier = Modifier
                        .size(56.dp)
                        .clip(CircleShape)
                        .border(
                            if (selected) 2.dp else 0.5.dp,
                            if (selected) CognosColors.Accent else androidx.compose.ui.graphics.Color.White.copy(alpha = 0.12f),
                            CircleShape,
                        ),
                    contentAlignment = Alignment.Center,
                ) {
                    CompositionLocalProvider(LocalOrbTheme provides theme) {
                        CognosOrb(phase = OrbPhase.Idle, size = 44.dp, staticMode = true, contentDescriptionOverride = "${theme.name} orb preview")
                    }
                }
                Text(
                    theme.name,
                    style = MaterialTheme.typography.labelSmall,
                    color = if (selected) CognosColors.Accent else MaterialTheme.colorScheme.onSurfaceVariant,
                    textAlign = TextAlign.Center,
                    maxLines = 2,
                )
            }
        }
    }
}
