import { createHash } from 'node:crypto';
import { readdirSync, readFileSync } from 'node:fs';
import { postgresDriver } from '../src/database/postgres/driver.mjs';

export function migrations() {
  const dir = new URL('../supabase/migrations/', import.meta.url);
  const files = readdirSync(dir).sort().map((name, i) => {
    if (!/^\d{3}_[a-z0-9_]+\.sql$/.test(name) || Number(name.slice(0, 3)) !== i + 1)
      throw new Error('Expected consecutively numbered migrations at ' + name);
    const sql = readFileSync(new URL(name, dir), 'utf8');
    if (i >= 8 && (!sql.trim() || /^\s*(BEGIN|COMMIT|ROLLBACK|END TRANSACTION)\s*;/im.test(sql)))
      throw new Error('Provide a nonempty migration without transaction wrappers in ' + name);
    return { name, sql, hash: createHash('sha256').update(sql).digest('hex') };
  });
  const baseline = readFileSync(new URL('../supabase/baseline.sha256', import.meta.url), 'utf8').trim();
  if (files.length < 8 || files.slice(0, 8).map(f => f.hash + '  supabase/migrations/' + f.name).join('\n') !== baseline)
    throw new Error('Migrations 001–008 are frozen. Append a new migration.');
  return files;
}

// The pilot was bootstrapped manually. Never replay its first eight files or
// change Supabase's own history. Call inside a single transaction.
export async function applyPending(client, files) {
  await client.query("SET LOCAL lock_timeout = '10s'");
  await client.query("SET LOCAL statement_timeout = '90s'");
  await client.query('SELECT pg_advisory_xact_lock(736517008)');
  await client.query(`SELECT a.owner_since, w.page_theme, w.monitor_limit,
    'overline.app_users'::regclass, 'overline.incident_components'::regclass,
    'overline.servers'::regclass, 'overline.infrastructure_alerts'::regclass,
    'overline.change_admin(text,text,boolean)'::regprocedure
    FROM overline.platform_admins a, overline.workspaces w LIMIT 0`);
  const existing = (await client.query("SELECT to_regclass('overline_release.applied') AS ledger")).rows[0].ledger;
  if (!existing && files.length === 8) return [];
  if (!existing) {
    await client.query('CREATE SCHEMA overline_release');
    await client.query('REVOKE ALL ON SCHEMA overline_release FROM PUBLIC');
    await client.query('CREATE TABLE overline_release.applied (name text PRIMARY KEY, hash text NOT NULL, applied_at timestamptz DEFAULT now())');
  }
  const history = (await client.query('SELECT name, hash FROM overline_release.applied ORDER BY name')).rows;
  const later = files.slice(8);
  for (const [i, row] of history.entries()) {
    if (row.name !== later[i]?.name || row.hash !== later[i]?.hash)
      throw new Error('Missing or modified applied migration ' + row.name);
  }
  const pending = later.slice(history.length);
  for (const { name, sql, hash } of pending) {
    await client.query(sql);
    await client.query('INSERT INTO overline_release.applied (name, hash) VALUES ($1,$2)', [name, hash]);
  }
  return pending.map(f => f.name);
}

export async function migrate() {
  const files = migrations();
  const url = process.env.SUPABASE_MIGRATION_URL;
  const ref = process.env.SUPABASE_PROJECT_REF;
  if (!url || !ref || !process.env.OVERLINE_DATABASE_CA) throw new Error('Missing release database settings');
  const db = new URL(url);
  if (db.protocol !== 'postgresql:' || db.port !== '5432' || db.pathname !== '/postgres' ||
      !db.hostname.endsWith('.pooler.supabase.com') || !['postgres.' + ref, 'overline_migrator.' + ref].includes(db.username) || db.search || db.hash)
    throw new Error('Expected the selected project’s Supabase session pooler URL');
  const pool = await postgresDriver(url);
  try {
    const applied = await pool.transaction(client => applyPending(client, files));
    console.log('New migrations applied', applied);
  } finally {
    await pool.close();
  }
}

if (import.meta.main) await migrate();
