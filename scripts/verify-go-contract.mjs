import assert from 'node:assert/strict';
import { spawn } from 'node:child_process';
import { createHash, randomBytes, randomUUID } from 'node:crypto';
import { once } from 'node:events';
import { setTimeout as delay } from 'node:timers/promises';
import express from 'express';
import { createRequestHandler } from '../api.mjs';
import { installDashboard } from '../src/modules/auth/routes.mjs';
import { createPostgresStorage, postgresDriver } from '../src/database/postgres/index.mjs';

const connection = process.env.OVERLINE_GO_TEST_DATABASE_URL;
const executable = process.argv[2];
if (!connection || !executable) {
  throw new Error('Provide OVERLINE_GO_TEST_DATABASE_URL for a disposable migrated database and the Go binary path.');
}
const url = new URL(connection);
if (!['localhost', '127.0.0.1', '[::1]'].includes(url.hostname) || !url.pathname.startsWith('/cockblock_go_test')) {
  throw new Error('Use a loopback PostgreSQL database named cockblock_go_test…');
}

const db = await postgresDriver(connection);
const storage = createPostgresStorage(db);
const app = express();
const browserOrigin = process.env.OVERLINE_APP_ORIGIN || 'http://localhost:3000';
const cookieName = browserOrigin.startsWith('https:') ? '__Host-overline-session' : 'overline-session';
installDashboard(app, storage, browserOrigin);
app.use(createRequestHandler(storage));
let node;
const fixture = 'go-test-' + randomUUID().slice(0, 12);
const other = fixture + '-other';
const id = randomUUID();
const timestamp = Date.now();
const heartbeat = randomBytes(32).toString('base64url');
const unknownHeartbeat = randomBytes(32).toString('base64url');
const priorWorker = await storage.registry.workerLastSeen();
const heartbeatPath = '/heartbeat/' + heartbeat;
const go = spawn(executable, [], {
  env: { ...process.env, OVERLINE_DATABASE_URL: connection, OVERLINE_HOST: '127.0.0.1', PORT: '0' },
  stdio: ['ignore', 'ignore', 'pipe']
});
const finished = once(go, 'exit');
const exitBeforeReady = finished.then(() => { throw new Error('Go monitor server exited before it was ready.'); });
const listening = new Promise(resolve => {
  let text = '';
  go.stderr.setEncoding('utf8').on('data', chunk => {
    text += chunk;
    const address = /"address":"(127\.0\.0\.1:\d+)"/.exec(text)?.[1];
    if (address) resolve('http://' + address);
  });
});

