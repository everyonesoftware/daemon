package com.everyonesoftware.daemon

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class ClaudeDownloadTest {
 @Test fun showsSpeedAndTimeLeft() {
  val status = parseObject("""{"state":"preparing","download":{"received_bytes":141000000,
   "total_bytes":320000000,"bytes_per_second":12000000,"seconds_left":15}}""")
  assertEquals(ClaudeDownload(0.44f, "44% · 12 MB/s", "About 15 seconds left"), claudeDownload(status))
  assertNull(claudeDownload(parseObject("""{"state":"preparing"}""")))
 }
}
