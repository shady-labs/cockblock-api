import { migrate, migrations } from './migrate.mjs';

// Production Git builds only. An unexpected production source must fail closed.
export async function runBuild(env, apply) {
  migrations();
  if (env.VERCEL_ENV === 'preview' || env.VERCEL_ENV === 'development') return;
  if (env.VERCEL_ENV !== 'production') {
    if (!env.VERCEL && !env.SUPABASE_MIGRATION_URL) return;
    throw new Error('Missing build environment');
  }
  if (env.VERCEL_GIT_PROVIDER !== 'github' ||
      env.VERCEL_GIT_REPO_OWNER !== 'shady-labs' ||
      env.VERCEL_GIT_REPO_SLUG !== 'cockblock-api' ||
      env.VERCEL_GIT_COMMIT_REF !== 'master' ||
      !/^[a-f0-9]{40}$/.test(env.VERCEL_GIT_COMMIT_SHA ?? '')) {
    throw new Error('Expected a production Git build from shady-labs/cockblock-api master');
  }
  const url = new URL(env.SUPABASE_MIGRATION_URL);
  if (!env.SUPABASE_PROJECT_REF || url.username !== 'overline_migrator.' + env.SUPABASE_PROJECT_REF)
    throw new Error('Production builds require the dedicated migration role');
  await apply();
}

if (import.meta.main) {
  try {
    await runBuild(process.env, migrate);
    console.log('Migration checks complete:', process.env.VERCEL_ENV === 'production' ? 'production' : 'validation only');
  } catch (error) {
    // Never include database URLs, SQL text or row values in public build logs.
    const code = /^[0-9A-Z]{5}$/.test(error.code ?? '') ? error.code : 'configuration or migration';
    console.error('Migration check failed (' + code + '). Release stopped.');
    process.exitCode = 1;
  }
}
