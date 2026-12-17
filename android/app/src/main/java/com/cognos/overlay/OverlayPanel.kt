package com.cognos.overlay

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Brush
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.Close
import androidx.compose.material.icons.outlined.Mic
import androidx.compose.material.icons.outlined.OpenInNew
import androidx.compose.material.icons.outlined.PhotoCamera
import androidx.compose.material.icons.outlined.Stop
import androidx.compose.material3.Button
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Shadow
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.text.style.TextOverflow
import com.cognos.ui.components.label
import androidx.compose.ui.unit.dp
import com.cognos.ui.components.CognosOrb
import com.cognos.ui.components.OrbPhase
import com.cognos.ui.theme.CognosColors
import com.cognos.ui.theme.CognosSpacing
import kotlin.math.sin

/**
 * Expanded overlay panel + Talk mode (Calmwave Stage 5). Rendered inside the
 * [com.cognos.CognosBubbleService] window. Scrim-free: taps outside dismiss
 * via the service's outside-touch handling (panel is bottom-anchored).
 *
 * Talk mode is the honest sequential pipeline (record → transcribe → chat →
 * speak). Tapping the orb stops the current turn — labelled "Stop", never
 * sold as duplex barge-in.
 */
@Composable
fun OverlayPanel(
    onUserInteraction: () -> Unit = {},
    onNeedsFocus: (Boolean) -> Unit = {},
) {
    val state by OverlayController.state.collectAsState()
    var askText by remember { mutableStateOf("") }

    // One window, one material: the panel IS the morphed orb lens, so its
    // surface is the shared glass at panel scale (continuous corners).
    // Cronos glass-style panel: translucent graphite + top-light hairline.
    // (A system overlay window cannot backdrop-blur app content, so this is
    // the tint-only look the in-app glass falls back to on API 27–30.)
    OverlaySurface(modifier = Modifier.fillMaxWidth()) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .padding(CognosSpacing.lg),
            verticalArrangement = Arrangement.spacedBy(CognosSpacing.md),
        ) {
            // Header: mini orb + status + actions.
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                CognosOrb(
                    phase = state.phase,
                    amplitude = state.amplitude,
                    size = 36.dp,
                    badgeCount = state.badgeCount,
                    onClick = {
                        onUserInteraction()
                        if (state.streaming || state.talking) {
                            OverlayController.send(OverlayController.Command.StopTurn)
                        }
                    },
                    contentDescriptionOverride = state.phase.label() +
                        if (state.streaming) ". Tap to stop." else "",
                )
                Spacer(Modifier.width(CognosSpacing.md))
                Column(modifier = Modifier.weight(1f)) {
                    Text(
                        state.statusLine ?: statusDefault(state.phase),
                        style = MaterialTheme.typography.titleSmall,
                        color = MaterialTheme.colorScheme.onSurface,
                        maxLines = 2,
                        overflow = TextOverflow.Ellipsis,
                    )
                    if (state.badgeCount > 0) {
                        Text(
                            "${state.badgeCount} waiting for approval — open app to review",
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                    }
                }
                IconButton(
                    onClick = {
                        onUserInteraction()
                        OverlayController.send(OverlayController.Command.OpenApp)
                    },
                    modifier = Modifier.semantics { contentDescription = "Open Cronos app" },
                ) {
                    Icon(Icons.Outlined.OpenInNew, contentDescription = null)
                }
                IconButton(
                    onClick = {
                        onUserInteraction()
                        OverlayController.send(OverlayController.Command.Collapse)
                    },
                    modifier = Modifier.semantics { contentDescription = "Collapse panel" },
                ) {
                    Icon(Icons.Outlined.Close, contentDescription = null)
                }
            }

            // Rolling transcript (last exchange). Streaming caret = "…".
            Box(
                modifier = Modifier
                    .fillMaxWidth()
                    .heightIn(max = 220.dp)
                    .verticalScroll(rememberScrollState()),
            ) {
                Column(verticalArrangement = Arrangement.spacedBy(CognosSpacing.sm)) {
                    if (state.lastUserText.isNullOrBlank() && state.lastAssistantText.isNullOrBlank()) {
                        Text(
                            "Ask anything. Answers stream here — approvals stay one tap away in the app.",
                            style = MaterialTheme.typography.bodyMedium,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                        )
                    } else {
                        state.lastUserText?.takeIf { it.isNotBlank() }?.let { u ->
                            Text(
                                "You: $u",
                                style = MaterialTheme.typography.bodyMedium,
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                            )
                        }
                        state.lastAssistantText?.takeIf { it.isNotBlank() }?.let { a ->
                            if (state.streaming) {
                                StreamingLine(text = a)
                            } else {
                                Text(
                                    a,
                                    style = MaterialTheme.typography.bodyLarge,
                                    color = MaterialTheme.colorScheme.onSurface,
                                )
                            }
                        }
                        // Release pass: interactive blocks (choices/files/
                        // images/actions) — tappable without opening the app.
                        if (!state.streaming && state.blocks.isNotEmpty()) {
                            com.cognos.ui.chat.AnswerBlocks(
                                blocks = state.blocks,
                                onChoice = { opt ->
                                    onUserInteraction()
                                    OverlayController.send(OverlayController.Command.Choose(opt))
                                },
                                onQuestionnaireAnswer = { block, answers ->
                                    onUserInteraction()
                                    OverlayController.send(OverlayController.Command.QuestionnaireAnswer(block, answers))
                                },
                                onQuestionnaireSkip = { block ->
                                    onUserInteraction()
                                    OverlayController.send(OverlayController.Command.QuestionnaireSkip(block))
                                },
                            )
                        }
                    }
                }
            }

            if (state.talking) {
                // Talk mode strip: waveform + stop. Sequential pipeline,
                // honestly labelled. Tap ✕ ends; tap orb stops the turn.
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Waveform(amplitude = state.amplitude)
                    Spacer(Modifier.weight(1f))
                    Text(
                        "Turn-by-turn voice",
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                    Spacer(Modifier.width(CognosSpacing.md))
                    OutlinedButton(
                        onClick = {
                            onUserInteraction()
                            OverlayController.send(OverlayController.Command.EndTalk)
                        },
                        modifier = Modifier.semantics { contentDescription = "End voice mode" },
                    ) {
                        Icon(Icons.Outlined.Close, contentDescription = null, modifier = Modifier.size(16.dp))
                        Spacer(Modifier.width(CognosSpacing.xs))
                        Text("End")
                    }
                }
            } else {
                // Quick-ask row: type or talk. One primary action each.
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(CognosSpacing.sm),
                ) {
                    OutlinedTextField(
                        value = askText,
                        onValueChange = { askText = it; onUserInteraction() },
                        placeholder = { Text("Ask Cronos…") },
                        modifier = Modifier.weight(1f),
                        shape = RoundedCornerShape(24.dp),
                        maxLines = 3,
                        colors = androidx.compose.material3.OutlinedTextFieldDefaults.colors(
                            focusedBorderColor = CognosColors.Accent,
                            unfocusedBorderColor = CognosColors.Outline,
                            cursorColor = CognosColors.Accent,
                        ),
                    )
                    // Release pass: per-tap camera (one photo → attached
                    // to the next ask; denied ⇒ quiet inline note).
                    val camera = com.cognos.ui.components.rememberCameraCapture(
                        onPhoto = { f ->
                            onUserInteraction()
                            OverlayController.send(OverlayController.Command.Photo(f))
                        },
                        onDenied = {
                            OverlayController.setStatusLine("Camera permission denied — tap 📷 again to allow.")
                        },
                    )
                    IconButton(
                        onClick = {
                            onUserInteraction()
                            camera.launch()
                        },
                        modifier = Modifier.semantics { contentDescription = "Take a photo for Cronos to see" },
                    ) {
                        Icon(Icons.Outlined.PhotoCamera, contentDescription = null)
                    }
                    IconButton(
                        onClick = {
                            onUserInteraction()
                            OverlayController.send(OverlayController.Command.StartTalk)
                        },
                        modifier = Modifier.semantics { contentDescription = "Talk to Cronos" },
                    ) {
                        Icon(Icons.Outlined.Mic, contentDescription = null)
                    }
                    if (state.streaming) {
                        IconButton(
                            onClick = {
                                onUserInteraction()
                                OverlayController.send(OverlayController.Command.StopTurn)
                            },
                            modifier = Modifier.semantics { contentDescription = "Stop generating" },
                        ) {
                            Icon(Icons.Outlined.Stop, contentDescription = null)
                        }
                    } else {
                        Button(
                            onClick = {
                                val q = askText.trim()
                                if (q.isNotBlank()) {
                                    onUserInteraction()
                                    OverlayController.send(OverlayController.Command.Ask(q))
                                    askText = ""
                                }
                            },
                            enabled = askText.isNotBlank(),
                            shape = RoundedCornerShape(24.dp),
                            colors = androidx.compose.material3.ButtonDefaults.buttonColors(
                                containerColor = CognosColors.Accent,
                                contentColor = Color.White,
                                disabledContainerColor = CognosColors.SurfaceHighest,
                                disabledContentColor = CognosColors.TextMuted,
                            ),
                            modifier = Modifier.semantics { contentDescription = "Ask" },
                        ) {
                            Text("Ask")
                        }
                    }
                }
            }
            Spacer(Modifier.height(CognosSpacing.xs))
        }
    }
}

