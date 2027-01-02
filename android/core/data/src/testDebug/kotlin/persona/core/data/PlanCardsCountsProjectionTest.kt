package persona.core.data

import java.io.File
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.decodeFromJsonElement
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import org.junit.Assert.*
import org.junit.Test
import persona.core.contracts.FeedItem
import persona.core.contracts.Interaction
import persona.core.contracts.JsonCodec
import persona.core.contracts.PlanTask
import persona.core.contracts.Session
import persona.core.contracts.TaskPlan
import persona.core.contracts.Todo
import persona.core.contracts.TodoAgent
import persona.core.contracts.api.AssistantSnapshot
import persona.core.contracts.api.CurrentAssistant
import persona.core.contracts.api.TasksApi
import persona.core.contracts.api.TodoHistoryCursor
import persona.core.contracts.api.TodoListSnapshot
import persona.core.contracts.generated.TodoCounts
import persona.core.contracts.generated.TodoListSection
import persona.core.contracts.generated.TodoPhase
import persona.core.contracts.generated.TodoReason
import persona.core.contracts.generated.TodoSummary
import persona.core.domain.lines.ChatLine
import persona.core.domain.sort.AgentPreferences
import persona.core.domain.tasks.AssistantTaskCards
import persona.core.domain.tasks.DispatchHint
import persona.core.hub.HttpTasksApi
import persona.core.hub.dualDomainCounts
import persona.core.rustcore.RustCoreProjections

class PlanCardsCountsProjectionTest {
    private val at = "2026-11-10T08:00:00Z"
    private val plan = TaskPlan("plan", "main", listOf(PlanTask("private-title", todoId = "a")), "started", at)
    private val todo = Todo("a", "private-title", itemType = "task", view = TodoSummary(TodoPhase.Working, TodoListSection.Working),
        agents = listOf(TodoAgent("m", "agent", linkedAt = at)))
    private val session = Session("m", "chat", assistant = true)
    private val owner = Interaction("owner", "m", "chat", kind = "question")
    private val snapshot = TodoListSnapshot(listOf(todo), listOf(todo).dualDomainCounts())

    private fun ShadowProjectionWorker.expect(rule: ProjectionRule) {
        awaitIdle()
        assertEquals(rule, last?.rule)
        assertFalse(last.toString().contains("private"))
    }

    private fun ShadowPlanContinuationAdapter.sample(plans: List<TaskPlan> = listOf(plan), todos: List<Todo> = listOf(todo),
        projected: Boolean = false, change: (List<ChatLine>) -> List<ChatLine> = { it }) {
        val byId = plans.associateBy { it.id }
        val feed = plans.filter { it.conversation == "main" }.map { FeedItem("feed-${it.id}", "main", it.createdAt, "plan", it.id) }
        val drawn = AssistantTaskCards.lines(emptyList(), feed, byId, todos, inline = true)
        observe("main", feed, byId, todos, null, projected, change(drawn))
    }

    @Test fun completePlanLinesKeepClearedLinksAgentsAndTheirOrder() {
        val file = File(System.getProperty("persona.repo.root"), "spec/fixtures/plan-continuation/cases.json")
        val cases = Json.parseToJsonElement(file.readText()).jsonObject.getValue("cases").jsonArray
        ShadowProjectionWorker {}.use { worker ->
            val observer = ShadowPlanContinuationAdapter(worker) { input ->
                check("Example task" !in input && "private" !in input && "cwd" !in input)
                RustCoreProjections.planContinuation(input)
            }
            for (entry in cases.take(10)) {
                val row = entry.jsonObject
                observer.sample(JsonCodec.decodeFromJsonElement(row.getValue("plans")), JsonCodec.decodeFromJsonElement(row.getValue("todos")))
                worker.expect(ProjectionRule.Match)
            }
            observer.sample { lines -> lines.filterNot { it is ChatLine.Extra && it.payload is DispatchHint } }
            worker.expect(ProjectionRule.PlanCards)
            assertEquals(1, worker.last?.mismatches)
        }
    }

