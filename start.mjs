
import express from 'express';
import { createRequestHandler } from './api.mjs';
import { installDashboard } from './src/modules/auth/routes.mjs';
import { runtimeStorage } from './src/database/runtime.mjs';
import { createWorker } from './src/workers/worker.mjs';

const storage = await runtimeStorage();
const worker = createWorker({ storage });
const app = express();
app.disable('x-powered-by');
installDashboard(app, storage);
app.use(createRequestHandler(storage));
const host = process.env.OVERLINE_HOST || '127.0.0.1';
const port = Number(process.env.PORT || 4388);
const address = host.includes(':') ? '[' + host + ']' : host;

const server = app.listen(port, host, () => console.log('Overline API and worker listening on http://' + address + ':' + server.address().port));
server.on('error', error => {
  worker.stop();
  console.error('Overline could not start.', error.message);
  process.exitCode = 1;
});

function shutdown() {
  worker.stop();
  server.close();
}

process.once('SIGTERM', shutdown);
process.once('SIGINT', shutdown);
