import assert from 'node:assert/strict';
import { spawn } from 'node:child_process';
import { randomUUID } from 'node:crypto';
import { once } from 'node:events';
import { setTimeout as delay } from 'node:timers/promises';
import { createApi } from '../api.mjs';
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
const node = createApi(storage);
const fixture = 'go-test-' + randomUUID().slice(0, 12);
const other = fixture + '-other';
const id = randomUUID();
const timestamp = Date.now();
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
  node.listen(0, '127.0.0.1');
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
  for (const [path, token, status] of cases) {
    const options = { headers: token ? { Authorization: 'Bearer ' + token } : {}, signal: AbortSignal.timeout(8000) };
    const [expected, actual] = await Promise.all([fetch(reference + path, options), fetch(origin + path, options)]);
    assert.equal(expected.status, status, 'Node ' + path);
    assert.equal(actual.status, status, 'Go ' + path);
    assert.deepEqual(await actual.json(), await expected.json(), path);
    for (const header of ['content-type', 'cache-control', 'www-authenticate', 'content-security-policy', 'referrer-policy', 'x-content-type-options']) {
      assert.equal(actual.headers.get(header), expected.headers.get(header), path + ' ' + header);
    }
  }
  console.log('Go and Node matched on ' + cases.length + ' PostgreSQL-backed monitor requests.');
} finally {
  try {
    await db.transaction(async tx => {
      await tx.query('DELETE FROM overline.monitors WHERE workspace=ANY($1::text[])', [[fixture, other]]);
      await tx.query('DELETE FROM overline.workspaces WHERE slug=ANY($1::text[])', [[fixture, other]]);
    });
  } finally {
    node.closeAllConnections();
    node.close();
    go.kill('SIGTERM');
    await finished;
    await db.close();
  }
}