    private fun ShadowPersonaCardsAdapter.sample(sessions: List<Session> = listOf(session), pending: List<Interaction> = listOf(owner),
        local: List<Interaction> = listOf(owner), count: Int = local.size, fallback: Boolean = true, mutes: AgentPreferences = AgentPreferences()) =
        observe(CurrentAssistant(), AssistantSnapshot(), sessions, mutes, pending, local, count, fallback)

    @Test fun pendingAskersAreCheckedBeforeFilteringNotJustTheTotal() {
        val hidden = session.copy(sessionId = "hidden", hiddenByDirectory = true)
        val agent = session.copy(sessionId = "agent", assistant = false)
        val second = owner.copy(id = "second")
        val pending = listOf(owner, owner.copy(id = "mirror", mirrorOf = "owner"), owner.copy(id = "agent", sessionId = "agent"),
            owner.copy(id = "hidden", sessionId = "hidden"), second)
        ShadowProjectionWorker {}.use { worker ->
            val adapter = ShadowPersonaCardsAdapter(worker)
            adapter.sample(listOf(session, hidden, agent), pending, listOf(owner, second))
            worker.expect(ProjectionRule.Match)
            adapter.sample(listOf(session, hidden, agent), pending, listOf(second, owner))
            worker.expect(ProjectionRule.PersonaMembership)
            adapter.sample(count = 2)
            worker.expect(ProjectionRule.PersonaMembership)
            adapter.sample(pending = emptyList(), local = emptyList())
            worker.expect(ProjectionRule.Match)
            assertEquals(2, worker.last?.mismatches)
        }
    }

    @Test fun singleSnapshotUsesAllSectionsAndNeverRepeatsTheRead() = runBlocking {
        val rows = TodoListSection.ALL.mapIndexed { i, section ->
            val phase = if (section == TodoListSection.Done) TodoPhase.Done else TodoPhase.Todo
            todo.copy(id = "t$i", view = TodoSummary(phase, section), quiet = section == TodoListSection.NeedsYou)
        } + listOf(todo.copy(id = "step", partOf = "t0"), todo.copy(id = "todo_od_x", partOf = "t0"))
        val page = TodoListSnapshot(rows, rows.dualDomainCounts())
        var reads = 0
        val api = object : TasksApi by HttpTasksApi(request = { _, _, _ -> error("unexpected second request") }) {
            override suspend fun todoList(): TodoListSnapshot { reads++; return page }
        }
        ShadowProjectionWorker {}.use { worker ->
            val adapter = ShadowTodoCountsAdapter(worker)
            assertSame(page, ShadowDueTasks(api, ShadowDueGroupsAdapter(worker), adapter).todoList())
            worker.expect(ProjectionRule.Match)
            assertEquals(1, reads)
            val counts = checkNotNull(page.counts)
            assertEquals(0, counts.needsYou)
            assertEquals(1, counts.sections.needsYou)
            assertEquals(3, counts.inProgress)
            adapter.observe(page.copy(counts = counts.copy(sections = counts.sections.copy(waiting = 0))))
            worker.expect(ProjectionRule.FiledCounts)
            adapter.observe(TodoListSnapshot(emptyList(), TodoCounts()))
            worker.expect(ProjectionRule.Match)
            assertEquals(1, worker.last?.mismatches)
        }
    }

