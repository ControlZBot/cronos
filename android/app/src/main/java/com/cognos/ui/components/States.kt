package com.cognos.ui.components

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.Lock
import androidx.compose.material3.Button
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.role
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import com.cognos.ui.theme.CognosSpacing
import com.cognos.ui.theme.GlassSurface
import com.cognos.ui.theme.SmoothShape
import com.cognos.ui.theme.rememberReducedMotion

/**
 * Shared state surfaces (Final Seamless Pass): same glass material as
 * every other floating surface; loading is the thinking orb field
 * (honest "working", never a fake progress ring).
 */

@Composable
fun LoadingState(modifier: Modifier = Modifier, message: String = "Loading…") {
    val reduced = rememberReducedMotion()
    Box(
        modifier = modifier
            .fillMaxSize()
            .semantics { contentDescription = message },
        contentAlignment = Alignment.Center,
    ) {
        Column(
            horizontalAlignment = Alignment.CenterHorizontally,
            verticalArrangement = Arrangement.spacedBy(CognosSpacing.md),
        ) {
            CognosOrb(phase = OrbPhase.Thinking, size = 64.dp, staticMode = reduced)
            Text(message, style = MaterialTheme.typography.bodyMedium)
        }
    }
}

@Composable
fun EmptyState(
    title: String,
    message: String? = null,
    icon: ImageVector? = null,
    modifier: Modifier = Modifier,
) {
    val reduced = rememberReducedMotion()
    Box(modifier = modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
        Column(
            horizontalAlignment = Alignment.CenterHorizontally,
            verticalArrangement = Arrangement.spacedBy(CognosSpacing.sm),
            modifier = Modifier.padding(CognosSpacing.xl),
        ) {
            CognosOrb(phase = OrbPhase.Idle, size = 56.dp, staticMode = reduced)
            Text(title, style = MaterialTheme.typography.titleMedium, textAlign = TextAlign.Center)
            if (!message.isNullOrBlank()) {
                Text(
                    message,
                    style = MaterialTheme.typography.bodyMedium,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                    textAlign = TextAlign.Center,
                )
            }
        }
    }
}

@Composable
fun ErrorState(
    title: String,
    message: String? = null,
    onRetry: (() -> Unit)? = null,
    modifier: Modifier = Modifier,
) {
    val reduced = rememberReducedMotion()
    Box(modifier = modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
        GlassSurface(
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = CognosSpacing.lg)
                .semantics { contentDescription = "$title. ${message ?: ""}" },
            shape = SmoothShape(24f),
            alpha = 0.96f,
        ) {
            Column(
                modifier = Modifier.padding(CognosSpacing.xl),
                horizontalAlignment = Alignment.CenterHorizontally,
                verticalArrangement = Arrangement.spacedBy(CognosSpacing.sm),
            ) {
                CognosOrb(phase = OrbPhase.Offline, size = 52.dp, staticMode = true)
                Text(title, style = MaterialTheme.typography.titleMedium, textAlign = TextAlign.Center)
                if (!message.isNullOrBlank()) {
                    Text(
                        message,
                        style = MaterialTheme.typography.bodyMedium,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                        textAlign = TextAlign.Center,
                    )
                }
                if (onRetry != null) {
                    Button(
                        onClick = onRetry,
                        shape = SmoothShape(24f),
                        modifier = Modifier.semantics { role = Role.Button },
                    ) { Text("Retry") }
                }
            }
        }
    }
}

/** Inline status strip in the shared glass material (colour + text). */
@Composable
fun StatusBanner(
    text: String,
    icon: ImageVector? = null,
    isError: Boolean = false,
    modifier: Modifier = Modifier,
) {
    GlassSurface(
        modifier = modifier
            .fillMaxWidth()
            .semantics { contentDescription = text },
        shape = SmoothShape(16f),
        alpha = 0.94f,
    ) {
        Row(
            modifier = Modifier.padding(horizontal = CognosSpacing.lg, vertical = CognosSpacing.md),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(CognosSpacing.sm),
        ) {
            if (icon != null) {
                Icon(
                    icon,
                    contentDescription = null,
                    tint = if (isError) MaterialTheme.colorScheme.error else MaterialTheme.colorScheme.onSurfaceVariant,
                    modifier = Modifier.size(18.dp),
                )
            }
            Text(text, style = MaterialTheme.typography.bodyMedium)
        }
    }
}

/** Connection/auth explainer reused by the shell and onboarding. */
@Composable
fun ConnectionHelpCard(
    title: String,
    message: String,
    onRetry: (() -> Unit)? = null,
    modifier: Modifier = Modifier,
) {
    GlassSurface(
        modifier = modifier
            .fillMaxWidth()
            .semantics { contentDescription = "$title. $message" },
        shape = SmoothShape(20f),
        alpha = 0.96f,
    ) {
        Column(modifier = Modifier.padding(CognosSpacing.xl)) {
            Row(
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(CognosSpacing.sm),
            ) {
                Icon(
                    Icons.Outlined.Lock,
                    contentDescription = null,
                    tint = MaterialTheme.colorScheme.primary,
                )
                Text(title, style = MaterialTheme.typography.titleMedium)
            }
            Text(
                message,
                style = MaterialTheme.typography.bodyMedium,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
                modifier = Modifier.padding(top = CognosSpacing.sm),
            )
            if (onRetry != null) {
                Button(
                    onClick = onRetry,
                    shape = SmoothShape(24f),
                    modifier = Modifier.padding(top = CognosSpacing.md),
                ) { Text("Retry connection") }
            }
        }
    }
}
