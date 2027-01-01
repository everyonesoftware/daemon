package com.everyonesoftware.daemon

import android.content.Intent
import android.net.Uri
import androidx.compose.foundation.layout.*
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Refresh
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.unit.dp
import kotlinx.serialization.json.JsonObject
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.time.format.FormatStyle

internal val claudePendingStates = setOf("preparing", "awaiting_code", "verifying")

internal fun validatedClaudeLoginUrl(value: String): String {
 val uri = java.net.URI(value)
 require(uri.scheme == "https" && uri.host in setOf("claude.ai", "claude.com", "platform.claude.com") &&
  uri.userInfo == null && (uri.port == -1 || uri.port == 443)) { "Untrusted Claude sign-in URL" }
 return value
}

/** The server reports a download only while a sign-in waits for Claude Code. */
internal data class ClaudeDownload(val fraction: Float, val figures: String, val left: String)

internal fun claudeDownload(claude: JsonObject?): ClaudeDownload? {
 if (claude?.text("state") != "preparing") return null
 val download = claude["download"] as? JsonObject ?: return null
 val total = download.number("total_bytes")?.takeIf { it > 0 } ?: return null
 val received = (download.number("received_bytes") ?: 0.0).coerceIn(0.0, total)
 val percent = (received * 100 / total).toInt()
 val speed = (download.number("bytes_per_second") ?: 0.0) / 1e6
 val rate = when {
  speed <= 0 -> ""
  speed < 10 -> " · %.1f MB/s".format(speed)
  else -> " · ${Math.round(speed)} MB/s"
 }
 val seconds = (download.number("seconds_left") ?: 0.0).toLong()
 val minutes = Math.round(seconds / 60.0)
 val left = when {
  percent >= 100 -> "Verifying the download…"
  seconds <= 0 -> "Estimating time left…"
  seconds == 1L -> "About 1 second left"
  seconds < 60 -> "About $seconds seconds left"
  minutes == 1L -> "About 1 minute left"
  else -> "About $minutes minutes left"
 }
 return ClaudeDownload(percent / 100f, "$percent%$rate", left)
}

internal fun claudeStatusLabel(state: AgentState): String {
 val claude = state.claude ?: return if (state.busy) "Loading…" else "Status unavailable"
 return when {
  !claude.flag("supported") -> "Unavailable on this server"
  claude.flag("connected") -> if (claude.flag("active")) "Connected · used for new messages" else "Connected"
  claudeDownload(claude) != null -> "Downloading"
  claude.text("state") in claudePendingStates -> "Signing in"
  claude.flag("active") -> "Sign-in required"
  claude.text("state") == "unavailable" -> "Status unavailable"
  else -> "Not connected"
 }
}

/** A missing or reset window is unknown, never zero. */
internal fun claudeWindowText(name: String, usage: JsonObject?, key: String): String {
 val window = usage?.obj(key)
 val used = window?.number("used_percent")?.takeIf { it in 0.0..100.0 } ?: return "$name: unknown"
 val resets = renewalTime(window.number("resets_at"))
 return "$name: ${Math.round(used)}% used" + (resets?.let { " · resets $it" } ?: "")
}

