package persona.core.data

import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.encodeToJsonElement
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.put
import persona.core.contracts.api.TodoListSnapshot
import persona.core.contracts.generated.TodoListSection
import persona.core.contracts.generated.TodoPhase
import persona.core.contracts.generated.TodoReason
import persona.core.rustcore.RustCoreProjections

/** The published list and its counts are one read. Places belong to a different request. */
internal class ShadowTodoCountsAdapter(
    private val worker: ShadowProjectionWorker,
    private val project: (String) -> String = RustCoreProjections::todoCounts,
) {
    private val totals = Json { encodeDefaults = true }

    fun observe(snapshot: TodoListSnapshot) = worker.submit(ProjectionKind.TodoCounts, snapshot.todos.size) {
        val local = snapshot.counts ?: return@submit ProjectionRule.Unsupported
        // Legacy totals can include closed history outside this window, even for task-only rows.
        if (snapshot.closedCursors.isNotEmpty() || snapshot.boardsByManager.orEmpty().size > 1) {
            return@submit ProjectionRule.Unsupported
        }
        val ids = HashSet<String>()
        val manager = snapshot.todos.firstOrNull()?.manager
        val rows = snapshot.todos.map { row ->
            val view = row.view ?: return@submit ProjectionRule.Unsupported
            val section = view.section
            val closed = row.isDone || row.isCancelled || view.phase == TodoPhase.Done
            // dualDomainCounts can refile a stale section. An open failed start may retain done_at,
            // and only the hub knows when a held decision has an independent alert.
            val parent = row.partOf
            if (row.itemType != "task" || row.manager != manager || row.id.length > 512 || row.id.isBlank() ||
                !ids.add(row.id) || parent != null && (parent.isBlank() || parent.length > 512) ||
                section is TodoListSection.Unknown || view.reason == TodoReason.FailedStart ||
                closed && section != TodoListSection.Done && section != TodoListSection.JustFinished ||
                !closed && (section == TodoListSection.Done || !row.somedayUntil.isNullOrBlank() && section != TodoListSection.Someday) ||
                section == TodoListSection.NeedsYou && (view.reason == TodoReason.CanWait || row.ask?.forBriefing == true)) {
                return@submit ProjectionRule.Unsupported
            }
            buildJsonObject {
                put("id", row.id)
                put("part_of", row.partOf)
                put("section", section.raw)
                put("closed", closed)
                put("quiet", row.quiet)
            }
        }
        val request = buildJsonObject { put("rows", JsonArray(rows)) }
        projectSnapshot(request, project, strict = true) { result ->
            val response = result.jsonObject
            check(response.size == 2 && response["places"] is JsonArray)
            if (response.getValue("counts").jsonObject == totals.encodeToJsonElement(local)) ProjectionRule.Match
            else ProjectionRule.FiledCounts
        }
    }
}
