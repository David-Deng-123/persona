package persona.core.data

import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.put
import persona.core.contracts.GroupKeys
import persona.core.contracts.Interaction
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.AssistantSnapshot
import persona.core.contracts.api.CurrentAssistant
import persona.core.domain.sort.AgentPreferences
import persona.core.rustcore.RustCoreProjections

/** Only the local tab fallback is an inventory of asking cards. Never compare the count alone. */
internal class ShadowPersonaCardsAdapter(
    private val worker: ShadowProjectionWorker,
    private val project: (String) -> String = RustCoreProjections::personaCards,
) {
    fun observe(current: CurrentAssistant, assistant: AssistantSnapshot, sessions: List<Session>, mutes: AgentPreferences,
        pending: List<Interaction>, local: List<Interaction>, count: Int, fallback: Boolean) =
        worker.submit(ProjectionKind.PersonaCards, { sessions.size + pending.size + assistant.conversations.size }) {
            if (!fallback || current.group != null || current.id.isBlank() || current.id != assistant.managerId ||
                local.size > MAX_PROJECTION_RECORDS || mutes.sessions.isNotEmpty() || mutes.spaces.isNotEmpty()) {
                return@submit ProjectionRule.Unsupported
            }
            val byKey = sessions.associateBy { it.key }
            if (byKey.size != sessions.size || sessions.any { !valid(it.key) || !current.owns(it.manager) } ||
                assistant.mainSession?.let { !valid(it) } == true || assistant.conversations.any { !valid(it.key) }) {
                return@submit ProjectionRule.Unsupported
            }
            val conversations = assistant.conversations.mapTo(HashSet()) { it.key }
            val ids = HashSet<String>()
            for (card in pending) {
                val row = byKey[card.sessionKey] ?: return@submit ProjectionRule.Unsupported
                // Sessionless cards, supervisor holds, display-only deliveries, secondary namespaces
                // and quiet Agents are not handled like ordinary assistant cards by the shell.
                if (!id(card.id) || !id(card.kind) || !ids.add(card.id) || !current.owns(card.manager ?: row.manager) ||
                    card.homeKey != row.key || card.delegating || row.sessionHidden || row.quiet || row.hiddenInAgents ||
                    !card.answerDelivery.isNullOrEmpty() || (card.mirrorOf?.length ?: 0) > 512 ||
                    !row.assistant && (row.key == assistant.mainSession || row.key in conversations)) {
                    return@submit ProjectionRule.Unsupported
                }
            }
            val input = buildJsonObject {
                put("sessions", JsonArray(sessions.map { row -> buildJsonObject {
                    put("machine_id", row.machineId)
                    put("session_id", row.sessionId)
                    put("assistant", row.assistant)
                    put("hidden_by_directory", row.hiddenByDirectory)
                } }))
                put("interactions", JsonArray(pending.map { card -> buildJsonObject {
                    put("id", card.id)
                    put("machine_id", card.machineId)
                    put("session_id", card.sessionId)
                    put("kind", card.kind)
                    put("mirror_of", card.mirrorOf)
                } }))
            }
            projectRecord(input, project) { result ->
                val reply = result.jsonObject
                check(reply.size == 1)
                val cards = reply.getValue("card_ids").jsonArray.map { it.strictText() }
                if (cards.size == count && cards == local.map { it.id }) ProjectionRule.Match else ProjectionRule.PersonaMembership
            }
        }

    private fun valid(key: SessionKey) = id(key.machineId) && '/' !in key.machineId &&
        GroupKeys.namespaceOf(key.machineId) == null && id(key.sessionId)
    private fun id(value: String) = value.length <= 512 && value.isNotBlank() && value == value.trim()
}
