import express from 'express';
import { createRequestHandler } from '../../../api.mjs';

export function adminRoutes(app, { storage, privateHeaders, sameOrigin, available, sessionToken }) {
  const admin = express.Router();
  app.use('/admin', privateHeaders, sameOrigin, available, admin);
  admin.get('/', async (req,res) => {
    try {
      await storage.admin.check(sessionToken(req));
      res.sendStatus(204);
    } catch (error) {
      if (error.status === 401) return res.redirect(302, '/app?admin-login');
      throw error;
    }
  });
  admin.get('/overview', async (req,res) => res.json(await storage.admin.overview(sessionToken(req))));
  admin.post('/manage', express.json({limit:'4kb'}), async (req,res) =>
    res.json(await storage.admin.manage(sessionToken(req),req.body)));

  // Visits never change workspace membership or the dashboard session's default workspace.
  admin.get('/workspace/:visit', async (req,res) => {
    await storage.admin.visit(sessionToken(req),req.params.visit);
    res.sendStatus(204);
  });
  admin.get('/workspace/:visit/context', async (req,res) => {
    const tenant = await storage.admin.visit(sessionToken(req),req.params.visit);
    const workspace = { slug:tenant.slug, name:tenant.name, pilot:tenant.selfServe };
    res.json({user:{name:'Administrator'}, workspace, workspaces:[workspace], expires:tenant.expires});
  });
  admin.use('/workspace/:visit/api', async (req,res,next) => {
    const operation = req.method === 'GET' ? null : req.method + ' ' + req.path.slice(0,120);
    req.adminTenant = await storage.admin.visit(sessionToken(req),req.params.visit,operation);
    next();
  }, createRequestHandler(storage, {accountWorkspace:req => req.adminTenant}));
}
