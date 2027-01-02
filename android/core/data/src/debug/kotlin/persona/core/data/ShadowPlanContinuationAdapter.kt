package persona.core.data

import java.time.Instant
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.put
import persona.core.contracts.FeedItem
import persona.core.contracts.TaskPlan
import persona.core.contracts.Todo
import persona.core.contracts.generated.TodoReason
import persona.core.contracts.parseTime
import persona.core.domain.lines.ChatLine
import persona.core.domain.tasks.DispatchHint
import persona.core.domain.tasks.PlannedHandoff
import persona.core.domain.tasks.feedWake
import persona.core.domain.tasks.isSupersededFailedStart
import persona.core.domain.tasks.taskHandoffs
import persona.core.rustcore.RustCoreProjections

/** Observe the actual dispatch hints, before background coalescing. Keep off-page plans for the tenure join. */
internal class ShadowPlanContinuationAdapter(
    private val worker: ShadowProjectionWorker,
    private val project: (String) -> String = RustCoreProjections::planContinuation,
) {
    fun observe(conversation: String, feed: List<FeedItem>, plans: Map<String, TaskPlan>, todos: List<Todo>,
        earliest: Instant?, projected: Boolean, local: List<ChatLine>) =
        worker.submit(ProjectionKind.PlanContinuation, { feed.size + plans.size + todos.size + local.size }) {
            if (projected || !id(conversation) || plans.isEmpty()) return@submit ProjectionRule.Unsupported
            val page = LinkedHashSet<String>()
            for (item in feed) {
                if (item.kind != "plan") continue
                val plan = plans[item.ref] ?: return@submit ProjectionRule.Unsupported
                if (plan.conversation != conversation || item.conversation != conversation || !page.add(plan.id) ||
                    !instant(item.at) || parseTime(item.at) != parseTime(plan.createdAt) ||
                    earliest != null && parseTime(item.at)!!.isBefore(earliest)) return@submit ProjectionRule.Unsupported
            }
            val byId = todos.associateBy { it.id }
            if (page.isEmpty() || byId.size != todos.size || !supported(plans, byId, feed.size + local.size) ||
                plans.values.any { it.conversation == conversation && it.id !in page }) return@submit ProjectionRule.Unsupported
            val input = buildJsonObject {
                put("conversation", conversation)
                put("plans", JsonArray(plans.values.map(::dispatch)))
                put("todos", JsonArray(todos.map(::work)))
            }
            val expected = drawn(page, local, plans, byId) ?: return@submit ProjectionRule.Unsupported
            projectRecord(input, project) { reply ->
                if (reply.jsonObject == expected) ProjectionRule.Match else ProjectionRule.PlanCards
            }
        }

    private fun id(value: String) = value.length in 1..256 && value.isNotBlank() && value == value.trim()
    private fun instant(value: String?) = value != null && sharedInstant(value) && parseTime(value)!!.nano % 1_000_000 == 0

    private fun supported(plans: Map<String, TaskPlan>, todos: Map<String, Todo>, other: Int): Boolean {
        var budget = MAX_PROJECTION_RECORDS - other - plans.size - todos.size
        val first = HashMap<String, Instant>()
        var steps = 0
        for ((key, plan) in plans) {
            budget -= plan.tasks.size
            if (budget < 0 || key != plan.id || !id(key) || !id(plan.conversation) || plan.state != "started" ||
                !instant(plan.createdAt) || plan.tasks.isEmpty()) return false
            val seen = HashSet<String>()
            for (step in plan.tasks) {
                steps++
                val ids = listOfNotNull(step.todoId, step.continues, step.reuseTodo, step.reservedTodoId)
                // No assumption about a missing task's write watermark, a deferred permission, a covered
                // start or a title-based retry. Kotlin and Rust use different lower bounds for creators.
                if (ids.isEmpty() || ids.any { !id(it) || it != ids.first() } || ids.first() !in todos ||
                    step.skipped == true || step.permissionDeferred == true || !step.error.isNullOrEmpty() ||
                    step.placementWait != null || (step.todoWriteSeq ?: 0) < 0) return false
                val todo = ids.first()
                // The line merger can coalesce two references. A creator has no lower bound on
                // Android, so two creators at different instants cannot share a safe cutoff.
                if (!seen.add(todo)) return false
                if (step.continues == null && step.reuseTodo == null && first.put(todo, parseTime(plan.createdAt)!!) != null) return false
            }
        }
        var links = 0
        for (todo in todos.values) {
            budget -= todo.agents.size
            if (budget < 0 || !id(todo.id) || todo.planId?.let { !id(it) } == true ||
                todo.doneAt?.let { !instant(it) } == true || todo.cancelledAt?.let { !instant(it) } == true ||
                todo.doneAt == null && (todo.isCancelled || todo.phase == persona.core.contracts.generated.CoreTaskPhase.Cancelled) ||
                !todo.startError.isNullOrEmpty() ||
                todo.failedStartSuperseded != null || todo.isSupersededFailedStart() || todo.view?.reason == TodoReason.FailedStart ||
                todo.needs?.kind?.raw == "retry") return false
            links += todo.agents.size
            for (a in todo.agents) {
                if (!id(a.sessionId) || !id(a.machineId) || !instant(a.linkedAt) || a.releasedAt?.let { !instant(it) } == true ||
                    a.source == "spawned" || a.dismissedAt != null || !a.startError.isNullOrEmpty() ||
                    first[todo.id]?.let { parseTime(a.linkedAt)!!.isBefore(it) } == true) return false
            }
        }
        // Even a short page of repeated task references can amplify a single roster many times.
        return steps.toLong() * (links + 1) <= 512
    }

    // PlanTask's normal write serializer intentionally strips the three read-only takeover IDs.
    private fun dispatch(plan: TaskPlan) = buildJsonObject {
        put("id", plan.id)
        put("conversation", plan.conversation)
        put("state", plan.state)
        put("created_at", plan.createdAt)
        put("tasks", JsonArray(plan.tasks.map { step -> buildJsonObject {
            put("todo_id", step.todoId)
            put("continues", step.continues)
            put("reuse_todo", step.reuseTodo)
            put("reserved_todo_id", step.reservedTodoId)
            put("todo_write_seq", step.todoWriteSeq)
        } }))
    }

    private fun work(todo: Todo) = buildJsonObject {
        put("id", todo.id)
        put("plan_id", todo.planId)
        put("done_at", todo.doneAt)
        put("agents", JsonArray(todo.agents.map { a -> buildJsonObject {
            put("session_id", a.sessionId)
            put("linked_at", a.linkedAt)
            put("released_at", a.releasedAt)
        } }))
    }

    private fun drawn(page: Set<String>, lines: List<ChatLine>, plans: Map<String, TaskPlan>, todos: Map<String, Todo>): JsonObject? {
        val hints = HashMap<String, DispatchHint>()
        for (line in lines) {
            if (line !is ChatLine.Extra || line.payload !is DispatchHint) continue
            val plan = line.id.removePrefix("dispatch-")
            if (plan !in page) continue
            if (hints.put(plan, line.payload as DispatchHint) != null) return null
        }
        val result = mutableMapOf<String, JsonArray>()
        for (id in page) {
            val tasks = hints[id]?.tasks.orEmpty()
            if (tasks.size > plans.getValue(id).tasks.size) return null
            result[id] = JsonArray(tasks.flatMap { task ->
                val todo = todos[task.todoId] ?: return null
                val planned = PlannedHandoff(key = task.key ?: return null, title = task.title, todoId = task.todoId,
                    todoWriteSeq = task.todoWriteSeq, tenure = task.tenure, successor = task.successor, error = task.error)
                taskHandoffs(todo, planned, feedWake(task.wake), plans).map { card -> buildJsonObject {
                    put("todo", card.todoId)
                    put("agent", card.sessionId)
                    if (card.sessionId != null) put("superseded", card.superseded)
                    else put("state", when {
                        card.failure != null -> "failed"
                        card.closedUnstarted -> "closed"
                        else -> "starting"
                    })
                } }
            })
        }
        return JsonObject(result)
    }
}
