package me.yetone.alma.app

import android.app.PendingIntent
import android.appwidget.AppWidgetManager
import android.appwidget.AppWidgetProvider
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.view.View
import android.widget.RemoteViews
import me.yetone.alma.R

/** Read-only Today widget. All writes happen after the app opens the board. */
class AlmaTodayWidgetProvider : AppWidgetProvider() {
    override fun onUpdate(context: Context, manager: AppWidgetManager, ids: IntArray) {
        ids.forEach { manager.updateAppWidget(it, buildRemoteViews(context)) }
    }

    companion object {
        private const val REQ_BASE = 7_100
        private const val ROWS = 7
        private val COLORS = intArrayOf(0xFF90B9A7.toInt(), 0xFF31B7EE.toInt(), 0xFF9CCD64.toInt(), 0xFF606AC4.toInt(), 0xFF2F9FAA.toInt())

        fun updateAll(context: Context) {
            val manager = AppWidgetManager.getInstance(context)
            val component = ComponentName(context, AlmaTodayWidgetProvider::class.java)
            manager.getAppWidgetIds(component).forEach { manager.updateAppWidget(it, buildRemoteViews(context)) }
        }

        private fun boardIntent(context: Context, boardId: String): PendingIntent =
            PendingIntent.getActivity(
                context,
                REQ_BASE + (boardId.hashCode() and 0x7FFF),
                Intent(Intent.ACTION_VIEW, Uri.parse(AlmaWidgetRoute.board(boardId, TodayWidgetSnapshot.read(context)?.computer)), context, AlmaActivity::class.java)
                    .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_CLEAR_TOP),
                PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
            )

        private fun agentsIntent(context: Context): PendingIntent =
            PendingIntent.getActivity(
                context,
                REQ_BASE,
                Intent(Intent.ACTION_VIEW, Uri.parse(AlmaWidgetRoute.uriFor(PendingShortcut.Action.Agents)), context, AlmaActivity::class.java)
                    .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_CLEAR_TOP),
                PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
            )

        private fun buildRemoteViews(context: Context): RemoteViews {
            val views = RemoteViews(context.packageName, R.layout.widget_today)
            val data = TodayWidgetSnapshot.read(context)
            views.setTextViewText(R.id.today_title, context.getString(R.string.widget_today_title))
            views.setTextViewText(R.id.today_board_name, data?.boardName.orEmpty())
            views.setOnClickPendingIntent(R.id.today_root, data?.let { boardIntent(context, it.boardId) } ?: agentsIntent(context))
            for (i in 0 until ROWS) {
                val row = data?.items?.getOrNull(i)
                views.setViewVisibility(rowId(i), if (row == null) View.GONE else View.VISIBLE)
                if (row != null) {
                    views.setTextViewText(titleId(i), row.title)
                    views.setInt(dotId(i), "setBackgroundColor", COLORS[row.color.coerceIn(0, COLORS.lastIndex)])
                }
            }
            val count = data?.total ?: 0
            val shown = data?.items?.size ?: 0
            when {
                count > shown -> {
                    views.setViewVisibility(R.id.today_more, View.VISIBLE)
                    views.setTextViewText(R.id.today_more, context.getString(R.string.widget_today_more, count - shown))
                }
                count == 0 -> {
                    views.setViewVisibility(R.id.today_more, View.VISIBLE)
                    views.setTextViewText(R.id.today_more, context.getString(R.string.widget_today_empty))
                }
                else -> views.setViewVisibility(R.id.today_more, View.GONE)
            }
            return views
        }

        private fun rowId(i: Int): Int = when (i) {
            0 -> R.id.today_row_0; 1 -> R.id.today_row_1; 2 -> R.id.today_row_2; 3 -> R.id.today_row_3
            4 -> R.id.today_row_4; 5 -> R.id.today_row_5; else -> R.id.today_row_6
        }
        private fun titleId(i: Int): Int = when (i) {
            0 -> R.id.today_task_0; 1 -> R.id.today_task_1; 2 -> R.id.today_task_2; 3 -> R.id.today_task_3
            4 -> R.id.today_task_4; 5 -> R.id.today_task_5; else -> R.id.today_task_6
        }
        private fun dotId(i: Int): Int = when (i) {
            0 -> R.id.today_dot_0; 1 -> R.id.today_dot_1; 2 -> R.id.today_dot_2; 3 -> R.id.today_dot_3
            4 -> R.id.today_dot_4; 5 -> R.id.today_dot_5; else -> R.id.today_dot_6
        }
    }
}
