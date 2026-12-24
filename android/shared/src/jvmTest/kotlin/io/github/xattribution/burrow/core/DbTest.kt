package io.github.xattribution.burrow.core

import app.cash.sqldelight.driver.jdbc.sqlite.JdbcSqliteDriver
import io.github.xattribution.burrow.core.db.BurrowDb
import kotlin.test.Test
import kotlin.test.assertEquals

/** Folder pairs from before there were accounts stay with the Burrow the phone is paired with. */
class DbTest {
    @Test
    fun oldPairsStayWhereTheyWere() {
        val d = JdbcSqliteDriver(JdbcSqliteDriver.IN_MEMORY)
        BurrowDb.Schema.create(d)
        // the table as version 1 made it
        d.execute(null, "DROP TABLE pair", 0)
        d.execute(null, "CREATE TABLE pair (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL, local_uri TEXT NOT NULL, local_label TEXT NOT NULL, remote TEXT NOT NULL, mode TEXT NOT NULL, wifi_only INTEGER NOT NULL DEFAULT 1, charging_only INTEGER NOT NULL DEFAULT 0, enabled INTEGER NOT NULL DEFAULT 1, cursor INTEGER NOT NULL DEFAULT 0, last_full INTEGER NOT NULL DEFAULT 0, last_sync INTEGER NOT NULL DEFAULT 0, last_error TEXT NOT NULL DEFAULT '', created INTEGER NOT NULL)", 0)
        d.execute(null, "INSERT INTO pair(name, local_uri, local_label, remote, mode, created) VALUES ('Photos', 'media://all', 'Photos', 'PHOTOS', 'backup', 1)", 0)
        BurrowDb.Schema.migrate(d, 1, BurrowDb.Schema.version)
        val p = BurrowDb(d).pairQueries.all().executeAsList().single()
        assertEquals("home", p.place)
        assertEquals("PHOTOS", p.remote)
        assertEquals(2, BurrowDb.Schema.version)
    }
}
