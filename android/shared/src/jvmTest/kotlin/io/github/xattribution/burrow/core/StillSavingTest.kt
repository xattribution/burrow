package io.github.xattribution.burrow.core

import kotlinx.coroutines.runBlocking
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFailsWith
import kotlin.time.Duration.Companion.milliseconds

/** A server that needs longer than a proxy waits says so (slowanswer.go); that is no failure. */
class StillSavingTest {
    private val saving = ApiException(503, "this takes a while and isn't done yet", """{"error":"this takes a while and isn't done yet","code":"saving"}""")

    @Test
    fun askedAgainUntilItIsThere() = runBlocking {
        var asked = 0
        assertEquals("there", untilSaved(1.milliseconds) { if (++asked < 4) throw saving else "there" })
        assertEquals(4, asked)
    }

    @Test
    fun anythingElseIsAnAnswer() = runBlocking {
        var asked = 0
        for (e in listOf(ApiException(503, "down", ""), ApiException(503, "busy", """{"error":"busy"}"""), ApiException(422, "damaged", """{"error":"damaged","code":"saving"}"""))) {
            assertEquals(e, assertFailsWith<ApiException> { untilSaved(1.milliseconds) { asked++; throw e } })
        }
        assertEquals(3, asked)
        assertFailsWith<ApiException> { untilSaved(1.milliseconds, 20.milliseconds) { throw saving } }
        Unit
    }
}
