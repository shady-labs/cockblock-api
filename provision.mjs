
import { runtimeStorage } from './src/database/runtime.mjs';

const [mode, slug, ...title] = process.argv.slice(2);
if (!['create', 'rotate'].includes(mode) || !/^[a-z][a-z0-9-]{2,39}$/.test(slug ?? '')) {
  console.error('Usage: node provision.mjs create <slug> <display name>');
  console.error('       node provision.mjs rotate <slug>');
  process.exit(1);
}
const { registry } = await runtimeStorage();
let token;
if (mode === 'create') {
  const name = title.join(' ').trim();
  if (!name || name.length > 80) throw new Error('Provide a display name between 1 and 80 characters.');
  if (await registry.workspace(slug)) throw new Error('This workspace slug is already in use.');
  token = await registry.provision(slug, name);
} else {
  token = await registry.rotate(slug);
  if (!token) throw new Error('This workspace does not exist.');
}
console.log(JSON.stringify({ workspace: slug, apiKey: token }, null, 2));
