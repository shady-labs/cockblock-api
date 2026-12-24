export function issues(sample) {
  const problems = [];
  if (sample.cpu >= 90) problems.push('CPU ≥ 90%');
  if (sample.memoryUsed / sample.memory >= .9) problems.push('Memory ≥ 90%');
  if (sample.diskUsed / sample.disk >= .9) problems.push('Disk ≥ 90%');
  const services = sample.services;
  if (!services) return problems;
  if (services.config !== 'ok') problems.push('Invalid check configuration');
  for (const check of services.checks) if (!check.up) problems.push('Check failed · ' + check.name);
  if (services.docker === 'stale' || services.docker === 'invalid') problems.push('Docker snapshot unavailable');
  else for (const item of services.containers) {
    if (item.health === 'unhealthy' || ['dead', 'restarting', 'exited'].includes(item.state)) {
      problems.push('Container · ' + item.name + ' · ' + (item.state === 'running' ? item.health : item.state));
    }
  }
  return problems.sort();
}

// One notification per change in the set of active problems on a server.
export function evaluate(previous, servers, now) {
  const active = {};
  const changes = [];
  for (const { id, name, sample } of servers) {
    if (!sample) continue;
    const current = now - sample.time > 90_000 ? ['Offline'] : issues(sample);
    const before = previous[id] ?? [];
    if (current.length) active[id] = current;
    if (JSON.stringify(current) === JSON.stringify(before)) continue;
    const event = current.length ? 'infrastructure' : 'infrastructure_recovery';
    changes.push({ event, data: { server: { id, name }, problems: current, previous: before,
      lastReport: sample.time, detail: current.join(', ') || 'All clear' } });
  }
  return { active, changes };
}
