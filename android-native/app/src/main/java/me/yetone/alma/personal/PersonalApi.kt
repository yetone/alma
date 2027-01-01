// What the personal pages read from the computer: its scheduled jobs
// (/api/cron) as routines, its memories (/api/memories) as "About you",
// and its personal agent (/api/personal): which thread is the main
// conversation, the rules background runs follow, the budget, every
// background run and the requests waiting for the user's OK.
// Port of Personal/PersonalAPI.swift and Personal/PersonalAgentAPI.swift.

package me.yetone.alma.personal

import me.yetone.alma.networking.AlmaApi
import me.yetone.alma.support.Iso
import me.yetone.alma.support.JsonValue
import java.time.Instant

data class Routine(
    val id: String,
    val name: String,
    val kind: Kind,
    /** A cron expression, an ISO date or an interval like "30m". */
    val schedule: String,
    val enabled: Boolean,
    val prompt: String,
    val timezone: String?,
    val lastRunAt: Instant?,
    val lastRunResult: String?,
    val runCount: Int,
    val model: String? = null,
    val reasoningEffort: String? = null,
    /** A conversation's loop (/loop) rather than a cron routine: stopped and
     *  restarted through /api/threads/:id/loop. */
    val loop: ThreadLoop? = null,
    /** Alma's own "Check in" routine for the main conversation. */
    val checkIn: Boolean = false,
    /** The bot it wakes (payload.botId); null for the default Alma agent. */
    val botId: String? = null,
    /** A bound chat it posts to (payload.deliverTo / deliveryPlatform);
     *  null: the bot's 1:1 chat. */
    val deliverTo: String? = null,
    val deliveryPlatform: String? = null,
) {
    enum class Kind { At, Every, Cron }

    companion object {
        fun from(j: JsonValue): Routine? {
            val id = j["id"]?.string ?: return null
            return Routine(
                id = id,
                name = j["name"]?.string ?: "Routine",
                kind = when (j["scheduleType"]?.string) { "at" -> Kind.At; "every" -> Kind.Every; else -> Kind.Cron },
                schedule = j["schedule"]?.string ?: "",
                enabled = j["enabled"]?.bool ?: false,
                prompt = j["payload"]?.get("agentTurn")?.string ?: j["payload"]?.get("systemEvent")?.string ?: "",
                timezone = j["payload"]?.get("timezone")?.string,
                lastRunAt = Iso.parse(j["lastRunAt"]?.string),
                lastRunResult = j["lastRunResult"]?.string,
                runCount = j["runCount"]?.int ?: 0,
                model = j["payload"]?.get("model")?.string?.takeIf { it.isNotBlank() },
                reasoningEffort = j["payload"]?.get("reasoningEffort")?.string?.takeIf { it.isNotBlank() },
                checkIn = j["payload"]?.get("personalCheckIn")?.bool ?: false,
                botId = j["payload"]?.get("botId")?.string?.takeIf { it.isNotBlank() },
                deliverTo = j["payload"]?.get("deliverTo")?.string?.takeIf { it.isNotBlank() },
                deliveryPlatform = j["payload"]?.get("deliveryPlatform")?.string?.takeIf { it.isNotBlank() },
            )
        }
    }
}

data class RoutineRun(val id: String, val startedAt: Instant?, val completedAt: Instant?, val result: String?, val error: String?) {
    companion object {
        fun from(j: JsonValue): RoutineRun? {
            val id = j["id"]?.string ?: return null
            // Delivery receipts ride in `error`; only a failed one is a failure.
            val raw = j["error"]?.string
            val skipped = raw?.startsWith("[Delivery Skipped]") == true
            return RoutineRun(
                id, Iso.parse(j["startedAt"]?.string), Iso.parse(j["completedAt"]?.string),
                if (skipped) "Nothing to say" else j["result"]?.string,
                if (skipped || raw?.startsWith("[Delivery Success]") == true) null else raw,
            )
        }
    }
}

