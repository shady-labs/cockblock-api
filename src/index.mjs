
import express from 'express';
import { createHash, createHmac, timingSafeEqual } from 'node:crypto';
import { createRequestHandler } from '../api.mjs';
import { runtimeStorage } from '../runtime-storage.mjs';
import { createWorker } from '../worker.mjs';
import { installDashboard } from '../app-routes.mjs';

const app = express();
app.disable('x-powered-by');
const storage = await runtimeStorage();
const secret = process.env.OVERLINE_TICK_SECRET;
if (secret) {
  const digest = value => createHash('sha256').update(value).digest();
  const expected = digest('Bearer ' + secret);
  const receiverKey = createHmac('sha256', secret).update('overline-pilot-alert-receiver:v1').digest('base64url');
  const expectedReceiver = digest(receiverKey);
  const worker = createWorker({ storage, autostart: false });
  app.post('/internal/test-alert/:token', (req, res) => {
    const authorized = timingSafeEqual(expectedReceiver, digest(req.params.token));
    res.status(authorized ? 204 : 404).end();
  });
  app.post('/internal/tick', async (req, res) => {
    if (!timingSafeEqual(expected, digest(req.headers.authorization ?? ''))) {
      res.status(404).end();
      return;
    }
    try {
      await worker.runOnce();
      res.status(204).end();
    } catch (error) {
      console.error('Scheduled worker failed.', error.code ?? error.message);
      res.status(500).end();
    }
  });
}
installDashboard(app, storage);
app.get('/', (req, res, next) => {
  if (req.get('accept')?.includes('text/html')) res.redirect(302, '/app');
  else next();
});
app.use(createRequestHandler(storage));

export default app;
