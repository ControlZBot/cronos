package com.cognos.ui.chat

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.border
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.asPaddingValues
import androidx.compose.foundation.layout.statusBars
import androidx.compose.foundation.layout.navigationBars
import androidx.compose.foundation.layout.ime
import androidx.compose.foundation.layout.union
import androidx.compose.foundation.layout.windowInsetsPadding
import androidx.compose.material.icons.outlined.GridView
import androidx.compose.material3.TextField
import androidx.compose.material3.TextFieldDefaults
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.layout.onSizeChanged
import com.cognos.ui.components.AmbientBackdrop
import com.cognos.ui.components.GlassBackButton
import com.cognos.ui.components.GlassIconButton
import com.cognos.ui.components.GlassPanel
import com.cognos.ui.components.GlassStrength
import com.cognos.ui.components.GlassTopBar
import com.cognos.ui.components.ProvideGlass
import com.cognos.ui.components.glass
import com.cognos.ui.components.glassSource
import com.cognos.ui.components.rememberGlassState
import android.Manifest
import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.content.pm.PackageManager
import android.media.MediaRecorder
import android.os.Build
import android.widget.Toast
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.animateContentSize
import androidx.compose.animation.core.CubicBezierEasing
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.scaleIn
import androidx.compose.animation.scaleOut
import androidx.compose.animation.slideInVertically
import androidx.compose.animation.slideOutVertically
import androidx.compose.animation.togetherWith
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.Image
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.outlined.Send
import androidx.compose.material.icons.outlined.AttachFile
import androidx.compose.material.icons.outlined.Check
import androidx.compose.material.icons.outlined.Close
import androidx.compose.material.icons.outlined.ContentCopy
import androidx.compose.material.icons.outlined.Mic
import androidx.compose.material.icons.outlined.Refresh
import androidx.compose.material.icons.outlined.Search
import androidx.compose.material.icons.outlined.Stop
import androidx.compose.material3.AssistChip
import androidx.compose.material3.Button
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.produceState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.graphics.Shadow
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.graphics.TransformOrigin
import androidx.compose.ui.graphics.drawscope.DrawScope
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.ui.layout.positionInRoot
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.IntOffset
import androidx.compose.ui.unit.dp
import androidx.core.content.ContextCompat
import androidx.lifecycle.viewmodel.compose.viewModel
import com.cognos.ui.components.CognosOrb
import com.cognos.ui.components.ErrorState
import com.cognos.ui.components.LoadingState
import com.cognos.ui.components.OrbPhase
import com.cognos.ui.components.TypingDots
import com.cognos.ui.theme.CognosColors
import com.cognos.ui.theme.CognosSpacing
import com.cognos.ui.theme.envelopeStep
import com.cognos.ui.theme.SeamlessMotion
import com.cognos.ui.theme.SmoothShape
import com.cognos.ui.theme.moteSeed
import com.cognos.ui.theme.rememberReducedMotion
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.withContext
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.launch
import java.io.File
import java.time.Instant
import java.time.LocalDate
import java.time.LocalDateTime
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.util.Locale

@Composable
internal fun AttachmentPreviewChip(
    attachment: PendingAttachment,
    onRemove: () -> Unit,
) {
    val isImage = remember(attachment.name) {
        attachment.name.substringAfterLast('.', "").lowercase() in setOf("jpg", "jpeg", "png", "webp", "heic", "heif")
    }
    val preview by produceState<androidx.compose.ui.graphics.ImageBitmap?>(
        initialValue = null,
        key1 = attachment.localPath,
        key2 = isImage,
    ) {
        val path = attachment.localPath
        value = if (isImage && !path.isNullOrBlank()) {
            withContext(Dispatchers.IO) {
                runCatching {
                    val options = android.graphics.BitmapFactory.Options().apply { inSampleSize = 4 }
                    android.graphics.BitmapFactory.decodeFile(path, options)?.asImageBitmap()
                }.getOrNull()
            }
        } else null
    }
    Row(
        modifier = Modifier
            .clip(RoundedCornerShape(14.dp))
            .background(MaterialTheme.colorScheme.surfaceContainerHigh)
            .border(0.5.dp, MaterialTheme.colorScheme.outlineVariant, RoundedCornerShape(14.dp))
            .padding(start = 6.dp, end = 2.dp, top = 6.dp, bottom = 6.dp)
            .semantics { contentDescription = "Attachment ${attachment.name}" },
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        if (preview != null) {
            Image(
                bitmap = preview!!,
                contentDescription = "Image preview: ${attachment.name}",
                contentScale = ContentScale.Crop,
                modifier = Modifier.size(44.dp).clip(RoundedCornerShape(10.dp)),
            )
        } else {
            Icon(
                Icons.Outlined.AttachFile,
                contentDescription = null,
                tint = MaterialTheme.colorScheme.primary,
                modifier = Modifier.padding(horizontal = 10.dp).size(20.dp),
            )
        }
        Text(
            attachment.name,
            style = MaterialTheme.typography.labelMedium,
            color = MaterialTheme.colorScheme.onSurface,
            maxLines = 1,
            overflow = androidx.compose.ui.text.style.TextOverflow.Ellipsis,
            modifier = Modifier.widthIn(max = 132.dp),
        )
        IconButton(onClick = onRemove, modifier = Modifier.size(40.dp)) {
            Icon(Icons.Outlined.Close, contentDescription = "Remove ${attachment.name}")
        }
    }
}