/** Translucent dark panel with a 1dp light hairline (matches in-app glass tint). */
@Composable
private fun OverlaySurface(modifier: Modifier = Modifier, content: @Composable () -> Unit) {
    val shape = RoundedCornerShape(28.dp)
    Box(
        modifier = modifier
            .clip(shape)
            .background(CognosColors.GlassTint.copy(alpha = 0.94f), shape)
            .border(
                1.dp,
                Brush.verticalGradient(
                    listOf(Color.White.copy(alpha = 0.16f), Color.White.copy(alpha = 0.06f)),
                ),
                shape,
            ),
    ) { content() }
}

/** Streaming line with the chat word-resolve grammar (newest words glow). */
@Composable
private fun StreamingLine(text: String) {
    val annotated = androidx.compose.runtime.remember(text) {
        val trimmed = text.trimEnd()
        val words = trimmed.split(Regex("\\s+")).filter { it.isNotEmpty() }
        if (words.size < 2) {
            androidx.compose.ui.text.AnnotatedString(text)
        } else {
            val lastTwo = words.takeLast(2).joinToString(" ")
            val start = trimmed.lastIndexOf(lastTwo)
            if (start < 0) {
                androidx.compose.ui.text.AnnotatedString(text)
            } else {
                val glow = com.cognos.ui.theme.OrbThemeStore.theme
                    .palette(OrbPhase.Thinking).core.copy(alpha = 0.85f)
                androidx.compose.ui.text.buildAnnotatedString {
                    append(text.substring(0, start))
                    withStyle(
                        androidx.compose.ui.text.SpanStyle(
                            color = glow,
                            shadow = Shadow(
                                color = glow.copy(alpha = 0.55f), blurRadius = 6f,
                            ),
                        )
                    ) { append(text.substring(start)) }
                }
            }
        }
    }
    Text(
        annotated,
        style = MaterialTheme.typography.bodyLarge,
        color = MaterialTheme.colorScheme.onSurface,
    )
}

