package com.cognos.ui.shell

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.CloudOff
import androidx.compose.material.icons.outlined.Lock
import androidx.compose.material.icons.outlined.PlayArrow
import androidx.compose.material3.Button
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp
import com.cognos.data.connection.ConnectionKind
import com.cognos.ui.theme.CognosSpacing
import com.cognos.ui.theme.GlassSurface
import com.cognos.ui.theme.SmoothShape

/**
 * Connection honesty as a one-line glass strip (Final Seamless Pass):
 * the same material as every other floating surface, so it reads as part
 * of the living shell — never a foreign card. Full setup guidance lives
 * in More → Vault.
 */
@Composable
fun ConnectionBanner(
    kind: ConnectionKind,
    detail: String?,
    onRetry: () -> Unit,
    onOpenSetup: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val (title, body, icon) = when (kind) {
        ConnectionKind.NotConfigured -> Triple(
            "Set up your daemon",
            "Start the embedded daemon, or connect an external one and save its token.",
            Icons.Outlined.PlayArrow,
        )
        ConnectionKind.Unauthorized -> Triple(
            "Token rejected",
            (detail ?: "The daemon is running but rejected the saved token.") +
                " Open More → Vault to save the current token.",
            Icons.Outlined.Lock,
        )
        ConnectionKind.EmbeddedFailed -> Triple(
            "Embedded daemon failed",
            "The in-app daemon could not start${detail?.let { " ($it)" } ?: ""}. Retry, or connect externally.",
            Icons.Outlined.CloudOff,
        )
        else -> Triple(
            "Daemon unreachable",
            "Nothing answered on this device yet${detail?.let { " ($it)" } ?: ""}. Start cognos and retry.",
            Icons.Outlined.CloudOff,
        )
    }
    GlassSurface(
        modifier = modifier
            .fillMaxWidth()
            .semantics { contentDescription = "$title. $body" },
        shape = SmoothShape(20f),
        alpha = 0.96f,
    ) {
        Column(modifier = Modifier.padding(CognosSpacing.lg)) {
            Row(
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(CognosSpacing.sm),
            ) {
                Icon(icon, contentDescription = null, tint = MaterialTheme.colorScheme.primary, modifier = Modifier.size(20.dp))
                Text(title, style = MaterialTheme.typography.titleSmall)
            }
            Text(
                body,
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
                modifier = Modifier.padding(top = CognosSpacing.xs),
            )
            Row(
                horizontalArrangement = Arrangement.spacedBy(CognosSpacing.sm),
                modifier = Modifier.padding(top = CognosSpacing.md),
            ) {
                Button(onClick = onRetry, shape = SmoothShape(24f)) { Text("Retry") }
                OutlinedButton(onClick = onOpenSetup, shape = SmoothShape(24f)) { Text("Setup & token") }
            }
        }
    }
}
