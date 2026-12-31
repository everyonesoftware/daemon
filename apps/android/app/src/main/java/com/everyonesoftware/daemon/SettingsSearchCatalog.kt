package com.everyonesoftware.daemon

import android.net.Uri
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.booleanOrNull

/** Only explicit display fields enter search; never walk the state JSON or inspect form drafts. */
internal fun settingsSearchEntries(state: AgentState, appearance: DaemonAppearance, updates: UpdateState?, version: String): List<SettingsSearchEntry> = buildList {
 for (page in SettingsPage.entries) add(SettingsSearchEntry(page, "section", page.label))
 fun row(page: SettingsPage, id: String, title: String, value: String? = null) {
  add(SettingsSearchEntry(page, id, title, value?.takeIf { it.isNotBlank() }))
 }
 fun toggle(value: Boolean?) = value?.let { if (it) "On" else "Off" }

 row(SettingsPage.Themes, "current", "Current theme", appearance.current.name)
 appearance.themes.forEach { row(SettingsPage.Themes, "theme-${it.id}", it.name) }

 row(SettingsPage.Updates, "installed", "Installed version", version)
 if (updates != null) {
  row(SettingsPage.Updates, "check", "Check for updates", updates.phase.takeIf { updates.offer == null })
  updates.offer?.let {
   row(SettingsPage.Updates, "offered", "Update available", it.version)
   row(SettingsPage.Updates, "notes", "What’s new")
   when (updates.phase) {
    "Downloading…" -> row(SettingsPage.Updates, "cancel", "Cancel download")
    "Checking…", "Verifying…" -> Unit
    "Ready to install" -> row(SettingsPage.Updates, "install", "Install update")
    else -> row(SettingsPage.Updates, "download", "Download update")
   }
  }
 }

 row(SettingsPage.Connection, "server", "Home server", Uri.parse(state.endpoint).host)
 row(SettingsPage.Connection, "refresh", "Refresh connection")
 row(SettingsPage.Connection, "change", "Change server")

 val active = state.activeProfile
 row(SettingsPage.ChatGPT, "account", "Active ChatGPT account")
 row(SettingsPage.ChatGPT, "refresh", "Refresh ChatGPT status", state.status?.let { chatGPTStatusLabel(state) })
 val auth = deviceAuthorizations(state)
 // Dynamic pending-account labels may include internal identifiers. Index only action names.
 if (auth.any { it.mode == "add" }) row(SettingsPage.ChatGPT, "add", "Add account")
 auth.firstOrNull { it.mode.isBlank() }?.let { row(SettingsPage.ChatGPT, "connect", it.label) }
 if (auth.any { it.mode == "retry" }) row(SettingsPage.ChatGPT, "resume", "Resume sign-in")
 if (state.deviceLogin != null) row(SettingsPage.ChatGPT, "verification", "Device verification")
 if (active.isNotEmpty()) {
  row(SettingsPage.ChatGPT, "disconnect", "Disconnect")
  val snapshot = state.usage?.obj("snapshot")
  row(SettingsPage.ChatGPT, "allowance", "Allowance", when {
   snapshot?.rows("windows").isNullOrEmpty() -> "Allowance unavailable"
   snapshot?.flag("stale") == true -> "Last known"
   else -> null
  })
  snapshot?.rows("windows")?.distinctBy { it.text("id") }?.forEach { window ->
   val id = window.text("id")
   val label = window.text("label")
   if (id.isNotBlank() && label.isNotBlank()) {
    val remaining = window.number("used_percent")?.takeIf { it in 0.0..100.0 }?.let { "${(100 - it).toInt()}% remaining" }
    val renewal = renewalTime(window.number("reset_at"))?.let { "Renews $it" }
    val reading = listOfNotNull(remaining, renewal).joinToString(" · ")
    val value = reading.takeIf { it.isNotBlank() }?.let { if (snapshot.flag("stale")) "Last known · $it" else it }
    row(SettingsPage.ChatGPT, "allowance-window-$id", label, value)
   }
  }
  row(SettingsPage.ChatGPT, "allowance-refresh", "Refresh allowance")
  row(SettingsPage.ChatGPT, "usage-history", "View usage history")
  row(SettingsPage.ChatGPT, "about-allowance", "About allowance")
  row(SettingsPage.ChatGPT, "resets", "Resets")
  row(SettingsPage.ChatGPT, "use-reset", "Use a reset")
  row(SettingsPage.ChatGPT, "reset-history", "Reset history")
 }

 // Account email and the sign-in link are never indexed.
 row(SettingsPage.Claude, "account", "Claude subscription")
 row(SettingsPage.Claude, "refresh", "Refresh Claude status", state.claude?.let { claudeStatusLabel(state) })
 if (state.claude?.flag("connected") == true) {
  row(SettingsPage.Claude, "active", "Use Claude for new messages", toggle(state.claude.flag("active")))
  row(SettingsPage.Claude, "usage", "Plan usage")
  row(SettingsPage.Claude, "usage-history", "View Claude usage history")
  row(SettingsPage.Claude, "disconnect", "Disconnect Claude")
 } else if (state.claude?.flag("supported") == true) {
  row(SettingsPage.Claude, "signin", "Sign in to Claude")
 }

 val research = state.researchSettings
 val configured = (research?.get("configured") as? JsonPrimitive)?.booleanOrNull
 row(SettingsPage.Research, "provider", "Brave Search", configured?.let { if (it) "Configured" else "Not configured" })
 row(SettingsPage.Research, "key", "Brave Search API key", configured?.let { if (it) "Saved" else "Not configured" })
 row(SettingsPage.Research, "verify", "Verify and save key")
 if (configured == true) {
  row(SettingsPage.Research, "test", "Test saved key")
  row(SettingsPage.Research, "remove", "Remove key")
 }
 if (research != null) {
  val budget = research.obj("budget")
  row(SettingsPage.Research, "limit", "Limit search requests", toggle((budget?.get("enabled") as? JsonPrimitive)?.booleanOrNull))
  row(SettingsPage.Research, "maximum", "Maximum requests", budget?.text("maximum"))
  row(SettingsPage.Research, "period", "Calendar period", when (budget?.text("period")) { "day" -> "Day"; "month" -> "Calendar month"; else -> null })
  row(SettingsPage.Research, "timezone", "Reset timezone", budget?.text("timezone"))
  row(SettingsPage.Research, "save-cap", "Save cap")
 }
 row(SettingsPage.Research, "usage-history", "View search usage history")

 row(SettingsPage.Permissions, "saved", "Saved search permissions", state.searchGrants?.let {
  when (it.size) { 0 -> "No saved search permissions"; 1 -> "1 saved search permission"; else -> "${it.size} saved search permissions" }
 })
 state.searchGrants?.forEach { grant ->
  val scope = if (grant.scope == SearchScope.SESSION) "This conversation" else "All conversations"
  row(SettingsPage.Permissions, "grant-${grant.id}", "Revoke search permission", scope)
 }
 row(SettingsPage.Permissions, "refresh", "Refresh permissions")

 row(SettingsPage.Memory, "include", "Include saved memory in new chats", toggle((state.memory?.get("enabled") as? JsonPrimitive)?.booleanOrNull))
 row(SettingsPage.Memory, "category", "Category")
 row(SettingsPage.Memory, "content", "Memory to save")
 row(SettingsPage.Memory, "save", "Save memory")
 // No stored memory entry, category value, or draft is indexed, even if visible in the editor.

 row(SettingsPage.Password, "current", "Current password")
 row(SettingsPage.Password, "new", "New password")
 row(SettingsPage.Password, "confirm", "Confirm new password")
 row(SettingsPage.Password, "update", "Update password")
}
