package com.everyonesoftware.daemon

import android.content.Context
import android.content.pm.*
import android.os.Build
import kotlinx.coroutines.*
import kotlinx.coroutines.flow.*
import net.everyonesoftware.android.updates.UpdateApkExpectation
import net.everyonesoftware.android.updates.UpdateApkHandoff
import net.everyonesoftware.android.updates.UpdateApkInstaller
import java.io.File
import java.nio.file.Files
import java.util.UUID

internal data class ApkIdentity(val packageName: String,val code: Int,val version: String?,val debuggable: Boolean,val signers: List<ByteArray>)
internal fun verifyApkPolicy(installed: ApkIdentity, archive: ApkIdentity, offer: UpdateOffer) {
 require(installed.packageName=="com.everyonesoftware.daemon" && archive.packageName==installed.packageName)
 require(archive.code==offer.code && archive.code>installed.code && archive.version==offer.version)
 require(!archive.debuggable || installed.debuggable)
 require(installed.signers.isNotEmpty() && archive.signers.isNotEmpty() && installed.signers.all { it.isNotEmpty() })
 val current=installed.signers.map(::sha256).sorted(); val next=archive.signers.map(::sha256).sorted()
 require(current==next && next.size==1 && next.single()==offer.signer) { "Update signer differs from installed app" }
}
internal class UpdateInstaller(private val context: Context) {
 private val shared = UpdateApkInstaller(context)
 val stagingDirectory: File get() = shared.stagingDirectory

 @Suppress("DEPRECATION") private fun identity(file: File?): ApkIdentity {
  var flags=if(Build.VERSION.SDK_INT>=28) PackageManager.GET_SIGNING_CERTIFICATES else PackageManager.GET_SIGNATURES
  // Some Android versions only collect archive certificates with both flags.
  if(file!=null) flags=flags or PackageManager.GET_SIGNATURES
  val info=requireNotNull(if(file==null) context.packageManager.getPackageInfo(context.packageName,flags) else context.packageManager.getPackageArchiveInfo(file.path,flags))
  val signers=if(Build.VERSION.SDK_INT>=28) info.signingInfo?.apkContentsSigners else info.signatures
  return ApkIdentity(info.packageName,if(Build.VERSION.SDK_INT>=28) Math.toIntExact(info.longVersionCode) else info.versionCode,info.versionName,requireNotNull(info.applicationInfo).flags and ApplicationInfo.FLAG_DEBUGGABLE != 0,requireNotNull(signers).map { it.toByteArray() })
 }
 fun verify(file: File, offer: UpdateOffer) {
  val directory=stagingDirectory
  val expected=File(File(context.cacheDir.canonicalFile,directory.name),file.name)
  require(file.parentFile==directory && !Files.isSymbolicLink(directory.toPath()) && !Files.isSymbolicLink(file.toPath()) &&
   file.canonicalFile==expected && file.isFile && file.length()==offer.size)
  val verified=verifiedApkSigners(file,Build.VERSION.SDK_INT)
  val archive=identity(file)
  require(verified.map(::sha256).sorted()==archive.signers.map(::sha256).sorted()) { "APK signer metadata differs from verified signer" }
  verifyApkPolicy(identity(null),archive.copy(signers=verified),offer)
  val digest=java.security.MessageDigest.getInstance("SHA-256")
  file.inputStream().use { input -> val bytes=ByteArray(32768); while(true) { val count=input.read(bytes); if(count<0) break; digest.update(bytes,0,count) } }
  require(digest.digest().joinToString("") { "%02x".format(it.toInt() and 255) }==offer.hash) { "Update bytes changed" }
 }
 fun prepare(file: File, offer: UpdateOffer): UpdateApkHandoff {
  // Keep Daemon's cryptographic verification and manifest signer pin even though
  // the shared installer also verifies the candidate identity and bytes.
  verify(file,offer)
  return shared.prepare(file,UpdateApkExpectation(offer.size,offer.hash,offer.code.toLong(),offer.version))
 }
 fun canInstall()=shared.canRequestInstall()
}

/** Owned by one visible update panel; called only on main. */
internal class UpdateInstallSession {
 private var generation=0L
 fun invalidate() { generation++ }
 fun tap(isForeground: ()->Boolean): (() -> Boolean)? {
  if(!isForeground()) return null
  val tapped=++generation
  return { tapped==generation && isForeground() }
 }
}

