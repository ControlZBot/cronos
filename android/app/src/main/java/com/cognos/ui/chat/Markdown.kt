package com.cognos.ui.chat

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.size
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.ContentCopy
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.ui.Alignment
import androidx.compose.ui.platform.LocalClipboardManager
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.unit.dp
import com.cognos.ui.components.ContentCard
import com.cognos.ui.theme.CognosSpacing

/**
 * Streaming-safe block Markdown (plan Stage 5): parse stable blocks only.
 * While streaming, callers render plain text (see [ChatMessageBubble]); on
 * completion this renders headings, lists, quotes, inline emphasis/code,
 * links (as styled text) and fenced code with selectable content.
 */
sealed interface MdBlock {
    data class Paragraph(val text: String) : MdBlock
    data class Heading(val level: Int, val text: String) : MdBlock
    data class Code(val text: String, val lang: String?) : MdBlock
    data class Table(val headers: List<String>, val rows: List<List<String>>) : MdBlock
    data class BulletList(val items: List<String>) : MdBlock
    data class NumberedList(val items: List<String>) : MdBlock
    data class Quote(val text: String) : MdBlock
    data class Rule(val unused: Int = 0) : MdBlock
}

fun parseMarkdown(source: String): List<MdBlock> {
    val lines = source.replace("\r\n", "\n").split("\n")
    val blocks = mutableListOf<MdBlock>()
    var i = 0
    val para = StringBuilder()

    fun flushPara() {
        if (para.isNotBlank()) {
            blocks += MdBlock.Paragraph(para.toString().trim())
            para.clear()
        }
    }

    while (i < lines.size) {
        val line = lines[i]
        val trimmed = line.trim()
        when {
            trimmed.contains("|") && i + 1 < lines.size && isTableSeparator(lines[i + 1].trim()) -> {
                flushPara()
                val headers = splitTableCells(trimmed)
                i += 2 // skip header and separator
                val rows = mutableListOf<List<String>>()
                while (i < lines.size && lines[i].trim().contains("|")) {
                    val row = splitTableCells(lines[i].trim())
                    if (row.isNotEmpty()) rows += row
                    i++
                }
                blocks += MdBlock.Table(headers, rows)
            }
            trimmed.startsWith("```") -> {
                flushPara()
                val lang = trimmed.removePrefix("```").trim().ifBlank { null }
                val code = StringBuilder()
                i++
                while (i < lines.size && !lines[i].trim().startsWith("```")) {
                    code.appendLine(lines[i])
                    i++
                }
                i++ // skip closing fence (or EOF)
                blocks += MdBlock.Code(code.toString().trimEnd('\n'), lang)
            }
            trimmed.startsWith("### ") -> { flushPara(); blocks += MdBlock.Heading(3, trimmed.removePrefix("### ")); i++ }
            trimmed.startsWith("## ") -> { flushPara(); blocks += MdBlock.Heading(2, trimmed.removePrefix("## ")); i++ }
            trimmed.startsWith("# ") -> { flushPara(); blocks += MdBlock.Heading(1, trimmed.removePrefix("# ")); i++ }
            trimmed == "---" || trimmed == "***" -> { flushPara(); blocks += MdBlock.Rule(); i++ }
            trimmed.startsWith("> ") -> {
                flushPara()
                val quote = StringBuilder()
                while (i < lines.size && lines[i].trim().startsWith(">")) {
                    quote.append(lines[i].trim().removePrefix(">").trim()).append("\n")
                    i++
                }
                blocks += MdBlock.Quote(quote.toString().trim())
            }
            isBullet(trimmed) -> {
                flushPara()
                val items = mutableListOf<String>()
                while (i < lines.size && isBullet(lines[i].trim())) {
                    items += lines[i].trim().drop(2).trim()
                    i++
                }
                blocks += MdBlock.BulletList(items)
            }
            isNumbered(trimmed) -> {
                flushPara()
                val items = mutableListOf<String>()
                while (i < lines.size && isNumbered(lines[i].trim())) {
                    val t = lines[i].trim()
                    val dot = t.indexOf('.')
                    items += if (dot >= 0) t.substring(dot + 1).trim() else t
                    i++
                }
                blocks += MdBlock.NumberedList(items)
            }
            trimmed.isEmpty() -> { flushPara(); i++ }
            else -> { para.append(trimmed).append(" "); i++ }
        }
    }
    flushPara()
    return blocks
}

