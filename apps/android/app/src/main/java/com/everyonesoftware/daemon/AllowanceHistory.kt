package com.everyonesoftware.daemon

import kotlinx.serialization.json.*

internal data class AllowancePoint(val at: Long, val percent: Double, val resetAt: Long)
internal data class AllowanceLink(val from: AllowancePoint, val to: AllowancePoint, val gap: Boolean)
internal data class AllowanceProjection(val start: Long, val startPercent: Double, val end: Double, val endPercent: Double, val runsOut: Boolean) {
 fun visibleThrough(chartEnd: Double): Double = minOf(end, chartEnd)
 fun percentAt(at: Double): Double = if (at >= end) endPercent
 else startPercent + (endPercent - startPercent) * ((at - start) / (end - start))
}
internal data class AllowanceHistory(
 val start: Long, val now: Long, val end: Double, val balance: Double?, val stale: Boolean, val resetAt: Long,
 val rate: Double?, val projection: AllowanceProjection?, val points: List<AllowancePoint>, val links: List<AllowanceLink>, val resets: List<Long>
)

private const val DaySeconds = 86_400L
private const val DisplayGapSeconds = 3_600L

private fun JsonObject.numeric(key: String) = (get(key) as? JsonPrimitive)?.takeUnless { it.isString }
private fun JsonObject.seconds(key: String) = numeric(key)?.longOrNull?.takeIf { it > 0 && it <= 253_402_300_799L }
private fun JsonObject.percent() = numeric("remaining_percent")?.doubleOrNull?.takeIf { it in 0.0..100.0 }

// sharedEnd puts a stacked window on the same time axis as the one above it.
internal fun allowanceHistory(data: JsonObject, range: String, now: Long, sharedEnd: Double? = null): AllowanceHistory {
 val start = when (range) {
  "period" -> (data.seconds("period_start") ?: data.seconds("tracking_started_at") ?: now).coerceIn(now - 90 * DaySeconds, now)
  "week" -> now - 7 * DaySeconds
  else -> now - DaySeconds
 }
 val resetAt = data.seconds("reset_at") ?: 0
 val observedAt = data.seconds("observed_at")
 val balance = data.percent()
 val maxAge = data.seconds("gap_seconds") ?: 180
 val stale = data.numeric("stale")?.booleanOrNull != false || observedAt == null ||
  observedAt > now + 5 || now - observedAt > maxAge || resetAt in 1..now
 val average = data["lifetime_average"] as? JsonObject
 val rate = average?.numeric("percent_per_day")?.doubleOrNull?.takeIf {
  it.isFinite() && it >= 0 && average.seconds("since") != null &&
   average.numeric("covered_seconds")?.longOrNull?.let { duration -> duration > 0 } == true
 }
 val projection = if (!stale && resetAt > now && balance != null && balance > 0 && rate != null) {
  val secondsToReset = (resetAt - now).toDouble()
  val secondsToZero = if (rate > 0) balance / rate * DaySeconds else Double.POSITIVE_INFINITY
  val duration = minOf(secondsToReset, secondsToZero)
  AllowanceProjection(now, balance, now + duration,
   if (secondsToZero <= secondsToReset) 0.0 else (balance - rate * (duration / DaySeconds)).coerceAtLeast(0.0),
   secondsToZero < secondsToReset)
 } else null
 val future = if (range == "period" && resetAt > now) resetAt - now else ((now - start) * 2) / 3
 // Keep each range's scale fixed; clip only drawing, never the runout estimate.
 val end = sharedEnd ?: (now + maxOf(60, future)).toDouble()

 // Keep only actual server readings. The server can send lookback before the visible range.
 val all = (data["points"] as? JsonArray).orEmpty().mapNotNull { value ->
  val point = value as? JsonObject ?: return@mapNotNull null
  val at = point.seconds("at")?.takeIf { it <= now } ?: return@mapNotNull null
  AllowancePoint(at, point.percent() ?: return@mapNotNull null, point.seconds("reset_at") ?: 0)
 }.associateBy { it.at }.values.sortedBy { it.at }
 val resets = all.mapNotNull { point -> point.resetAt.takeIf { it in start..now && it >= point.at } }.distinct().sorted()
 val points = all.filter { it.at >= start }
 val links = points.zipWithNext().mapNotNull { (a, b) ->
  val resetChanged = a.resetAt > 0 && b.resetAt > 0 && a.resetAt != b.resetAt
  if (resetChanged || a.resetAt in 1..b.at || b.percent > a.percent) null
  else AllowanceLink(a, b, b.at - a.at >= DisplayGapSeconds)
 }
 return AllowanceHistory(start, now, end, balance, stale, resetAt, rate, projection, points, links, resets)
}
