export async function changeUserAccess(client, action, target, audit, reject) {
  const subject = (await client.query('SELECT handle FROM overline.app_users WHERE id=$1 FOR UPDATE',[target])).rows[0];
  if (!subject) reject(404,'Account not found.');
  const admin = await client.query('SELECT user_id FROM overline.platform_admins WHERE user_id=$1',[target]);
  if (admin.rows.length) reject(403,'Administrator accounts are protected.');
  if (action !== 'revoke') await client.query('UPDATE overline.app_users SET suspended=$2 WHERE id=$1',[target,action==='suspend']);
  if (action !== 'restore') await client.query('DELETE FROM overline.app_sessions WHERE user_id=$1',[target]);
  await audit(action,target,subject.handle);
  return {};
}
