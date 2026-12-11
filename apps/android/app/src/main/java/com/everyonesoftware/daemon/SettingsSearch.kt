package com.everyonesoftware.daemon

internal data class SettingsSearchEntry(val page: SettingsPage, val id: String, val title: String, val value: String? = null) {
 val breadcrumb get() = if (id == "section") "Settings" else page.label
}
internal data class SettingsSearchMatch(val entry: SettingsSearchEntry, val titleRanges: List<IntRange>, val valueRanges: List<IntRange>, val sectionRanges: List<IntRange>)
private val settingWords = Regex("[\\p{L}\\p{N}\\p{M}]+")
private data class TokenHit(val field: Int, val score: Int, val range: IntRange)

internal fun searchSettings(entries: List<SettingsSearchEntry>, query: String): List<SettingsSearchMatch> {
 val phrase = query.trim().take(100)
 val tokens = settingWords.findAll(phrase).map { it.value.foldForSearch() }.toList()
 if (tokens.isEmpty()) return emptyList()
 return entries.mapNotNull { entry ->
  val fields = listOf(entry.title, entry.value.orEmpty(), entry.breadcrumb)
  val words = fields.map { settingWords.findAll(it).toList() }
  val highlights = List(fields.size) { mutableListOf<IntRange>() }
  var score = 0
  for (token in tokens) {
   val hits = words.flatMapIndexed { field, matches -> matches.mapNotNull { matchToken(token, it, field) } }
   if (hits.isEmpty()) return@mapNotNull null
   score += hits.maxOf { it.score + (2 - it.field) }
   val strongest = hits.maxOf { it.score }
   hits.filter { it.score == strongest || (strongest >= 8 && it.score >= 8) }
    .forEach { highlights[it.field].add(it.range) }
  }
  fields.forEachIndexed { field, text ->
   val start = text.indexOf(phrase, ignoreCase = true)
   if (text.equals(phrase, ignoreCase = true)) score += (7 - field * 2)
   if (start >= 0) highlights[field].add(start until start + phrase.length)
  }
  score to SettingsSearchMatch(entry, mergeRanges(highlights[0]), mergeRanges(highlights[1]), mergeRanges(highlights[2]))
 }.sortedByDescending { it.first }.map { it.second }
}

// Fold each char without expanding it, so highlights keep the display string's offsets.
private fun String.foldForSearch() = map { it.lowercaseChar() }.joinToString("")

private fun matchToken(query: String, match: MatchResult, field: Int): TokenHit? {
 val word = match.value.foldForSearch()
 val start = word.indexOf(query)
 if (start >= 0) {
  val score = when { word == query -> 12; start == 0 -> 10; else -> 8 }
  val first = match.range.first + start
  return TokenHit(field, score, first until first + query.length)
 }
 // Don't autocorrect versions, counts or other numeric tokens.
 if (query.length < 4 || query.any { it.isDigit() } || word.any { it.isDigit() }) return null
 val limit = if (query.length >= 8) 2 else 1
 if (kotlin.math.abs(word.length - query.length) <= limit) {
  val edits = editDistance(query, word)
  if (edits <= limit) return TokenHit(field, 6 - edits, match.range)
 }
 if (query.length * 100 < word.length * 55) return null
 var cursor = 0
 for (letter in query) {
  val next = word.indexOf(letter, cursor)
  if (next < 0) return null
  cursor = next + 1
 }
 return TokenHit(field, 3, match.range)
}

/** Optimal string alignment: adjacent transposition counts as one edit. */
private fun editDistance(a: String, b: String): Int {
 val distances = Array(a.length + 1) { i -> IntArray(b.length + 1) { j -> if (i == 0) j else i } }
 for (i in 1..a.length) for (j in 1..b.length) {
  var best = minOf(distances[i - 1][j] + 1, distances[i][j - 1] + 1,
   distances[i - 1][j - 1] + if (a[i - 1] == b[j - 1]) 0 else 1)
  if (i > 1 && j > 1 && a[i - 1] == b[j - 2] && a[i - 2] == b[j - 1]) best = minOf(best, distances[i - 2][j - 2] + 1)
  distances[i][j] = best
 }
 return distances[a.length][b.length]
}

private fun mergeRanges(ranges: List<IntRange>): List<IntRange> = buildList {
 for (range in ranges.sortedBy { it.first }) {
  val previous = lastOrNull()
  if (previous != null && range.first <= previous.last + 1) set(lastIndex, previous.first..maxOf(previous.last, range.last))
  else add(range)
 }
}
