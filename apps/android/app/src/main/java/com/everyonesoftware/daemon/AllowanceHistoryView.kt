package com.everyonesoftware.daemon

import android.graphics.Paint
import androidx.activity.compose.BackHandler
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.focusable
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Close
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.*
import androidx.compose.ui.graphics.drawscope.drawIntoCanvas
import androidx.compose.ui.input.key.*
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.*
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.repeatOnLifecycle
import kotlinx.coroutines.delay
import kotlinx.serialization.json.JsonObject
import java.text.NumberFormat
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import kotlin.math.roundToLong

private val ranges = linkedMapOf("24h" to "24 hours", "week" to "1 week", "period" to "Entire period")

@Composable internal fun AllowanceHistoryView(controller: AgentController, state: AgentState) {
 val data = state.history
 // Claude sends its five-hour window beside the weekly one, and both are shown.
 val fiveHour = data?.get("five_hour") as? JsonObject
 val windows = if (fiveHour != null) emptyMap() else data?.rows("windows").orEmpty().associate { it.text("id") to it.text("label").ifBlank { it.text("id") } }
 val lifecycle = LocalLifecycleOwner.current.lifecycle
 var tick by remember { mutableLongStateOf(Instant.now().epochSecond) }
 LaunchedEffect(lifecycle, controller, state.historyRange, state.historyWindow) {
  lifecycle.repeatOnLifecycle(Lifecycle.State.RESUMED) {
   tick = Instant.now().epochSecond
   while (true) {
    delay(60_000)
    tick = Instant.now().epochSecond
    controller.refreshAllowanceHistory()
    tick = Instant.now().epochSecond
   }
  }
 }
 Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(16.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
  val provider = state.historyProvider
  Text(if (provider == "claude") "Claude usage" else "ChatGPT usage", style = MaterialTheme.typography.titleLarge)
  Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
   Box(Modifier.weight(1f)) {
    if (windows.size > 1) HistorySelector("Allowance window", windows, state.historyWindow, !state.busy) {
     controller.history(provider, state.historyRange, it)
    } else windows[state.historyWindow]?.let { Text(it, style = MaterialTheme.typography.labelLarge) }
   }
   HistorySelector("History range", ranges, state.historyRange, !state.busy) { controller.history(provider, it, state.historyWindow) }
  }
  if (data == null) Text(if (state.busy) "Loading history…" else "History unavailable. Choose a range to retry.")
  else key(state.historyWindow, state.historyRange) {
   val now = maxOf(tick, remember(data) { Instant.now().epochSecond })
   val model = remember(data, state.historyRange, now) { allowanceHistory(data, state.historyRange, now) }
   if (fiveHour == null) AllowanceCard(data, model, state.historyRange)
   else {
    val session = remember(data, state.historyRange, now) { allowanceHistory(fiveHour, state.historyRange, now, model.end) }
    StackedAllowanceCard(data, model, session, state.historyRange)
   }
  }
 }
}

@Composable private fun HistorySelector(label: String, options: Map<String, String>, value: String, enabled: Boolean, select: (String) -> Unit) {
 var open by remember { mutableStateOf(false) }
 Box {
  OutlinedButton(onClick = { open = true }, enabled = enabled) {
   Text(options[value] ?: label, Modifier.semantics { contentDescription = label })
   Text(" ▾")
  }
  DropdownMenu(expanded = open, onDismissRequest = { open = false }) {
   options.forEach { (id, name) ->
    DropdownMenuItem(text = { Text(name) }, onClick = { open = false; select(id) })
   }
  }
 }
}

private fun allowanceNumber(value: Double, decimals: Int = 1) = NumberFormat.getNumberInstance().apply {
 maximumFractionDigits = decimals
 isGroupingUsed = false
}.format(value)

