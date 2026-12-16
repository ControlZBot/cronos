package com.cognos.ui.components

import android.Manifest
import android.content.Context
import android.content.pm.PackageManager
import android.net.Uri
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.runtime.Composable
import androidx.compose.runtime.remember
import androidx.core.content.FileProvider
import java.io.File

/** One-photo capture helper (release pass): tap-time CAMERA permission,
 *  TakePicturePreview → cache JPEG. No continuous feed, no background
 *  capture — one tap, one photo, user-visible. */
class CameraCaptureLauncher(
    val launch: () -> Unit,
    val hasPermission: () -> Boolean,
) {
    companion object {
        fun hasCameraPermission(ctx: Context): Boolean =
            ctx.checkSelfPermission(Manifest.permission.CAMERA) == PackageManager.PERMISSION_GRANTED

        fun photoFile(ctx: Context): File {
            val dir = File(ctx.cacheDir, "camera").apply { mkdirs() }
            return File(dir, "photo-${System.currentTimeMillis()}.jpg")
        }

        fun uriFor(ctx: Context, file: File): Uri =
            FileProvider.getUriForFile(ctx, ctx.packageName + ".fileprovider", file)
    }
}

@Composable
fun rememberCameraCapture(
    onPhoto: (File) -> Unit,
    onDenied: () -> Unit = {},
): CameraCaptureLauncher {
    val ctx = androidx.compose.ui.platform.LocalContext.current
    val preview = rememberLauncherForActivityResult(ActivityResultContracts.TakePicturePreview()) { bmp ->
        if (bmp == null) {
            onDenied()
        } else {
            val file = CameraCaptureLauncher.photoFile(ctx)
            file.outputStream().use { out ->
                bmp.compress(android.graphics.Bitmap.CompressFormat.JPEG, 88, out)
            }
            onPhoto(file)
        }
    }
    val perm = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { granted ->
        if (granted) preview.launch(null) else onDenied()
    }
    return remember {
        CameraCaptureLauncher(
            launch = {
                if (CameraCaptureLauncher.hasCameraPermission(ctx)) preview.launch(null)
                else perm.launch(Manifest.permission.CAMERA)
            },
            hasPermission = { CameraCaptureLauncher.hasCameraPermission(ctx) },
        )
    }
}
