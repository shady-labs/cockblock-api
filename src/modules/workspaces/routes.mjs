export function workspaceRoutes(auth, { accounts, requireSession, sessionToken, fail }) {
  auth.post('/workspace/link', async (req, res) => {
    const identity = await requireSession(req);
    const key = req.body?.key;
    if (!/^ovl_[A-Za-z0-9_-]{43}$/.test(key ?? '')) throw fail(400, 'Enter a valid Overline workspace API key.');
    const slug = await accounts.linkWorkspace(identity, sessionToken(req), key);
    res.json({ slug });
  });

  auth.post('/workspace/select', async (req, res) => {
    await requireSession(req);
    const slug = req.body?.slug;
    if (!/^[a-z][a-z0-9-]{2,39}$/.test(slug ?? '')) throw fail(400, 'Select a valid workspace.');
    await accounts.selectWorkspace(sessionToken(req), slug);
    res.json({ slug });
  });
}
