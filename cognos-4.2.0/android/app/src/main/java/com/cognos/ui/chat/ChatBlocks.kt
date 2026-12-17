package com.cognos.ui.chat

import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.AttachFile
import androidx.compose.material.icons.outlined.ErrorOutline
import androidx.compose.material.icons.outlined.Image
import androidx.compose.material.icons.outlined.OpenInNew
import androidx.compose.material3.AssistChip
import androidx.compose.material3.Button
import androidx.compose.material3.Icon
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.Surface
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp
import com.cognos.data.api.AnswerBlock
import com.cognos.data.api.BlockOption
import com.cognos.ui.theme.CognosSpacing
import com.cognos.ui.theme.SeamlessMotion
import com.cognos.ui.theme.rememberReducedMotion

/**
 * Structured answer blocks (release pass): choices / files / images /
 * actions / error rendered identically in chat and the assistant pill.
 * Tapping a choice sends it as the next turn (see ChatViewModel.sendChoice
 * in chat; the overlay routes through its controller).
 */
@Composable
fun AnswerBlocks(
    blocks: List<AnswerBlock>,
    onChoice: (BlockOption) -> Unit,
    onRetry: (() -> Unit)? = null,
    onQuestionnaireAnswer: ((block: AnswerBlock, answers: Map<String, String>) -> Unit)? = null,
    onQuestionnaireSkip: ((block: AnswerBlock) -> Unit)? = null,
    modifier: Modifier = Modifier,
) {
    if (blocks.isEmpty()) return
    val reduced = rememberReducedMotion()
    Column(modifier = modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(CognosSpacing.sm)) {
        blocks.forEach { block ->
            when (block.type) {
                "choices" -> {
                    block.prompt?.let {
                        Text(it, style = MaterialTheme.typography.labelMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
                    }
                    Column(verticalArrangement = Arrangement.spacedBy(CognosSpacing.xs)) {
                        block.options.forEach { opt -> ChoiceRow(opt, onChoice, reduced) }
                        if (block.allow_custom == true) {
                            Text(
                                "Something else? Just type it below.",
                                style = MaterialTheme.typography.bodySmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                            )
                        }
                    }
                }
                "files" -> {
                    block.items.ifEmpty { block.options }.forEach { opt -> FileRow(opt, onChoice, reduced) }
                }
                "images" -> {
                    block.items.ifEmpty { block.options }.forEach { opt -> ImageRow(opt, onChoice, reduced) }
                }
                "actions" -> {
                    Row(horizontalArrangement = Arrangement.spacedBy(CognosSpacing.sm)) {
                        block.options.forEach { opt ->
                            AssistChip(
                                onClick = { onChoice(opt) },
                                label = { Text(opt.label) },
                                modifier = Modifier.semantics { contentDescription = "Action: ${opt.label}" },
                            )
                        }
                    }
                }
                "questionnaire" -> {
                    QuestionnaireCard(
                        block = block,
                        onAnswer = onQuestionnaireAnswer,
                        onSkip = onQuestionnaireSkip,
                    )
                }
                "error" -> {
                    Surface(
                        shape = RoundedCornerShape(16.dp),
                        color = MaterialTheme.colorScheme.surfaceContainerHigh,
                        border = BorderStroke(0.5.dp, MaterialTheme.colorScheme.outlineVariant),
                    ) {
                        Row(
                            modifier = Modifier.padding(CognosSpacing.md),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Icon(Icons.Outlined.ErrorOutline, contentDescription = null,
                                tint = MaterialTheme.colorScheme.error, modifier = Modifier.size(18.dp))
                            Text(
                                block.message ?: "Something went wrong.",
                                style = MaterialTheme.typography.bodyMedium,
                                color = MaterialTheme.colorScheme.onSurface,
                                modifier = Modifier.weight(1f).padding(horizontal = CognosSpacing.sm),
                            )
                            if (onRetry != null) {
                                TextButton(onClick = onRetry) { Text("Retry") }
                            }
                        }
                    }
                }
                else -> {
                    // Unknown block kind: render options as plain chips
                    // (forward-compatible, never crashes the thread).
                    block.options.forEach { opt -> ChoiceRow(opt, onChoice, reduced) }
                }
            }
        }
    }
}

/**
 * Cronos Stage 11 questionnaire card: 1 adaptive question for quick
 * gates, up to 4 related questions. Every question offers a typed
 * custom answer and a neutral skip (parked decision stays pending;
 * safe independent work continues elsewhere).
 */
@Composable
private fun QuestionnaireCard(
    block: AnswerBlock,
    onAnswer: ((AnswerBlock, Map<String, String>) -> Unit)?,
    onSkip: ((AnswerBlock) -> Unit)?,
) {
    var answers by remember(block.decision_id, block.questions.size) { mutableStateOf<Map<String, String>>(emptyMap()) }
    var submitted by remember(block.decision_id) { mutableStateOf(false) }
    Surface(
        shape = RoundedCornerShape(18.dp),
        color = MaterialTheme.colorScheme.surfaceContainerHigh,
        border = BorderStroke(0.5.dp, MaterialTheme.colorScheme.outlineVariant),
    ) {
        Column(
            modifier = Modifier.padding(CognosSpacing.md).fillMaxWidth(),
            verticalArrangement = Arrangement.spacedBy(CognosSpacing.xs),
        ) {
            block.title?.takeIf { it.isNotBlank() }?.let {
                Text(it, style = MaterialTheme.typography.titleSmall, color = MaterialTheme.colorScheme.onSurface)
            }
            block.questions.forEach { q ->
                Text(q.prompt, style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurface)
                q.options.forEach { opt ->
                    val selected = answers[q.id] == opt.id
                    Surface(
                        shape = RoundedCornerShape(14.dp),
                        color = if (selected) MaterialTheme.colorScheme.primaryContainer else MaterialTheme.colorScheme.surfaceContainerHighest,
                        border = BorderStroke(0.5.dp, MaterialTheme.colorScheme.outlineVariant),
                        modifier = Modifier.fillMaxWidth()
                            .clickable(enabled = !submitted) {
                                answers = answers + (q.id to opt.id)
                            }
                            .semantics { contentDescription = "Answer: ${opt.label}" },
                    ) {
                        Column(modifier = Modifier.padding(CognosSpacing.md)) {
                            Text(
                                (if (selected) "● " else "○ ") + opt.label,
                                style = MaterialTheme.typography.bodyMedium,
                                color = MaterialTheme.colorScheme.onSurface,
                            )
                            opt.description?.takeIf { it.isNotBlank() }?.let {
                                Text(it, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant, maxLines = 2)
                            }
                        }
                    }
                }
                if (q.allow_custom != false) {
                    var custom by remember(q.id) { mutableStateOf("") }
                    OutlinedTextField(
                        value = custom,
                        onValueChange = {
                            custom = it
                            answers = answers + (q.id to it)
                        },
                        label = { Text("Or type your own answer") },
                        modifier = Modifier.fillMaxWidth(),
                        enabled = !submitted,
                        singleLine = true,
                    )
                }
            }
            Row(horizontalArrangement = Arrangement.spacedBy(CognosSpacing.sm)) {
                Button(
                    onClick = {
                        submitted = true
                        onAnswer?.invoke(block, answers)
                    },
                    enabled = !submitted,
                ) { Text("Send answer") }
                TextButton(
                    onClick = {
                        submitted = true
                        onSkip?.invoke(block)
                    },
                    enabled = !submitted,
                ) { Text("Skip (none)") }
            }
            if (submitted) {
                Text(
                    "Saved — Cronos continues from your answer.",
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
            }
        }
    }
}

@Composable
private fun ChoiceRow(opt: BlockOption, onChoice: (BlockOption) -> Unit, reduced: Boolean) {
    val scale by animateFloatAsState(
        targetValue = 1f,
        animationSpec = if (reduced) SeamlessMotion.glass<Float>() else SeamlessMotion.bubblePop<Float>(),
        label = "choicePop",
    )
    Surface(
        shape = RoundedCornerShape(18.dp),
        color = MaterialTheme.colorScheme.surfaceContainerHigh,
        border = BorderStroke(0.5.dp, MaterialTheme.colorScheme.outlineVariant),
        modifier = Modifier.fillMaxWidth()
            .graphicsLayer { scaleX = scale; scaleY = scale }
            .clickable { onChoice(opt) }
            .semantics { contentDescription = "Choose: ${opt.label}" },
    ) {
        Column(modifier = Modifier.padding(CognosSpacing.md)) {
            Text(opt.label, style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurface)
            opt.preview?.takeIf { it.isNotBlank() }?.let {
                Text(it, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant, maxLines = 2)
            }
        }
    }
}

@Composable
private fun FileRow(opt: BlockOption, onChoice: (BlockOption) -> Unit, reduced: Boolean) {
    Row(
        modifier = Modifier.fillMaxWidth()
            .clickable { onChoice(opt) }
            .semantics { contentDescription = "Open file: ${opt.label}" }
            .padding(vertical = CognosSpacing.xs),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Icon(Icons.Outlined.AttachFile, contentDescription = null,
            tint = MaterialTheme.colorScheme.primary, modifier = Modifier.size(18.dp))
        Column(modifier = Modifier.weight(1f).padding(horizontal = CognosSpacing.sm)) {
            Text(opt.label, style = MaterialTheme.typography.bodyMedium)
            opt.preview?.takeIf { it.isNotBlank() }?.let {
                Text(it, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant, maxLines = 1)
            }
        }
        Icon(Icons.Outlined.OpenInNew, contentDescription = null, modifier = Modifier.size(16.dp),
            tint = MaterialTheme.colorScheme.onSurfaceVariant)
    }
}

@Composable
private fun ImageRow(opt: BlockOption, onChoice: (BlockOption) -> Unit, reduced: Boolean) {
    // Real images only: vault attachments or labelled web results. The
    // row never fabricates a picture — it shows the source label and
    // opens the real item on tap.
    Row(
        modifier = Modifier.fillMaxWidth()
            .clickable { onChoice(opt) }
            .semantics { contentDescription = "Image: ${opt.label}" }
            .padding(vertical = CognosSpacing.xs),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Icon(Icons.Outlined.Image, contentDescription = null,
            tint = MaterialTheme.colorScheme.primary, modifier = Modifier.size(18.dp))
        Column(modifier = Modifier.weight(1f).padding(horizontal = CognosSpacing.sm)) {
            Text(opt.label, style = MaterialTheme.typography.bodyMedium, maxLines = 1)
            opt.source?.takeIf { it.isNotBlank() }?.let {
                Text(it, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
        }
    }
}
