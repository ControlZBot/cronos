package com.cognos.ui.chat

import androidx.compose.animation.animateContentSize
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.ui.layout.positionInRoot
import androidx.compose.ui.unit.IntSize
import androidx.compose.ui.unit.dp
import com.cognos.ui.components.GlassStrength
import com.cognos.ui.components.glass
import com.cognos.ui.theme.CognosSpacing
import com.cognos.ui.theme.SeamlessMotion

/** Shared capsule frame; the caller owns the composer controls and state. */
@Composable
internal fun ChatComposerFrame(
    modifier: Modifier = Modifier,
    onBoundsChanged: (Rect) -> Unit,
    content: @Composable ColumnScope.() -> Unit,
) {
    Box(
        modifier = modifier
            .fillMaxWidth()
            .onGloballyPositioned { coords ->
                val position = coords.positionInRoot()
                onBoundsChanged(Rect(
                    position.x,
                    position.y,
                    position.x + coords.size.width,
                    position.y + coords.size.height,
                ))
            }
            .glass(RoundedCornerShape(28.dp), GlassStrength.Panel),
    ) {
        Column(
            modifier = Modifier
                .padding(CognosSpacing.xs)
                .animateContentSize(SeamlessMotion.morph<IntSize>()),
            content = content,
        )
    }
}
