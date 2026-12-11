package com.everyonesoftware.daemon

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.expandIn
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.shrinkOut
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.relocation.BringIntoViewRequester
import androidx.compose.foundation.relocation.bringIntoViewRequester
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.KeyboardArrowRight
import androidx.compose.material.icons.filled.Close
import androidx.compose.material.icons.filled.Search
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.ui.platform.LocalSoftwareKeyboardController
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.*
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.TextFieldValue
import androidx.compose.ui.unit.dp

@Composable internal fun SettingsSearchToggle(open: Boolean, modifier: Modifier, onClick: () -> Unit) {
 val label = if (open) "Close settings search" else "Search settings"
 IconButton(onClick, modifier.testTag("settings-search-toggle")) {
  Icon(if (open) Icons.Default.Close else Icons.Default.Search, label,
   tint = if (open) MaterialTheme.colorScheme.primary else LocalContentColor.current)
 }
}

@Composable internal fun SettingsSearchField(open: Boolean, query: TextFieldValue, onQuery: (TextFieldValue) -> Unit, onSubmit: () -> Unit) {
 val keyboard = LocalSoftwareKeyboardController.current
 val focus = remember { FocusRequester() }
 AnimatedVisibility(open, enter = expandIn(expandFrom = Alignment.TopEnd) + fadeIn(),
  exit = shrinkOut(shrinkTowards = Alignment.TopEnd) + fadeOut()) {
  OutlinedTextField(query, { if (it.text.length <= 100 || it.text.length < query.text.length) onQuery(it) },
   modifier = Modifier.fillMaxWidth().padding(start = 14.dp, end = 14.dp, bottom = 12.dp)
    .focusRequester(focus).testTag("settings-search-field"),
   enabled = open, singleLine = true, label = { Text("Search all settings") },
   leadingIcon = { Icon(Icons.Default.Search, null) },
   trailingIcon = {
    if (query.text.isNotEmpty()) IconButton(onClick = {
     onQuery(TextFieldValue()); focus.requestFocus(); keyboard?.show()
    }) { Icon(Icons.Default.Close, "Clear settings search") }
   },
   keyboardOptions = KeyboardOptions(autoCorrectEnabled = false, imeAction = ImeAction.Search),
   keyboardActions = KeyboardActions(onSearch = { if (query.composition == null) onSubmit() }),
   colors = daemonFieldColors())
  LaunchedEffect(open) { if (open) { focus.requestFocus(); keyboard?.show() } }
 }
}

@Composable internal fun SettingsSearchResults(query: String, matches: List<SettingsSearchMatch>, onOpen: (SettingsSearchEntry) -> Unit) {
 // A changed query starts at the top without replacing or unfocusing the input.
 key(query) {
  LazyColumn(Modifier.fillMaxSize().testTag("settings-search-results"), contentPadding = PaddingValues(14.dp)) {
   item {
    Row(Modifier.fillMaxWidth().padding(bottom = 8.dp), horizontalArrangement = Arrangement.SpaceBetween) {
     Text("Search results", Modifier.weight(1f).semantics { heading() }, style = MaterialTheme.typography.titleSmall)
     Text("${matches.size} ${if (matches.size == 1) "match" else "matches"}",
      Modifier.semantics { liveRegion = LiveRegionMode.Polite }, style = MaterialTheme.typography.bodySmall)
    }
   }
   if (matches.isEmpty()) item {
    SettingsCard { Text("No settings found"); Text("Try a shorter word, a setting name, or a value.") }
   }
   itemsIndexed(matches, key = { _, result -> "${result.entry.page.tag}-${result.entry.id}" }) { index, result ->
    val colors = MaterialTheme.colorScheme
    Surface(color = colors.surfaceContainer) {
     Column {
      if (index > 0) SettingsDivider()
      Row(Modifier.fillMaxWidth().heightIn(min = 64.dp).clickable(role = Role.Button) { onOpen(result.entry) }
       .padding(horizontal = 12.dp, vertical = 8.dp), verticalAlignment = Alignment.CenterVertically) {
       Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
        Text(markedSettingText(result.entry.breadcrumb, result.sectionRanges), style = MaterialTheme.typography.labelSmall, color = colors.onSurfaceVariant)
        Text(markedSettingText(result.entry.title, result.titleRanges), style = MaterialTheme.typography.titleSmall)
        result.entry.value?.let {
         Text(markedSettingText(it, result.valueRanges), style = MaterialTheme.typography.bodySmall, color = colors.onSurfaceVariant)
        }
       }
       Icon(Icons.AutoMirrored.Filled.KeyboardArrowRight, null, tint = colors.onSurfaceVariant)
      }
     }
    }
   }
  }
 }
}

@Composable private fun markedSettingText(text: String, ranges: List<IntRange>) = buildAnnotatedString {
 val colors = MaterialTheme.colorScheme
 append(text)
 ranges.forEach { addStyle(SpanStyle(color = colors.onPrimary, background = colors.primary, fontWeight = FontWeight.SemiBold), it.first, it.last + 1) }
}

internal val LocalSettingsSearchTarget = compositionLocalOf<SettingsSearchEntry?> { null }

/** Reveal a control without activating it (or opening its keyboard, confirmation or disclosure). */
@Composable internal fun settingsTarget(id: String): Modifier {
 val target = LocalSettingsSearchTarget.current ?: return Modifier
 if (target.id != id) return Modifier
 val requester = remember(target) { BringIntoViewRequester() }
 var positioned by remember(target) { mutableStateOf(false) }
 LaunchedEffect(target, positioned) { if (positioned) requester.bringIntoView() }
 return Modifier.testTag("settings-target-${target.page.tag}-$id")
  .bringIntoViewRequester(requester).onGloballyPositioned { positioned = true }
  .border(1.dp, MaterialTheme.colorScheme.primary, MaterialTheme.shapes.small)
}
