package com.cognos

import android.app.PendingIntent
import android.appwidget.AppWidgetManager
import android.appwidget.AppWidgetProvider
import android.content.Context
import android.content.Intent
import android.widget.RemoteViews

/**
 * Minimal home-screen widget (v3.7): "Ask cognos" and "Today" launch
 * actions only. Renders no private previews and fetches nothing —
 * taps open the existing PWA routes via AssistActivity / MainActivity.
 * Reliable fallback when the OEM ignores the default-assistant role.
 */
class CognosWidgetProvider : AppWidgetProvider() {

    override fun onUpdate(context: Context, manager: AppWidgetManager, ids: IntArray) {
        for (id in ids) {
            manager.updateAppWidget(id, buildViews(context))
        }
    }

    private fun buildViews(context: Context): RemoteViews {
        val views = RemoteViews(context.packageName, R.layout.widget_cognos)
        val askIntent = PendingIntent.getActivity(
            context, 10,
            Intent(context, AssistActivity::class.java).apply {
                action = Intent.ACTION_ASSIST
                addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
            },
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT
        )
        val todayIntent = PendingIntent.getActivity(
            context, 11,
            Intent(context, MainActivity::class.java).apply {
                action = Intent.ACTION_VIEW
                data = android.net.Uri.parse("cognos://today")
                addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_SINGLE_TOP)
            },
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT
        )
        views.setOnClickPendingIntent(R.id.widget_ask, askIntent)
        views.setOnClickPendingIntent(R.id.widget_today, todayIntent)
        return views
    }
}