data class Memory(
    val id: String,
    val content: String,
    val tags: List<String>,
    val source: String?,
    val permanent: Boolean,
    val accessCount: Int,
    val createdAt: Instant?,
    val updatedAt: Instant?,
) {
    companion object {
        fun from(j: JsonValue): Memory? {
            val id = j["id"]?.string ?: return null
            val content = j["content"]?.string ?: return null
            val meta = j["metadata"]
            return Memory(
                id, content,
                tags = meta?.get("tags")?.array?.mapNotNull { it.string } ?: emptyList(),
                source = meta?.get("source")?.string,
                permanent = meta?.get("durability")?.string == "permanent",
                accessCount = meta?.get("accessCount")?.int ?: 0,
                createdAt = Iso.parse(j["createdAt"]?.string),
                updatedAt = Iso.parse(j["updatedAt"]?.string),
            )
        }
    }
}

data class MemorySleep(val sleeping: Boolean, val nextRun: Instant?, val lastRunAt: Instant?) {
    companion object {
        fun from(j: JsonValue?) = MemorySleep(
            sleeping = j?.get("sleeping")?.bool ?: false,
            nextRun = Iso.parse(j?.get("nextRunDate")?.string),
            lastRunAt = Iso.parse(j?.get("lastRun")?.get("completedAt")?.string ?: j?.get("lastRun")?.get("startedAt")?.string),
        )
    }
}

data class PersonalRules(
    val reportResults: Boolean,
    val proactive: Boolean,
    val permissions: Map<String, Mode>,
    val dailyBudgetUsd: Double?,
    val routeEmail: Boolean,
    val routeTelegram: Boolean,
    val routeNotifications: Boolean,
    val mutedApps: List<String>,
    val autoHandle: Boolean,
    /** She starts a new chat by herself when the topic has changed. */
    val newTopics: Boolean = false,
) {
    enum class Mode(val raw: String) { Allow("allow"), Ask("ask"), Never("never") }

    companion object {
        val categories = listOf("web", "browser", "files", "send", "spend")

        fun from(j: JsonValue?): PersonalRules {
            val p = categories.associateWith { c ->
                Mode.entries.firstOrNull { it.raw == j?.get("permissions")?.get(c)?.string }
                    ?: if (c == "send" || c == "spend") Mode.Ask else Mode.Allow
            }
            return PersonalRules(
                reportResults = j?.get("reportResults")?.bool ?: true,
                proactive = j?.get("proactive")?.bool ?: true,
                permissions = p,
                dailyBudgetUsd = j?.get("dailyBudgetUsd")?.double,
                routeEmail = j?.get("routing")?.get("email")?.bool ?: false,
                routeTelegram = j?.get("routing")?.get("telegram")?.bool ?: true,
                routeNotifications = j?.get("routing")?.get("notifications")?.bool ?: false,
                mutedApps = j?.get("routing")?.get("mutedApps")?.array.orEmpty().mapNotNull { it.string },
                autoHandle = j?.get("routing")?.get("autoHandle")?.bool ?: true,
                newTopics = j?.get("newTopics")?.bool ?: false,
            )
        }

        fun label(category: String) = when (category) {
            "web" -> "Search and read the web"
            "browser" -> "Use the browser"
            "files" -> "Change files and run commands"
            "send" -> "Send messages as you"
            "spend" -> "Buy, pay or book"
            else -> category
        }

        fun hint(category: String) = when (category) {
            "web" -> "Web search, fetching pages"
            "browser" -> "Clicking and typing on pages"
            "files" -> "Writing files, shell commands"
            "send" -> "Email, chat, posts"
            "spend" -> "Orders, payments, reservations"
            else -> ""
        }
    }
}

data class PersonalOverview(
    val threadId: String?,
    val rules: PersonalRules,
    val spentUsd: Double,
    val budgetUsd: Double?,
    val overBudget: Boolean,
    val running: Int,
    val pendingApprovals: Int,
    /** Desktop notification routing: off, ok, needs_access, dbus_unavailable, unsupported or error. */
    val notificationStatus: String?,
    /** Desktop OS running the notification watcher: "darwin" or "linux". */
    val notificationPlatform: String? = null,
) {
    companion object {
        fun from(j: JsonValue?) = PersonalOverview(
            threadId = j?.get("threadId")?.string,
            rules = PersonalRules.from(j?.get("settings")),
            spentUsd = j?.get("today")?.get("spentUsd")?.double ?: 0.0,
            budgetUsd = j?.get("today")?.get("budgetUsd")?.double,
            overBudget = j?.get("today")?.get("over")?.bool ?: false,
            running = j?.get("running")?.int ?: 0,
            pendingApprovals = j?.get("pendingApprovals")?.int ?: 0,
            notificationStatus = j?.get("notifications")?.get("status")?.string,
            notificationPlatform = j?.get("notifications")?.get("platform")?.string,
        )
    }
}

