-- Removes only seeded rows that nothing points at. Anything a company has actually
-- recorded - an employee on a position, a payslip line on a component - stays behind,
-- because deleting it would be a data loss rather than a rollback.
DELETE d FROM document_folders d
WHERE d.is_system = 1 AND d.name = 'HR (restricted) - personnel files'
  AND NOT EXISTS (
      SELECT 1 FROM (SELECT company_id, folder_id FROM documents) AS doc
      WHERE doc.company_id = d.company_id AND doc.folder_id = d.id);

DELETE dt FROM document_types dt
WHERE dt.is_system = 1
  AND dt.code IN ('EMP_CONTRACT','OFFER_LETTER','NATIONAL_ID','QUALIFICATION','MEDICAL','DISCIPLINARY','CV')
  AND NOT EXISTS (
      SELECT 1 FROM (SELECT company_id, document_type_id FROM documents) AS doc
      WHERE doc.company_id = dt.company_id AND doc.document_type_id = dt.id);

DELETE lt FROM leave_types lt
WHERE lt.code IN ('ANNUAL','SICK_FULL','SICK_HALF','MATERNITY','PATERNITY','COMPASSIONATE','STUDY','UNPAID')
  AND NOT EXISTS (
      SELECT 1 FROM (SELECT company_id, leave_type_id FROM leave_requests) AS l
      WHERE l.company_id = lt.company_id AND l.leave_type_id = lt.id)
  AND NOT EXISTS (
      SELECT 1 FROM (SELECT company_id, leave_type_id FROM leave_ledger) AS l
      WHERE l.company_id = lt.company_id AND l.leave_type_id = lt.id);

DELETE pc FROM pay_components pc
WHERE pc.is_system = 1
  AND NOT EXISTS (
      SELECT 1 FROM (SELECT company_id, pay_component_id FROM payroll_item_lines) AS l
      WHERE l.company_id = pc.company_id AND l.pay_component_id = pc.id);

DELETE pg FROM pay_groups pg
WHERE pg.code IN ('MONTHLY','WEEKLY')
  AND NOT EXISTS (
      SELECT 1 FROM (SELECT company_id, pay_group_id FROM employee_pay_setups) AS s
      WHERE s.company_id = pg.company_id AND s.pay_group_id = pg.id);

DELETE jp FROM job_positions jp
WHERE NOT EXISTS (
    SELECT 1 FROM (SELECT company_id, position_id FROM employees) AS e
    WHERE e.company_id = jp.company_id AND e.position_id = jp.id AND e.position_id IS NOT NULL);

DELETE d FROM departments d
WHERE d.code IN ('MGT','SITE','ENG','FIN','PROC','HR')
  AND NOT EXISTS (
      SELECT 1 FROM (SELECT company_id, department_id FROM employees) AS e
      WHERE e.company_id = d.company_id AND e.department_id = d.id AND e.department_id IS NOT NULL);

DELETE hs FROM hr_settings hs
WHERE NOT EXISTS (
    SELECT 1 FROM (SELECT company_id FROM employees) AS e WHERE e.company_id = hs.company_id);