private fun splitTableCells(line: String): List<String> =
    line.trim().removePrefix("|").removeSuffix("|").split("|").map { it.trim() }

private fun isTableSeparator(line: String): Boolean {
    val cells = splitTableCells(line)
    return cells.size >= 2 && cells.all { it.matches(Regex(":?-{3,}:?")) }
}

private fun isBullet(t: String) = t.startsWith("- ") || t.startsWith("* ") || t.startsWith("• ")
private fun isNumbered(t: String): Boolean {
    val dot = t.indexOf('.')
    if (dot <= 0) return false
    return t.take(dot).all { it.isDigit() } && dot + 1 < t.length && t[dot + 1] == ' '
}

/** Inline emphasis/code/link styling for a single text run. */
fun inlineAnnotated(raw: String): AnnotatedString = buildAnnotatedString {
    var i = 0
    while (i < raw.length) {
        when {
            raw.startsWith("**", i) -> {
                val end = raw.indexOf("**", i + 2)
                if (end > i + 2) {
                    withStyle(SpanStyle(fontWeight = FontWeight.Bold)) { append(raw.substring(i + 2, end)) }
                    i = end + 2
                } else { append(raw[i]); i++ }
            }
            raw[i] == '*' -> {
                val end = raw.indexOf('*', i + 1)
                if (end > i + 1) {
                    withStyle(SpanStyle(fontStyle = androidx.compose.ui.text.font.FontStyle.Italic)) {
                        append(raw.substring(i + 1, end))
                    }
                    i = end + 1
                } else { append(raw[i]); i++ }
            }
            raw[i] == '`' -> {
                val end = raw.indexOf('`', i + 1)
                if (end > i + 1) {
                    withStyle(SpanStyle(fontFamily = FontFamily.Monospace)) { append(raw.substring(i + 1, end)) }
                    i = end + 1
                } else { append(raw[i]); i++ }
            }
            raw[i] == '[' -> {
                val close = raw.indexOf("](", i)
                val paren = if (close >= 0) raw.indexOf(')', close) else -1
                if (close > i && paren > close) {
                    withStyle(
                        SpanStyle(
                            color = androidx.compose.ui.graphics.Color(0xFF5AC8FA),
                            textDecoration = TextDecoration.Underline,
                        )
                    ) { append(raw.substring(i + 1, close)) }
                    i = paren + 1
                } else { append(raw[i]); i++ }
            }
            else -> { append(raw[i]); i++ }
        }
    }
}

@Composable
private fun MarkdownTableRow(
    cells: List<String>,
    columnCount: Int,
    header: Boolean,
) {
    Row(
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(0.dp),
    ) {
        repeat(columnCount) { index ->
            val cell = cells.getOrNull(index).orEmpty()
            Text(
                inlineAnnotated(cell),
                style = if (header) {
                    MaterialTheme.typography.labelLarge.copy(fontWeight = FontWeight.SemiBold)
                } else {
                    MaterialTheme.typography.bodySmall
                },
                color = if (header) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.onSurface,
                modifier = Modifier.width(144.dp).padding(horizontal = 10.dp, vertical = 9.dp),
            )
        }
    }
}

