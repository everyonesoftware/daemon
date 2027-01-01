package com.everyonesoftware.daemon

import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import android.view.KeyEvent as AndroidKeyEvent
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.toPixelMap
import androidx.compose.ui.input.key.Key
import androidx.compose.ui.test.*
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.core.view.ViewCompat
import androidx.core.view.WindowInsetsCompat
import androidx.core.view.WindowInsetsControllerCompat
import androidx.test.platform.app.InstrumentationRegistry
import kotlinx.coroutines.*
import okhttp3.mockwebserver.*
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import java.io.Closeable
import java.net.InetAddress
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit

class ControllerUiRegressionTest {
 @get:Rule val compose=createAndroidComposeRule<ComponentActivity>()
 private inner class Fixture(val pending: Boolean=false, val resets: Boolean=false, val failConsume: Boolean=false, edgeToEdgeChat: Boolean=false, search: Boolean=false, history: Boolean=false, allowance: Boolean=false) : Closeable {
  val requests=CopyOnWriteArrayList<RecordedRequest>()
  val actionPosts get()=requests.filter { it.method=="POST" && it.path!="/api/auth/login" }
  private val searchFinished=CountDownLatch(1)
  private val grants="""{"grants":[{"id":"grant-session","scope":"session","conversation_id":"c","title":"Saved conversation"},{"id":"grant-always","scope":"always"}]}"""
  private val profile="profile_abcdefghijklmnopqrstuv"
  private val expiry=4102444800L
  private val status="""{"profile_id":"$profile","connection_id":"connection","state":"connected","available":true,"resets":{"available_count":1,"expirations":[{"count":1,"expires_at":$expiry}],"details_complete":true,"next":{"credit_id":"first-credit","expires_at":$expiry},"history":[{"kind":"expired","at":1795050000}]}}"""
  val server=MockWebServer()
  val controller=AgentController(MemorySessionStore(),CoroutineScope(SupervisorJob()+Dispatchers.Main.immediate))
  init {
   server.dispatcher=object: Dispatcher() { override fun dispatch(r: RecordedRequest): MockResponse {
    requests.add(r)
    val body=when(r.requestUrl!!.encodedPath) {
     "/api/auth/login", "/api/auth/me" -> "{\"id\":\"user\",\"username\":\"fixture\"}"
     "/api/conversations" -> if(history) """{"conversations":[{"id":"a","title":"Sage garden"},{"id":"b","title":"Weekend plans"}]}""" else """{"conversations":[]}"""
     "/api/models" -> "{\"models\":[{\"id\":\"model\"}]}"
     "/api/auth/status" -> if(allowance) """{"connected":true,"plan_usage_enabled":true}""" else "{\"connected\":false}"
     "/api/auth/profiles" -> "{\"active_profile_id\":\"${if(pending) "" else "profile_abcdefghijklmnopqrstuv"}\",\"profiles\":[{\"id\":\"profile_abcdefghijklmnopqrstuv\",\"label\":\"Saved account\",\"registration_pending\":$pending}]}"
     "/api/usage/status" -> if(resets) status else """{"profile_id":"$profile","connection_id":"connection"}"""
     "/api/usage/history" -> {
      if(!allowance) return MockResponse().setResponseCode(404)
      val now=java.time.Instant.now().epochSecond
      val reset=now+7200
      val window=r.requestUrl!!.queryParameter("window_id").takeUnless { it.isNullOrBlank() } ?: "primary"
      """{"provider":"chatgpt","scope":"$profile","window_id":"$window","windows":[{"id":"primary","label":"5-hour window"},{"id":"secondary","label":"Weekly window"}],"observed_at":$now,"period_start":${now-86400},"remaining_percent":40,"reset_at":$reset,"stale":false,"gap_seconds":180,"lifetime_average":{"percent_per_day":600,"since":${now-86400},"covered_seconds":3600},"points":[{"at":${now-3600},"remaining_percent":50,"reset_at":$reset},{"at":$now,"remaining_percent":40,"reset_at":$reset}]}"""
     }
     "/api/claude/history" -> claudeHistory(java.time.Instant.now().epochSecond)
     "/api/usage/resets/consume" -> if(failConsume) return MockResponse().setResponseCode(503).setBody("""{"error":"Could not verify the reset."}""") else
      """{"outcome":"reset","status":{"profile_id":"$profile","connection_id":"connection","state":"connected","available":true,"resets":{"available_count":0,"expirations":[],"details_complete":true,"history":[{"kind":"used","at":1796000000},{"kind":"expired","at":1795050000}]}}}"""
     "/api/research/settings" -> """{"settings":{"revision":"current-revision","configured":true,"budget":{"enabled":true,"maximum":123,"period":"month","timezone":"America/Los_Angeles"}}}"""
     "/api/research/settings/check" -> "{}"
     "/api/research/permissions" -> grants
     "/api/research/permissions/revoke" -> """{"grants":[{"id":"grant-always","scope":"always"}]}"""
     "/api/research/tasks" -> {
      if(r.path!="/api/research/tasks?mode=auto" || !search) return MockResponse().setResponseCode(404)
      return MockResponse().setResponseCode(201).setBody("""{"task":{"id":"t","scope":"public_web_search","status":"approved","search_available":true}}""")
     }
     "/api/research/tasks/t" -> """{"task":{"id":"t","status":"running","pending_search":{"id":"search-1","query":"LED bulb recycling Portland"}}}"""
     "/api/research/tasks/t/search" -> { searchFinished.countDown(); """{"task":{"id":"t","status":"running"}}""" }
     "/api/chat" -> { searchFinished.await(45,TimeUnit.SECONDS); """{"reply":"Search result answer","conversation_id":"c"}""" }
     "/api/memories" -> """{"enabled":true,"entries":[{"id":"memory","category":"preference","content":"fixture-private-memo-xylophone"}]}"""
     "/auth/start" -> "{\"connected\":true,\"profile_id\":\"profile_abcdefghijklmnopqrstuv\"}"
     else -> return MockResponse().setResponseCode(404).setBody("{\"error\":\"Not found\"}")
    }
    return MockResponse().setBody(body).setHeader("Content-Type","application/json")
   } }
   server.start(InetAddress.getByName("127.0.0.1"),0)
   val endpoint="http://127.0.0.1:${server.port}/"
   compose.runOnUiThread {
    if(edgeToEdgeChat) compose.activity.enableEdgeToEdge()
    compose.activity.setContent { DaemonTheme { AgentApp(controller) } }
    controller.login(endpoint,"fixture","fixture-password",false)
   }
   compose.waitUntil(30000) { !controller.state.value.busy }
   assertNotNull("Fixture sign-in failed: ${controller.state.value.error}; requests=${requests.map { it.path }}",controller.state.value.user)
   if(!edgeToEdgeChat && !search && !history) {
    compose.onNodeWithContentDescription("Settings").performClick()
    compose.waitUntil(30000) { !controller.state.value.busy }
    assertNotNull("Fixture Settings failed: ${controller.state.value.error}; requests=${requests.map { it.path }}",controller.state.value.researchSettings)
   }
  }
  // A week of weekly readings, with the current five-hour window beside them.
  private fun claudeHistory(now: Long): String {
   fun window(id: String, reset: Long, left: Int, points: List<String>, extra: String="") =
    """{"provider":"claude","scope":"Claude","window_id":"$id","observed_at":$now,"gap_seconds":960,"stale":false,"period_start":${now-374400},"reset_at":$reset,"remaining_percent":$left,"lifetime_average":{"percent_per_day":11,"since":${now-1209600},"covered_seconds":600000},"points":[${points.joinToString(",")}]$extra}"""
   fun points(reset: Long, from: Int, start: Int, end: Int) = (from downTo 0 step 300).map {
    """{"at":${now-it},"remaining_percent":${end+(start-end)*it.toLong()/from},"reset_at":$reset}"""
   }
   val session=window("five_hour",now+9000,28,points(now+9000,9000,100,28))
   return window("seven_day",now+230400,48,points(now+230400,86400,65,48),""","five_hour":$session""")
  }
  fun click(label: String) {
   compose.onNodeWithTag("settings-detail").performScrollToNode(hasText(label))
   compose.onNodeWithText(label).performClick()
   compose.waitUntil(10000) { !controller.state.value.busy }
  }
  override fun close() { searchFinished.countDown(); compose.runOnUiThread { controller.close() }; server.close() }
 }
 @Test fun allowanceHistoryRendersLifetimeRateInspectsExactReadingsAndPreservesSelectors() {
  Fixture(allowance=true).use { f ->
   compose.onNodeWithText("ChatGPT Connection").performClick()
   f.click("View usage history")
   compose.onNodeWithText("Lifetime average · 600% / day").assertIsDisplayed()
   compose.onNodeWithText("40%").assertIsDisplayed()
   compose.onNodeWithText("Forecast").assertDoesNotExist()
   // The point one hour before Now is ~60% across the 24h plot, at the 50% grid line.
   compose.onNodeWithTag("allowance-chart").performTouchInput { click(androidx.compose.ui.geometry.Offset(width * 0.60f, height * 0.50f)) }
   compose.onNodeWithText("50% remaining").assertIsDisplayed()
   compose.onNodeWithContentDescription("Clear selected point").performClick()
   compose.onNodeWithText("50% remaining").assertDoesNotExist()
   compose.onNodeWithText("24 hours").performClick()
   compose.onNodeWithText("1 week").performClick()
   compose.waitUntil(10000) { !f.controller.state.value.busy }
   compose.onNodeWithText("5-hour window").performClick()
   compose.onNodeWithText("Weekly window").performClick()
   compose.waitUntil(10000) { !f.controller.state.value.busy }
   val history=f.requests.filter { it.requestUrl!!.encodedPath=="/api/usage/history" }.map { it.requestUrl!! }
   assertEquals(listOf("24h", "week", "week"),history.map { it.queryParameter("range") })
   assertEquals(listOf("", "primary", "secondary"),history.map { it.queryParameter("window_id") })
  }
 }
 @Test fun claudeHistoryStacksWeeklyAboveFiveHourWithoutASelector() {
  Fixture(history=true).use { f ->
   compose.runOnUiThread { f.controller.history("claude") }
   compose.waitUntil(10000) { f.controller.state.value.history!=null }
   compose.onNodeWithText("48% left").assertIsDisplayed()
   compose.onNodeWithText("28% left").assertIsDisplayed()
   compose.onNodeWithText("Weekly window").assertDoesNotExist()
   val weekly=compose.onNodeWithTag("allowance-chart").fetchSemanticsNode().boundsInRoot
   val session=compose.onNodeWithTag("allowance-chart-five").fetchSemanticsNode().boundsInRoot
   assertTrue(weekly.bottom <= session.top)
   assertEquals(weekly.width,session.width,1f)
   assertEquals(listOf(""),f.requests.filter { it.requestUrl!!.encodedPath=="/api/claude/history" }
    .map { it.requestUrl!!.queryParameter("window_id") })
  }
 }
 @Test fun inlineSearchScopeSelectionDoesNotApproveUntilPrimaryAction() {
  Fixture(search=true).use { f ->
   compose.onNodeWithText("Request web research").assertDoesNotExist()
   compose.onNodeWithTag("composer").performTextInput("Where can I recycle LED bulbs?")
   compose.onNodeWithTag("send").performClick()
   compose.waitUntil(30000) { f.controller.state.value.pendingResearch!=null }
   compose.onNodeWithText("Search the public web?").assertIsDisplayed()
   compose.onNodeWithText("Query to send to Brave Search").assertIsDisplayed()
   compose.onNodeWithText("LED bulb recycling Portland").assertIsDisplayed()
   compose.onNodeWithText("Allow once").assertIsDisplayed()
   compose.onNodeWithContentDescription("Choose approval duration").performClick()
   compose.onNodeWithText("Allow always").performClick()
   compose.onNodeWithContentDescription("Choose approval duration").assertIsDisplayed()
   compose.onNodeWithText("Allow session").assertDoesNotExist()
   assertEquals(listOf("/api/research/tasks?mode=auto","/api/chat"),f.actionPosts.map { it.path })
   compose.onNodeWithText("Allow always").performClick()
   compose.waitUntil(30000) { !f.controller.state.value.busy }
   val decision=f.actionPosts.single { it.path=="/api/research/tasks/t/search" }
   assertEquals(json("id" to "search-1","scope" to "always"),parseObject(decision.body.clone().readUtf8()))
   compose.onNodeWithText("Search the public web?").assertDoesNotExist()
   compose.onNodeWithText("Search result answer").assertIsDisplayed()
  }
 }
 @Test fun permissionsRevokeReadsBackRemainingGrants() {
  Fixture().use { f ->
   compose.onNodeWithTag("settings-scroll").performScrollToNode(hasTestTag("settings-permissions"))
   compose.onNodeWithTag("settings-permissions").performClick()
   val settings=compose.onNodeWithTag("settings-detail")
   val revoke=hasContentDescription("Revoke search permission for Saved conversation")
   settings.performScrollToNode(revoke)
   compose.onNode(revoke).performClick()
   compose.waitUntil(30000) { !f.controller.state.value.busy }
   val request=f.actionPosts.single()
   assertEquals("/api/research/permissions/revoke",request.path)
   assertEquals(json("id" to "grant-session"),parseObject(request.body.clone().readUtf8()))
   compose.onNode(revoke).assertDoesNotExist()
   settings.performScrollToNode(hasText("All conversations"))
   compose.onNodeWithText("All conversations").assertIsDisplayed()
  }
 }
 @Test fun edgeToEdgeConversationDrawerOpensWithMenuTapButNotBySwiping() {
  Fixture(edgeToEdgeChat=true).use { fixture ->
   val menu=compose.onNodeWithContentDescription("Conversations")
   val windowInsets=compose.runOnIdle {
    checkNotNull(ViewCompat.getRootWindowInsets(compose.activity.window.decorView))
   }
   val statusBarBottom=windowInsets.getInsets(WindowInsetsCompat.Type.statusBars()).top
   assertTrue("Test requires a visible status bar",statusBarBottom>0)
   val menuTop=menu.fetchSemanticsNode().boundsInWindow.top
   assertTrue("Menu starts at $menuTop px, behind the status bar ending at $statusBarBottom px",menuTop>=statusBarBottom)
   val drawerAction=compose.onNodeWithContentDescription("Search conversations")
   val leftInset=windowInsets.getInsets(WindowInsetsCompat.Type.displayCutout()).left
   if(InstrumentationRegistry.getArguments().getString("requireLeftCutout")=="true") {
    assertTrue("Test requires a left display cutout",leftInset>0)
   }
   fun assertNoDrawerInCutoutMargin() {
    if(leftInset==0) return
    val background=compose.runOnIdle { DaemonAppearance(compose.activity).current.background }
    val pixels=compose.onRoot().captureToImage().toPixelMap()
    assertEquals("Closed drawer must not paint in the left safe-area margin",
     background,pixels[leftInset-1,pixels.height/4])
   }
   fun swipeTowardConversations() {
    compose.onRoot().performTouchInput {
     swipe(Offset(width * 0.05f, height * 0.45f), Offset(width * 0.85f, height * 0.45f))
    }
   }
   assertNoDrawerInCutoutMargin()
   drawerAction.assertIsNotDisplayed()
   swipeTowardConversations()
   drawerAction.assertIsNotDisplayed()
   menu.performTouchInput { click() }
   drawerAction.assertIsDisplayed()
   compose.onNode(hasText("Settings") and hasClickAction()).performClick()
   compose.waitUntil(10000) { !fixture.controller.state.value.busy }
   compose.onNodeWithTag("settings-scroll").performScrollToNode(hasTestTag("settings-chatgpt"))
   compose.onNodeWithTag("settings-chatgpt").performClick()
   compose.onNodeWithTag("settings-detail").assertIsDisplayed()
   swipeTowardConversations()
   drawerAction.assertIsNotDisplayed()
   compose.onNodeWithTag("settings-detail").assertIsDisplayed()
   assertNoDrawerInCutoutMargin()
  }
 }
 @OptIn(ExperimentalTestApi::class)
 @Test fun conversationSearchTogglesFiltersAndResetsWithoutLeavingHistoryOnEscape() {
  Fixture(history=true).use { fixture ->
   val menu=compose.onNodeWithContentDescription("Conversations")
   val toggle=compose.onNodeWithContentDescription("Search conversations")
   val field=compose.onNodeWithTag("conversation-search")
   val sage=compose.onNode(hasText("Sage garden") and hasClickAction())
   val weekend=compose.onNode(hasText("Weekend plans") and hasClickAction())
   val newChat=compose.onNodeWithTag("drawer-new-conversation")
   val requests=fixture.requests.map { it.path }

   menu.performTouchInput { click() }
   toggle.assertIsOff()
   field.assertDoesNotExist()
   sage.assertIsDisplayed()
   weekend.assertIsDisplayed()

   toggle.performTouchInput { click() }
   toggle.assertIsOn()
   field.assertIsFocused().performTextInput("  sAgE  ")
   sage.assertIsDisplayed()
   weekend.assertDoesNotExist()
   field.performKeyInput { pressKey(Key.Escape) }
   field.assertDoesNotExist()
   toggle.assertIsOff().assertIsFocused()
   weekend.assertIsDisplayed()
   toggle.performKeyInput { pressKey(Key.Escape) }
   toggle.assertIsNotDisplayed()
   menu.performTouchInput { click() }
   toggle.assertIsOff()

   toggle.performTouchInput { click() }
   field.assertIsFocused().performTextInput("week")
   sage.assertDoesNotExist()
   toggle.performTouchInput { click() }
   field.assertDoesNotExist()
   sage.assertIsDisplayed()
   weekend.assertIsDisplayed()

   toggle.performTouchInput { click() }
   field.performTextInput("week")
   newChat.performTouchInput { click() }
   toggle.assertIsNotDisplayed()
   menu.performTouchInput { click() }
   field.assertDoesNotExist()
   weekend.assertIsDisplayed()
   sage.assertIsDisplayed()
   assertEquals(requests,fixture.requests.map { it.path })
  }
 }
 @Test fun settingsSearchFindsLiveValuesWithoutRequestsAndJumpsToTheExactControl() {
  Fixture().use { fixture ->
   val toggle=compose.onNodeWithTag("settings-search-toggle")
   val field=compose.onNodeWithTag("settings-search-field")
   val requests=fixture.requests.map { it.path }
   compose.onNodeWithTag("settings-scroll").assertIsDisplayed()
   toggle.performTouchInput { click() }
   field.assertIsFocused().performTextInput("xylophone")
   compose.onNodeWithText("No settings found").assertIsDisplayed()
   compose.onNodeWithContentDescription("Clear settings search").performClick()
   compose.onNodeWithTag("settings-scroll").assertIsDisplayed()
   field.assertIsFocused().performTextInput("brvae")
   compose.onNode(hasText("Brave Search API key") and hasClickAction()).assertIsDisplayed()
   compose.onNodeWithContentDescription("Clear settings search").performClick()
   field.assertIsFocused().performTextInput("timezne angeles")
   val resetTimezone=hasText("Reset timezone") and hasClickAction()
   val result=compose.onNode(resetTimezone)
   val results=compose.onNodeWithTag("settings-search-results")
   results.performScrollToNode(resetTimezone)
   result.assertIsDisplayed()
   // Exercise hardware Escape after the IME has relinquished its own key handling.
   val view=compose.activity.window.decorView
   compose.runOnUiThread {
    WindowInsetsControllerCompat(compose.activity.window,view).hide(WindowInsetsCompat.Type.ime())
   }
   compose.waitUntil(10000) { view.hasWindowFocus() && ViewCompat.getRootWindowInsets(view)?.isVisible(WindowInsetsCompat.Type.ime()) == false }
   val input=InstrumentationRegistry.getInstrumentation()
   field.assertIsFocused()
   input.sendKeyDownUpSync(AndroidKeyEvent.KEYCODE_ESCAPE)
   field.assertDoesNotExist()
   toggle.assertIsFocused()
   input.sendKeyDownUpSync(AndroidKeyEvent.KEYCODE_ENTER)
   field.assertIsFocused().performTextInput("timezne angeles")
   results.performScrollToNode(resetTimezone)
   result.performClick()
   field.assertDoesNotExist()
   toggle.assertDoesNotExist()
   compose.onNodeWithTag("settings-target-research-timezone").assertIsDisplayed()
   compose.onNodeWithContentDescription("Back to Settings").performClick()
   field.assertDoesNotExist()
   compose.onNodeWithTag("settings-research").assertIsDisplayed()
   assertEquals(requests,fixture.requests.map { it.path })
  }
 }
 @Test fun testSavedKeyButtonUsesActualCheckEndpoint() {
  Fixture().use { f ->
   compose.onNodeWithTag("settings-scroll").performScrollToNode(hasTestTag("settings-research"))
   compose.onNodeWithTag("settings-research").performClick()
   f.click("Test saved key")
   val request=f.requests.last { it.method=="POST" }
   assertEquals("/api/research/settings/check",request.path)
   assertEquals(json("expected_revision" to "current-revision"),parseObject(request.body.clone().readUtf8()))
   assertEquals("",f.controller.state.value.error)
  }
 }
 @Test fun savedDisconnectedAccountHasReconnectSeparateFromAddAccount() {
  Fixture().use { f ->
   compose.onNodeWithTag("settings-chatgpt").performClick()
   f.click("Reconnect with ChatGPT")
   assertEquals("/auth/start",f.requests.last { it.method=="POST" }.path)
   f.click("Add account")
   assertEquals("/auth/start?mode=add",f.requests.last { it.method=="POST" }.path)
  }
 }
 @Test fun pendingAccountSelectorResumesExactAccountWithoutPasswordConfirmation() {
  Fixture(pending=true).use { f ->
   compose.onNodeWithTag("settings-chatgpt").performClick()
   compose.onNodeWithTag("settings-detail").performScrollToNode(hasText("Select active account"))
   compose.onNodeWithText("Select active account").performClick()
   compose.onNodeWithText("Saved account").performClick()
   compose.waitUntil(10000) { f.requests.any { it.path?.startsWith("/auth/start?")==true } && !f.controller.state.value.busy }
   assertEquals("/auth/start?mode=retry&profile_id=profile_abcdefghijklmnopqrstuv",f.requests.last { it.method=="POST" }.path)
   compose.onNodeWithText("Daemon password").assertDoesNotExist()
   f.click("Add account")
   assertEquals("/auth/start?mode=add",f.requests.last { it.method=="POST" }.path)
  }
 }
 @Test fun resetConfirmationCancelsWithoutWriteAndPublishesOnlyServerHistory() {
  Fixture(resets=true).use { f ->
   compose.onNodeWithTag("settings-chatgpt").performClick()
   f.click("Use a reset")
   compose.onNodeWithText("Use 1 reset?").assertIsDisplayed()
   compose.onNode(hasText("Saved account",substring=true) and hasText("This can’t be undone.",substring=true)).assertExists()
   compose.onNodeWithText("This can’t be undone.",substring=true).assertExists()
   compose.onNodeWithText("Cancel").performClick()
   assertTrue(f.actionPosts.isEmpty())
   f.click("Use a reset")
   compose.onNodeWithText("Use reset").performClick()
   compose.waitUntil(10000) { !f.controller.state.value.busy }
   val request=f.actionPosts.single()
   assertEquals("/api/usage/resets/consume",request.path)
   val body=parseObject(request.body.clone().readUtf8())
   java.util.UUID.fromString(body.text("attempt_id"))
   assertEquals(json("profile_id" to "profile_abcdefghijklmnopqrstuv","connection_id" to "connection","credit_id" to "first-credit","attempt_id" to body.text("attempt_id"),
    "confirmed_count" to 1,"confirmed_expires_at" to 4102444800L),body)
   compose.onNodeWithTag("settings-detail").performScrollToNode(hasText("Use a reset"))
   compose.onNodeWithText("Use a reset").assertIsNotEnabled()
   f.click("Reset history")
   compose.onNodeWithTag("settings-detail").performScrollToNode(hasText("1 reset used"))
   compose.onAllNodesWithText("1 reset used").assertCountEquals(1)
  }
 }
 @Test fun uncertainResetDoesNotReplayOrKeepTheObsoleteOffer() {
  Fixture(resets=true,failConsume=true).use { f ->
   compose.onNodeWithTag("settings-chatgpt").performClick()
   f.click("Use a reset")
   compose.onNodeWithText("Use reset").performClick()
   compose.waitUntil(10000) { !f.controller.state.value.busy }
   compose.onNodeWithTag("settings-detail").performScrollToNode(hasText("Use a reset"))
   compose.onNodeWithText("Use a reset").assertIsNotEnabled()
   compose.onNodeWithText("Could not verify the reset.",substring=true).assertExists()
   assertEquals(listOf("/api/usage/resets/consume"),f.actionPosts.map { it.path })
  }
 }
}
