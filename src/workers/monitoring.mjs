export async function monitoring(db, now, checks, runCheck, track) {
  const checkCapacity = Math.min(12, 24 - checks.size);
  for (const item of checkCapacity ? await db.dueMonitors(now, checkCapacity, [...checks]) : []) {
    if (checks.has(item.id)) continue;
    checks.add(item.id);
    track(Promise.resolve().then(() => runCheck(item))
      .then(result => db.recordCheck(item, result))
      .catch(error => console.error('Check failed to finish.', error.message))
      .finally(() => checks.delete(item.id)));
  }
}