@Composable internal fun ClaudeView(controller: AgentController, state: AgentState) {
 val claude = state.claude
 val context = LocalContext.current
 var code by remember { mutableStateOf("") }
 var password by remember { mutableStateOf("") }
 var disconnecting by remember { mutableStateOf(false) }
 val connected = claude?.flag("connected") == true
 val active = claude?.flag("active") == true
 val phase = claude?.text("state").orEmpty()
 val supported = claude?.flag("supported") == true
 // A code belongs to one attempt and must not survive it.
 LaunchedEffect(claude?.text("attempt_id"), phase) { code = "" }

 SettingsGroup("Account") {
  Row(verticalAlignment = Alignment.CenterVertically, modifier = Modifier.padding(end = 4.dp)) {
   Box(Modifier.weight(1f)) {
    val account = listOf(claude?.text("email").orEmpty(), claude?.text("plan").orEmpty().let { if (it.isBlank()) "" else "$it plan" })
     .filter { it.isNotBlank() }.joinToString(" · ")
    SettingsRow(account.ifBlank { "Claude subscription" }, summary = claudeStatusLabel(state), modifier = settingsTarget("account"))
   }
   IconButton(onClick = { controller.refreshClaude() }, enabled = !state.busy, modifier = settingsTarget("refresh")) {
    Icon(Icons.Default.Refresh, "Refresh Claude status")
   }
  }
  Column(Modifier.fillMaxWidth().padding(horizontal = 12.dp, vertical = 8.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
   val problem = claude?.text("error").orEmpty()
   if (problem.isNotBlank()) Text(problem, color = MaterialTheme.colorScheme.error)
   when {
    claude == null -> Text("The Claude status could not be read. An older Daemon server does not offer it.")
    !supported -> Text("The Claude connection requires the Linux Daemon server.")
    claudeDownload(claude) != null -> claudeDownload(claude)?.let { download ->
     Text("Downloading Claude Code to your server")
     LinearProgressIndicator(progress = { download.fraction }, modifier = Modifier.fillMaxWidth())
     Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
      Text(download.figures, style = MaterialTheme.typography.bodySmall)
      Text(download.left, style = MaterialTheme.typography.bodySmall)
     }
     Text("You can leave Settings; the download continues.",
      style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
    }
    phase == "preparing" -> Text("Getting Claude Code ready. The first time, the server downloads about 320 MB.")
    phase == "verifying" -> Text("Checking the code…")
    phase == "awaiting_code" -> {
     Text("Open Claude’s sign-in page, approve access, then paste the code it shows you. Daemon passes the code to Claude Code on your server and does not keep it.")
     OutlinedButton(onClick = {
      runCatching { context.startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(validatedClaudeLoginUrl(claude.text("login_url"))))) }
     }) { Text("Open sign-in page") }
     OutlinedTextField(code, { code = it }, label = { Text("Sign-in code") }, singleLine = true,
      visualTransformation = PasswordVisualTransformation(), modifier = Modifier.fillMaxWidth(), colors = daemonFieldColors())
     Button(onClick = { controller.claudeCode(code); code = "" }, enabled = !state.busy && code.isNotBlank()) { Text("Connect") }
    }
    !connected -> {
     Text("Use your own Claude subscription in Daemon.")
     Button(onClick = { controller.claudeSignIn() }, enabled = !state.busy && phase != "unavailable", modifier = settingsTarget("signin")) { Text("Sign in to Claude") }
    }
   }
   if (phase in claudePendingStates) TextButton(onClick = { controller.claudeCancel() }, enabled = !state.busy) { Text("Cancel sign-in") }
  }
  if (phase !in claudePendingStates && (connected || active)) {
   SettingsDivider()
   Row(Modifier.fillMaxWidth().padding(horizontal = 12.dp, vertical = 4.dp), verticalAlignment = Alignment.CenterVertically) {
    Text("Use Claude for new messages", Modifier.weight(1f))
    Switch(checked = active, onCheckedChange = { controller.claudeActive(it) }, enabled = !state.busy, modifier = settingsTarget("active"))
   }
  }
  if (connected && phase !in claudePendingStates) {
   SettingsDivider()
   TextButton(onClick = { disconnecting = true }, enabled = !state.busy, modifier = settingsTarget("disconnect").padding(horizontal = 4.dp),
    colors = ButtonDefaults.textButtonColors(contentColor = MaterialTheme.colorScheme.error)) { Text("Disconnect") }
  }
 }
 if (connected) SettingsCard {
  Text("Plan usage", settingsTarget("usage"), style = MaterialTheme.typography.titleMedium)
  val usage = claude?.get("usage") as? JsonObject
  Text(claudeWindowText("Five-hour window", usage, "five_hour"))
  Text(claudeWindowText("Weekly window", usage, "seven_day"))
  val checked = usage?.number("checked_at")?.takeIf { it > 0 }?.let {
   DateTimeFormatter.ofLocalizedDateTime(FormatStyle.MEDIUM, FormatStyle.SHORT).withZone(ZoneId.systemDefault()).format(Instant.ofEpochSecond(it.toLong()))
  }
  Text(if (checked != null) "Checked $checked." else "Not checked yet.",
   style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
 }
 if (disconnecting) AlertDialog(onDismissRequest = { disconnecting = false; password = "" }, title = { Text("Disconnect Claude") },
  text = { Column {
   Text("Enter your Daemon password to confirm.")
   OutlinedTextField(password, { password = it }, label = { Text("Daemon password") }, singleLine = true,
    visualTransformation = PasswordVisualTransformation(), colors = daemonFieldColors())
  } },
  confirmButton = { TextButton(onClick = { controller.claudeDisconnect(password); disconnecting = false; password = "" },
   enabled = password.isNotEmpty() && !state.busy) { Text("Confirm") } },
  dismissButton = { TextButton(onClick = { disconnecting = false; password = "" }) { Text("Cancel") } })
}