data class BackgroundRun(
    val id: String,
    val kind: String,
    val title: String,
    val status: Status,
    val threadId: String?,
    val startedAt: Instant?,
    val summary: String?,
    val error: String?,
    val costUsd: Double,
    /** While it runs: the latest milestone it reported, else its latest step. */
    val progress: String? = null,
    val stopped: Boolean = false,
) {
    enum class Status { Running, Waiting, Done, Failed, Skipped }

    val kindLabel: String
        get() = when (kind) {
            "dispatch" -> "Dispatched"
            "inbound" -> "Message"
            else -> "Routine"
        }

    val statusLabel: String
        get() = if (stopped) "Stopped" else when (status) {
            Status.Running -> "Running"
            Status.Waiting -> "Waiting for you"
            Status.Done -> "Done"
            Status.Failed -> "Failed"
            Status.Skipped -> "Skipped"
        }

    companion object {
        fun from(j: JsonValue): BackgroundRun? {
            val id = j["id"]?.string ?: return null
            val status = Status.entries.firstOrNull { it.name.lowercase() == j["status"]?.string } ?: Status.Done
            val error = j["error"]?.string
            val stopped = j["stopped"]?.bool == true || (status == Status.Failed && error == "Stopped" && j["reportSkipReason"]?.string == "suppressed")
            return BackgroundRun(
                id = id,
                kind = j["kind"]?.string ?: "routine",
                title = j["title"]?.string ?: "Background run",
                status = status,
                threadId = j["threadId"]?.string,
                startedAt = Iso.parse(j["startedAt"]?.string),
                summary = j["summary"]?.string,
                error = error,
                costUsd = j["costUsd"]?.double ?: 0.0,
                progress = j["milestone"]?.string ?: j["lastStep"]?.string,
                stopped = stopped,
            )
        }
    }
}

/**
 * A herdr chat the personal agent handed coding work to and follows until
 * it is over (`herdrChats` beside the runs). It is listed while it works,
 * long before a follow-up run reports on it.
 */
data class FollowedHerdrChat(
    val paneId: String,
    val workspace: String,
    val agent: String,
    /** Its latest turn once named, else its terminal title. */
    val title: String?,
    /** The first line of what it was asked. */
    val task: String,
    /** As the computer saw it when the list was fetched; the phone's own
     *  herdr snapshot, live, takes over when it has the pane. */
    val status: me.yetone.alma.agents.AgentStatus,
    val cwd: String?,
    val startedAt: Instant?,
    val activeAt: Instant?,
) {
    companion object {
        fun from(j: JsonValue): FollowedHerdrChat? {
            val pane = j["paneId"]?.string ?: return null
            return FollowedHerdrChat(
                paneId = pane,
                workspace = j["workspace"]?.string ?: "",
                agent = j["agent"]?.string ?: "agent",
                title = j["title"]?.string,
                task = j["task"]?.string ?: "",
                status = me.yetone.alma.agents.AgentStatus.of(j["status"]),
                cwd = j["cwd"]?.string,
                startedAt = Iso.parse(j["startedAt"]?.string),
                activeAt = Iso.parse(j["activeAt"]?.string),
            )
        }
    }
}

/** `/api/personal/runs`. [herdrChats] is empty when herdr isn't running,
 *  or the computer's Alma predates it. */
data class PersonalActivity(
    val runs: List<BackgroundRun>,
    val approvals: List<PersonalApproval>,
    val herdrChats: List<FollowedHerdrChat>,
)

data class PersonalApproval(val id: String, val threadId: String?, val category: String, val action: String, val createdAt: Instant?) {
    companion object {
        fun from(j: JsonValue): PersonalApproval? {
            val id = j["id"]?.string ?: return null
            return PersonalApproval(id, j["threadId"]?.string, j["category"]?.string ?: "", j["action"]?.string ?: "", Iso.parse(j["createdAt"]?.string))
        }
    }
}

/**
 * `metadata.personal` on a notice the personal agent posted into the main
 * conversation: a run's report, a request for the user's OK, or an
 * incoming message.
 */
