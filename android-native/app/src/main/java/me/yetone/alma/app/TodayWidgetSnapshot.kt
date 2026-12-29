package me.yetone.alma.app

import android.appwidget.AppWidgetManager
import android.content.ComponentName
import android.content.Context
import me.yetone.alma.agents.Board
import me.yetone.alma.agents.BoardCard
import me.yetone.alma.agents.todayCards
import me.yetone.alma.agents.todayColorIndex
import me.yetone.alma.agents.todayDate
import me.yetone.alma.agents.TodayBoardMaxRows
import me.yetone.alma.support.JsonValue
import me.yetone.alma.support.Platform

/** Minimal, read-only data for the home-screen widget. It never stores a
 * pairing token or a body. Tapping the widget opens the app, which owns edits. */
internal object TodayWidgetSnapshot {
    private const val PREFS = "today_widget"
    private const val KEY = "snapshot"

    data class Item(val title: String, val color: Int)
    data class Data(
        val computer: String,
        val boardId: String,
        val boardName: String,
        val date: String,
        val total: Int,
        val items: List<Item>,
    )

    fun save(board: Board, cards: List<BoardCard>, computer: String?) {
        val context = context() ?: return
        if (!board.supportsPlanning) {
            clear(context)
            return
        }
        val date = todayDate()
        val tasks = todayCards(board, cards, date)
        val data = JsonValue.of(
            "computer" to (computer ?: "local"),
            "boardId" to board.id,
            "boardName" to board.name,
            "date" to date,
            "total" to tasks.size,
            "items" to tasks.take(TodayBoardMaxRows).map {
                mapOf("title" to it.title, "color" to todayColorIndex(it))
            },
        )
        context.getSharedPreferences(PREFS, Context.MODE_PRIVATE).edit().putString(KEY, data.text).apply()
        AlmaTodayWidgetProvider.updateAll(context)
    }

    fun clear() {
        context()?.let(::clear)
    }

    private fun clear(context: Context) {
        context.getSharedPreferences(PREFS, Context.MODE_PRIVATE).edit().remove(KEY).apply()
        AlmaTodayWidgetProvider.updateAll(context)
    }

    fun read(context: Context): Data? {
        val j = context.getSharedPreferences(PREFS, Context.MODE_PRIVATE).getString(KEY, null)
            ?.let(JsonValue::parse) ?: return null
        val boardId = j["boardId"]?.string?.takeIf { it.isNotEmpty() } ?: return null
        val date = j["date"]?.string ?: return null
        if (date != todayDate()) return null
        val items = j["items"]?.array.orEmpty().mapNotNull { item ->
            val title = item["title"]?.string ?: return@mapNotNull null
            Item(title, (item["color"]?.int ?: 0).coerceIn(0, 4))
        }
        return Data(
            computer = j["computer"]?.string ?: "local",
            boardId = boardId,
            boardName = j["boardName"]?.string ?: "",
            date = j["date"]?.string ?: "",
            total = (j["total"]?.int ?: items.size).coerceAtLeast(items.size),
            items = items,
        )
    }

    private fun context(): Context? = runCatching { Platform.context }.getOrNull()
}
