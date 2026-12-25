package io.github.xattribution.burrow.core

import kotlinx.coroutines.runBlocking
import okhttp3.OkHttpClient
import java.net.ServerSocket
import java.net.SocketException
import kotlin.concurrent.thread
import kotlin.test.Test
import kotlin.test.assertEquals
import kotlin.test.assertFailsWith

/** The other end goes away in the middle of an answer: a lost connection, which is worth another try. */
class CutShortTest {
    private fun ask(answer: String) = ServerSocket(0).use { s ->
        val t = thread {
            s.accept().use { c ->
                val r = c.getInputStream().bufferedReader()
                while (r.readLine().isNotEmpty()) Unit
                r.read()
                c.getOutputStream().write(answer.toByteArray())
            }
        }
        try {
            runBlocking { OkHttpTransport(OkHttpClient()).post("http://127.0.0.1:${s.localPort}/api/d", OutgoingBody(1) { it.writeByte(7) }).use { it.body.readByteArray() } }
        } finally {
            t.join()
        }
    }

    @Test
    fun anAnswerCutShortIsALostConnection() {
        for (a in listOf("", "HTTP/1.1 200 OK\r\nContent-Length: 100\r\n\r\nhalf", "HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\n64\r\nhalf"))
            assertEquals("The connection broke off.", assertFailsWith<SocketException>("after \"$a\"") { ask(a) }.message)
        assertEquals("all", ask("HTTP/1.1 200 OK\r\nContent-Length: 3\r\n\r\nall").decodeToString())
    }
}
