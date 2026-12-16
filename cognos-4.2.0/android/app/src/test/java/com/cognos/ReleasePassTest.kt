package com.cognos

import com.cognos.data.api.AnswerBlock
import com.cognos.data.api.CognosApi
import com.cognos.ui.components.ModelFit
import com.cognos.ui.components.fitFor
import kotlinx.serialization.json.Json
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

/** Release-pass unit tests: fit derivation, gate logic inputs, blocks parse. */
class ReleasePassTest {

    @Test
    fun fit_thresholds() {
        // 24 GB flagship: 1B (~800 MB) fits; 8B (~5 GB) fits; 70B doesn't.
        assertEquals(ModelFit.Fits, fitFor(800, 24576))
        assertEquals(ModelFit.Fits, fitFor(5000, 24576))
        assertEquals(ModelFit.TooLarge, fitFor(42000, 24576))
        // 8 GB phone: 7B (~4400 MB) is tight (>60%, ≤85%); fits at ≤60%.
        assertEquals(ModelFit.Tight, fitFor(4400, 8192))
        assertEquals(ModelFit.Fits, fitFor(2000, 8192))
        assertEquals(ModelFit.TooLarge, fitFor(8000, 8192))
        // Unknown RAM/estimate → Unknown, never guessed.
        assertEquals(ModelFit.Unknown, fitFor(null, 8192))
        assertEquals(ModelFit.Unknown, fitFor(1000, null))
        assertEquals(ModelFit.Unknown, fitFor(0, 8192))
    }

    @Test
    fun blocks_sse_parse_choices() {
        val json = Json { ignoreUnknownKeys = true }
        val data = """{"blocks":[{"type":"choices","prompt":"Which one?","allow_custom":true,"options":[{"label":"portfolio-site.zip — sent Mar 4","preview":"my portfolio project zip","attachment_id":42,"action":{"kind":"attach","attachment_id":42}}]}]}"""
        val ev = CognosApi.parseChatEvent("blocks", data, json)
        assertTrue(ev is com.cognos.data.api.ChatSse.Blocks)
        val blocks = (ev as com.cognos.data.api.ChatSse.Blocks).blocks
        assertEquals(1, blocks.size)
        assertEquals("choices", blocks[0].type)
        assertEquals(42L, blocks[0].options[0].attachment_id)
        assertEquals(42L, blocks[0].options[0].action?.attachment_id)
    }

    @Test
    fun blocks_sse_parse_files() {
        val json = Json { ignoreUnknownKeys = true }
        val data = """{"blocks":[{"type":"files","items":[{"label":"notes.md","episode_id":7}]}]}"""
        val ev = CognosApi.parseChatEvent("blocks", data, json) as com.cognos.data.api.ChatSse.Blocks
        assertEquals("files", ev.blocks[0].type)
        assertEquals(7L, ev.blocks[0].items[0].episode_id)
    }

    @Test
    fun done_with_blocks_parse() {
        val json = Json { ignoreUnknownKeys = true }
        val data = """{"session_id":3,"episode_id":9,"heuristic":true,"blocks":[{"type":"error","message":"boom"}]}"""
        val ev = CognosApi.parseChatEvent("done", data, json) as com.cognos.data.api.ChatSse.Done
        assertEquals(1, ev.payload.blocks.size)
        assertEquals("error", ev.payload.blocks[0].type)
        assertEquals("boom", ev.payload.blocks[0].message)
    }

    @Test
    fun blocks_json_reload_parse() {
        val json = Json { ignoreUnknownKeys = true }
        val raw = """[{"type":"choices","options":[{"label":"a"}]}]"""
        val list = json.decodeFromString(
            kotlinx.serialization.builtins.ListSerializer(AnswerBlock.serializer()), raw,
        )
        assertEquals(1, list.size)
        assertEquals("a", list[0].options[0].label)
    }

    @Test
    fun unknown_event_is_failed_not_crash() {
        val json = Json { ignoreUnknownKeys = true }
        val ev = CognosApi.parseChatEvent("mystery", "{}", json)
        assertTrue(ev is com.cognos.data.api.ChatSse.Failed)
    }
}
