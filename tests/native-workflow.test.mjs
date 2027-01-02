import assert from 'node:assert/strict';
import { test } from 'node:test';
import { readFileSync } from 'node:fs';
const workflow=readFileSync(new URL('../.github/workflows/publish-image.yml',import.meta.url),'utf8').replaceAll('\r\n','\n');
test('single push workflow uses mandatory shared verify, one job/platform, skipped-compatible release and unconditional release-table repair',()=>{
 const jobs=[...workflow.matchAll(/^  ([a-z_]+):\n(?=    (?:name|outputs|needs|runs-on|if):)/gm)].map(m=>m[1]);
 for(const name of ['verify','publish','android','windows','release'])assert.equal(jobs.filter(j=>j===name).length,1,name);
 assert.match(workflow,/android: \$\{\{ steps\.selection\.outputs\.android \}\}/);
 assert.match(workflow,/if: needs\.verify\.outputs\.container == 'true'/);
 const final=workflow.slice(workflow.indexOf('  release:'));
 assert.match(final,/needs: \[verify, android, windows, publish\]/);
 for(const p of ['android','windows','publish'])assert.ok(final.includes(`needs.${p}.result == 'skipped'`));
 assert.ok(final.indexOf('native-release.mjs publish')<final.indexOf('current-downloads.mjs'));
 assert.match(final,/actions: read/);
 assert.match(final,/--output-directory dist\/current-downloads --publish/);
 assert.match(workflow,/test-windows-installer\.ps1/);
 assert.match(workflow,/AGENT_KEYSTORE_BASE64/);
 assert.match(workflow,/native-release\.mjs package-android/);
});
test('Daemon artifact identities stay in lockstep with the release job',()=>{
 assert.match(workflow,/images: ghcr\.io\/everyonesoftware\/daemon\n/);
 assert.match(workflow,/Daemon-android-0\.1\.\$COMMIT_COUNT\.apk/);
 assert.match(workflow,/DaemonWindows-\$\{env:NATIVE_VERSION\}-win-x64-Setup\.exe/);
 for(const platform of ['android','windows','container'])assert.equal(workflow.split(`name: daemon-${platform}-`+'${{ github.sha }}').length-1,2);
});