data class UpdateState(val phase: String="Not checked yet",val offer: UpdateOffer?=null,val progress: Float=0f,val notes: List<Change>?=null,val notesStatus: String="",val error: String="",val preparingInstall: Boolean=false)
class UpdateManager private constructor(
 private val scope: CoroutineScope,private val client: UpdateClient,private val stagingDirectory: File,
 private val installer: UpdateInstaller?,
 private val downloadFile: suspend (UpdateOffer,File,(Float)->Unit)->Unit,
 private val verifyFile: ((File,UpdateOffer)->Unit)?
) {
 constructor(context: Context,scope: CoroutineScope,client: UpdateClient=UpdateClient()) :
  this(scope,client,UpdateInstaller(context))
 private constructor(scope: CoroutineScope,client: UpdateClient,installer: UpdateInstaller) :
  this(scope,client,installer.stagingDirectory,installer,client::download,null)
 internal constructor(scope: CoroutineScope,client: UpdateClient,stagingDirectory: File,
  downloadFile: suspend (UpdateOffer,File,(Float)->Unit)->Unit,verifyFile: (File,UpdateOffer)->Unit) :
  this(scope,client,stagingDirectory,null,downloadFile,verifyFile)
 private val mutable=MutableStateFlow(UpdateState()); val state=mutable.asStateFlow()
 private var job: Job?=null
 private var staged: File?=null
 fun check() {
  if(job?.isCompleted==false || state.value.phase=="Ready to install") return
  job=scope.launch {
   mutable.value=UpdateState(phase="Checking…")
   try { val offer=client.latest(BuildConfig.VERSION_CODE); mutable.value=UpdateState(phase=if(offer==null) "Up to date" else "Update available",offer=offer) }
   catch(e: Exception) { if(e is CancellationException) throw e; mutable.value=UpdateState(phase="Update unavailable",error=e.message ?: "Try again") }
  }
 }
 fun loadNotes() {
  val offer=state.value.offer ?: return
  if(state.value.notesStatus=="Loading…" || state.value.notes != null) return
  scope.launch {
   mutable.update { it.copy(notesStatus="Loading…") }
   try { val notes=client.changes(BuildConfig.VERSION_CODE,BuildConfig.SOURCE_COMMIT,offer); mutable.update { if(it.offer==offer) it.copy(notes=notes,notesStatus="") else it } }
   catch(e: Exception) { if(e is CancellationException) throw e; mutable.update { if(it.offer==offer) it.copy(notesStatus="Changelog unavailable. Retry") else it } }
  }
 }
 fun download() {
  val offer=state.value.offer ?: return
  if(job?.isCompleted==false || state.value.phase=="Ready to install") return
  job=scope.launch {
   val attempt=currentCoroutineContext().job
   val target=File(stagingDirectory,"update-${UUID.randomUUID()}.apk")
   var downloaded=false
   mutable.update { it.copy(phase="Downloading…",progress=0f,error="") }
   try {
    withContext(Dispatchers.IO) { require(stagingDirectory.isDirectory || stagingDirectory.mkdirs()) }
    withContext(Dispatchers.IO) {
     downloadFile(offer,target) { progress -> if(attempt.isActive) mutable.update { it.copy(progress=progress) } }
     downloaded=true
    }
    mutable.update { it.copy(phase="Verifying…") }
    withContext(Dispatchers.IO) { (verifyFile ?: requireNotNull(installer)::verify)(target,offer) }
    staged=target
    mutable.update { it.copy(phase="Ready to install") }
   } catch(e: Exception) {
    // The job remains incomplete (and all actions stay blocked) until every old
    // download finally and this cleanup have finished settling the attempt.
    withContext(NonCancellable) {
     // A failed transfer cleans its own file. Only delete a completed, unshared transfer here.
     if(downloaded) withContext(Dispatchers.IO) { target.delete() }
     mutable.update {
      if(e is CancellationException) it.copy(phase="Update available",progress=0f,error="Download cancelled")
      else it.copy(phase="Update failed",error=e.message ?: "Verification failed")
     }
    }
    if(e is CancellationException) throw e
   }
  }
 }
 internal fun canInstall()=requireNotNull(installer).canInstall()
 internal fun install(session: UpdateInstallSession,isForeground: ()->Boolean,launch: (UpdateApkHandoff)->Unit) {
  if(state.value.phase!="Ready to install" || job?.isCompleted==false) return
  val offer=state.value.offer ?: return
  val target=staged ?: return
  val stillAllowed=session.tap(isForeground) ?: return
  val installer=requireNotNull(installer)
  job=scope.launch {
   mutable.update { it.copy(preparingInstall=true,error="") }
   try {
    val handoff=withContext(Dispatchers.IO) { installer.prepare(target,offer) }
    if(stillAllowed()) launch(handoff)
   } catch(e: Exception) {
    if(e is CancellationException) throw e
    if(stillAllowed()) {
     // Leave handed-off files intact; Android may still be reading the URI.
     staged=null
     mutable.update { it.copy(phase="Update failed",error="Installation could not start. Download the update and try again.") }
    }
   } finally { mutable.update { it.copy(preparingInstall=false) } }
  }
 }
 fun cancelDownload() {
  if(state.value.phase !in setOf("Downloading…","Verifying…") || job?.isActive!=true) return
  job?.cancel()
  client.cancel()
  // Do not expose Download again or detach file deletion from the owning job.
 }
}