private fun allowanceDuration(seconds: Double): String {
 val (amount, unit) = when {
  seconds >= 86400 -> seconds / 86400 to "day"
  seconds >= 3600 -> seconds / 3600 to "hour"
  seconds >= 60 -> seconds / 60 to "minute"
  else -> return "less than a minute"
 }
 val text = allowanceNumber(amount)
 return "$text $unit" + if (text == allowanceNumber(1.0)) "" else "s"
}

private data class ChartReading(val at: Double, val percent: Double, val recordedAt: Long? = null) {
 val kind get() = if (recordedAt != null) "Recorded" else "Projected · Lifetime average"
}

private class ChartSelection(val readings: List<ChartReading>, val current: ChartReading?, val select: (ChartReading?) -> Unit)

@Composable private fun chartSelection(model: AllowanceHistory): ChartSelection {
 val readings = remember(model) {
  model.points.map { ChartReading(it.at.toDouble(), it.percent, it.at) } + listOfNotNull(
   model.projection?.let { val end = it.visibleThrough(model.end); ChartReading(end, it.percentAt(end)) })
 }
 // A projection is a logical endpoint on refresh. Recorded selections keep the exact timestamp.
 var active by remember { mutableStateOf<Long?>(null) }
 val selection = readings.firstOrNull { active == it.key() }
 LaunchedEffect(active, selection) { if (active != null && selection == null) active = null }
 BackHandler(enabled = selection != null) { active = null }
 return ChartSelection(readings, selection) { active = it?.key() }
}

@Composable private fun SelectedReading(selection: ChartReading, clear: () -> Unit) {
 val scheme = MaterialTheme.colorScheme
 Row(Modifier.fillMaxWidth().semantics { liveRegion = LiveRegionMode.Polite }, verticalAlignment = Alignment.CenterVertically) {
  Column(Modifier.weight(1f)) {
   val percent = if (selection.recordedAt != null) selection.percent.toString().removeSuffix(".0") else allowanceNumber(selection.percent)
   Text("$percent% remaining", style = MaterialTheme.typography.titleSmall)
   val whenText = DateTimeFormatter.ofPattern("MMM d, HH:mm:ss").withZone(ZoneId.systemDefault())
    .format(Instant.ofEpochSecond(selection.recordedAt ?: selection.at.roundToLong()))
   Text("$whenText · ${selection.kind}", color = scheme.onSurfaceVariant, style = MaterialTheme.typography.bodySmall)
  }
  IconButton(onClick = clear) { Icon(Icons.Default.Close, "Clear selected point") }
 }
}

private fun runoutWarning(model: AllowanceHistory): String = when {
 model.stale -> ""
 model.balance == 0.0 -> "Allowance depleted"
 model.projection?.runsOut == true -> {
  val remaining = model.projection.end - model.now
  if (remaining < 60) "May run out in less than a minute" else "May run out in about ${allowanceDuration(remaining)}"
 }
 else -> ""
}

// The same blue in every theme, so the five-hour plot reads differently from the weekly one.
private val FiveHourSeries = Color(0xFF6AA9E0)