try {
  const origin = await Promise.race([listening, exitBeforeReady, delay(5000, undefined, { ref: false }).then(() => { throw new Error('Go monitor server did not start.'); })]);
  node = app.listen(0, '127.0.0.1');
  await once(node, 'listening');
  const reference = 'http://127.0.0.1:' + node.address().port;
  const key = await storage.registry.provision(fixture, 'Go contract test');
  const otherKey = await storage.registry.provision(other, 'Other workspace');
  const insert = (workspace, monitor, name, paused) => db.query(
    `INSERT INTO overline.monitors
      (workspace,id,kind,name,target,period,timeout,slow,threshold,published,paused,created,due)
      VALUES ($1,$2,'heartbeat',$3,NULL,60,8,500,2,false,$4,$5,$5)`,
    [workspace, monitor, name, paused, timestamp]
  );
  await insert(fixture, id, 'Contract monitor', true);
  await db.query(
    `INSERT INTO overline.checks (workspace,monitor,time,state,latency,detail)
      VALUES ($1,$2,$3,'operational',NULL,'Heartbeat received'),($1,$2,$4,'down',75,'Check timed out')`,
    [fixture, id, timestamp - 1, timestamp - 2]
  );
  await insert(other, randomUUID(), 'Unrelated monitor', false);

  await db.query(
    "UPDATE overline.workspaces SET page_enabled=true,page_title='Public fixtures',page_theme='graphite' WHERE slug=$1",
    [fixture]
  );
  await db.query('UPDATE overline.monitors SET published=true WHERE workspace=$1 AND id=$2', [fixture, id]);
  const noChecks = randomUUID();
  await insert(fixture, noChecks, 'No samples', false);
  await db.query('UPDATE overline.monitors SET published=true WHERE workspace=$1 AND id=$2', [fixture, noChecks]);
  const privateMonitor = randomUUID();
  await insert(fixture, privateMonitor, 'Private monitor', false);
  await db.query(
    "UPDATE overline.monitors SET heartbeat_hash=$3 WHERE workspace=$1 AND id=$2",
    [fixture, privateMonitor, createHash('sha256').update(heartbeat).digest('hex')]
  );
  const manual = randomUUID();
  const incident = randomUUID();
  const privateIncident = randomUUID();
  const detachedIncident = randomUUID();
  await db.query(
    "INSERT INTO overline.status_components(workspace,id,name,state,created) VALUES ($1,$2,'Manual component','degraded',$3)",
    [fixture, manual, timestamp]
  );
  await db.query(
    `INSERT INTO overline.incidents(workspace,id,monitor,title,impact,state,published,automatic,opened)
     VALUES ($1,$2,NULL,'Manual incident','minor','investigating',true,false,$3),
            ($1,$4,$5,'Private automatic incident','major','investigating',true,true,$3),
            ($1,$6,$5,'Page-wide incident','minor','investigating',true,false,$3-1)`,
    [fixture, incident, timestamp, privateIncident, privateMonitor, detachedIncident]
  );
  await db.query(
    "INSERT INTO overline.incident_components(workspace,incident,component) VALUES ($1,$2,$3)",
    [fixture, incident, manual]
  );
  await db.query(
    `INSERT INTO overline.incident_updates(workspace,incident,time,state,message)
     VALUES ($1,$2,$3,'investigating','Update one'),($1,$2,$3,'identified','Update two')`,
    [fixture, incident, timestamp]
  );

  const compare = async (path, token, status, method = 'GET', cookie) => {
    const headers = {};
    if (token) headers.Authorization = 'Bearer ' + token;
    if (cookie) headers.Cookie = cookie;
    const options = { method, headers, signal: AbortSignal.timeout(8000) };
    const [expected, actual] = await Promise.all([fetch(reference + path, options), fetch(origin + path, options)]);
    // Heartbeat paths are capabilities. Do not include their values in test errors.
    const label = path.startsWith('/heartbeat/') ? method + ' heartbeat' : path;
    assert.equal(expected.status, status, 'Node ' + label);
    assert.equal(actual.status, status, 'Go ' + label);
    let actualBody;
    if (status === 204) {
      assert.equal(await expected.text(), '', label);
      assert.equal(await actual.text(), '', label);
    } else {
      const expectedBody = await expected.json();
      actualBody = await actual.json();
      if (status === 200 && path.startsWith('/status/')) {
        assert.ok(Math.abs(Date.parse(actualBody.updatedAt) - Date.parse(expectedBody.updatedAt)) < 2000, label);
        const { updatedAt: expectedTime, ...expectedPage } = expectedBody;
        const { updatedAt: actualTime, ...actualPage } = actualBody;
        assert.deepEqual(actualPage, expectedPage, label);
      } else {
        assert.deepEqual(actualBody, expectedBody, label);
      }
    }
    for (const header of ['content-type', 'cache-control', 'www-authenticate', 'content-security-policy', 'referrer-policy', 'x-content-type-options', 'x-frame-options']) {
      assert.equal(actual.headers.get(header), expected.headers.get(header), label + ' ' + header);
    }
    return actualBody;
  };

  const cases = [
    ['/v1/monitors', key, 200],
    ['/v1/monitors?recentChecks=1', key, 200],
    ['/v1/monitors?recentChecks=0x2', key, 200],
    ['/v1/monitors?recentChecks=2;', key, 400],
    ['/v1/monitors?recentChecks=31', key, 400],
    ['/v1/monitors', undefined, 401],
    ['/v1/monitors?recentChecks=31', 'ovl_' + 'z'.repeat(43), 401],
    ['/v1/monitors/' + id, key, 200],
    ['/v1/monitors/' + id, otherKey, 404],
    ['/v1/monitors/' + id + '/checks', otherKey, 404],
    ['/v1/monitors/' + id + '/checks?limit=1&before=' + (timestamp - 1), key, 200],
    ['/v1/monitors/' + id + '/checks?before=1', key, 200],
    ['/v1/monitors/' + id + '/checks?limit=201', key, 400],
  ];
  for (const args of cases) await compare(...args);
  const browserUser = randomUUID();
  const validSession = randomBytes(32).toString('base64url');
  const expiredSession = randomBytes(32).toString('base64url');
  await db.query("INSERT INTO overline.app_users(id,handle,name,created) VALUES ($1,$2,'Go contract user',$3)", [browserUser, fixture, timestamp]);
  await db.query('INSERT INTO overline.app_members(user_id,workspace,joined) VALUES ($1,$2,$3)', [browserUser, fixture, timestamp]);
  await db.query(
    'INSERT INTO overline.app_sessions(token_hash,user_id,workspace,expires) VALUES ($1,$3,$4,$5),($2,$3,$4,$6)',
    [validSession, expiredSession].map(token => createHash('sha256').update(token).digest('hex')).concat(browserUser, fixture, timestamp + 60_000, timestamp - 1)
  );
  const cookie = cookieName + '=' + validSession;
  await compare('/app/auth/session', undefined, 200);
  await compare('/app/auth/session/', undefined, 200, 'GET', cookie);
  await compare('/app/auth/session', undefined, 200, 'GET', cookieName + '=' + expiredSession);
  await compare('/app/api/monitors?recentChecks=2', undefined, 200, 'GET', cookie);
  await compare('/app/api/monitors/' + id, undefined, 200, 'GET', cookie);
  await compare('/app/api/monitors/' + id + '/checks', undefined, 200, 'GET', cookie);
  await compare('/app/api/monitors', key, 401);
  await compare('/app/api/monitors', undefined, 401, 'GET', cookieName + '=' + expiredSession);
  await compare('/v1/monitors', undefined, 401, 'GET', cookie);
  await db.query('UPDATE overline.app_users SET suspended=true WHERE id=$1', [browserUser]);
  await compare('/app/api/monitors', undefined, 401, 'GET', cookie);
  await compare('/app/auth/session', undefined, 200, 'GET', cookie);
  await compare('/', undefined, 200);
  const page = await compare('/status/' + fixture, undefined, 200);
  assert.equal(page.components.find(item => item.id === id).uptime, 50);
  assert.equal(page.components.find(item => item.id === noChecks).daily, null);
  assert.equal(page.components.find(item => item.id === manual).source, 'manual');
  assert.equal(page.incidents.find(item => item.id === incident).componentId, manual);
  assert.deepEqual(page.incidents.find(item => item.id === incident).updates.map(item => item.message), ['Update two', 'Update one']);
  assert.ok(!page.incidents.some(item => item.id === privateIncident));
  assert.ok(!Object.hasOwn(page.incidents.find(item => item.id === detachedIncident), 'componentId'));
  const compact = await compare('/status/' + fixture + '/data/', undefined, 200);
  assert.ok(compact.components.every(item => !Object.hasOwn(item, 'daily')));
  await compare('/status/' + other, undefined, 404);
  await compare('/status/missing-fixture', undefined, 404);
  await db.query("DELETE FROM overline.runtime WHERE key='worker'");
  await compare('/health', undefined, 503);
  await storage.registry.workerSeen(Date.now() - 60_000);
  await compare('/health', undefined, process.env.OVERLINE_TICK_SECRET ? 200 : 503);
  await storage.registry.workerSeen(Date.now());
  await compare('/health', undefined, 200);
  await compare('/heartbeat/' + unknownHeartbeat, undefined, 404, 'POST');
  await db.query(
    "UPDATE overline.monitors SET paused=true,lease='fixture',lease_until=$3 WHERE workspace=$1 AND id=$2",
    [fixture, privateMonitor, timestamp + 90_000]
  );
  await compare(heartbeatPath, undefined, 404, 'POST');
  await db.query('UPDATE overline.monitors SET paused=false WHERE workspace=$1 AND id=$2', [fixture, privateMonitor]);
  // Reset between implementations so the second can't pass on the first one's write.
  for (const server of [reference, origin]) {
    await db.query(
      "UPDATE overline.monitors SET heartbeat=NULL,lease='fixture',lease_until=$3 WHERE workspace=$1 AND id=$2",
      [fixture, privateMonitor, timestamp + 90_000]
    );
    const response = await fetch(server + heartbeatPath, { method: 'POST', signal: AbortSignal.timeout(8000) });
    assert.equal(response.status, 204);
    assert.equal(await response.text(), '');
    assert.equal(response.headers.get('cache-control'), 'no-store');
    const row = (await db.query('SELECT heartbeat,due,lease,lease_until FROM overline.monitors WHERE workspace=$1 AND id=$2', [fixture, privateMonitor])).rows[0];
    assert.ok(row.heartbeat >= timestamp);
    assert.equal(row.due, row.heartbeat);
    assert.equal(row.lease, null);
    assert.equal(row.lease_until, null);
  }
  console.log('Go and Node matched on 35 HTTP contract cases and heartbeat database effects.');
} finally {
  try {
    await db.transaction(async tx => {
      if (priorWorker === null) await tx.query("DELETE FROM overline.runtime WHERE key='worker'");
      else await tx.query(
        "INSERT INTO overline.runtime(key,value) VALUES ('worker',$1) ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value",
        [priorWorker]
      );
      await tx.query('DELETE FROM overline.app_users WHERE handle=$1', [fixture]);
      await tx.query('DELETE FROM overline.incidents WHERE workspace=ANY($1::text[])', [[fixture, other]]);
      await tx.query('DELETE FROM overline.monitors WHERE workspace=ANY($1::text[])', [[fixture, other]]);
      await tx.query('DELETE FROM overline.workspaces WHERE slug=ANY($1::text[])', [[fixture, other]]);
    });
  } finally {
    node?.closeAllConnections();
    node?.close();
    go.kill('SIGTERM');
    await finished;
    await db.close();
  }
}
