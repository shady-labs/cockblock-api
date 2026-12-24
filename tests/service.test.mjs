import assert from 'node:assert/strict';
import { test } from 'node:test';
import { mkdtempSync, readFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { once } from 'node:events';
import { migrations } from '../scripts/migrate.mjs';

process.env.OVERLINE_DATA = mkdtempSync(join(tmpdir(), 'overline-test-'));
const { createApi, serverState } = await import('../api.mjs');
const { createWorker } = await import('../src/workers/worker.mjs');
const { sqliteStorage } = await import('../src/database/runtime.mjs');
const { createPostgresStorage } = await import('../src/database/postgres/index.mjs');
const { endpoint, publicAddress, probe } = await import('../src/network.mjs');

test('public egress rejects non-public addresses and DNS results', async () => {
  for (const address of [
    '127.0.0.1', '169.254.169.254', '10.2.0.33', '100.64.0.2', '192.168.5.6',
    '::1', '::ffff:127.0.0.1', 'fe80::1', 'fd00::1', '2001:db8::1', '2002:7f00:1::1'
  ]) {
    assert.equal(publicAddress(address), false, address);
  }
  assert.equal(publicAddress('93.184.216.34'), true);
  assert.equal(publicAddress('2606:4700::1111'), true);
  assert.throws(() => endpoint('http://0x7f000001/'), /public IP/);
  assert.throws(() => endpoint('http://user:pass@example.com/'), /without credentials/);
  const simulatedLocalDomain = await probe({ kind: 'http', target: 'http://localhost:9222', timeout: 2 });
  assert.equal(simulatedLocalDomain.state, 'down');
  assert.match(simulatedLocalDomain.detail, /restricted address/);
});

async function exerciseLifecycle(t, storage) {
  const { registry, workspace } = storage;
  const alpine = await registry.provision('alpine', 'Alpine');
  const harbor = await registry.provision('harbor', 'Harbor');
  const server = createApi(storage);
  server.listen(0, '127.0.0.1');
  await once(server, 'listening');
  const base = 'http://127.0.0.1:' + server.address().port;
  t.after(() => new Promise(resolve => server.close(resolve)));

  let health = 'operational';
  const payloads = [];
  const worker = createWorker({
    storage,
    tickMs: 25,
    runCheck: item => item.kind === 'heartbeat' ? probe(item) : {
      state: health, latency: health === 'down' ? null : 43, detail: health === 'down' ? 'HTTP 503' : 'HTTP 200'
    },
    sendWebhook: item => {
      payloads.push(JSON.parse(item.payload));
      return { ok: true, detail: 'HTTP 204' };
    }
  });
  t.after(worker.stop);

  async function request(path, { method = 'GET', key, body, status = 200 } = {}) {
    const headers = {};
    if (key) headers.Authorization = 'Bearer ' + key;
    if (body !== undefined) headers['Content-Type'] = 'application/json';
    const response = await fetch(base + path, { method, headers, body: body === undefined ? undefined : JSON.stringify(body) });
    const data = response.headers.get('Content-Type')?.startsWith('application/json') && response.status !== 204
      ? await response.json() : await response.text();
    assert.equal(response.status, status, path + ' ' + JSON.stringify(data));
    return data;
  }
  async function until(find) {
    for (let attempt = 0; attempt < 80; attempt++) {
      const value = await find();
      if (value) return value;
      await new Promise(resolve => setTimeout(resolve, 25));
    }
    throw new Error('Timed out waiting for a worker result');
  }

  await request('/v1/monitors', { status: 401 });
  await request('/status/alpine', { status: 404 });

  const serverPath = '/v1/servers';
  const register = await request(serverPath, { method: 'POST', key: alpine, body: { name: 'Web' }, status: 201 });
  const servers = async () => (await request(serverPath, { key: alpine })).items;
  assert.equal((await servers())[0].state, 'pending');
  const metrics = { cpu: 40, memory: 200, memoryUsed: 100, disk: 1000, diskUsed: 200,
    kernel: '6.8', arch: 'amd64', cores: 4, uptime: 400, rx: 120, tx: 80 };
  const report = (body, status, key = register.token) => request('/v1/agent/report', { method: 'POST', key, body, status });
  const installer = await request('/install.sh');
  for (const input of ['main.go', 'services.go', 'report.go', 'go.mod','Dockerfile']) {
    assert.ok(installer.includes(readFileSync('agent/' + input, 'utf8')));
  }
  assert.ok(!installer.includes(register.token));
  const pending = await request(serverPath, { method: 'POST', key: alpine, body: { name: 'Worker', install: true }, status: 201 });
  assert.match(pending.code, /^ovi_[A-Za-z0-9_-]{43}$/);
  assert.equal(pending.token, undefined);
  await report({...metrics,os:'unknown'}, 400);
  await report(metrics, 401, pending.code);
  const claim = '/v1/agent/claim';
  await request(claim, { method: 'POST', key: register.token, status: 401 });
  assert.equal(await registry.claimServer(pending.code, 'unused', Date.now() + 1000), false);
  const responses = await Promise.all([1, 2].map(() => fetch(base + claim, {
    method: 'POST', headers: { Authorization: 'Bearer ' + pending.code }
  })));
  assert.deepEqual(responses.map(r => r.status).sort(), [200, 401]);
  const key = await responses.find(r => r.ok).text();
  await report({...metrics,os:'windows'}, 204, key);
  assert.equal((await servers()).find(s => s.id === pending.id).history[0].os, 'windows');
  await request(serverPath + '/' + pending.id, { method: 'DELETE', key: alpine, status: 204 });
  await report(metrics, 401, key);
  await report(metrics, 401, alpine);
  await report({ ...metrics, diskUsed: 2000 }, 400);
  await report(metrics, 204);
  await report(metrics, 429);
  const [host] = await servers();
  assert.equal(host.state, 'online');
  assert.equal(host.history.length, 1);
  assert.equal(host.history[0].cpu, 40);
  assert.equal(host.history[0].os, 'linux');
  assert.equal(serverState(host.history, host.history[0].time + 90_001), 'offline');
  assert.equal(serverState([{...host.history[0], cpu: 90}], Date.now()), 'warning');
  assert.ok(!JSON.stringify(host).includes(register.token));
  assert.deepEqual((await request(serverPath, { key: harbor })).items, []);
  await request(serverPath, { key: register.token, status: 401 });
  await request(serverPath + '/' + register.id, { method: 'DELETE', key: harbor, status: 404 });
  await request(serverPath + '/' + register.id, { method: 'DELETE', key: alpine, status: 204 });
  await report(metrics, 401);
  assert.deepEqual(await servers(), []);

  const monitor = await request('/v1/monitors', {
    method: 'POST', key: alpine, status: 201,
    body: { type: 'http', name: 'Public API', target: 'https://example.com/health', failureThreshold: 2, published: true }
  });
  const heartbeat = await request('/v1/monitors', {
    method: 'POST', key: alpine, status: 201, body: { type: 'heartbeat', name: 'Backup job' }
  });
  await request(heartbeat.heartbeatPath, { method: 'POST', status: 204 });
  const backup = await until(async () => {
    const row = await request('/v1/monitors/' + heartbeat.id, { key: alpine });
    return row.status === 'operational' && row;
  });
  assert.ok(!Object.hasOwn(backup, 'heartbeatPath'));
  assert.equal((await request('/v1/monitors', { key: harbor })).items.length, 0);
  await request('/v1/monitors/' + monitor.id, { key: harbor, status: 404 });
  await request('/v1/webhooks', {
    method: 'POST', key: harbor, status: 400,
    body: { name: 'Invalid route', url: 'https://example.com/webhook', monitorId: monitor.id }
  });
  await request('/v1/monitors', {
    method: 'POST', key: alpine, status: 400, body: { type: 'tcp', name: 'Local', target: '127.0.0.1:443' }
  });
  const hook = await request('/v1/webhooks', {
    method: 'POST', key: alpine, status: 201,
    body: { name: 'On-call', url: 'https://example.com/webhook', monitorId: monitor.id }
  });
  await request('/v1/webhooks/' + hook.id + '/test', { method: 'POST', key: alpine, status: 202 });
  await until(() => payloads.find(item => item.event === 'test'));
  const updatePage = (body, status = 200) => request('/v1/status-page', { method: 'PATCH', key: alpine, body, status });
  assert.equal((await updatePage({ enabled: true })).theme, 'light');
  assert.equal((await request('/status/alpine')).theme, 'light');
  await updatePage({ theme: 'graphite' });
  await updatePage({ theme: 'invalid' }, 400);
  assert.equal((await updatePage({ enabled: true })).theme, 'graphite');
  assert.equal((await request('/v1/status-page', { key: harbor })).theme, 'light');
  assert.equal((await request('/status/alpine')).theme, 'graphite');

  const monitorPath = '/v1/monitors/' + monitor.id;
  const setName = name => request(monitorPath, { method: 'PATCH', key: alpine, body: { name } });
  const lastState = () => request(monitorPath, { key: alpine });
  await until(async () => (await lastState()).status === 'operational');
  health = 'down';
  await setName('Public API');
  await until(async () => {
    const checks = await request(monitorPath + '/checks', { key: alpine });
    return checks.items[0]?.state === 'down';
  });
  assert.equal((await lastState()).status, 'operational');
  assert.equal((await request('/v1/incidents', { key: alpine })).items.length, 0);
  await setName('Public API');
  const outage = await until(() => payloads.find(item => item.event === 'down'));
  const publicData = await request('/status/alpine/data');
  assert.equal(publicData.components.length, 1);
  assert.equal(publicData.components[0].state, 'down');
  assert.equal(publicData.incidents[0].id, outage.incident);
  assert.doesNotMatch(JSON.stringify(publicData), /example\.com|heartbeatPath/);
  assert.equal((await request('/status/alpine')).components[0].state, 'down');
  await request('/status/harbor/data', { status: 404 });

  health = 'operational';
  await setName('Public API');
  const recovery = await until(() => payloads.find(item => item.event === 'recovery'));
  assert.equal(recovery.incident, outage.incident);
  assert.equal((await request('/status/alpine/data')).incidents[0].state, 'resolved');
  assert.equal((await request('/v1/deliveries', { key: alpine })).items.filter(item => item.state === 'delivered').length, 3);
  assert.equal((await request('/health')).worker, 'online');
  const withHistory = await request('/v1/monitors?recentChecks=2', { key: alpine });
  const activeMonitor = withHistory.items.find(item => item.id === monitor.id);
  assert.deepEqual(activeMonitor.recentChecks.map(item => [item.state, item.latency]), [['operational', 43], ['down', null]]);
  assert.ok(activeMonitor.recentChecks[0].time >= activeMonitor.recentChecks[1].time);
  assert.ok(!Object.hasOwn((await request('/v1/monitors', { key: alpine })).items[0], 'recentChecks'));
  assert.deepEqual((await request('/v1/monitors?recentChecks=2', { key: harbor })).items, []);
  await request('/v1/monitors?recentChecks=31', { key: alpine, status: 400 });
  const chart = await request('/status/alpine');
  assert.ok(Object.keys(chart.components[0].daily).length > 0);
  assert.doesNotMatch(JSON.stringify(await request('/status/alpine/data')), /"daily":/);

  const db = workspace('alpine');
  assert.equal((await db.monitor(monitor.id)).state, 'operational');
  assert.equal((await db.incidentList())[0].state, 'resolved');
  const replacementKey = await registry.rotate('alpine');
  await request('/v1/workspace', { key: alpine, status: 401 });
  assert.equal((await request('/v1/workspace', { key: replacementKey })).slug, 'alpine');

  const componentsPath = '/v1/status-page/components';
  const component = await request(componentsPath, {
    method: 'POST', key: harbor, status: 201, body: { name: 'Dashboard' }
  });
  assert.equal(component.state, 'operational');
  assert.deepEqual(await request(componentsPath, { key: harbor }), { items: [component], monitors: [] });
  await request(componentsPath + '/' + component.id, {
    method: 'PATCH', key: replacementKey, status: 404, body: { state: 'down' }
  });
  const incidentBody = {
    title: 'Dashboard maintenance', impact: 'maintenance', state: 'investigating',
    message: 'Maintenance has started.', componentId: component.id, published: true
  };
  await request('/v1/incidents', { method: 'POST', key: replacementKey, body: incidentBody, status: 400 });
  const incident = await request('/v1/incidents', { method: 'POST', key: harbor, body: incidentBody, status: 201 });
  await request('/v1/incidents', { method: 'POST', key: harbor, status: 201, body: {
    ...incidentBody, componentId: null, title: 'Internal note', published: false
  } });
  assert.deepEqual((await request('/v1/incidents?published=true', { key: harbor })).items.map(item => item.id), [incident.id]);
  await request('/status/harbor/data', { status: 404 });
  await request('/v1/status-page', { method: 'PATCH', key: harbor, body: { enabled: true } });
  await request(componentsPath + '/' + component.id, { method: 'PATCH', key: harbor, body: { state: 'maintenance' } });
  const standalone = await request('/status/harbor/data');
  assert.deepEqual(standalone.components, [{ ...component, state: 'maintenance', uptime: null, source: 'manual' }]);
  assert.equal(standalone.incidents.length, 1);
  assert.equal(standalone.incidents[0].componentId, component.id);
  const page = await request('/status/harbor');
  assert.equal(page.components[0].state,'maintenance');
  assert.equal(page.incidents[0].componentId,component.id);
  assert.doesNotMatch(JSON.stringify(page), /Internal note/);
  await request('/v1/incidents/' + incident.id + '/updates', {
    method: 'POST', key: harbor, status: 204, body: { state: 'resolved', message: 'Maintenance complete.' }
  });
  await request(componentsPath + '/' + component.id, { method: 'DELETE', key: harbor, status: 204 });
  const history = await request('/status/harbor/data');
  assert.equal(history.components.length, 0);
  assert.equal(history.incidents[0].state, 'resolved');
  assert.equal(history.incidents[0].updates[0].message, 'Maintenance complete.');
  assert.equal(history.incidents[0].componentId, undefined);
  assert.equal((await request('/v1/monitors', { key: harbor })).items.length, 0);

  const manual = await request(componentsPath, {
    method: 'POST', key: replacementKey, status: 201, body: { name: 'Support portal' }
  });
  const mixed = await request('/status/alpine/data');
  assert.deepEqual(mixed.components.map(item => item.id), [monitor.id, manual.id]);
  assert.equal(mixed.incidents[0].id, outage.incident);
  assert.equal(mixed.incidents[0].componentId, monitor.id);

  worker.stop();
  const local = await request(serverPath, { method: 'POST', key: harbor, body: { name: 'Private node' }, status: 201 });
  const services = { docker: 'ok', config: 'ok', containers: [{name:'cache',state:'running',health:'unhealthy'}],
    checks: [{name:'api',type:'http',code:503,up:false,latency:18, target:'secret'}] };
  await report({...metrics,services:{...services,checks:Array(9).fill(services.checks[0])}},400,local.token);
  await report({...metrics,cpu:90,services},204,local.token);
  assert.ok(!JSON.stringify(await request(serverPath, {key:harbor})).includes('secret'));
  assert.ok(!JSON.stringify(await request('/status/harbor/data')).includes('Private node'));
  const route = await request('/v1/webhooks', { method:'POST',key:harbor,status:201,
    body:{name:'Fleet',url:'https://example.com/hook',event:'infrastructure'} });
  const notifications = [];
  const tick = async () => {
    const w = createWorker({storage,autostart:false,runCheck:async()=>({state:'operational',latency:1,detail:'OK'}),
      sendWebhook:async item=>{ if(item.subscription===route.id) notifications.push(JSON.parse(item.payload)); return {ok:true,detail:'OK'}; }});
    await w.runOnce();
  };
  await tick();
  await tick();
  assert.equal(notifications.length,1);
  assert.equal(notifications[0].problems.length,3);
  assert.equal(notifications[0].server.id,local.id);
  await registry.report(local.token, () => [{...metrics,time:Date.now()-92000}]);
  await tick();
  assert.deepEqual(notifications[1].problems,['Offline']);
  await report(metrics,204,local.token);
  await tick();
  assert.equal(notifications[2].event,'infrastructure_recovery');
  assert.equal(notifications.length,3);
}

test('SQLite workspace, check, alert, and status lifecycle', t => exerciseLifecycle(t, sqliteStorage()));

test('PostgreSQL workspace, check, alert, status, and worker lease lifecycle', async t => {
  let PGlite;
  try {
    ({ PGlite } = await import(process.env.OVERLINE_PGLITE_MODULE || '@electric-sql/pglite'));
  } catch (error) {
    if (error.code !== 'ERR_MODULE_NOT_FOUND' || process.env.OVERLINE_PGLITE_MODULE) throw error;
    t.skip('Run npm ci for the PostgreSQL integration test.');
    return;
  }
  const db = new PGlite();
  const migration = readFileSync(new URL('../supabase/migrations/001_overline.sql', import.meta.url), 'utf8');
  await db.exec(migration);
  await db.exec(migration);
  await db.exec(readFileSync(new URL('../supabase/migrations/002_self_service.sql', import.meta.url), 'utf8'));
  await db.exec(readFileSync(new URL('../supabase/migrations/003_status_page_components.sql', import.meta.url), 'utf8'));
  const themeMigration = readFileSync(new URL('../supabase/migrations/004_status_page_theme.sql', import.meta.url), 'utf8');
  await db.exec(`INSERT INTO overline.workspaces (slug,token_hash,name,created,page_enabled)
    VALUES ('legacy','legacy','Legacy',0,true)`);
  await db.exec(themeMigration);
  const legacyTheme = async () => (await db.query("SELECT page_theme FROM overline.workspaces WHERE slug='legacy'")).rows[0].page_theme;
  assert.equal(await legacyTheme(), 'graphite');
  await db.exec("UPDATE overline.workspaces SET page_theme='light' WHERE slug='legacy'");
  await db.exec(themeMigration);
  assert.equal(await legacyTheme(), 'light');
  await db.exec("DELETE FROM overline.workspaces WHERE slug='legacy'");
  await db.exec(readFileSync(new URL('../supabase/migrations/005_infrastructure.sql', import.meta.url), 'utf8'));
  await db.exec(readFileSync(new URL('../supabase/migrations/006_infrastructure_alerts.sql', import.meta.url), 'utf8'));
  await db.exec(readFileSync(new URL('../supabase/migrations/007_platform_admin.sql', import.meta.url), 'utf8'));
  await db.exec(readFileSync(new URL('../supabase/migrations/008_admin_owner.sql', import.meta.url), 'utf8'));
  for (const file of migrations().slice(8)) await db.exec(file.sql);
  const wrap = client => ({
    async query(sql, parameters) {
      const result = await client.query(sql, parameters);
      return { ...result, rowCount: result.affectedRows };
    }
  });
  const adapter = createPostgresStorage({ ...wrap(db), transaction: operation => db.transaction(tx => operation(wrap(tx))) });
  t.after(() => db.close());
  await adapter.registry.provision('lease-test', 'Lease test');
  await adapter.createMonitor('lease-test', {
    name: 'Check', kind: 'http', target: 'https://example.com', period: 60, timeout: 5, slow: 500, threshold: 1, published: false, paused: false
  }, 'lease-check');
  const leaseDb = adapter.workspace('lease-test');
  const now = Date.now();
  const [claimed, competing] = await Promise.all([leaseDb.dueMonitors(now, 1), leaseDb.dueMonitors(now, 1)]);
  assert.equal(claimed.length + competing.length, 1);
  const initial = (claimed.length ? claimed : competing)[0];
  const [replacement] = await leaseDb.dueMonitors(now + 91_000, 1);
  assert.notEqual(initial.lease, replacement.lease);
  await leaseDb.recordCheck(initial, { state: 'down', latency: null, detail: 'Stale worker result' });
  assert.equal((await leaseDb.monitor('lease-check')).state, 'pending');
  await leaseDb.removeMonitor('lease-check');
  await exerciseLifecycle(t, adapter);
});