data class PersonalNotice(
    val type: String, val status: String?, val threadId: String?, val approvalId: String?,
    val title: String? = null, val jobId: String? = null, val runId: String? = null,
    /** An approval's whole held call. The message says it in one line; the
     *  bar opens this on tap. Absent on requests from before the computer sent it. */
    val action: String? = null,
    /** The herdr chat behind the message (a follow-up on a chat Alma handed
     *  work to). Absent on messages from before the computer sent it. */
    val herdrPaneId: String? = null,
    val herdrWorkspaceId: String? = null,
) {
    /** A routine's reply: it ran out of sight and this is what it had to say. */
    val isRoutineReply: Boolean get() = type == "routine"

    val isPendingApproval: Boolean get() = type == "approval" && approvalId != null && (status ?: "pending") == "pending"

    /** Approve / Decline (or how it was decided) under the message. The run
     *  itself opens from the PersonalSessionChip. */
    val hasBar: Boolean get() = type == "approval"

    companion object {
        fun from(j: JsonValue?): PersonalNotice? {
            val type = j?.get("type")?.string ?: return null
            return PersonalNotice(type, j["status"]?.string, j["threadId"]?.string, j["approvalId"]?.string, j["title"]?.string, j["jobId"]?.string, j["runId"]?.string,
                action = j["action"]?.string?.takeIf { it.isNotEmpty() },
                herdrPaneId = j["herdrPaneId"]?.string?.takeIf { it.isNotEmpty() },
                herdrWorkspaceId = j["herdrWorkspaceId"]?.string,
            )
        }
    }
}

object PersonalMoney {
    fun format(v: Double): String = if (v > 0 && v < 0.01) "$%.3f".format(v) else "$%.2f".format(v)
}

// MARK: - API

suspend fun AlmaApi.routines(): List<Routine> =
    check(backend.get("/api/cron/jobs")).json?.array.orEmpty().mapNotNull { Routine.from(it) }

suspend fun AlmaApi.setRoutine(id: String, enabled: Boolean): Routine? =
    check(backend.post("/api/cron/jobs/$id/toggle", JsonValue.of("enabled" to enabled))).json?.let { Routine.from(it) }

suspend fun AlmaApi.updateRoutine(id: String, patch: JsonValue): Routine? =
    check(backend.put("/api/cron/jobs/$id", patch)).json?.let { Routine.from(it) }

/**
 * A loop set on a conversation (/loop on the computer). It fires on its own
 * timer, not cron's, so switching off a routine it spawned does not stop it:
 * it is listed with the routines to be stopped from here (Discord: Lifesign).
 */
data class ThreadLoop(val threadId: String, val title: String, val prompt: String, val intervalMs: Long, val lastFiredAt: Instant?) {
    fun asRoutine(): Routine = Routine(
        id = "loop:$threadId",
        name = title.ifBlank { prompt },
        kind = Routine.Kind.Every,
        schedule = interval(intervalMs),
        enabled = true,
        prompt = prompt,
        timezone = null,
        lastRunAt = lastFiredAt,
        lastRunResult = null,
        runCount = 0,
        loop = this,
    )

    companion object {
        fun from(j: JsonValue): ThreadLoop? {
            val id = j["threadId"]?.string ?: return null
            val ms = j["intervalMs"]?.long ?: return null
            return ThreadLoop(
                threadId = id,
                title = j["title"]?.string ?: "",
                prompt = j["prompt"]?.string ?: "",
                intervalMs = ms,
                lastFiredAt = j["lastFiredAt"]?.long?.let { Instant.ofEpochMilli(it) },
            )
        }

        /** "10m", "2h", "1d": what RoutineSchedule reads for an interval. */
        fun interval(ms: Long): String = when {
            ms > 0 && ms % 86_400_000L == 0L -> "${ms / 86_400_000L}d"
            ms > 0 && ms % 3_600_000L == 0L -> "${ms / 3_600_000L}h"
            else -> "${maxOf(1L, Math.round(ms / 60_000.0))}m"
        }
    }
}

/** Running loops; none from a computer too old to list them. */
suspend fun AlmaApi.threadLoops(): List<ThreadLoop> {
    val r = backend.get("/api/loops")
    if (r.status == 404) return emptyList()
    return check(r).json?.get("loops")?.array.orEmpty().mapNotNull { ThreadLoop.from(it) }
}

suspend fun AlmaApi.stopThreadLoop(threadId: String) {
    check(backend.delete("/api/threads/${AlmaApi.encode(threadId)}/loop"))
}

