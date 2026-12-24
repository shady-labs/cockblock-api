import assert from 'node:assert/strict';
import { setTimeout as wait } from 'node:timers/promises';

const origin = process.env.RELEASE_ORIGIN;
if (!origin || !origin.startsWith('https://') || new URL(origin).origin !== origin) {
  throw new Error('Set RELEASE_ORIGIN to the exact HTTPS origin for this project');
}
async function check(path, status) {
  const response = await fetch(origin + path, { redirect: 'manual', signal: AbortSignal.timeout(10000) });
  assert.equal(response.status, status, path + ' returned ' + response.status);
  if (path === '/admin') assert.equal(response.headers.get('location'), '/app?admin-login');
  if (path === '/health') {
    const health = await response.json();
    assert.equal(health.api, 'online');
    assert.equal(health.worker, 'online');
  } else await response.body?.cancel();
}
for (let attempt = 1; ; attempt++) {
  try {
    await check('/health', 200);
    await check('/app/auth/session', 200);
    await check('/admin', 302);
    await check('/admin/overview', 401);
    console.log('API release checks passed.');
    break;
  } catch (error) {
    if (attempt >= 4) throw error;
    console.warn(error.message);
    await wait(10000);
  }
}
