package com.everyonesoftware.daemon

import org.junit.Assert.*
import org.junit.Test

class SettingsSearchTest {
 private val key = SettingsSearchEntry(SettingsPage.Research, "key", "Brave Search API key", "Saved")
 private val timezone = SettingsSearchEntry(SettingsPage.Research, "timezone", "Reset timezone", "America/Los_Angeles")
 private val installed = SettingsSearchEntry(SettingsPage.Updates, "version", "Installed version", "0.1.240")
 private val index = listOf(key, timezone, installed)

 @Test fun transpositionHighlightsTheCorrectedWord() {
  val result = searchSettings(index, "brvae").single()
  assertEquals(key, result.entry)
  assertEquals(listOf(0 until 5), result.titleRanges)
 }

 @Test fun partialMatchHighlightsOnlyTheSubstring() {
  val range = searchSettings(index, "TIME").single().titleRanges.single()
  assertEquals("time", timezone.title.substring(range))
 }

 @Test fun tokensCanCrossBreadcrumbAndValue() {
  val result = searchSettings(index, "research angeles").single()
  assertEquals(timezone, result.entry)
  assertEquals(listOf(4 until 12), result.sectionRanges)
  assertEquals(listOf(12 until 19), result.valueRanges)
 }

 @Test fun actualVersionCanBeMatchedWithPunctuation() {
  assertEquals(listOf(0 until 7), searchSettings(index, "0.1.240").single().valueRanges)
 }

 @Test fun unrelatedOrNonwordQueriesReturnNoResults() {
  for (query in listOf("", "  ", "...", "brave irrelevant")) assertTrue(searchSettings(index, query).isEmpty())
 }
}
