export async function notifications(db, now, deliveries, sendWebhook, track) {
  const deliveryCapacity = Math.min(6, 12 - deliveries.size);
  for (const item of deliveryCapacity ? await db.dueDeliveries(now, deliveryCapacity) : []) {
    if (deliveries.has(item.id)) continue;
    deliveries.add(item.id);
    track(Promise.resolve().then(() => sendWebhook(item)).then(result => {
      const attempts = item.attempts + 1;
      const retry = !result.ok && attempts < 4 && item.event !== 'test';
      return db.finishDelivery(item.id, attempts,
        result.ok ? 'delivered' : retry ? 'queued' : 'failed',
        Date.now() + 30_000 * 2 ** (attempts - 1), result.detail, item.lease);
    }).catch(error => console.error('Webhook failed to finish.', error.message))
      .finally(() => deliveries.delete(item.id)));
  }
}
