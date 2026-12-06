package com.everyonesoftware.daemon

import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.launch
import kotlinx.coroutines.test.runTest
import org.junit.Assert.*
import org.junit.Test

class UpdateInstallSessionTest {
 @Test fun pauseAndResumeInvalidateBothKindsOfPendingHandoff() = runTest {
  for(result in listOf("permission settings", "installer")) {
   val session=UpdateInstallSession()
   var foreground=true
   val pending=requireNotNull(session.tap { foreground })
   val started=CompletableDeferred<Unit>()
   val prepare=CompletableDeferred<String>()
   val launches=mutableListOf<String>()
   val job=launch { started.complete(Unit); val handoff=prepare.await(); if(pending()) launches.add(handoff) }
   started.await()
   foreground=false
   session.invalidate()
   foreground=true
   prepare.complete(result)
   job.join()
   assertTrue(launches.isEmpty())
   assertTrue(requireNotNull(session.tap { foreground })())
  }
 }

 @Test fun liveNavigationChangeAndPanelReplacementDiscardOldTap() {
  val session=UpdateInstallSession()
  var revision=0
  val original=revision
  val navigated=requireNotNull(session.tap { revision==original })
  revision++
  assertFalse(navigated())
  val detached=requireNotNull(session.tap { true })
  session.invalidate()
  assertTrue(requireNotNull(UpdateInstallSession().tap { true })())
  assertFalse(detached())
 }

 @Test fun noTapCanBeCapturedInBackground() {
  assertNull(UpdateInstallSession().tap { false })
 }
}