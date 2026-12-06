import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';

const read = path => readFileSync(new URL(path, import.meta.url), 'utf8');

test('Daemon consumes the published installer and does not declare a second APK provider', () => {
  assert.match(read('app/build.gradle.kts'), /implementation\("net\.everyonesoftware\.android:updates-ui:0\.1\.14"\)/);
  assert.match(read('settings.gradle.kts'), /includeModule\("net\.everyonesoftware\.android", "updates-ui"\)/);
  const manifest = read('app/src/main/AndroidManifest.xml');
  assert.match(manifest, /android\.permission\.REQUEST_INSTALL_PACKAGES/);
  assert.doesNotMatch(manifest, /\$\{applicationId\}\.updates|@xml\/update_paths/);
});