@Composable private fun StackedAllowanceCard(data: JsonObject, weekly: AllowanceHistory, session: AllowanceHistory, range: String) {
 val scheme = MaterialTheme.colorScheme
 val amber = Color(0xFFF0C47B)
 // Many five-hour windows would bury a long range in reset lines.
 val hourly = if (session.resets.size > 6) session.copy(resets = emptyList()) else session
 val panels = listOf(Triple("Weekly", weekly, scheme.primary), Triple("5-hour", hourly, FiveHourSeries))
 Surface(shape = MaterialTheme.shapes.large, color = scheme.surface, border = androidx.compose.foundation.BorderStroke(1.dp, scheme.outlineVariant)) {
  Column(Modifier.fillMaxWidth().padding(12.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
   Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(12.dp)) {
    panels.forEach { (name, model, color) ->
     Column(Modifier.weight(1f)) {
      Text("■ $name", color = color, style = MaterialTheme.typography.labelLarge)
      Text(model.balance?.let { "${allowanceNumber(it)}% left" } ?: "Unavailable", style = MaterialTheme.typography.headlineSmall)
      val reset = when {
       model.resetAt > model.now -> "Resets in ${allowanceDuration((model.resetAt - model.now).toDouble())}"
       model !== weekly && model.resetAt == 0L && model.balance == 100.0 -> "Window not started"
       else -> "Reset time unavailable"
      }
      Text(reset, color = scheme.onSurfaceVariant, style = MaterialTheme.typography.labelMedium)
      runoutWarning(model).takeIf { it.isNotEmpty() }?.let { Text(it, color = amber, style = MaterialTheme.typography.labelMedium) }
     }
    }
   }
   if (weekly.stale) Text(data.text("warning").ifBlank { "Latest reading is out of date" }, color = amber, style = MaterialTheme.typography.labelMedium)
   panels.forEach { (name, model, color) ->
    key(name) {
     val chart = chartSelection(model)
     Text(name, style = MaterialTheme.typography.titleSmall)
     Text(model.rate?.let { "Lifetime average · ${allowanceNumber(it, 4)}% / day" } ?: "Lifetime average · unavailable",
      color = scheme.onSurfaceVariant, style = MaterialTheme.typography.labelMedium)
     if (chart.readings.isNotEmpty()) {
      AllowancePlot(model, range, chart.readings, chart.current, amber, onSelect = chart.select,
       series = color, height = 170.dp, tag = if (model === weekly) "allowance-chart" else "allowance-chart-five", name = name)
     } else Text("No recorded observations in this range.", style = MaterialTheme.typography.bodySmall)
     chart.current?.let { SelectedReading(it) { chart.select(null) } }
    }
   }
   FlowRow(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(16.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
    AllowanceLegend("Recorded", scheme.onSurfaceVariant, false)
    AllowanceLegend("Projection", scheme.onSurfaceVariant, true)
   }
  }
 }
}

@Composable private fun AllowanceCard(data: JsonObject, model: AllowanceHistory, range: String) {
 val scheme = MaterialTheme.colorScheme
 val amber = Color(0xFFF0C47B)
 val chart = chartSelection(model)
 val readings = chart.readings
 val selection = chart.current

 Surface(shape = MaterialTheme.shapes.large, color = scheme.surface, border = androidx.compose.foundation.BorderStroke(1.dp, scheme.outlineVariant)) {
  Column(Modifier.fillMaxWidth().padding(12.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
   Row(verticalAlignment = Alignment.Bottom, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
    Text(model.balance?.let { "${allowanceNumber(it)}%" } ?: "—", style = MaterialTheme.typography.displaySmall)
    Text(when {
     model.balance == null -> "Allowance unavailable"
     model.stale -> "left · last known"
     else -> "left"
    }, Modifier.padding(bottom = 5.dp), color = scheme.onSurfaceVariant)
   }
   Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.Top) {
    val warning = when {
     model.stale -> data.text("warning").ifBlank { "Latest reading is out of date" }
     model.balance == 0.0 -> "Allowance depleted"
     model.projection?.runsOut == true -> {
      val remaining = model.projection.end - model.now
      if (remaining < 60) "May run out in less than a minute" else "May run out in about ${allowanceDuration(remaining)}"
     }
     else -> ""
    }
    Text(warning, Modifier.weight(1f), color = amber, style = MaterialTheme.typography.labelMedium)
    if (model.resetAt > model.now) Text("Resets in ${allowanceDuration((model.resetAt - model.now).toDouble())}",
     Modifier.weight(0.85f), textAlign = TextAlign.End, color = scheme.onSurfaceVariant, style = MaterialTheme.typography.labelMedium)
   }
   if (readings.isNotEmpty()) {
    AllowancePlot(model, range, readings, selection, amber, onSelect = chart.select)
   } else Text("No recorded observations in this range.", style = MaterialTheme.typography.bodySmall)
   if (selection != null) SelectedReading(selection) { chart.select(null) }
   FlowRow(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(16.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
    AllowanceLegend("Recorded", scheme.primary, false)
    AllowanceLegend(model.rate?.let { "Lifetime average · ${allowanceNumber(it, 4)}% / day" } ?: "Lifetime average · unavailable",
     if (model.projection != null) scheme.primary else scheme.onSurfaceVariant, true)
   }
  }
 }
}

private fun ChartReading.key() = recordedAt ?: 0L

@Composable private fun AllowanceLegend(label: String, color: Color, dashed: Boolean) {
 Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(5.dp)) {
  Canvas(Modifier.size(19.dp, 12.dp)) {
   drawLine(color, Offset(0f, center.y), Offset(size.width, center.y), 2.dp.toPx(),
    pathEffect = if (dashed) PathEffect.dashPathEffect(floatArrayOf(7.dp.toPx(), 4.dp.toPx())) else null)
  }
  Text(label, style = MaterialTheme.typography.labelMedium)
 }
}

private class PlotBounds(val model: AllowanceHistory, width: Float, height: Float, dp: Float) {
 val left = 34 * dp
 val right = (width - 8 * dp).coerceAtLeast(left + 1)
 val top = 22 * dp
 val bottom = height - 24 * dp
 fun x(at: Double) = left + ((at - model.start) / (model.end - model.start)).toFloat() * (right - left)
 fun y(percent: Double) = bottom - (percent / 100).toFloat() * (bottom - top)
 fun at(time: Double, percent: Double) = Offset(x(time), y(percent))
}

@Composable private fun AllowancePlot(model: AllowanceHistory, range: String, readings: List<ChartReading>, selection: ChartReading?, amber: Color, onSelect: (ChartReading?) -> Unit,
 series: Color = MaterialTheme.colorScheme.primary, height: Dp = 220.dp, tag: String = "allowance-chart", name: String = "") {
 val scheme = MaterialTheme.colorScheme
 val currentSelection by rememberUpdatedState(selection)
 val select by rememberUpdatedState(onSelect)
 fun move(delta: Int) {
  val index = readings.indexOf(selection)
  onSelect(readings[if (index < 0) (if (delta > 0) 0 else readings.lastIndex) else (index + delta).coerceIn(0, readings.lastIndex)])
 }
 Canvas(Modifier.fillMaxWidth().height(height).testTag(tag)
  .semantics {
   contentDescription = (if (name.isEmpty()) "" else "$name window. ") + "Remaining allowance. Recorded readings are solid, gaps are dotted, and lifetime projections are dashed."
   customActions = listOf(CustomAccessibilityAction("Previous reading") { move(-1); true }, CustomAccessibilityAction("Next reading") { move(1); true })
  }
  .onKeyEvent { event ->
   if (event.type != KeyEventType.KeyDown) false else when (event.key) {
    Key.DirectionLeft -> { move(-1); true }
    Key.DirectionRight -> { move(1); true }
    Key.MoveHome -> { onSelect(readings.first()); true }
    Key.MoveEnd -> { onSelect(readings.last()); true }
    Key.Escape -> { if (selection == null) false else { onSelect(null); true } }
    else -> false
   }
  }.focusable()
  .pointerInput(model, readings) {
   detectTapGestures { position ->
    val bounds = PlotBounds(model, size.width.toFloat(), size.height.toFloat(), density)
    var distance = 23.dp.toPx()
    var hit: ChartReading? = null
    for (reading in readings) {
     val candidate = (bounds.at(reading.at, reading.percent) - position).getDistance()
     if (candidate < distance) { distance = candidate; hit = reading }
    }
    select(hit.takeUnless { it == currentSelection })
   }
  }) {
  val bounds = PlotBounds(model, size.width, size.height, density)
  val label = Paint(Paint.ANTI_ALIAS_FLAG).apply { textSize = minOf(10.sp.toPx(), 13.dp.toPx()) }
  fun text(value: String, x: Float, y: Float, color: Color, align: Paint.Align = Paint.Align.LEFT) {
   label.color = color.toArgb(); label.textAlign = align
   drawIntoCanvas { it.nativeCanvas.drawText(value, x, y, label) }
  }
  fun guide(at: Long, color: Color, effect: PathEffect? = null) {
   val x = bounds.x(at.toDouble())
   drawLine(color, Offset(x, bounds.top), Offset(x, bounds.bottom), 1.dp.toPx(), pathEffect = effect)
  }
  fun dashes(on: Int, off: Int) = PathEffect.dashPathEffect(floatArrayOf(on.dp.toPx(), off.dp.toPx()))
  for (percent in listOf(100, 50, 0)) {
   val y = bounds.y(percent.toDouble())
   drawLine(scheme.outlineVariant, Offset(bounds.left, y), Offset(bounds.right, y), 1.dp.toPx())
   text("$percent%", bounds.left - 4.dp.toPx(), y + 4.dp.toPx(), scheme.onSurfaceVariant, Paint.Align.RIGHT)
  }
  val nextReset = model.resetAt > model.now && model.resetAt <= model.end
  var lastLabel = Float.NEGATIVE_INFINITY
  model.resets.forEach { at ->
   guide(at, amber.copy(alpha = .60f), dashes(3, 4))
   val x = bounds.x(at.toDouble()).coerceIn(bounds.left + 18.dp.toPx(), bounds.right - 18.dp.toPx())
   if (x > lastLabel + 34.dp.toPx() && (!nextReset || x < bounds.x(model.resetAt.toDouble()) - 62.dp.toPx())) {
    text("Reset", x, bounds.top - 7.dp.toPx(), amber, Paint.Align.CENTER); lastLabel = x
   }
  }
  if (nextReset) {
   guide(model.resetAt, amber.copy(alpha = .65f), dashes(4, 4))
   text("Next reset", bounds.x(model.resetAt.toDouble()).coerceAtLeast(bounds.left + 53.dp.toPx()), bounds.top - 7.dp.toPx(), amber, Paint.Align.RIGHT)
  }
  guide(model.now, scheme.onSurfaceVariant.copy(alpha = .65f))
  val startLabel = when (range) { "period" -> "Period start"; "week" -> "1 week ago"; else -> "24h ago" }
  val nowX = bounds.x(model.now.toDouble())
  text("Now", nowX.coerceIn(bounds.left, bounds.right - 22.dp.toPx()), bounds.bottom + 17.dp.toPx(), scheme.onSurface, Paint.Align.CENTER)
  if (nowX - bounds.left > 75.dp.toPx()) text(startLabel, bounds.left, bounds.bottom + 17.dp.toPx(), scheme.onSurfaceVariant)
  val dotted = dashes(1, 5)
  model.links.forEach { (a, b, gap) -> drawLine(series, bounds.at(a.at.toDouble(), a.percent), bounds.at(b.at.toDouble(), b.percent),
   (if (gap) 1.5.dp else 2.dp).toPx(), cap = StrokeCap.Round, pathEffect = if (gap) dotted else null) }
  model.points.forEach { drawCircle(series, 1.5.dp.toPx(), bounds.at(it.at.toDouble(), it.percent)) }
  model.projection?.let {
   val end = it.visibleThrough(model.end)
   drawLine(series, bounds.at(it.start.toDouble(), it.startPercent), bounds.at(end, it.percentAt(end)),
    2.dp.toPx(), pathEffect = dashes(9, 5))
  }
  selection?.let {
   val x = bounds.x(it.at)
   drawLine(scheme.onSurfaceVariant, Offset(x, bounds.top), Offset(x, bounds.bottom), 1.dp.toPx(), pathEffect = dashes(2, 3))
   drawCircle(scheme.surface, 5.dp.toPx(), bounds.at(it.at, it.percent))
   drawCircle(series, 3.5.dp.toPx(), bounds.at(it.at, it.percent))
  }
 }
}
