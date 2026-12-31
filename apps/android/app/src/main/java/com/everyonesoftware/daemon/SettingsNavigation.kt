package com.everyonesoftware.daemon

import android.net.Uri
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.ExitToApp
import androidx.compose.material.icons.automirrored.filled.KeyboardArrowRight
import androidx.compose.material.icons.filled.*
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier

import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.unit.dp
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.booleanOrNull
import kotlinx.coroutines.flow.first

internal enum class SettingsPage(val label: String, val icon: ImageVector, val tag: String) {
 Themes("Themes", Icons.Default.Palette, "themes"),
 Updates("Updates", Icons.Default.GetApp, "updates"),
 Connection("Connection", Icons.Default.Dns, "connection"),
 ChatGPT("ChatGPT Connection", Icons.Default.ChatBubbleOutline, "chatgpt"),
 Claude("Claude Connection", Icons.Default.Forum, "claude"),
 Research("Web Research", Icons.Default.Language, "research"),
 Permissions("Permissions", Icons.Default.VerifiedUser, "permissions"),
 Memory("Memory", Icons.Default.BookmarkBorder, "memory"),
 Password("Reset Password", Icons.Default.Lock, "password"),
 SignOut("Sign Out", Icons.AutoMirrored.Filled.ExitToApp, "sign-out");
}

private val settingsGroups = listOf(
 "On this device" to listOf(SettingsPage.Themes, SettingsPage.Updates),
 "Connections" to listOf(SettingsPage.Connection, SettingsPage.ChatGPT, SettingsPage.Claude, SettingsPage.Research),
 "Privacy" to listOf(SettingsPage.Permissions, SettingsPage.Memory),
 "Account" to listOf(SettingsPage.Password, SettingsPage.SignOut),
)

@Composable internal fun SettingsOverview(
 state: AgentState,
 updates: UpdateManager?,
 listState: LazyListState,
 returnFocus: SettingsPage?,
 onFocusRestored: () -> Unit,
 onOpen: (SettingsPage) -> Unit,
) {
 val appearance = LocalDaemonAppearance.current.current
 val update = updates?.state?.collectAsState()?.value
 val colors = MaterialTheme.colorScheme

 LaunchedEffect(returnFocus) {
  val page = returnFocus ?: return@LaunchedEffect
  val groupIndex = settingsGroups.indexOfFirst { (_, pages) -> page in pages }
  val visible = snapshotFlow { listState.layoutInfo.visibleItemsInfo }.first { it.isNotEmpty() }
  if (visible.none { it.index == groupIndex }) listState.scrollToItem(groupIndex)
 }

 LazyColumn(Modifier.fillMaxSize().testTag("settings-scroll"), state = listState,
  contentPadding = PaddingValues(start = 14.dp, end = 14.dp, top = 12.dp, bottom = 20.dp),
  verticalArrangement = Arrangement.spacedBy(16.dp)) {
  settingsGroups.forEach { (group, pages) ->
   item(key = group) {
    SettingsGroup(group) {
     pages.forEachIndexed { index, page ->
      if (index > 0) SettingsDivider()
      val focus = remember { FocusRequester() }
      val summary = when (page) {
       SettingsPage.Themes -> appearance.name
       SettingsPage.Updates -> if (update?.offer != null) "Update available" else "Version ${BuildConfig.VERSION_NAME}"
       SettingsPage.Connection -> Uri.parse(state.endpoint).host?.takeIf { it.isNotBlank() } ?: "Home server"
       SettingsPage.ChatGPT -> chatGPTStatusLabel(state)
       SettingsPage.Claude -> claudeStatusLabel(state)
       SettingsPage.Research -> when ((state.researchSettings?.get("configured") as? JsonPrimitive)?.booleanOrNull) {
        true -> "Brave Search configured"
        false -> "Brave Search not configured"
        null -> if (state.busy) "Loading…" else "Status unavailable"
       }
       SettingsPage.Permissions -> when (val count = state.searchGrants?.size) {
        null -> if (state.busy) "Loading…" else "Permissions unavailable"
        0 -> "No saved search permissions"
        1 -> "1 saved search permission"
        else -> "$count saved search permissions"
       }
       SettingsPage.Memory -> when ((state.memory?.get("enabled") as? JsonPrimitive)?.booleanOrNull) {
        true -> "Included in new chats"
        false -> "Not included in new chats"
        null -> if (state.busy) "Loading…" else "Memory unavailable"
       }
       SettingsPage.Password -> "Change your Daemon password"
       SettingsPage.SignOut -> "This device only"
      }
      SettingsRow(page.label, summary, modifier = Modifier.testTag("settings-${page.tag}").focusRequester(focus), prominent = true,
       titleColor = if (page == SettingsPage.SignOut) colors.error else colors.onSurface,
       leading = {
        if (page == SettingsPage.Themes) DaemonArtwork(appearance, Modifier.size(38.dp))
        else Box(Modifier.size(38.dp).background(colors.secondaryContainer, RoundedCornerShape(10.dp)),
         contentAlignment = Alignment.Center) {
         Icon(page.icon, null, Modifier.size(22.dp), tint = colors.primary)
        }
       }, onClick = { onOpen(page) }, arrow = page != SettingsPage.SignOut)
      if (page == returnFocus) LaunchedEffect(page) {
       // Restore keyboard focus when available; touch navigation keeps the stored list position.
       focus.requestFocus()
       onFocusRestored()
      }
     }
    }
   }
  }
 }
}

