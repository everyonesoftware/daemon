import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';

const read = path => readFileSync(new URL(path, import.meta.url), 'utf8');

test('Daemon consumes the published installer and does not declare a second APK provider', () => {
  const build = read('app/build.gradle.kts');
  const launcherPin = build.match(/implementation\("net\.everyonesoftware\.android:launcher-icons:(\d+\.\d+\.\d+)"\)/)?.[1];
  const updatesPin = build.match(/implementation\("net\.everyonesoftware\.android:updates-ui:(\d+\.\d+\.\d+)"\)/)?.[1];
  assert.ok(launcherPin, 'launcher-icons must be pinned to an exact version');
  assert.equal(updatesPin, launcherPin, 'both Android Common modules must use the same exact version');
  const settings = read('settings.gradle.kts');
  assert.deepEqual([...settings.matchAll(/includeModule\("net\.everyonesoftware\.android", "([^"]+)"\)/g)].map(([, name]) => name).sort(),
    ['apk-transfer', 'launcher-icons', 'updates-ui']);
  const manifest = read('app/src/main/AndroidManifest.xml');
  assert.match(manifest, /android\.permission\.REQUEST_INSTALL_PACKAGES/);
  assert.doesNotMatch(manifest, /\$\{applicationId\}\.updates|@xml\/update_paths/);
});
