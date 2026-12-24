export async function postgresDriver(connectionString) {
  const { Pool, types } = await import('pg');
  const url = new URL(connectionString);
  if (!['postgres:', 'postgresql:'].includes(url.protocol)) throw new Error('Provide a PostgreSQL connection URL.');
  for (const setting of ['sslmode', 'sslcert', 'sslkey', 'sslrootcert', 'ssl']) url.searchParams.delete(setting);
  const certificate = process.env.OVERLINE_DATABASE_CA?.replaceAll('\\n', '\n');
  const pool = new Pool({
    connectionString: url.href,
    ssl: { rejectUnauthorized: true, ...(certificate ? { ca: certificate } : {}) },
    max: 5,
    connectionTimeoutMillis: 8000,
    idleTimeoutMillis: 15_000,
    allowExitOnIdle: true,
    types: { getTypeParser: (oid, format) => oid === 20 && format !== 'binary' ? Number : types.getTypeParser(oid, format) }
  });
  pool.on('error', error => console.error('Database connection error.', error.code ?? error.name));
  return {
    query: (sql, parameters) => pool.query(sql, parameters),
    async transaction(action) {
      const client = await pool.connect();
      try {
        await client.query('BEGIN');
        const result = await action(client);
        await client.query('COMMIT');
        return result;
      } catch (error) {
        await client.query('ROLLBACK');
        throw error;
      } finally {
        client.release();
      }
    },
    close: () => pool.end()
  };
}
