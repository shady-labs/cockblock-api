// Local reference service for the opt-in PostgreSQL differential test.
// The API key stays in the parent process. Failures never print the request.
import { createApi } from '../../../api.mjs';
import { createPostgresStorage, postgresDriver } from '../../../src/database/postgres/index.mjs';

try {
  const connection = new URL(process.env.OVERLINE_GO_TEST_DATABASE_URL);
  if (!['127.0.0.1','localhost','[::1]'].includes(connection.hostname) ||
      !connection.pathname.startsWith('/cockblock_go_test')) throw new Error();
  const db = await postgresDriver(connection.href);
  const app = createApi(createPostgresStorage(db));
  app.listen(0,'127.0.0.1',() => process.stdout.write(String(app.address().port) + '\n'));
  process.stdin.resume();
  process.stdin.once('end', () => {
    app.close(() => db.close());
    app.closeAllConnections();
  });
} catch {
  process.exitCode = 1;
}
