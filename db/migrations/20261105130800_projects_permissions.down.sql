DELETE rp FROM role_permissions rp
JOIN roles r ON r.id = rp.role_id
JOIN permissions p ON p.id = rp.permission_id
WHERE p.module IN ('clients','suppliers','projects','catalog','boq','mr','pr','rfq','po','grn','invoice','procurement');

DELETE FROM permissions WHERE module IN
  ('clients','suppliers','projects','catalog','boq','mr','pr','rfq','po','grn','invoice','procurement');
