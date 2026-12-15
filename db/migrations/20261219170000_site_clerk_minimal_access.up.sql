-- A site clerk's world is Site Management: requests, attendance and the site
-- store. The extra grants it carried (projects.view, catalog.view,
-- inventory.view, documents.view, self.*) were only there to feed pickers and
-- attachments inside site screens - they also unlocked the Projects,
-- Procurement, Inventory, Documents and HR sidebar modules, which a clerk
-- should never see. Those code paths now work without them:
--   * GET /v1/sites serves the site picker (scoped to assignments)
--   * GET /v1/catalog/units and GET /v1/document-types accept sites.view
--   * document upload/download stay via documents.create/download, which are
--     attachment capabilities, not the Documents workspace.
DELETE rp FROM role_permissions rp
JOIN roles r ON r.id = rp.role_id
JOIN permissions p ON p.id = rp.permission_id
WHERE r.code = 'site_clerk'
  AND p.code IN (
    'catalog.view', 'documents.view', 'inventory.view', 'projects.view',
    'self.leave.request', 'self.payslips.view', 'self.profile.view');
