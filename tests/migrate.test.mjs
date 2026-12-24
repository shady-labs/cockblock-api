import test from 'node:test';
import assert from 'node:assert/strict';
import { PGlite } from '@electric-sql/pglite';
import { migrations, applyPending } from '../scripts/migrate.mjs';

test('upgrade the manual baseline once, reject drift and roll back failed releases', async t => {
  const db = new PGlite();
  t.after(() => db.close());
  const files = migrations();
  const run = list => db.transaction(tx => applyPending({
    query: async (sql, args) => args ? tx.query(sql, args) : (await tx.exec(sql)).at(-1)
  }, list));
  await assert.rejects(run(files), /does not exist/);
  for (const f of files.slice(0, 8)) await db.exec(f.sql);
  assert.deepEqual(await run(files.slice(0, 8)), []);
  assert.deepEqual(await run(files), files.slice(8).map(f => f.name));
  assert.deepEqual(await run(files), []);
  const extra = [...files, {name:'zzz_test.sql', hash:'a', sql:'CREATE TABLE release_probe(id int);'}];
  await assert.rejects(run([...extra, {name:'zzz_fail.sql',hash:'b',sql:'SELECT 1/0;'}]), /division by zero/);
  assert.deepEqual(await run(extra), ['zzz_test.sql']);
  await assert.rejects(run(files), /Missing or modified/);
  await assert.rejects(run([...files, {...extra.at(-1), hash:'changed'}]), /Missing or modified/);
});