suspend fun AlmaApi.startThreadLoop(loop: ThreadLoop) {
    check(backend.put("/api/threads/${AlmaApi.encode(loop.threadId)}/loop", JsonValue.of("prompt" to loop.prompt, "intervalMs" to loop.intervalMs)))
}

/** A chat read here, read on the other devices too (thread_read). */
suspend fun AlmaApi.markRead(threadId: String) {
    check(backend.post("/api/threads/${AlmaApi.encode(threadId)}/read", JsonValue.Obj(emptyMap())))
}

/** A pat on her face, kept on the Mac for the other devices (PersonalPats). */
suspend fun AlmaApi.pat(threadId: String, at: Long) {
    check(backend.post("/api/threads/$threadId/pat", JsonValue.Obj(mapOf("at" to JsonValue.Num(at.toDouble())))))
}

suspend fun AlmaApi.runRoutineNow(id: String) {
    check(backend.post("/api/cron/jobs/$id/run", JsonValue.Obj(emptyMap())))
}

suspend fun AlmaApi.deleteRoutine(id: String) {
    check(backend.delete("/api/cron/jobs/$id"))
}

suspend fun AlmaApi.routineRuns(id: String, limit: Int = 10): List<RoutineRun> =
    check(backend.get("/api/cron/jobs/$id/runs" + AlmaApi.query("limit" to limit.toString()))).json?.array.orEmpty().mapNotNull { RoutineRun.from(it) }

/** The newest memories (by last update) and how many there are in all. */
suspend fun AlmaApi.memories(limit: Int, offset: Int = 0): Pair<List<Memory>, Int> {
    val j = check(backend.get("/api/memories" + AlmaApi.query("limit" to limit.toString(), "offset" to offset.toString()))).json
    val items = j?.get("items")?.array.orEmpty().mapNotNull { Memory.from(it) }
    return items to (j?.get("total")?.int ?: items.size)
}

suspend fun AlmaApi.deleteMemory(id: String) {
    check(backend.delete("/api/memories/$id"))
}

suspend fun AlmaApi.memorySleep(): MemorySleep = MemorySleep.from(check(backend.get("/api/memories/sleep/status")).json)

/** null when the computer's Alma is older than the personal agent (404). */
suspend fun AlmaApi.personalOverview(): PersonalOverview? {
    val r = backend.get("/api/personal")
    if (r.status == 404) return null
    return PersonalOverview.from(check(r).json)
}

suspend fun AlmaApi.setPersonalMain(threadId: String): PersonalOverview =
    PersonalOverview.from(check(backend.put("/api/personal/main", JsonValue.of("threadId" to threadId))).json)

suspend fun AlmaApi.updatePersonalRules(patch: JsonValue): PersonalOverview =
    PersonalOverview.from(check(backend.put("/api/personal/settings", patch)).json)

suspend fun AlmaApi.personalActivity(limit: Int = 30): PersonalActivity {
    val j = check(backend.get("/api/personal/runs" + AlmaApi.query("limit" to limit.toString()))).json
    return PersonalActivity(
        j?.get("runs")?.array.orEmpty().mapNotNull { BackgroundRun.from(it) },
        j?.get("approvals")?.array.orEmpty().mapNotNull { PersonalApproval.from(it) },
        j?.get("herdrChats")?.array.orEmpty().mapNotNull { FollowedHerdrChat.from(it) },
    )
}

sealed interface RunLookup {
    data class Found(val run: BackgroundRun) : RunLookup
    data object Missing : RunLookup
    data object Failed : RunLookup
}

/** One run by id: [RunLookup.Missing] when the computer no longer keeps it (404). */
suspend fun AlmaApi.personalRun(id: String): RunLookup {
    val r = try { backend.get("/api/personal/runs/$id") } catch (e: kotlinx.coroutines.CancellationException) { throw e } catch (_: Throwable) { return RunLookup.Failed }
    if (r.status == 404) return RunLookup.Missing
    val j = try { check(r).json } catch (e: kotlinx.coroutines.CancellationException) { throw e } catch (_: Throwable) { null }
    return j?.let { BackgroundRun.from(it) }?.let { RunLookup.Found(it) } ?: RunLookup.Failed
}

suspend fun AlmaApi.decidePersonal(approvalId: String, approve: Boolean) {
    check(backend.post("/api/personal/approvals/$approvalId", JsonValue.of("decision" to (if (approve) "approve" else "deny"))))
}