@Composable
fun MarkdownText(source: String, modifier: Modifier = Modifier) {
    val blocks = parseMarkdown(source)
    val clipboard = LocalClipboardManager.current
    Column(modifier = modifier.fillMaxWidth()) {
        blocks.forEach { block ->
            when (block) {
                is MdBlock.Paragraph -> Text(
                    inlineAnnotated(block.text),
                    style = MaterialTheme.typography.bodyLarge,
                    modifier = Modifier.padding(bottom = CognosSpacing.sm),
                )
                is MdBlock.Heading -> Text(
                    inlineAnnotated(block.text),
                    style = when (block.level) {
                        1 -> MaterialTheme.typography.headlineSmall
                        2 -> MaterialTheme.typography.titleLarge
                        else -> MaterialTheme.typography.titleMedium
                    },
                    modifier = Modifier.padding(top = CognosSpacing.sm, bottom = CognosSpacing.xs),
                )
                is MdBlock.Code -> Surface(
                    shape = androidx.compose.foundation.shape.RoundedCornerShape(14.dp),
                    color = MaterialTheme.colorScheme.surfaceContainerLowest,
                    border = BorderStroke(0.5.dp, MaterialTheme.colorScheme.outlineVariant),
                    modifier = Modifier.fillMaxWidth().padding(bottom = CognosSpacing.sm),
                ) {
                    Column(modifier = Modifier.fillMaxWidth()) {
                        Row(
                            modifier = Modifier.fillMaxWidth().padding(start = CognosSpacing.md, end = CognosSpacing.xs),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Text(
                                block.lang?.uppercase() ?: "CODE",
                                style = MaterialTheme.typography.labelSmall,
                                color = MaterialTheme.colorScheme.primary,
                                modifier = Modifier.weight(1f),
                            )
                            IconButton(
                                onClick = { clipboard.setText(AnnotatedString(block.text)) },
                            ) {
                                Icon(Icons.Outlined.ContentCopy, contentDescription = "Copy code")
                            }
                        }
                        SelectionContainer {
                            Text(
                                block.text,
                                style = MaterialTheme.typography.bodySmall.copy(fontFamily = FontFamily.Monospace),
                                modifier = Modifier.fillMaxWidth().padding(
                                    start = CognosSpacing.md,
                                    end = CognosSpacing.md,
                                    bottom = CognosSpacing.md,
                                ),
                            )
                        }
                    }
                }
                is MdBlock.BulletList -> Column(modifier = Modifier.padding(bottom = CognosSpacing.sm)) {
                    block.items.forEach { item ->
                        Text("•  " + item, style = MaterialTheme.typography.bodyLarge,
                            modifier = Modifier.padding(start = CognosSpacing.md, bottom = CognosSpacing.xs))
                    }
                }
                is MdBlock.NumberedList -> Column(modifier = Modifier.padding(bottom = CognosSpacing.sm)) {
                    block.items.forEachIndexed { idx, item ->
                        Text("${idx + 1}.  $item", style = MaterialTheme.typography.bodyLarge,
                            modifier = Modifier.padding(start = CognosSpacing.md, bottom = CognosSpacing.xs))
                    }
                }
                is MdBlock.Quote -> Text(
                    inlineAnnotated(block.text),
                    style = MaterialTheme.typography.bodyLarge.copy(
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    ),
                    modifier = Modifier.padding(start = CognosSpacing.md, bottom = CognosSpacing.sm),
                )
                is MdBlock.Table -> {
                    val columnCount = maxOf(
                        block.headers.size,
                        block.rows.maxOfOrNull { it.size } ?: 0,
                    )
                    ContentCard(modifier = Modifier.fillMaxWidth()) {
                        Column(
                            modifier = Modifier.horizontalScroll(rememberScrollState()),
                            verticalArrangement = Arrangement.spacedBy(2.dp),
                        ) {
                            MarkdownTableRow(block.headers, columnCount, header = true)
                            block.rows.forEachIndexed { index, cells ->
                                Box(
                                    Modifier
                                        .width(144.dp * columnCount)
                                        .height(0.5.dp)
                                        .background(MaterialTheme.colorScheme.outlineVariant.copy(alpha = 0.7f)),
                                )
                                MarkdownTableRow(cells, columnCount, header = false)
                            }
                        }
                    }
                }
                is MdBlock.Rule -> Text(
                    "— — —",
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.outline,
                    modifier = Modifier.padding(vertical = CognosSpacing.sm),
                )
            }
        }
    }
}