@Composable
internal fun RecordIndicator(seconds: Int, amplitude: Float) {
    val mm = seconds / 60
    val ss = seconds % 60
    Row(
        modifier = Modifier.fillMaxWidth().padding(horizontal = CognosSpacing.md, vertical = CognosSpacing.xs),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(CognosSpacing.md),
    ) {
        Box(
            modifier = Modifier.size(10.dp)
                .background(MaterialTheme.colorScheme.error, androidx.compose.foundation.shape.CircleShape)
                .semantics { contentDescription = "Recording" },
        )
        Canvas(modifier = Modifier.weight(1f).height(28.dp)) {
            val bars = 24
            val w = size.width
            val barW = w / bars
            for (i in 0 until bars) {
                val phase = ((i * 37) % 10) / 9f
                val hgt = (size.height * (0.25f + amplitude * 0.75f) * (0.5f + phase * 0.5f)).coerceAtLeast(4f)
                val x = i * barW + barW * 0.25f
                val y = (size.height - hgt) / 2f
                drawRoundRect(
                    color = Color(0xFFFF3B30),
                    topLeft = Offset(x, y),
                    size = androidx.compose.ui.geometry.Size(barW * 0.5f, hgt),
                    cornerRadius = androidx.compose.ui.geometry.CornerRadius(barW * 0.25f, barW * 0.25f),
                )
            }
        }
        Text(
            "%d:%02d".format(mm, ss),
            style = MaterialTheme.typography.labelLarge,
            color = MaterialTheme.colorScheme.onSurface,
            modifier = Modifier.semantics { contentDescription = "Recording time $mm minutes $ss seconds" },
        )
    }
}

/** Tray that grows inside the composer (animateContentSize on the parent). */
@Composable
internal fun TrayInline(
    onPickFile: () -> Unit,
    onTask: () -> Unit,
    onToday: () -> Unit,
    onNewChat: () -> Unit,
    onClose: () -> Unit,
    onCamera: () -> Unit = {},
    onFindFile: () -> Unit = {},
) {
    Column(
        modifier = Modifier.fillMaxWidth().padding(horizontal = CognosSpacing.md, vertical = CognosSpacing.sm),
        verticalArrangement = Arrangement.spacedBy(CognosSpacing.xs),
    ) {
        TrayRow("📎  File or photo", "Document, image, audio, PDF", onPickFile)
        TrayRow("📷  Camera", "Take a photo for cognos to see", onCamera)
        TrayRow("🔎  Find a past file", "Recall something you sent before", onFindFile)
        TrayRow("＋  One-sentence task", "“in 10 minutes ping me to …”", onTask)
        TrayRow("☀  Today", "Clock, signals, approvals", onToday)
        TrayRow("＋  New chat", "Fresh conversation", onNewChat)
        TextButtonCompat("Close", onClose)
    }
}

@Composable
private fun TextButtonCompat(label: String, onClick: () -> Unit) {
    Box(
        modifier = Modifier
            .clickable { onClick() }
            .padding(horizontal = CognosSpacing.md, vertical = CognosSpacing.sm)
            .semantics { contentDescription = label },
    ) {
        Text(label, style = MaterialTheme.typography.labelLarge, color = MaterialTheme.colorScheme.primary)
    }
}

