import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';

const source = readFileSync(new URL('app/src/main/java/com/everyonesoftware/daemon/MainActivity.kt', import.meta.url), 'utf8');
const catalog = readFileSync(new URL('app/src/main/java/com/everyonesoftware/daemon/SettingsSearchCatalog.kt', import.meta.url), 'utf8');

test('the Settings root toolbar exposes a dedicated native search toggle', () => {
 const toolbar = source.slice(source.indexOf('Scaffold(topBar='), source.indexOf('containerColor=scheme.background'));
 assert.match(toolbar, /if \(settingsRoot\) \{\s*SettingsSearchToggle\(/);
});

test('account search indexes the setting name without a profile identifier', () => {
 assert.match(catalog, /row\(SettingsPage\.ChatGPT, "account", "Active ChatGPT account"\)/);
});

test('revoke search results use the same per-grant destination as permission rows', () => {
 assert.match(catalog, /row\(SettingsPage\.Permissions, "grant-\$\{grant\.id\}", "Revoke search permission", scope\)/);
 assert.match(source, /Column\(settingsTarget\("grant-\$\{grant\.id\}"\)\)/);
});