    @Test fun incompatibleSnapshotsSkipBeforeAnyNativeCall() {
        var calls = 0
        val reject: (String) -> String = { calls++; "" }
        ShadowProjectionWorker {}.use { worker ->
            val plans = ShadowPlanContinuationAdapter(worker, reject)
            fun skip(block: () -> Unit) { block(); worker.expect(ProjectionRule.Unsupported) }
            for (stamp in listOf(null, "invalid", "2026-11-10T08:00:00.000000001Z")) {
                skip { plans.sample(listOf(plan.copy(createdAt = stamp))) }
                skip { plans.sample(todos = listOf(todo.copy(agents = listOf(todo.agents.single().copy(linkedAt = stamp))))) }
            }
            skip { plans.sample(projected = true) }
            skip { plans.sample(todos = emptyList()) }
            skip { plans.sample(todos = listOf(todo, todo)) }
            skip { plans.sample(todos = listOf(todo.copy(cancelledAt = at))) }
            skip { plans.sample(listOf(plan.copy(tasks = plan.tasks + plan.tasks))) }
            val later = plan.copy(id = "later", createdAt = "2026-11-10T10:00:00Z")
            skip { plans.sample(listOf(later, plan)) }
            skip { plans.sample(listOf(plan, later)) }
            skip { plans.sample(listOf(plan.copy(tasks = listOf(PlanTask(todoId = "a", permissionDeferred = true))))) }
            skip { plans.observe("main", emptyList(), emptyMap(), List(MAX_PROJECTION_RECORDS + 1) { todo }, null, false, emptyList()) }
            val cards = ShadowPersonaCardsAdapter(worker, reject)
            skip { cards.sample(fallback = false) }
            skip { cards.sample(listOf(session.copy(machineId = "m~g12345678"))) }
            skip { cards.sample(listOf(session.copy(quiet = true))) }
            skip { cards.sample(pending = listOf(owner.copy(delegating = true))) }
            skip { cards.sample(pending = listOf(owner.copy(answerDelivery = "queued"))) }
            skip { cards.sample(pending = listOf(owner.copy(sessionId = ""))) }
            skip { cards.sample(mutes = AgentPreferences(sessions = listOf("m/chat"))) }
            skip { cards.sample(pending = List(400) { owner.copy(id = "$it-" + "\u754c".repeat(500)) }) }
            val adapter = ShadowTodoCountsAdapter(worker, reject)
            val view = checkNotNull(todo.view)
            for (bad in listOf(todo.copy(itemType = "personal"), todo.copy(view = null), todo.copy(id = ""),
                todo.copy(view = view.copy(section = TodoListSection.Unknown("new"))), todo.copy(id = "\uD800"),
                todo.copy(view = view.copy(section = TodoListSection.NeedsYou, reason = TodoReason.CanWait)))) {
                skip { adapter.observe(snapshot.copy(todos = listOf(bad))) }
            }
            skip { adapter.observe(snapshot.copy(counts = null)) }
            skip { adapter.observe(snapshot.copy(closedCursors = listOf(TodoHistoryCursor(null, "older")))) }
            skip { adapter.observe(snapshot.copy(todos = listOf(todo, todo))) }
            assertEquals(0, calls)
            assertEquals(0, worker.last?.failures)
            assertEquals(0, worker.last?.compared)
        }
    }

    @Test fun rejectionErrorsAndSaturationAreIsolatedAndContentFree() {
        val gate = CountDownLatch(1)
        val started = CountDownLatch(1)
        val caller = Thread.currentThread()
        val events = mutableListOf<ProjectionDiagnostic>()
        ShadowProjectionWorker(1) { events.add(it) }.use { worker ->
            ShadowTodoCountsAdapter(worker) {
                check(Thread.currentThread() !== caller)
                started.countDown()
                check(gate.await(10, TimeUnit.SECONDS))
                ""
            }.observe(snapshot)
            assertTrue(started.await(10, TimeUnit.SECONDS))
            try {
                ShadowPlanContinuationAdapter(worker).sample()
                ShadowPersonaCardsAdapter(worker).sample()
            } finally { gate.countDown() }
            worker.expect(ProjectionRule.Rejected)
            ShadowPlanContinuationAdapter(worker) { error("private-exception") }.sample()
            worker.expect(ProjectionRule.Failure)
            ShadowPersonaCardsAdapter(worker) { "private-bad-json" }.sample()
            worker.expect(ProjectionRule.Failure)
            ShadowTodoCountsAdapter(worker).observe(snapshot)
            worker.expect(ProjectionRule.Match)
            assertEquals(2, events.last().dropped)
            assertEquals(3, events.last().failures)
            assertEquals(1, events.last().compared)
            assertFalse(events.toString().contains("private"))
        }
    }
}
