package io.github.xattribution.burrow.core

import app.cash.sqldelight.driver.jdbc.sqlite.JdbcSqliteDriver
import io.github.xattribution.burrow.core.db.BurrowDb
import kotlin.test.Test
import kotlin.test.assertEquals

/** What older versions of the app stored is still there after an update. */
class DbTest {
    @Test
    fun oldPairsStayWhereTheyWere() {
        val d = JdbcSqliteDriver(JdbcSqliteDriver.IN_MEMORY)
        BurrowDb.Schema.create(d)
        // the tables as version 1 made them
        d.execute(null, "DROP TABLE transfer", 0)
        d.execute(null, OLD_TRANSFER, 0)
        d.execute(null, "DROP TABLE pair", 0)
        d.execute(null, "CREATE TABLE pair (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL, local_uri TEXT NOT NULL, local_label TEXT NOT NULL, remote TEXT NOT NULL, mode TEXT NOT NULL, wifi_only INTEGER NOT NULL DEFAULT 1, charging_only INTEGER NOT NULL DEFAULT 0, enabled INTEGER NOT NULL DEFAULT 1, cursor INTEGER NOT NULL DEFAULT 0, last_full INTEGER NOT NULL DEFAULT 0, last_sync INTEGER NOT NULL DEFAULT 0, last_error TEXT NOT NULL DEFAULT '', created INTEGER NOT NULL)", 0)
        d.execute(null, "INSERT INTO pair(name, local_uri, local_label, remote, mode, created) VALUES ('Photos', 'media://all', 'Photos', 'PHOTOS', 'backup', 1)", 0)
        BurrowDb.Schema.migrate(d, 1, BurrowDb.Schema.version)
        val p = BurrowDb(d).pairQueries.all().executeAsList().single()
        assertEquals("home", p.place)
        assertEquals("PHOTOS", p.remote)
        assertEquals("", p.burrow)
        assertEquals(listOf("", 120L, 0L), listOf(p.runs, p.at, p.ran))
        assertEquals(4, BurrowDb.Schema.version)
    }

    @Test
    fun aQueueFromBeforeCarriesOn() {
        val d = JdbcSqliteDriver(JdbcSqliteDriver.IN_MEMORY)
        BurrowDb.Schema.create(d)
        d.execute(null, "DROP TABLE transfer", 0)
        d.execute(null, OLD_TRANSFER, 0)
        d.execute(null, "DROP TABLE seen", 0)
        for (c in listOf("burrow", "runs", "at", "ran")) d.execute(null, "ALTER TABLE pair DROP COLUMN $c", 0)
        d.execute(null, "INSERT INTO transfer(direction, local_uri, remote_dir, name, size, mtime, created, updated) VALUES ('up', 'content://a/1', 'DOCS', 'a.txt', 3, 5, 1, 1)", 0)
        BurrowDb.Schema.migrate(d, 2, BurrowDb.Schema.version)
        val t = BurrowDb(d).transferQueries.waiting().executeAsOne()
        assertEquals(listOf("a.txt", "up", "queued"), listOf(t.name, t.direction, t.state))
        assertEquals(listOf(-1L, -1L, 0L, 0L), listOf(t.base_size, t.tried_size, t.tries, t.due))
        assertEquals(0L to "", t.incomplete to t.burrow)
        BurrowDb(d).transferQueries.run {
            saw(1, "home", "DOCS/a", 3, 5, 1)
            saw(1, "home", "DOCS/a/b", 3, 5, 1)
            saw(1, "home", "DOCS/ab", 3, 5, 1)
            forget("home", "DOCS/a")
            assertEquals(listOf(null, null, 3L), listOf("DOCS/a", "DOCS/a/b", "DOCS/ab").map { seenBy(1, "home", it).executeAsOneOrNull()?.size })
        }
    }

    private companion object {
        const val OLD_TRANSFER = "CREATE TABLE transfer (id INTEGER PRIMARY KEY AUTOINCREMENT, direction TEXT NOT NULL, local_uri TEXT NOT NULL, remote_dir TEXT NOT NULL, name TEXT NOT NULL, size INTEGER NOT NULL DEFAULT -1, mtime INTEGER NOT NULL DEFAULT 0, done_bytes INTEGER NOT NULL DEFAULT 0, upload_id TEXT NOT NULL DEFAULT '', state TEXT NOT NULL DEFAULT 'queued', result TEXT NOT NULL DEFAULT '', created INTEGER NOT NULL, updated INTEGER NOT NULL)"
    }
}
