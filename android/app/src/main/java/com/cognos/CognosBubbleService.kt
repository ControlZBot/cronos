package com.cognos

import android.app.Service
import android.content.Context
import android.content.Intent
import android.graphics.Color
import android.graphics.PixelFormat
import android.os.Build
import android.os.IBinder
import android.provider.Settings
import android.view.Gravity
import android.view.MotionEvent
import android.view.View
import android.view.WindowManager
import android.widget.TextView
import kotlin.math.abs

/**
 * Optional floating assist bubble (v4, opt-in ONLY).
 *
 * Requires SYSTEM_ALERT_WINDOW (user-granted in Settings → Display over
 * other apps) AND the "assist_bubble" pref (default OFF). A visible
 * overlay window is also the Android 15+ exemption that lets the bubble
 * open the assist session. Drag to move; tap to open the full app's
 * assist route (the session UI is power-button/gesture territory — the
 * bubble routes to AssistActivity → PWA, honestly labelled).
 *
 * No other app content is read. Remove the permission at any time in
 * system settings; the service stops itself when the grant is revoked.
 */
class CognosBubbleService : Service() {

    private var windowManager: WindowManager? = null
    private var bubbleView: View? = null

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onCreate() {
        super.onCreate()
        if (!bubbleEnabled(this) || !Settings.canDrawOverlays(this)) {
            stopSelf()
            return
        }
        windowManager = getSystemService(Context.WINDOW_SERVICE) as WindowManager
        val ctx = this
        val bubble = TextView(ctx).apply {
            text = "c"
            textSize = 20f
            setTextColor(Color.BLACK)
            gravity = Gravity.CENTER
            typeface = android.graphics.Typeface.DEFAULT_BOLD
            setBackgroundColor(Color.parseColor("#FFB000"))
            elevation = 8f
        }
        val size = dp(52)
        bubble.layoutParams = WindowManager.LayoutParams(
            size, size,
            if (Build.VERSION.SDK_INT >= 26) WindowManager.LayoutParams.TYPE_APPLICATION_OVERLAY
            else @Suppress("DEPRECATION") WindowManager.LayoutParams.TYPE_PHONE,
            WindowManager.LayoutParams.FLAG_NOT_FOCUSABLE,
            PixelFormat.TRANSLUCENT
        ).apply {
            gravity = Gravity.TOP or Gravity.START
            x = dp(16); y = dp(180)
        }
        var downX = 0; var downY = 0; var startX = 0; var startY = 0; var moved = false
        bubble.setOnTouchListener { _, ev ->
            val p = bubble.layoutParams as WindowManager.LayoutParams
            when (ev.action) {
                MotionEvent.ACTION_DOWN -> {
                    downX = ev.rawX.toInt(); downY = ev.rawY.toInt()
                    startX = p.x; startY = p.y; moved = false
                    true
                }
                MotionEvent.ACTION_MOVE -> {
                    val dx = ev.rawX.toInt() - downX
                    val dy = ev.rawY.toInt() - downY
                    if (abs(dx) > dp(6) || abs(dy) > dp(6)) moved = true
                    p.x = startX + dx; p.y = startY + dy
                    windowManager?.updateViewLayout(bubble, p)
                    true
                }
                MotionEvent.ACTION_UP -> {
                    if (!moved) openAssist()
                    true
                }
                else -> false
            }
        }
        bubbleView = bubble
        try {
            windowManager?.addView(bubble, bubble.layoutParams)
        } catch (_: Exception) {
            stopSelf()
        }
    }

    private fun openAssist() {
        val intent = Intent(this, AssistActivity::class.java).apply {
            action = Intent.ACTION_ASSIST
            addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        }
        try {
            startActivity(intent)
            CognosService.recordAssistTest(this, "bubble_opened")
        } catch (_: Exception) {
            CognosService.recordAssistTest(this, "bubble_failed")
        }
    }

    override fun onDestroy() {
        bubbleView?.let { try { windowManager?.removeView(it) } catch (_: Exception) {} }
        bubbleView = null
        super.onDestroy()
    }

    private fun dp(v: Int): Int = (v * resources.displayMetrics.density).toInt()

    companion object {
        fun bubbleEnabled(context: Context): Boolean {
            return try {
                context.getSharedPreferences("cognos", Context.MODE_PRIVATE)
                    .getBoolean("assist_bubble", false)
            } catch (_: Exception) { false }
        }

        fun setBubbleEnabled(context: Context, enabled: Boolean) {
            context.getSharedPreferences("cognos", Context.MODE_PRIVATE)
                .edit().putBoolean("assist_bubble", enabled).apply()
            if (enabled && Settings.canDrawOverlays(context)) {
                context.startService(Intent(context, CognosBubbleService::class.java))
            } else {
                context.stopService(Intent(context, CognosBubbleService::class.java))
            }
        }
    }
}