internal fun chatGPTStatusLabel(state: AgentState): String = state.status?.let { status ->
 status.text("state").ifBlank { if (status.flag("connected")) "Connected" else "Not connected" }
  .replace('_', ' ').replaceFirstChar { it.uppercase() }
} ?: if (state.busy) "Loading…" else "Status unavailable"

@Composable internal fun SettingsGroup(title: String? = null, modifier: Modifier = Modifier, content: @Composable ColumnScope.() -> Unit) {
 Column(modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(5.dp)) {
  if (title != null) Text(title, Modifier.padding(start = 12.dp).semantics { heading() },
   style = MaterialTheme.typography.labelLarge, color = MaterialTheme.colorScheme.primary)
  Surface(shape = RoundedCornerShape(16.dp), color = MaterialTheme.colorScheme.surfaceContainer) {
   Column(Modifier.fillMaxWidth(), content = content)
  }
 }
}

@Composable internal fun SettingsDivider() {
 HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
}

@Composable internal fun SettingsRow(
 title: String,
 summary: String? = null,
 modifier: Modifier = Modifier,
 value: String? = null,
 enabled: Boolean = true,
 arrow: Boolean = true,
 prominent: Boolean = false,
 titleColor: Color = MaterialTheme.colorScheme.onSurface,
 leading: (@Composable () -> Unit)? = null,
 onClick: (() -> Unit)? = null,
) {
 val colors = MaterialTheme.colorScheme
 Row(modifier.fillMaxWidth().heightIn(min = if (prominent) 64.dp else 54.dp)
  .then(if (onClick != null) Modifier.clickable(enabled = enabled, role = Role.Button, onClick = onClick) else Modifier)
  .padding(horizontal = 12.dp, vertical = 8.dp), verticalAlignment = Alignment.CenterVertically,
  horizontalArrangement = Arrangement.spacedBy(10.dp)) {
  leading?.invoke()
  Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
   Text(title, style = MaterialTheme.typography.titleSmall, color = if (enabled) titleColor else titleColor.copy(alpha = .55f))
   if (summary != null) Text(summary, style = MaterialTheme.typography.bodySmall, color = colors.onSurfaceVariant)
  }
  if (value != null) Text(value, Modifier.widthIn(max = 104.dp), style = MaterialTheme.typography.bodySmall, color = colors.onSurfaceVariant)
  if (onClick != null && arrow) Icon(Icons.AutoMirrored.Filled.KeyboardArrowRight, null, Modifier.size(18.dp), tint = colors.onSurfaceVariant)
 }
}

@Composable internal fun SettingsCard(title: String? = null, modifier: Modifier = Modifier, content: @Composable ColumnScope.() -> Unit) {
 SettingsGroup(title, modifier) {
  Column(Modifier.fillMaxWidth().padding(12.dp), verticalArrangement = Arrangement.spacedBy(8.dp), content = content)
 }
}
