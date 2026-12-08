package io.github.xattribution.burrow

import io.github.xattribution.burrow.work.AppUpdates
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class AppUpdatesTest {
    @Test
    fun comparesVersions() {
        assertTrue(AppUpdates.isNewer("1.2.0", "v1.3.0"))
        assertTrue(AppUpdates.isNewer("1.2.9", "1.10.0"))
        assertFalse(AppUpdates.isNewer("1.3.0", "v1.3.0"))
        assertFalse(AppUpdates.isNewer("2.0.0", "v1.9.9"))
        assertFalse(AppUpdates.isNewer("1.2.0", "nightly"))
        assertFalse("test builds don't update themselves", AppUpdates.updatable("0.1.0-dev"))
        assertTrue(AppUpdates.updatable("1.3.0"))
    }

    @Test
    fun readsTheChecksumFile() {
        val sums = "abc123  burrow-v1.3.0.apk\nDEF456 *other.apk\n"
        assertEquals("abc123", AppUpdates.sumFor(sums, "burrow-v1.3.0.apk"))
        assertEquals("def456", AppUpdates.sumFor(sums, "other.apk"))
        assertNull(AppUpdates.sumFor(sums, "missing.apk"))
    }
}