private fun statusDefault(phase: OrbPhase): String = when (phase) {
    OrbPhase.Idle -> "Cronos"
    OrbPhase.Listening -> "listening…"
    OrbPhase.Thinking -> "thinking…"
    OrbPhase.Speaking -> "speaking"
    OrbPhase.AwaitingApproval -> "waiting for your approval"
    OrbPhase.Eco -> "eco — quiet mode"
    OrbPhase.Offline -> "daemon unreachable"
}

@Composable
private fun Waveform(amplitude: Float) {
    var tick by remember { mutableFloatStateOf(0f) }
    androidx.compose.runtime.LaunchedEffect(Unit) {
        while (true) {
            tick += 0.06f
            kotlinx.coroutines.delay(33)
        }
    }
    val barColor = com.cognos.ui.theme.OrbThemeStore.theme.palette(OrbPhase.Listening).core
    Canvas(
        modifier = Modifier
            .size(width = 96.dp, height = 28.dp)
            .semantics { contentDescription = "Voice level" },
    ) {
        val bars = 14
        val w = size.width
        val h = size.height
        for (i in 0 until bars) {
            val x = w * (i + 0.5f) / bars
            val wave = (sin((tick + i * 0.55f) * 2f) * 0.5f + 0.5f)
            val level = (0.15f + amplitude * 1.4f * wave).coerceIn(0.08f, 1f)
            val barH = h * level
            val topY = (h - barH) / 2f
            drawLine(
                color = barColor.copy(alpha = 0.35f + level * 0.6f),
                start = Offset(x, topY),
                end = Offset(x, topY + barH),
                strokeWidth = w / bars * 0.45f,
                cap = androidx.compose.ui.graphics.StrokeCap.Round,
            )
        }
    }
}