@Composable
private fun TrayRow(title: String, subtitle: String, onClick: () -> Unit) {
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .combinedClickable(onClick = onClick)
            .padding(horizontal = CognosSpacing.lg, vertical = CognosSpacing.md)
            .semantics { contentDescription = "$title. $subtitle" },
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Column {
            Text(title, style = MaterialTheme.typography.titleSmall, color = MaterialTheme.colorScheme.onSurface)
            Text(subtitle, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
    }
}

/**
 * Release pass: "find a past file" — searches the same recall endpoint
 * the agent tool uses and offers candidates as tappable rows.
 */
@Composable
internal fun FindFileInline(
    onClose: () -> Unit,
    onPick: (com.cognos.data.api.BlockOption) -> Unit,
) {
    val ctx = LocalContext.current
    val scope = androidx.compose.runtime.rememberCoroutineScope()
    var query by remember { mutableStateOf("") }
    var candidates by remember { mutableStateOf<List<com.cognos.data.api.BlockOption>>(emptyList()) }
    var searched by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    Column(
        modifier = Modifier.fillMaxWidth().padding(horizontal = CognosSpacing.md, vertical = CognosSpacing.sm),
        verticalArrangement = Arrangement.spacedBy(CognosSpacing.xs),
    ) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text(
                "Find a past file",
                style = MaterialTheme.typography.titleSmall,
                color = MaterialTheme.colorScheme.onSurface,
                modifier = Modifier.weight(1f),
            )
            IconButton(onClick = onClose, modifier = Modifier.size(36.dp)) {
                Icon(Icons.Outlined.Close, contentDescription = "Close find file")
            }
        }
        Row(horizontalArrangement = Arrangement.spacedBy(CognosSpacing.sm), verticalAlignment = Alignment.CenterVertically) {
            OutlinedTextField(
                value = query,
                onValueChange = { query = it },
                placeholder = { Text("e.g. portfolio zip, March notes…") },
                singleLine = true,
                modifier = Modifier.weight(1f).semantics { contentDescription = "Search past files" },
            )
            Button(
                onClick = {
                    val q = query.trim()
                    if (q.isBlank()) return@Button
                    scope.launch {
                        runCatching {
                            (ctx.applicationContext as com.cognos.CognosApp).graph.api.recallFiles(q)
                        }.onSuccess { r ->
                            searched = true
                            error = null
                            candidates = r.blocks.flatMap { it.items.ifEmpty { it.options } }
                        }.onFailure { e ->
                            searched = true
                            error = e.message
                        }
                    }
                },
            ) { Text("Find") }
        }
        error?.let {
            Text("Search failed: $it", style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error)
        }
        if (searched && candidates.isEmpty() && error == null) {
            Text(
                "Nothing matched. Files cognos has never seen can't be found — attach it with 📎 instead.",
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
            )
        }
        candidates.forEach { opt ->
            Row(
                modifier = Modifier.fillMaxWidth()
                    .clickable { onPick(opt) }
                    .semantics { contentDescription = "Attach: ${opt.label}" }
                    .padding(vertical = CognosSpacing.xs),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Icon(Icons.Outlined.AttachFile, contentDescription = null,
                    tint = MaterialTheme.colorScheme.primary, modifier = Modifier.size(18.dp))
                Column(modifier = Modifier.weight(1f).padding(horizontal = CognosSpacing.sm)) {
                    Text(opt.label, style = MaterialTheme.typography.bodyMedium, maxLines = 1)
                    opt.preview?.takeIf { it.isNotBlank() }?.let {
                        Text(it, style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant, maxLines = 1)
                    }
                }
            }
        }
    }
}

/** Task composer that replaces the old modal sheet — grows inside the pill. */
@Composable
internal fun TaskInline(
    text: String,
    onText: (String) -> Unit,
    onClose: () -> Unit,
    onCreate: (String) -> Unit,
) {
    Column(modifier = Modifier.fillMaxWidth().padding(horizontal = CognosSpacing.md, vertical = CognosSpacing.sm)) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text(
                "One-sentence task",
                style = MaterialTheme.typography.titleSmall,
                color = MaterialTheme.colorScheme.onSurface,
                modifier = Modifier.weight(1f),
            )
            IconButton(onClick = onClose, modifier = Modifier.size(36.dp)) {
                Icon(Icons.Outlined.Close, contentDescription = "Close task composer")
            }
        }
        Text(
            "“remind me tomorrow at 9 to call Ali” · “when I plug in tonight, back up”",
            style = MaterialTheme.typography.bodySmall,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
        Spacer(Modifier.size(CognosSpacing.sm))
        Row(horizontalArrangement = Arrangement.spacedBy(CognosSpacing.sm)) {
            listOf("in 10 minutes ping me to ", "in 1 hours ping me to ", "tonight at 21:00 ping me to ", "tomorrow at 9 ping me to ").forEach { p ->
                AssistChip(
                    onClick = { onText(p + text.replace(Regex("^(in \\d+ minutes? ping me to |in 1 hours? ping me to |tonight at \\d+:\\d+ ping me to |tomorrow at \\d+ ping me to )"), "")) },
                    label = { Text(p.trim()) },
                    modifier = Modifier.semantics { contentDescription = "Preset: $p" },
                )
            }
        }
        Spacer(Modifier.size(CognosSpacing.sm))
        OutlinedTextField(
            value = text,
            onValueChange = onText,
            label = { Text("Task") },
            modifier = Modifier.fillMaxWidth(),
            minLines = 2,
            shape = SmoothShape(20f),
        )
        Spacer(Modifier.size(CognosSpacing.sm))
        Button(
            onClick = { onCreate(text) },
            enabled = text.isNotBlank(),
            modifier = Modifier.fillMaxWidth(),
            shape = SmoothShape(24f),
        ) {
            Icon(Icons.Outlined.Check, contentDescription = null)
            Spacer(Modifier.size(CognosSpacing.sm))
            Text("Create task")
        }
    }
}

