package com.cognos

import com.cognos.data.api.CatalogItem
import com.cognos.data.api.ChatSse
import com.cognos.data.api.CognosApi
import com.cognos.data.api.Session
import com.cognos.data.api.Today
import com.cognos.data.connection.ConnectionState
import kotlinx.serialization.builtins.ListSerializer
import kotlinx.serialization.json.Json
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class CognosApiTest {
    private val json = Json { ignoreUnknownKeys = true; coerceInputValues = true }

    @Test
    fun parsesDeltaEvent() {
        val ev = CognosApi.parseChatEvent("delta", """{"text":"hello "}""", json)
        assertEquals(ChatSse.Delta("hello "), ev)
    }

    @Test
    fun parsesTracePartialSessionId() {
        val ev = CognosApi.parseChatEvent(
            "trace_partial",
            """{"session_id":42,"budget":4096,"heuristic":false}""",
            json,
        )
        assertEquals(ChatSse.TracePartial(42L), ev)
    }

    @Test
    fun parsesDoneEvent() {
        val ev = CognosApi.parseChatEvent(
            "done",
            """{"session_id":7,"episode_id":9,"provider":"local","model":"qwen","latency_ms":123,"heuristic":false}""",
            json,
        )
        val done = ev as ChatSse.Done
        assertEquals(7L, done.payload.session_id)
        assertEquals(9L, done.payload.episode_id)
        assertEquals(123L, done.payload.latency_ms)
    }

    @Test
    fun parsesAgentStatusEvent() {
        val ev = CognosApi.parseChatEvent(
            "agent_status",
            """{"run_id":"run-123","status":"tool_call"}""",
            json,
        )
        assertEquals(ChatSse.AgentStatus("run-123", "tool_call"), ev)
    }

    @Test
    fun parsesToolStepEvent() {
        val ev = CognosApi.parseChatEvent(
            "tool_step",
            """{"index":1,"tool":"image_understand","output":"A diagram","success":true}""",
            json,
        )
        val step = (ev as ChatSse.ToolStep).step
        assertEquals("image_understand", step.tool)
        assertEquals("A diagram", step.output)
        assertEquals(true, step.success)
    }

    @Test
    fun parsesErrorEvent() {
        val ev = CognosApi.parseChatEvent("error", """{"message":"boom"}""", json)
        assertEquals(ChatSse.Failed("boom"), ev)
    }

    @Test
    fun toleratesUnknownFieldsInSessionList() {
        val text = """[{"id":1,"title":"a","provider_mode":"auto_hybrid","created_at":"t","updated_at":"t","future_field":true}]"""
        val list = json.decodeFromString(ListSerializer(Session.serializer()), text)
        assertEquals(1, list.size)
        assertEquals(1L, list[0].id)
    }

    @Test
    fun parsesTodayShape() {
        val payload = """
        {"now":{"clock":"Mon 10:00","eco_state":"active","eco_reasons":[]},
         "inbox":{"unread":3},
         "signal":{"top":[{"id":5,"title":"Build done","priority_band":"now","priority_score":88,"priority_reasons":["failing job"]}]},
         "suggestions":[{"text":"Catch up","action":"catch_up"}]}
        """.trimIndent()
        val today = json.decodeFromString(Today.serializer(), payload)
        assertEquals(3, today.inbox?.unread)
        assertEquals("now", today.signal?.top?.firstOrNull()?.priority_band)
        assertEquals("catch_up", today.suggestions.firstOrNull()?.action)
    }

    @Test
    fun parsesCatalogMeasuredTokS() {
        val payload = """
        {"items":[{"id":"m1","kind":"model","name":"Qwen","installed":true,
          "measured_tok_s":{"model":"qwen2.5-1.5b-q4","provider":"local","samples":12,
          "tok_s_median":31.5,"tok_s_min":28.0,"tok_s_max":35.2,"last_measured_at":"2026-01-01","kind":"chat"}}]}
        """.trimIndent()
        val items = json.decodeFromString(
            com.cognos.data.api.CatalogResponse.serializer(), payload,
        ).items
        assertTrue(items.first().installed == true)
        assertEquals(31.5, items.first().measured_tok_s?.tok_s_median)
    }

    @Test
    fun connectionDefaultsAreLoopback() {
        assertEquals("http://127.0.0.1:8080", ConnectionState().baseUrl)
    }
}
