import test from 'node:test';
import assert from 'node:assert/strict';
import { runBuild } from '../scripts/vercel-migrate.mjs';

test('only backend master production applies migrations and database failures stop the build', async () => {
  const prod = {
    VERCEL_ENV:'production', VERCEL_GIT_PROVIDER:'github',
    VERCEL_GIT_REPO_OWNER:'shady-labs', VERCEL_GIT_REPO_SLUG:'cockblock-api',
    VERCEL_GIT_COMMIT_REF:'master', VERCEL_GIT_COMMIT_SHA:'a'.repeat(40),
    SUPABASE_PROJECT_REF:'test', SUPABASE_MIGRATION_URL:'postgresql://overline_migrator.test@example.invalid:5432/postgres'
  };
  let calls = 0;
  const apply = async () => { calls++; };
  await runBuild({}, apply);
  await assert.rejects(runBuild({VERCEL:'1'}, apply));
  await assert.rejects(runBuild({...prod, VERCEL_ENV:undefined}, apply));
  await runBuild({...prod, VERCEL_ENV:'preview'}, apply);
  for (const key of Object.keys(prod).filter(k => k !== 'VERCEL_ENV')) {
    await assert.rejects(runBuild({...prod, [key]:'other'}, apply));
  }
  await assert.rejects(runBuild({...prod, SUPABASE_MIGRATION_URL:prod.SUPABASE_MIGRATION_URL.replace('overline_migrator','postgres')}, apply));
  assert.equal(calls, 0);
  await runBuild(prod, apply);
  assert.equal(calls, 1);
  await assert.rejects(runBuild(prod, async () => { throw new Error('failed SQL'); }), /failed SQL/);
});
