
import { createApi } from './api.mjs';
import { runtimeStorage } from './runtime-storage.mjs';
import { createWorker } from './worker.mjs';

const storage = await runtimeStorage();
const worker = createWorker({ storage });
const server = createApi(storage);
const host = process.env.OVERLINE_HOST || '127.0.0.1';
const port = Number(process.env.PORT || 4388);
const address = host.includes(':') ? '[' + host + ']' : host;

server.listen(port, host, () => console.log('Overline API and worker listening on http://' + address + ':' + server.address().port));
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
