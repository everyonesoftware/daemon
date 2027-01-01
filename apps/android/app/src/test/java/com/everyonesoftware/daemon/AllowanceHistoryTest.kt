package com.everyonesoftware.daemon

import kotlinx.serialization.json.*
import org.junit.Assert.*
import org.junit.Test

class AllowanceHistoryTest {
 private val now = 1_900_000_000L
 private val reset = now + 2 * 86400
 private fun snapshot(extra: String = "", points: String = "[]") = Json.parseToJsonElement("""{
  "observed_at":${now - 60},"remaining_percent":40,"reset_at":$reset,"gap_seconds":180,"stale":false,
  "points":$points $extra
 }""").jsonObject

 @Test fun lifetimeProjectionStopsAtZeroAndDoesNotDependOnSelectedRange() {
  val data = snapshot(",\"lifetime_average\":{\"percent_per_day\":40,\"since\":${now-86400},\"covered_seconds\":17280}")
  val models = listOf("24h", "week", "period").map { allowanceHistory(data, it, now) }
  val projection = requireNotNull(models.first().projection)
  assertEquals(now.toDouble(), projection.start.toDouble(), 0.0)
  assertEquals(now + 86400.0, projection.end, 0.001)
  assertEquals(0.0, projection.endPercent, 0.0)
  models.forEach { assertEquals(projection, it.projection); assertEquals(40.0, it.rate!!, 0.0) }
  val edge = projection.visibleThrough(models.first().end)
  assertEquals(now + 57_600.0, edge, 0.0)
  assertEquals(40.0 / 3, projection.percentAt(edge), 0.001)
  assertEquals(0.0, projection.percentAt(projection.visibleThrough(models.last().end)), 0.0)
 }

 @Test fun missingOrMalformedAverageCannotUseRecentSamplesInstead() {
  assertNull(allowanceHistory(snapshot(",\"forecast_points\":[{\"at\":${now-120},\"remaining_percent\":80},{\"at\":${now-60},\"remaining_percent\":40}]"), "24h", now).projection)
  for ((rate, since, covered) in listOf(Triple("-1", "$now", "1"), Triple("\"20\"", "$now", "1"), Triple("20", "$now", "0"), Triple("20", "$now", "1.5"), Triple("20", "null", "1"))) {
   val data = snapshot(",\"lifetime_average\":{\"percent_per_day\":$rate,\"since\":$since,\"covered_seconds\":$covered}")
   assertNull(allowanceHistory(data, "24h", now).projection)
  }
 }

 @Test fun zeroDailyUseProjectsFlatToResetButNotFromStaleOrExpiredBalance() {
  val data = snapshot(",\"lifetime_average\":{\"percent_per_day\":0,\"since\":${now-86400},\"covered_seconds\":3600}")
  assertEquals(reset.toDouble(), allowanceHistory(data, "24h", now + 120).projection!!.end, 0.0)
  assertEquals(40.0, allowanceHistory(data, "24h", now).projection!!.endPercent, 0.0)
  assertNull(allowanceHistory(data, "24h", now + 121).projection)
  assertNull(allowanceHistory(JsonObject(data + ("stale" to JsonPrimitive(true))), "24h", now).projection)
  assertNull(allowanceHistory(JsonObject(data + ("reset_at" to JsonPrimitive(now))), "24h", now).projection)
 }

 @Test fun gapsJoinOnlyActualComparableEndpointsAtTheOneHourBoundary() {
  fun point(before: Long, percent: Int, resetAt: Long = reset) = """{"at":${now-before},"remaining_percent":$percent,"reset_at":$resetAt}"""
  val data = snapshot(points = listOf(point(8800, 84, now-8500), point(8000, 91), point(4401, 89), point(801, 81), point(700, 84), point(60, 40), point(-1, 33)).joinToString(",", "[", "]"))
  val model = allowanceHistory(data, "24h", now)
  assertEquals(listOf(8800L, 8000L, 4401L, 801L, 700L, 60L).map { now-it }, model.points.map { it.at })
  assertEquals(listOf(false, true, false), model.links.map { it.gap })
  assertEquals(listOf(now-8500), model.resets)
 }
 @Test fun aStackedWindowSharesTheWeeklyAxisAndClipsItsProjection() {
  val data = parseObject("""{"observed_at":1000000,"reset_at":1018000,"remaining_percent":50,"stale":false,
   "lifetime_average":{"percent_per_day":10,"since":900000,"covered_seconds":600}}""")
  val own = allowanceHistory(data, "24h", 1000000)
  val shared = allowanceHistory(data, "24h", 1000000, 1000600.0)
  assertEquals(1000600.0, shared.end, 0.0)
  assertEquals(own.start, shared.start)
  assertEquals(1000600.0, shared.projection!!.visibleThrough(shared.end), 0.0)
 }
}
